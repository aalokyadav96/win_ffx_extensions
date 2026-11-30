package main

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	afInet              = 2
	tcpTableOwnerPidAll = 5
	mibTcpStateEstab    = 5
	mibTcpStateSynSent  = 3
)

type mibTcpRowOwnerPid struct {
	State      uint32
	LocalAddr  uint32
	LocalPort  uint32
	RemoteAddr uint32
	RemotePort uint32
	OwningPid  uint32
}

type mibTcpTableOwnerPid struct {
	NumEntries uint32
	Table      [1]mibTcpRowOwnerPid
}

var (
	modIphlpapi             = windows.NewLazySystemDLL("iphlpapi.dll")
	procGetExtendedTcpTable = modIphlpapi.NewProc("GetExtendedTcpTable")
)

type EndpointEvent struct {
	PID        uint32
	AppName    string
	AppPath    string
	RemoteIP   string
	RemotePort uint16
	Domain     string
	LastSeen   time.Time
}

type Firewall struct {
	mu           sync.RWMutex
	observed     map[string]*EndpointEvent // key: appPath|remoteIP:port
	dnsCache     map[string]string         // IP -> hostname
	blockedApps  map[string]bool           // lowercase exe path
	blockedHosts map[string]bool           // IP or domain substring
}

func NewFirewall() *Firewall {
	return &Firewall{
		observed:     make(map[string]*EndpointEvent),
		dnsCache:     make(map[string]string),
		blockedApps:  make(map[string]bool),
		blockedHosts: make(map[string]bool),
	}
}

func uint32ToIP(addr uint32) net.IP {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, addr)
	return net.IP(b)
}

func ntohs(port uint32) uint16 {
	return uint16((port>>8)&0xff | (port&0xff)<<8)
}

func getProcessPath(pid uint32) string {
	if pid == 0 {
		return "System Idle Process"
	}
	if pid == 4 {
		return "System"
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return fmt.Sprintf("PID:%d", pid)
	}
	defer windows.CloseHandle(h)

	var buf [windows.MAX_PATH]uint16
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil {
		return fmt.Sprintf("PID:%d", pid)
	}
	return syscall.UTF16ToString(buf[:size])
}

func (fw *Firewall) resolveHost(ip string) string {
	fw.mu.RLock()
	if host, ok := fw.dnsCache[ip]; ok {
		fw.mu.RUnlock()
		return host
	}
	fw.mu.RUnlock()

	names, err := net.LookupAddr(ip)
	host := ""
	if err == nil && len(names) > 0 {
		host = strings.TrimSuffix(names[0], ".")
	}

	fw.mu.Lock()
	fw.dnsCache[ip] = host
	fw.mu.Unlock()
	return host
}

func (fw *Firewall) pollConnections() error {
	var size uint32
	procGetExtendedTcpTable.Call(0, uintptr(unsafe.Pointer(&size)), 0, afInet, tcpTableOwnerPidAll, 0)
	if size == 0 {
		return fmt.Errorf("empty tcp table size")
	}

	buf := make([]byte, size)
	ret, _, err := procGetExtendedTcpTable.Call(
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)),
		0,
		afInet,
		tcpTableOwnerPidAll,
		0,
	)
	if ret != 0 {
		return fmt.Errorf("GetExtendedTcpTable failed: %v (code %d)", err, ret)
	}

	table := (*mibTcpTableOwnerPid)(unsafe.Pointer(&buf[0]))
	rows := unsafe.Slice(&table.Table[0], table.NumEntries)

	for _, row := range rows {
		// Track active outbound/established or connecting sockets
		if row.State != mibTcpStateEstab && row.State != mibTcpStateSynSent {
			continue
		}
		remoteIP := uint32ToIP(row.RemoteAddr)
		if remoteIP.IsLoopback() || remoteIP.IsUnspecified() {
			continue
		}

		ipStr := remoteIP.String()
		rPort := ntohs(row.RemotePort)
		appPath := getProcessPath(row.OwningPid)
		appName := filepath.Base(appPath)
		key := fmt.Sprintf("%s|%s:%d", appPath, ipStr, rPort)

		fw.mu.Lock()
		ev, exists := fw.observed[key]
		if !exists {
			ev = &EndpointEvent{
				PID:        row.OwningPid,
				AppName:    appName,
				AppPath:    appPath,
				RemoteIP:   ipStr,
				RemotePort: rPort,
				LastSeen:   time.Now(),
			}
			fw.observed[key] = ev
			fw.mu.Unlock()

			// Resolve reverse DNS asynchronously
			go func(e *EndpointEvent) {
				e.Domain = fw.resolveHost(e.RemoteIP)
				fw.enforceIfBlocked(e)
			}(ev)
		} else {
			ev.LastSeen = time.Now()
			fw.mu.Unlock()
		}
	}
	return nil
}

