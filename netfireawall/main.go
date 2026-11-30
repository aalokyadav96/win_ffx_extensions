package main

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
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

	guiListenAddr   = "127.0.0.1:8080"
	proxyListenAddr = "127.0.0.1:8888"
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
	PID        uint32    `json:"pid"`
	AppName    string    `json:"app_name"`
	AppPath    string    `json:"app_path"`
	Proto      string    `json:"proto"`
	RemoteIP   string    `json:"remote_ip"`
	RemotePort uint16    `json:"remote_port"`
	FullURL    string    `json:"full_url"`
	PTRHost    string    `json:"ptr_host"`
	Hits       int       `json:"hits"`
	LastSeen   time.Time `json:"last_seen"`
	AppBlocked bool      `json:"app_blocked"`
	IPBlocked  bool      `json:"ip_blocked"`
}

type Firewall struct {
	mu           sync.RWMutex
	endpoints    map[string]*EndpointInfo
	ptrCache     map[string]string
	blockedApps  map[string]bool
	blockedIPs   map[string]bool
	blockedHosts map[string]string // host/URL substring -> note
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

func (fw *Firewall) recordProxyURL(appName, appPath, fullURL, remoteIP string, port uint16) {
	fw.mu.Lock()
	defer fw.mu.Unlock()

	exeKey := strings.ToLower(appPath)
	epKey := fmt.Sprintf("%s|HTTP-PROXY|%s", exeKey, fullURL)
	if ep, ok := fw.endpoints[epKey]; ok {
		ep.Hits++
		ep.LastSeen = time.Now()
		if remoteIP != "" {
			ep.RemoteIP = remoteIP
		}
		if port != 0 {
			ep.RemotePort = port
		}
		return
	}
	fw.endpoints[epKey] = &EndpointInfo{
		PID:        0,
		AppName:    appName,
		AppPath:    appPath,
		Proto:      "PROXY",
		RemoteIP:   remoteIP,
		RemotePort: port,
		FullURL:    fullURL,
		PTRHost:    fw.ptrCache[remoteIP],
		Hits:       1,
		LastSeen:   time.Now(),
	}
}

func (fw *Firewall) isURLOrHostBlocked(target string) bool {
	tLower := strings.ToLower(target)
	fw.mu.RLock()
	defer fw.mu.RUnlock()
	for pat := range fw.blockedHosts {
		if strings.Contains(tLower, pat) {
			return true
		}
	}
	return false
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

func (fw *Firewall) startProxy(addr string) {
	srv := &http.Server{
		Addr: addr,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodConnect {
				hostPort := r.Host
				if !strings.Contains(hostPort, ":") {
					hostPort += ":443"
				}
				fullTarget := "https://" + hostPort
				if fw.isURLOrHostBlocked(fullTarget) || fw.isURLOrHostBlocked(hostPort) {
					fw.recordProxyURL("browser/proxy", "proxy:connect", fullTarget, "", 443)
					http.Error(w, "Blocked by Go App Firewall", http.StatusForbidden)
					return
				}
				dstConn, err := net.DialTimeout("tcp", hostPort, 10*time.Second)
				if err != nil {
					http.Error(w, err.Error(), http.StatusBadGateway)
					return
				}
				remoteIP := ""
				var remotePort uint16
				if tcpAddr, ok := dstConn.RemoteAddr().(*net.TCPAddr); ok {
					remoteIP = tcpAddr.IP.String()
					remotePort = uint16(tcpAddr.Port)
				}
				fw.recordProxyURL("browser/proxy", "proxy:connect", fullTarget, remoteIP, remotePort)

				hijacker, ok := w.(http.Hijacker)
				if !ok {
					_ = dstConn.Close()
					http.Error(w, "Hijacking not supported", http.StatusInternalServerError)
					return
				}
				clientConn, _, err := hijacker.Hijack()
				if err != nil {
					_ = dstConn.Close()
					return
				}
				_, _ = io.WriteString(clientConn, "HTTP/1.1 200 Connection Established\r\n\r\n")
				go func() {
					defer dstConn.Close()
					defer clientConn.Close()
					_, _ = io.Copy(dstConn, clientConn)
				}()
				go func() {
					defer dstConn.Close()
					defer clientConn.Close()
					_, _ = io.Copy(clientConn, dstConn)
				}()
				return
			}

			// Plain HTTP request: full URL is available in r.URL.String()
			fullURL := r.URL.String()
			if fullURL == "" || strings.HasPrefix(fullURL, "/") {
				fullURL = "http://" + r.Host + r.URL.RequestURI()
			}
			if fw.isURLOrHostBlocked(fullURL) || fw.isURLOrHostBlocked(r.Host) {
				fw.recordProxyURL("browser/proxy", "proxy:http", fullURL, "", 80)
				http.Error(w, "Blocked by Go App Firewall", http.StatusForbidden)
				return
			}

			outReq, err := http.NewRequest(r.Method, fullURL, r.Body)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			outReq.Header = r.Header.Clone()
			outReq.Header.Del("Proxy-Connection")

			resp, err := http.DefaultTransport.RoundTrip(outReq)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
			defer resp.Body.Close()

			fw.recordProxyURL("browser/proxy", "proxy:http", fullURL, "", 80)
			for k, vals := range resp.Header {
				for _, v := range vals {
					w.Header().Add(k, v)
				}
			}
			w.WriteHeader(resp.StatusCode)
			_, _ = io.Copy(w, resp.Body)
		}),
	}
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		fmt.Fprintf(os.Stderr, "\n[warn] Proxy server error: %v\n", err)
	}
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

