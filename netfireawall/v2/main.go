package main

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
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
	udpTableOwnerPid    = 1

	mibTcpStateSynSent = 3
	mibTcpStateEstab   = 5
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

type mibUdpRowOwnerPid struct {
	LocalAddr uint32
	LocalPort uint32
	OwningPid uint32
}

type mibUdpTableOwnerPid struct {
	NumEntries uint32
	Table      [1]mibUdpRowOwnerPid
}

var (
	modIphlpapi             = windows.NewLazySystemDLL("iphlpapi.dll")
	procGetExtendedTcpTable = modIphlpapi.NewProc("GetExtendedTcpTable")
	procGetExtendedUdpTable = modIphlpapi.NewProc("GetExtendedUdpTable")
)

type EndpointInfo struct {
	PID        uint32
	AppName    string
	AppPath    string
	Proto      string
	RemoteIP   string
	RemotePort uint16
	PTRHost    string
	Hits       int
	LastSeen   time.Time
}

type Firewall struct {
	mu           sync.RWMutex
	endpoints    map[string]*EndpointInfo // key: exeLower|proto|remoteIP:port
	ptrCache     map[string]string        // remoteIP -> reverse DNS name
	blockedApps  map[string]bool          // exeLower -> blocked
	blockedIPs   map[string]bool          // ip -> blocked
	blockedHosts map[string]string        // pattern -> matched IPs count/note
}

func NewFirewall() *Firewall {
	return &Firewall{
		endpoints:    make(map[string]*EndpointInfo),
		ptrCache:     make(map[string]string),
		blockedApps:  make(map[string]bool),
		blockedIPs:   make(map[string]bool),
		blockedHosts: make(map[string]string),
	}
}

func uint32ToIP(addr uint32) net.IP {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], addr)
	return net.IPv4(b[0], b[1], b[2], b[3])
}

func ntohs(port uint32) uint16 {
	return uint16((port>>8)&0xff | (port&0xff)<<8)
}

func resolveProcessPath(pid uint32, cache map[uint32]string) string {
	if p, ok := cache[pid]; ok {
		return p
	}
	var path string
	switch pid {
	case 0:
		path = "System Idle Process"
	case 4:
		path = `C:\Windows\System32\ntoskrnl.exe`
	default:
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
		if err != nil {
			path = fmt.Sprintf("PID_%d.exe", pid)
		} else {
			defer windows.CloseHandle(h)
			var buf [windows.MAX_PATH]uint16
			size := uint32(len(buf))
			if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil {
				path = fmt.Sprintf("PID_%d.exe", pid)
			} else {
				path = syscall.UTF16ToString(buf[:size])
			}
		}
	}
	cache[pid] = path
	return path
}

func (fw *Firewall) lookupPTR(ip string) string {
	fw.mu.RLock()
	if h, ok := fw.ptrCache[ip]; ok {
		fw.mu.RUnlock()
		return h
	}
	fw.mu.RUnlock()

	names, err := net.LookupAddr(ip)
	host := ""
	if err == nil && len(names) > 0 {
		host = strings.TrimSuffix(names[0], ".")
	}

	fw.mu.Lock()
	fw.ptrCache[ip] = host
	fw.mu.Unlock()
	return host
}

func queryTCPTable() ([]mibTcpRowOwnerPid, error) {
	var size uint32
	procGetExtendedTcpTable.Call(0, uintptr(unsafe.Pointer(&size)), 0, afInet, tcpTableOwnerPidAll, 0)
	if size == 0 {
		return nil, nil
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
		return nil, fmt.Errorf("GetExtendedTcpTable failed (code %d): %v", ret, err)
	}
	tbl := (*mibTcpTableOwnerPid)(unsafe.Pointer(&buf[0]))
	if tbl.NumEntries == 0 {
		return nil, nil
	}
	rawRows := unsafe.Slice(&tbl.Table[0], tbl.NumEntries)
	out := make([]mibTcpRowOwnerPid, len(rawRows))
	copy(out, rawRows)
	return out, nil
}