func (fw *Firewall) enforceIfBlocked(ev *EndpointEvent) {
	fw.mu.RLock()
	appBlocked := fw.blockedApps[strings.ToLower(ev.AppPath)]
	hostBlocked := fw.blockedHosts[strings.ToLower(ev.RemoteIP)]
	if !hostBlocked && ev.Domain != "" {
		domLower := strings.ToLower(ev.Domain)
		for pattern := range fw.blockedHosts {
			if strings.Contains(domLower, pattern) {
				hostBlocked = true
				break
			}
		}
	}
	fw.mu.RUnlock()

	if appBlocked {
		_ = blockAppWindowsFirewall(ev.AppPath)
	}
	if hostBlocked {
		_ = blockIPWindowsFirewall(ev.RemoteIP)
	}
}

// Block an executable using Windows Defender Firewall via netsh
func blockAppWindowsFirewall(exePath string) error {
	if !strings.HasSuffix(strings.ToLower(exePath), ".exe") {
		return fmt.Errorf("invalid executable path: %s", exePath)
	}
	ruleName := "GoAppFW_App_" + filepath.Base(exePath)
	cmd := exec.Command("netsh", "advfirewall", "firewall", "add", "rule",
		"name="+ruleName,
		"dir=out",
		"action=block",
		"program="+exePath,
		"enable=yes",
	)
	return cmd.Run()
}

// Block a remote IP across all apps using Windows Defender Firewall via netsh
func blockIPWindowsFirewall(ip string) error {
	ruleName := "GoAppFW_IP_" + ip
	cmd := exec.Command("netsh", "advfirewall", "firewall", "add", "rule",
		"name="+ruleName,
		"dir=out",
		"action=block",
		"remoteip="+ip,
		"enable=yes",
	)
	return cmd.Run()
}

func (fw *Firewall) printEndpoints() {
	fw.mu.RLock()
	defer fw.mu.RUnlock()

	fmt.Println("\n--- Observed Application Endpoints ---")
	fmt.Printf("%-22s %-7s %-16s %-6s %-32s\n", "APPLICATION", "PID", "REMOTE IP", "PORT", "HOST / RDNS")
	fmt.Println(strings.Repeat("-", 90))
	for _, ev := range fw.observed {
		host := ev.Domain
		if host == "" {
			host = "-"
		}
		fmt.Printf("%-22s %-7d %-16s %-6d %-32s\n",
			truncate(ev.AppName, 21), ev.PID, ev.RemoteIP, ev.RemotePort, truncate(host, 31))
	}
	fmt.Println()
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max-3] + "..."
}

func main() {
	fw := NewFirewall()

	// Background polling loop every 1.5 seconds
	go func() {
		for {
			if err := fw.pollConnections(); err != nil {
				fmt.Fprintf(os.Stderr, "[warn] poll error: %v\n", err)
			}
			time.Sleep(1500 * time.Millisecond)
		}
	}()

	fmt.Println("Windows Go App Firewall started (Run as Administrator to block).")
	fmt.Println("Commands:")
	fmt.Println("  list                  -> Show apps and endpoints they are talking to")
	fmt.Println("  blockapp <full_path>  -> Block an app (e.g., blockapp C:\\Path\\To\\app.exe)")
	fmt.Println("  blockhost <ip|domain> -> Block suspicious IP or domain match")
	fmt.Println("  quit                  -> Exit")

	scanner := bufio.NewScanner(os.Stdin)
	for {
		fmt.Print("> ")
		if !scanner.Scan() {
			break
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, " ", 2)
		cmd := strings.ToLower(parts[0])

		switch cmd {
		case "list":
			fw.printEndpoints()
		case "blockapp":
			if len(parts) < 2 {
				fmt.Println("Usage: blockapp C:\\path\\to\\app.exe")
				continue
			}
			exe := strings.Trim(parts[1], `"`)
			fw.mu.Lock()
			fw.blockedApps[strings.ToLower(exe)] = true
			fw.mu.Unlock()
			if err := blockAppWindowsFirewall(exe); err != nil {
				fmt.Printf("Failed to add firewall rule (are you Admin?): %v\n", err)
			} else {
				fmt.Printf("Blocked application: %s\n", exe)
			}
		case "blockhost":
			if len(parts) < 2 {
				fmt.Println("Usage: blockhost <ip or domain substring>")
				continue
			}
			target := strings.ToLower(strings.TrimSpace(parts[1]))
			fw.mu.Lock()
			fw.blockedHosts[target] = true
			fw.mu.Unlock()
			if net.ParseIP(target) != nil {
				if err := blockIPWindowsFirewall(target); err != nil {
					fmt.Printf("Failed to block IP: %v\n", err)
				} else {
					fmt.Printf("Blocked IP: %s\n", target)
				}
			} else {
				fmt.Printf("Added domain watch/block rule for: %s\n", target)
			}
		case "quit", "exit":
			return
		default:
			fmt.Println("Unknown command. Use: list, blockapp, blockhost, quit")
		}
	}
}