func (fw *Firewall) blockApp(exePath string) error {
	clean := strings.Trim(exePath, `"`)
	if err := netshBlockProgram(clean); err != nil {
		return err
	}
	fw.mu.Lock()
	fw.blockedApps[strings.ToLower(clean)] = true
	fw.mu.Unlock()
	return nil
}

func (fw *Firewall) unblockApp(exePath string) error {
	clean := strings.Trim(exePath, `"`)
	if err := netshUnblockProgram(clean); err != nil {
		return err
	}
	fw.mu.Lock()
	delete(fw.blockedApps, strings.ToLower(clean))
	fw.mu.Unlock()
	return nil
}

func (fw *Firewall) blockIP(ip string) (string, error) {
	parsed := net.ParseIP(strings.TrimSpace(ip))
	if parsed == nil || parsed.To4() == nil {
		return "", fmt.Errorf("invalid IPv4 address: %s", ip)
	}
	ipStr := parsed.To4().String()
	if err := netshBlockRemoteIP(ipStr); err != nil {
		return "", err
	}
	fw.mu.Lock()
	fw.blockedIPs[ipStr] = true
	fw.mu.Unlock()
	return ipStr, nil
}

func (fw *Firewall) unblockIP(ip string) (string, error) {
	parsed := net.ParseIP(strings.TrimSpace(ip))
	if parsed == nil || parsed.To4() == nil {
		return "", fmt.Errorf("invalid IPv4 address: %s", ip)
	}
	ipStr := parsed.To4().String()
	if err := netshUnblockRemoteIP(ipStr); err != nil {
		return "", err
	}
	fw.mu.Lock()
	delete(fw.blockedIPs, ipStr)
	fw.mu.Unlock()
	return ipStr, nil
}

func (fw *Firewall) addHostWatch(pattern string) (int, error) {
	pat := strings.ToLower(strings.TrimSpace(pattern))
	if pat == "" {
		return 0, fmt.Errorf("pattern cannot be empty")
	}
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
	return len(matched), nil
}