func queryUDPTable() ([]mibUdpRowOwnerPid, error) {
	var size uint32
	procGetExtendedUdpTable.Call(0, uintptr(unsafe.Pointer(&size)), 0, afInet, udpTableOwnerPid, 0)
	if size == 0 {
		return nil, nil
	}
	buf := make([]byte, size)
	ret, _, err := procGetExtendedUdpTable.Call(
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)),
		0,
		afInet,
		udpTableOwnerPid,
		0,
	)
	if ret != 0 {
		return nil, fmt.Errorf("GetExtendedUdpTable failed (code %d): %v", ret, err)
	}
	tbl := (*mibUdpTableOwnerPid)(unsafe.Pointer(&buf[0]))
	if tbl.NumEntries == 0 {
		return nil, nil
	}
	rawRows := unsafe.Slice(&tbl.Table[0], tbl.NumEntries)
	out := make([]mibUdpRowOwnerPid, len(rawRows))
	copy(out, rawRows)
	return out, nil
}

func (fw *Firewall) pollOnce() error {
	tcpRows, err := queryTCPTable()
	if err != nil {
		return err
	}
	udpRows, err := queryUDPTable()
	if err != nil {
		return err
	}

	pidCache := make(map[uint32]string)
	newIPsForPTR := make(map[string]bool)

	fw.mu.Lock()
	defer fw.mu.Unlock()

	for _, r := range tcpRows {
		if r.State != mibTcpStateEstab && r.State != mibTcpStateSynSent {
			continue
		}
		ip := uint32ToIP(r.RemoteAddr)
		if ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() {
			continue
		}
		ipStr := ip.String()
		port := ntohs(r.RemotePort)
		exePath := resolveProcessPath(r.OwningPid, pidCache)
		exeKey := strings.ToLower(exePath)
		epKey := fmt.Sprintf("%s|TCP|%s:%d", exeKey, ipStr, port)

		if ep, ok := fw.endpoints[epKey]; ok {
			ep.PID = r.OwningPid
			ep.Hits++
			ep.LastSeen = time.Now()
		} else {
			fw.endpoints[epKey] = &EndpointInfo{
				PID:        r.OwningPid,
				AppName:    filepath.Base(exePath),
				AppPath:    exePath,
				Proto:      "TCP",
				RemoteIP:   ipStr,
				RemotePort: port,
				PTRHost:    fw.ptrCache[ipStr],
				Hits:       1,
				LastSeen:   time.Now(),
			}
		}
		if _, known := fw.ptrCache[ipStr]; !known {
			newIPsForPTR[ipStr] = true
		}
	}

	for _, r := range udpRows {
		ip := uint32ToIP(r.LocalAddr)
		if ip.IsLoopback() || ip.IsUnspecified() {
			continue
		}
		// UDP table in iphlpapi does not list remote peer; track active local bound UDP sockets
		ipStr := ip.String()
		port := ntohs(r.LocalPort)
		exePath := resolveProcessPath(r.OwningPid, pidCache)
		exeKey := strings.ToLower(exePath)
		epKey := fmt.Sprintf("%s|UDP|%s:%d", exeKey, ipStr, port)

		if ep, ok := fw.endpoints[epKey]; ok {
			ep.PID = r.OwningPid
			ep.Hits++
			ep.LastSeen = time.Now()
		} else {
			fw.endpoints[epKey] = &EndpointInfo{
				PID:        r.OwningPid,
				AppName:    filepath.Base(exePath),
				AppPath:    exePath,
				Proto:      "UDP",
				RemoteIP:   ipStr,
				RemotePort: port,
				Hits:       1,
				LastSeen:   time.Now(),
			}
		}
	}

	// Resolve PTR hostnames in background without blocking polling
	for ipStr := range newIPsForPTR {
		go func(targetIP string) {
			host := fw.lookupPTR(targetIP)
			if host == "" {
				return
			}
			fw.mu.Lock()
			defer fw.mu.Unlock()
			for _, ep := range fw.endpoints {
				if ep.RemoteIP == targetIP && ep.PTRHost == "" {
					ep.PTRHost = host
				}
			}
			for pattern := range fw.blockedHosts {
				if strings.Contains(strings.ToLower(host), pattern) && !fw.blockedIPs[targetIP] {
					fw.blockedIPs[targetIP] = true
					go func(ipToBlock string) {
						_ = netshBlockRemoteIP(ipToBlock)
					}(targetIP)
				}
			}
		}(ipStr)
	}

	return nil
}