func (fw *Firewall) snapshotState() map[string]any {
	fw.mu.RLock()
	defer fw.mu.RUnlock()

	list := make([]EndpointInfo, 0, len(fw.endpoints))
	for _, ep := range fw.endpoints {
		cp := *ep
		cp.AppBlocked = fw.blockedApps[strings.ToLower(ep.AppPath)]
		cp.IPBlocked = fw.blockedIPs[ep.RemoteIP] || fw.isURLOrHostBlocked(ep.FullURL)
		list = append(list, cp)
	}

	sort.Slice(list, func(i, j int) bool {
		if list[i].LastSeen.Equal(list[j].LastSeen) {
			return list[i].AppName < list[j].AppName
		}
		return list[i].LastSeen.After(list[j].LastSeen)
	})

	apps := make([]string, 0, len(fw.blockedApps))
	for a := range fw.blockedApps {
		apps = append(apps, a)
	}
	sort.Strings(apps)

	ips := make([]string, 0, len(fw.blockedIPs))
	for ip := range fw.blockedIPs {
		ips = append(ips, ip)
	}
	sort.Strings(ips)

	hosts := make([]string, 0, len(fw.blockedHosts))
	for h := range fw.blockedHosts {
		hosts = append(hosts, h)
	}
	sort.Strings(hosts)

	return map[string]any{
		"endpoints":     list,
		"blocked_apps":  apps,
		"blocked_ips":   ips,
		"blocked_hosts": hosts,
	}
}

func (fw *Firewall) startWebGUI(addr string) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(webGUIHTML))
	})
	mux.HandleFunc("/api/state", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(fw.snapshotState())
	})
	mux.HandleFunc("/api/action", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Action string `json:"action"`
			Target string `json:"target"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch req.Action {
		case "block_app":
			if err := fw.blockApp(req.Target); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
				return
			}
		case "unblock_app":
			if err := fw.unblockApp(req.Target); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
				return
			}
		case "block_ip":
			if _, err := fw.blockIP(req.Target); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
				return
			}
		case "unblock_ip":
			if _, err := fw.unblockIP(req.Target); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
				return
			}
		case "block_host":
			matched, err := fw.addHostWatch(req.Target)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "matched_ips": matched})
			return
		default:
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "unknown action"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
	})

	srv := &http.Server{Addr: addr, Handler: mux}
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		fmt.Fprintf(os.Stderr, "\n[warn] Web GUI server error: %v\n", err)
	}
}

const webGUIHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width,initial-scale=1" />
<title>Go App Firewall (Windows)</title>
<style>
  body { font-family: Segoe UI, Arial, sans-serif; margin: 20px; background: #11151c; color: #e6edf3; }
  h1 { margin: 0 0 12px; font-size: 20px; }
  .bar { display: flex; gap: 8px; flex-wrap: wrap; margin-bottom: 14px; }
  input, button { padding: 7px 10px; border-radius: 6px; border: 1px solid #30363d; background: #161b22; color: #e6edf3; font-size: 13px; }
  button { cursor: pointer; background: #21262d; }
  button:hover { background: #30363d; }
  button.danger { border-color: #f85149; color: #ff7b72; }
  button.ok { border-color: #3fb950; color: #7ee787; }
  .panels { display: grid; grid-template-columns: repeat(3, minmax(240px, 1fr)); gap: 12px; margin-bottom: 16px; }
  .card { background: #161b22; border: 1px solid #30363d; border-radius: 8px; padding: 10px 12px; font-size: 12px; }
  .card h3 { margin: 0 0 8px; font-size: 13px; color: #8b949e; }
  .rule-row { display: flex; justify-content: space-between; align-items: center; gap: 6px; padding: 3px 0; border-bottom: 1px solid #21262d; word-break: break-all; }
  table { width: 100%; border-collapse: collapse; font-size: 12px; background: #161b22; }
  th, td { border-bottom: 1px solid #21262d; padding: 6px 8px; text-align: left; }
  th { background: #1f242c; position: sticky; top: 0; }
  .badge { padding: 2px 6px; border-radius: 4px; font-size: 11px; }
  .b-blk { background: rgba(248,81,73,.2); color: #ff7b72; }
  .b-ok { background: rgba(63,185,80,.15); color: #7ee787; }
  #status { margin-left: auto; color: #8b949e; font-size: 12px; align-self: center; }
</style>
</head>
<body>
  <h1>Windows Go App Firewall</h1>
  <div class="bar">
    <input id="filter" placeholder="Filter app, URL, IP, or PTR..." oninput="render()" />
    <input id="hostInput" placeholder="Block URL/host substring (e.g. /ads or example.com)" />
    <button onclick="addHost()">Block URL/Host</button>
    <input id="ipInput" placeholder="Block IPv4 (e.g. 1.2.3.4)" />
    <button onclick="addIP()">Block IP</button>
    <span id="status">Loading...</span>
  </div>
  <div class="panels">
    <div class="card"><h3>Blocked Apps</h3><div id="blockedApps"></div></div>
    <div class="card"><h3>Blocked IPs</h3><div id="blockedIPs"></div></div>
    <div class="card"><h3>Blocked URL / Host Substrings</h3><div id="blockedHosts"></div></div>
  </div>
  <table>
    <thead>
      <tr>
        <th>App</th><th>Proto</th><th>Remote IP:Port</th><th>Full URL / Target</th><th>PTR Host</th><th>Hits</th><th>Status</th><th>Actions</th>
      </tr>
    </thead>
    <tbody id="rows"></tbody>
  </table>
<script>
let state = { endpoints: [], blocked_apps: [], blocked_ips: [], blocked_hosts: [] };

async function api(action, target) {
  const res = await fetch('/api/action', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ action, target })
  });
  const data = await res.json();
  if (!res.ok || !data.ok) {
    alert(data.error || 'Action failed');
  }
  await refresh();
}

function addHost() {
  const v = document.getElementById('hostInput').value.trim();
  if (v) api('block_host', v);
}
function addIP() {
  const v = document.getElementById('ipInput').value.trim();
  if (v) api('block_ip', v);
}
function esc(s) {
  return String(s ?? '').replace(/[&<>"']/g, m => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[m]));
}

function render() {
  const q = document.getElementById('filter').value.trim().toLowerCase();
  const appsEl = document.getElementById('blockedApps');
  appsEl.innerHTML = (state.blocked_apps || []).length
    ? state.blocked_apps.map(a => '<div class="rule-row"><span>'+esc(a)+'</span><button class="ok" onclick="api(\'unblock_app\', '+JSON.stringify(a)+')">Unblock</button></div>').join('')
    : '<div>None</div>';

  const ipsEl = document.getElementById('blockedIPs');
  ipsEl.innerHTML = (state.blocked_ips || []).length
    ? state.blocked_ips.map(ip => '<div class="rule-row"><span>'+esc(ip)+'</span><button class="ok" onclick="api(\'unblock_ip\', '+JSON.stringify(ip)+')">Unblock</button></div>').join('')
    : '<div>None</div>';

  const hostsEl = document.getElementById('blockedHosts');
  hostsEl.innerHTML = (state.blocked_hosts || []).length
    ? state.blocked_hosts.map(h => '<div class="rule-row"><span>'+esc(h)+'</span></div>').join('')
    : '<div>None</div>';

  const eps = (state.endpoints || []).filter(ep => {
    if (!q) return true;
    return [ep.app_name, ep.app_path, ep.remote_ip, String(ep.remote_port), ep.full_url, ep.ptr_host].some(v => (v || '').toLowerCase().includes(q));
  });

  document.getElementById('rows').innerHTML = eps.map(ep => {
    const blk = ep.app_blocked || ep.ip_blocked;
    const badge = blk ? '<span class="badge b-blk">BLOCKED</span>' : '<span class="badge b-ok">ACTIVE</span>';
    const appBtn = ep.app_path.startsWith('proxy:')
      ? ''
      : (ep.app_blocked
          ? '<button class="ok" onclick="api(\'unblock_app\', '+JSON.stringify(ep.app_path)+')">Allow App</button>'
          : '<button class="danger" onclick="api(\'block_app\', '+JSON.stringify(ep.app_path)+')">Block App</button>');
    const ipBtn = ep.remote_ip
      ? (ep.ip_blocked
          ? '<button class="ok" onclick="api(\'unblock_ip\', '+JSON.stringify(ep.remote_ip)+')">Allow IP</button>'
          : '<button class="danger" onclick="api(\'block_ip\', '+JSON.stringify(ep.remote_ip)+')">Block IP</button>')
      : '<button class="danger" onclick="api(\'block_host\', '+JSON.stringify(ep.full_url)+')">Block URL</button>';
    return '<tr>'
      + '<td title="'+esc(ep.app_path)+'">'+esc(ep.app_name)+'</td>'
      + '<td>'+esc(ep.proto)+'</td>'
      + '<td>'+esc(ep.remote_ip ? ep.remote_ip+':'+ep.remote_port : '-')+'</td>'
      + '<td title="'+esc(ep.full_url)+'">'+esc(ep.full_url || '-')+'</td>'
      + '<td>'+esc(ep.ptr_host || '-')+'</td>'
      + '<td>'+ep.hits+'</td>'
      + '<td>'+badge+'</td>'
      + '<td>'+appBtn+' '+ipBtn+'</td>'
      + '</tr>';
  }).join('');
}

async function refresh() {
  try {
    const res = await fetch('/api/state');
    state = await res.json();
    render();
    document.getElementById('status').textContent = 'Updated ' + new Date().toLocaleTimeString();
  } catch (e) {
    document.getElementById('status').textContent = 'Disconnected';
  }
}

refresh();
setInterval(refresh, 2000);
</script>
</body>
</html>`

func (fw *Firewall) printEndpoints(filterApp string) {
	fw.mu.RLock()
	list := make([]*EndpointInfo, 0, len(fw.endpoints))
	fLower := strings.ToLower(strings.TrimSpace(filterApp))
	for _, ep := range fw.endpoints {
		if fLower != "" && !strings.Contains(strings.ToLower(ep.AppName), fLower) && !strings.Contains(strings.ToLower(ep.FullURL), fLower) {
			continue
		}
		cp := *ep
		list = append(list, &cp)
	}
	fw.mu.RUnlock()

	sort.Slice(list, func(i, j int) bool {
		return list[i].LastSeen.After(list[j].LastSeen)
	})

	fmt.Printf("\n%-18s %-6s %-15s %-5s %-36s\n", "APP", "TYPE", "IP", "PORT", "URL / PTR")
	fmt.Println(strings.Repeat("-", 86))
	for _, ep := range list {
		detail := ep.FullURL
		if detail == "" {
			detail = ep.PTRHost
		}
		if detail == "" {
			detail = "-"
		}
		fmt.Printf("%-18s %-6s %-15s %-5d %-36s\n",
			trunc(ep.AppName, 17), ep.Proto, ep.RemoteIP, ep.RemotePort, trunc(detail, 35))
	}
	fmt.Printf("Total rows: %d\n\n", len(list))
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

	go fw.startWebGUI(guiListenAddr)
	go fw.startProxy(proxyListenAddr)

	fmt.Printf("Firewall running -> GUI: http://%s | HTTP/CONNECT Proxy: %s\n", guiListenAddr, proxyListenAddr)
	fmt.Println("In Firefox: Settings -> Network Settings -> Manual proxy -> HTTP/HTTPS 127.0.0.1 Port 8888.")
	fmt.Println("CLI: list [filter], blockapp <path>, unblockapp <path>, blockip <ip>, blockhost <substr>, quit")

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
		case "blockapp":
			if err := fw.blockApp(arg); err != nil {
				fmt.Printf("[error] %v\n", err)
			} else {
				fmt.Printf("[ok] Blocked app: %s\n", arg)
			}
		case "unblockapp":
			if err := fw.unblockApp(arg); err != nil {
				fmt.Printf("[error] %v\n", err)
			} else {
				fmt.Printf("[ok] Unblocked app: %s\n", arg)
			}
		case "blockip":
			if ipStr, err := fw.blockIP(arg); err != nil {
				fmt.Printf("[error] %v\n", err)
			} else {
				fmt.Printf("[ok] Blocked IP: %s\n", ipStr)
			}
		case "blockhost":
			if matched, err := fw.addHostWatch(arg); err != nil {
				fmt.Printf("[error] %v\n", err)
			} else {
				fmt.Printf("[ok] Blocking host/URL substring %q (%d IPs blocked)\n", arg, matched)
			}
		case "quit", "exit":
			return
		default:
			fmt.Println("Commands: list, blockapp, unblockapp, blockip, blockhost, quit")
		}
	}

	if err := scanner.Err(); err != nil {
		fmt.Fprintf(os.Stderr, "[error] reading commands: %v\n", err)
	}
}