func sanitizeRuleToken(s string) string {
	replacer := strings.NewReplacer(`\`, `_`, `/`, `_`, `:`, `_`, ` `, `_`, `*`, `_`, `?`, `_`, `"`, `_`, `<`, `_`, `>`, `_`, `|`, `_`)
	return replacer.Replace(s)
}

func netshBlockProgram(exePath string) error {
	cleanPath := strings.Trim(exePath, `"`)
	if !strings.HasSuffix(strings.ToLower(cleanPath), ".exe") {
		return fmt.Errorf("expected an .exe path, got %q", cleanPath)
	}
	ruleName := "GoAppFW_App_" + sanitizeRuleToken(filepath.Base(cleanPath)) + "_" + sanitizeRuleToken(cleanPath)
	cmd := exec.Command("netsh", "advfirewall", "firewall", "add", "rule",
		"name="+ruleName,
		"dir=out",
		"action=block",
		"program="+cleanPath,
		"enable=yes",
		"profile=any",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func netshUnblockProgram(exePath string) error {
	cleanPath := strings.Trim(exePath, `"`)
	ruleName := "GoAppFW_App_" + sanitizeRuleToken(filepath.Base(cleanPath)) + "_" + sanitizeRuleToken(cleanPath)
	cmd := exec.Command("netsh", "advfirewall", "firewall", "delete", "rule",
		"name="+ruleName,
		"program="+cleanPath,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func netshBlockRemoteIP(ip string) error {
	parsed := net.ParseIP(strings.TrimSpace(ip))
	if parsed == nil || parsed.To4() == nil {
		return fmt.Errorf("invalid IPv4 address: %s", ip)
	}
	ipStr := parsed.To4().String()
	ruleName := "GoAppFW_IP_" + sanitizeRuleToken(ipStr)
	cmd := exec.Command("netsh", "advfirewall", "firewall", "add", "rule",
		"name="+ruleName,
		"dir=out",
		"action=block",
		"remoteip="+ipStr,
		"enable=yes",
		"profile=any",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func netshUnblockRemoteIP(ip string) error {
	parsed := net.ParseIP(strings.TrimSpace(ip))
	if parsed == nil || parsed.To4() == nil {
		return fmt.Errorf("invalid IPv4 address: %s", ip)
	}
	ipStr := parsed.To4().String()
	ruleName := "GoAppFW_IP_" + sanitizeRuleToken(ipStr)
	cmd := exec.Command("netsh", "advfirewall", "firewall", "delete", "rule",
		"name="+ruleName,
		"remoteip="+ipStr,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (fw *Firewall) printEndpoints(filterApp string) {
	fw.mu.RLock()
	list := make([]*EndpointInfo, 0, len(fw.endpoints))
	fLower := strings.ToLower(strings.TrimSpace(filterApp))
	for _, ep := range fw.endpoints {
		if fLower != "" && !strings.Contains(strings.ToLower(ep.AppName), fLower) && !strings.Contains(strings.ToLower(ep.AppPath), fLower) {
			continue
		}
		cp := *ep
		list = append(list, &cp)
	}
	fw.mu.RUnlock()

	sort.Slice(list, func(i, j int) bool {
		if list[i].AppName != list[j].AppName {
			return list[i].AppName < list[j].AppName
		}
		if list[i].RemoteIP != list[j].RemoteIP {
			return list[i].RemoteIP < list[j].RemoteIP
		}
		return list[i].RemotePort < list[j].RemotePort
	})

	fmt.Printf("\n%-20s %-6s %-4s %-15s %-5s %-6s %-32s\n",
		"APP", "PID", "TYPE", "IP/ADDR", "PORT", "HITS", "PTR HOSTNAME")
	fmt.Println(strings.Repeat("-", 92))
	for _, ep := range list {
		ptr := ep.PTRHost
		if ptr == "" {
			ptr = "-"
		}
		fmt.Printf("%-20s %-6d %-4s %-15s %-5d %-6d %-32s\n",
			trunc(ep.AppName, 19), ep.PID, ep.Proto, ep.RemoteIP, ep.RemotePort, ep.Hits, trunc(ptr, 31))
	}
	fmt.Printf("Total rows: %d\n\n", len(list))
}

func (fw *Firewall) printRules() {
	fw.mu.RLock()
	defer fw.mu.RUnlock()

	fmt.Println("\n--- Blocked Apps ---")
	if len(fw.blockedApps) == 0 {
		fmt.Println("  (none)")
	}
	for app := range fw.blockedApps {
		fmt.Println("  -", app)
	}

	fmt.Println("--- Blocked IPs ---")
	if len(fw.blockedIPs) == 0 {
		fmt.Println("  (none)")
	}
	for ip := range fw.blockedIPs {
		fmt.Println("  -", ip)
	}

	fmt.Println("--- Watched Hostname Substrings ---")
	if len(fw.blockedHosts) == 0 {
		fmt.Println("  (none)")
	}
	for pat := range fw.blockedHosts {
		fmt.Println("  -", pat)
	}
	fmt.Println()
}

func trunc(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n <= 3 {
		return s[:n]
	}
	return s[:n-3] + "..."
}

func main() {
	fw := NewFirewall()

	go func() {
		for {
			if err := fw.pollOnce(); err != nil {
				fmt.Fprintf(os.Stderr, "\n[warn] %v\n", err)
			}
			time.Sleep(1500 * time.Millisecond)
		}
	}()

	fmt.Println("Zero-DLL Windows Go App Firewall (iphlpapi.dll + netsh)")
	fmt.Println("Commands:")
	fmt.Println("  list [app_filter]     -> Show observed apps & endpoints")
	fmt.Println("  rules                 -> Show active blocked apps, IPs, and host patterns")
	fmt.Println("  blockapp <exe_path>   -> Block outbound traffic for an .exe via netsh")
	fmt.Println("  unblockapp <exe_path> -> Remove app block rule")
	fmt.Println("  blockip <ipv4>        -> Block outbound IPv4 address via netsh")
	fmt.Println("  unblockip <ipv4>      -> Remove IPv4 block rule")
	fmt.Println("  blockhost <substr>    -> Auto-block discovered IPs whose PTR host matches <substr>")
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
		arg := ""
		if len(parts) == 2 {
			arg = strings.TrimSpace(parts[1])
		}

		switch cmd {
		case "list":
			fw.printEndpoints(arg)
		case "rules":
			fw.printRules()
		case "blockapp":
			if arg == "" {
				fmt.Println("Usage: blockapp C:\\Path\\To\\app.exe")
				continue
			}
			clean := strings.Trim(arg, `"`)
			if err := netshBlockProgram(clean); err != nil {
				fmt.Printf("[error] %v\n", err)
				continue
			}
			fw.mu.Lock()
			fw.blockedApps[strings.ToLower(clean)] = true
			fw.mu.Unlock()
			fmt.Printf("[ok] Blocked app: %s\n", clean)
		case "unblockapp":
			if arg == "" {
				fmt.Println("Usage: unblockapp C:\\Path\\To\\app.exe")
				continue
			}
			clean := strings.Trim(arg, `"`)
			if err := netshUnblockProgram(clean); err != nil {
				fmt.Printf("[error] %v\n", err)
				continue
			}
			fw.mu.Lock()
			delete(fw.blockedApps, strings.ToLower(clean))
			fw.mu.Unlock()
			fmt.Printf("[ok] Unblocked app: %s\n", clean)
		case "blockip":
			if err := netshBlockRemoteIP(arg); err != nil {
				fmt.Printf("[error] %v\n", err)
				continue
			}
			fw.mu.Lock()
			fw.blockedIPs[net.ParseIP(arg).To4().String()] = true
			fw.mu.Unlock()
			fmt.Printf("[ok] Blocked IP: %s\n", net.ParseIP(arg).To4().String())
		case "unblockip":
			if err := netshUnblockRemoteIP(arg); err != nil {
				fmt.Printf("[error] %v\n", err)
				continue
			}
			fw.mu.Lock()
			delete(fw.blockedIPs, net.ParseIP(arg).To4().String())
			fw.mu.Unlock()
			fmt.Printf("[ok] Unblocked IP: %s\n", net.ParseIP(arg).To4().String())
		case "blockhost":
			if arg == "" {
				fmt.Println("Usage: blockhost <hostname_substring>")
				continue
			}
			pat := strings.ToLower(arg)
			fw.mu.Lock()
			fw.blockedHosts[pat] = "active"
			var matched []string
			for _, ep := range fw.endpoints {
				if ep.PTRHost != "" && strings.Contains(strings.ToLower(ep.PTRHost), pat) && !fw.blockedIPs[ep.RemoteIP] {
					fw.blockedIPs[ep.RemoteIP] = true
					matched = append(matched, ep.RemoteIP)
				}
			}
			fw.mu.Unlock()
			for _, ipStr := range matched {
				_ = netshBlockRemoteIP(ipStr)
			}
			fmt.Printf("[ok] Watching host substring %q (blocked %d already-known IPs)\n", pat, len(matched))
		case "quit", "exit":
			return
		default:
			fmt.Println("Unknown command. Try: list, rules, blockapp, unblockapp, blockip, unblockip, blockhost, quit")
		}
	}
	if err := scanner.Err(); err != nil {
		fmt.Fprintf(os.Stderr, "[error] reading commands: %v\n", err)
	}
}
