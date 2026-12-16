package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "embed"
)

//go:embed index.html
var indexHTML []byte

type ProxyConfig struct {
	ListenAddr      string `json:"listen_addr"`
	WebUIAddr       string `json:"web_ui_addr"`
	UpstreamEnabled bool   `json:"upstream_enabled"`
	UpstreamURL     string `json:"upstream_url"` // e.g. socks5://127.0.0.1:1080, socks5h://127.0.0.1:1080, or http://127.0.0.1:8080
}

type LogEntry struct {
	Time     string `json:"time"`
	Method   string `json:"method"`
	Host     string `json:"host"`
	Route    string `json:"route"`
	Status   string `json:"status"`
	BytesOut int64  `json:"bytes_out"`
}

type StatsSnapshot struct {
	ActiveConns int64 `json:"active_conns"`
	TotalReqs   int64 `json:"total_reqs"`
	BytesTx     int64 `json:"bytes_tx"`
	BytesRx     int64 `json:"bytes_rx"`
}

type SSEEvent struct {
	Type  string         `json:"type"` // "log" or "stats"
	Log   *LogEntry      `json:"log,omitempty"`
	Stats *StatsSnapshot `json:"stats,omitempty"`
}

type AppState struct {
	mu          sync.RWMutex
	cfg         ProxyConfig
	activeConns int64
	totalReqs   int64
	bytesTx     int64
	bytesRx     int64
	clients     map[chan SSEEvent]struct{}
	clientsMu   sync.Mutex
}

var state = &AppState{
	cfg: ProxyConfig{
		ListenAddr:      "127.0.0.1:55555",
		WebUIAddr:       "127.0.0.1:8090",
		UpstreamEnabled: false,
		UpstreamURL:     "socks5h://127.0.0.1:1080",
	},
	clients: make(map[chan SSEEvent]struct{}),
}

func (s *AppState) getConfig() ProxyConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

func (s *AppState) setConfig(cfg ProxyConfig) {
	s.mu.Lock()
	s.cfg = cfg
	s.mu.Unlock()
}

func (s *AppState) statsSnapshot() StatsSnapshot {
	return StatsSnapshot{
		ActiveConns: atomic.LoadInt64(&s.activeConns),
		TotalReqs:   atomic.LoadInt64(&s.totalReqs),
		BytesTx:     atomic.LoadInt64(&s.bytesTx),
		BytesRx:     atomic.LoadInt64(&s.bytesRx),
	}
}

func (s *AppState) emit(ev SSEEvent) {
	s.clientsMu.Lock()
	defer s.clientsMu.Unlock()
	for ch := range s.clients {
		select {
		case ch <- ev:
		default:
		}
	}
}

func (s *AppState) pushLog(entry LogEntry) {
	s.emit(SSEEvent{Type: "log", Log: &entry})
	s.pushStats()
}

func (s *AppState) pushStats() {
	snap := s.statsSnapshot()
	s.emit(SSEEvent{Type: "stats", Stats: &snap})
}

func splitHostPortDefault(addr, defaultPort string) (string, uint16, error) {
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		if strings.Contains(err.Error(), "missing port") {
			host = strings.Trim(addr, "[]")
			portStr = defaultPort
		} else {
			return "", 0, err
		}
	}
	p, err := strconv.Atoi(portStr)
	if err != nil || p <= 0 || p > 65535 {
		return "", 0, fmt.Errorf("invalid port: %s", portStr)
	}
	return host, uint16(p), nil
}

// dialSOCKS5 connects to a SOCKS5 proxy and asks the remote proxy to resolve targetAddr (prevents local DNS leaks).
func dialSOCKS5(proxyURL *url.URL, targetAddr string) (net.Conn, error) {
	proxyHost := proxyURL.Host
	if proxyURL.Port() == "" {
		proxyHost = net.JoinHostPort(proxyURL.Hostname(), "1080")
	}

	conn, err := net.DialTimeout("tcp", proxyHost, 10*time.Second)
	if err != nil {
		return nil, fmt.Errorf("socks5 dial failed: %w", err)
	}
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))

	hasAuth := proxyURL.User != nil && proxyURL.User.Username() != ""
	if hasAuth {
		_, err = conn.Write([]byte{0x05, 0x02, 0x00, 0x02})
	} else {
		_, err = conn.Write([]byte{0x05, 0x01, 0x00})
	}
	if err != nil {
		conn.Close()
		return nil, err
	}

	var greeting [2]byte
	if _, err := io.ReadFull(conn, greeting[:]); err != nil {
		conn.Close()
		return nil, err
	}
	if greeting[0] != 0x05 {
		conn.Close()
		return nil, errors.New("invalid SOCKS5 version")
	}

	switch greeting[1] {
	case 0x00:
		// No auth required
	case 0x02:
		if proxyURL.User == nil {
			conn.Close()
			return nil, errors.New("SOCKS5 requires credentials")
		}
		user := proxyURL.User.Username()
		pass, _ := proxyURL.User.Password()
		if len(user) > 255 || len(pass) > 255 {
			conn.Close()
			return nil, errors.New("SOCKS5 credentials too long")
		}
		authBuf := make([]byte, 0, 3+len(user)+len(pass))
		authBuf = append(authBuf, 0x01, byte(len(user)))
		authBuf = append(authBuf, user...)
		authBuf = append(authBuf, byte(len(pass)))
		authBuf = append(authBuf, pass...)
		if _, err := conn.Write(authBuf); err != nil {
			conn.Close()
			return nil, err
		}
		var authResp [2]byte
		if _, err := io.ReadFull(conn, authResp[:]); err != nil {
			conn.Close()
			return nil, err
		}
		if authResp[1] != 0x00 {
			conn.Close()
			return nil, errors.New("SOCKS5 authentication failed")
		}
	default:
		conn.Close()
		return nil, fmt.Errorf("unsupported SOCKS5 auth method: 0x%x", greeting[1])
	}

	targetHost, targetPort, err := splitHostPortDefault(targetAddr, "443")
	if err != nil {
		conn.Close()
		return nil, err
	}

	// VER=5, CMD=1 (CONNECT), RSV=0
	req := make([]byte, 0, 7+len(targetHost))
	req = append(req, 0x05, 0x01, 0x00)

	// Send domain names as ATYP=0x03 so DNS resolution occurs remotely on the SOCKS5 proxy.
	if ip := net.ParseIP(targetHost); ip != nil {
		if v4 := ip.To4(); v4 != nil {
			req = append(req, 0x01)
			req = append(req, v4...)
		} else {
			req = append(req, 0x04)
			req = append(req, ip.To16()...)
		}
	} else {
		if len(targetHost) > 255 {
			conn.Close()
			return nil, errors.New("target hostname too long")
		}
		req = append(req, 0x03, byte(len(targetHost)))
		req = append(req, targetHost...)
	}

	var portBytes [2]byte
	binary.BigEndian.PutUint16(portBytes[:], targetPort)
	req = append(req, portBytes[:]...)

	if _, err := conn.Write(req); err != nil {
		conn.Close()
		return nil, err
	}

	var hdr [4]byte
	if _, err := io.ReadFull(conn, hdr[:]); err != nil {
		conn.Close()
		return nil, err
	}
	if hdr[0] != 0x05 || hdr[1] != 0x00 {
		conn.Close()
		return nil, fmt.Errorf("SOCKS5 connect rejected (rep=0x%x)", hdr[1])
	}

	// Drain bound address field
	switch hdr[3] {
	case 0x01:
		var discard [4 + 2]byte
		_, err = io.ReadFull(conn, discard[:])
	case 0x04:
		var discard [16 + 2]byte
		_, err = io.ReadFull(conn, discard[:])
	case 0x03:
		var lenByte [1]byte
		if _, err = io.ReadFull(conn, lenByte[:]); err == nil {
			discard := make([]byte, int(lenByte[0])+2)
			_, err = io.ReadFull(conn, discard)
		}
	default:
		err = fmt.Errorf("unknown SOCKS5 ATYP: 0x%x", hdr[3])
	}
	if err != nil {
		conn.Close()
		return nil, err
	}

	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}

// dialTarget connects to targetAddr without performing local DNS lookups when bridging through a proxy.
func dialTarget(targetAddr string) (net.Conn, string, error) {
	cfg := state.getConfig()
	if !cfg.UpstreamEnabled || strings.TrimSpace(cfg.UpstreamURL) == "" {
		conn, err := net.DialTimeout("tcp", targetAddr, 10*time.Second)
		return conn, "DIRECT (NO-LEAK)", err
	}

	u, err := url.Parse(strings.TrimSpace(cfg.UpstreamURL))
	if err != nil {
		return nil, "UPSTREAM_ERR", fmt.Errorf("invalid upstream URL: %w", err)
	}

	scheme := strings.ToLower(u.Scheme)
	if scheme == "socks5" || scheme == "socks5h" {
		conn, err := dialSOCKS5(u, targetAddr)
		if err != nil {
			return nil, "SOCKS5_ERR", err
		}
		return conn, "SOCKS5 -> " + u.Host, nil
	}

	upstreamHost := u.Host
	if u.Port() == "" {
		upstreamHost = net.JoinHostPort(u.Hostname(), "80")
	}

	conn, err := net.DialTimeout("tcp", upstreamHost, 10*time.Second)
	if err != nil {
		return nil, "UPSTREAM_ERR", fmt.Errorf("dial upstream failed: %w", err)
	}

	req := fmt.Sprintf("CONNECT %s HTTP/1.1\r\nHost: %s\r\n", targetAddr, targetAddr)
	if u.User != nil {
		pass, _ := u.User.Password()
		auth := base64.StdEncoding.EncodeToString([]byte(u.User.Username() + ":" + pass))
		req += fmt.Sprintf("Proxy-Authorization: Basic %s\r\n", auth)
	}
	req += "\r\n"

	if _, err := conn.Write([]byte(req)); err != nil {
		conn.Close()
		return nil, "UPSTREAM_ERR", err
	}

	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		conn.Close()
		return nil, "UPSTREAM_ERR", err
	}
	resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		conn.Close()
		return nil, "UPSTREAM_ERR", fmt.Errorf("upstream rejected CONNECT: %s", resp.Status)
	}

	return conn, "HTTP-BRIDGE -> " + upstreamHost, nil
}

func handleHTTPS(w http.ResponseWriter, r *http.Request) {
	atomic.AddInt64(&state.totalReqs, 1)
	atomic.AddInt64(&state.activeConns, 1)
	state.pushStats()
	defer func() {
		atomic.AddInt64(&state.activeConns, -1)
		state.pushStats()
	}()

	destConn, route, err := dialTarget(r.Host)
	if err != nil {
		state.pushLog(LogEntry{
			Time:   time.Now().Format("15:04:05"),
			Method: "CONNECT",
			Host:   r.Host,
			Route:  route,
			Status: "502 Bad Gateway",
		})
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer destConn.Close()

	hijacker, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "Hijacking not supported", http.StatusInternalServerError)
		return
	}

	clientConn, _, err := hijacker.Hijack()
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	defer clientConn.Close()

	_, _ = clientConn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))

	var tx, rx int64
	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		n, _ := io.Copy(destConn, clientConn)
		atomic.AddInt64(&tx, n)
		atomic.AddInt64(&state.bytesTx, n)
		if tcp, ok := destConn.(*net.TCPConn); ok {
			_ = tcp.CloseWrite()
		}
	}()

	go func() {
		defer wg.Done()
		n, _ := io.Copy(clientConn, destConn)
		atomic.AddInt64(&rx, n)
		atomic.AddInt64(&state.bytesRx, n)
		if tcp, ok := clientConn.(*net.TCPConn); ok {
			_ = tcp.CloseWrite()
		}
	}()

	wg.Wait()

	state.pushLog(LogEntry{
		Time:     time.Now().Format("15:04:05"),
		Method:   "CONNECT",
		Host:     r.Host,
		Route:    route,
		Status:   "200 OK",
		BytesOut: atomic.LoadInt64(&rx),
	})
}

func handleHTTP(w http.ResponseWriter, r *http.Request) {
	atomic.AddInt64(&state.totalReqs, 1)
	state.pushStats()

	cfg := state.getConfig()
	route := "DIRECT (NO-LEAK)"

	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if cfg.UpstreamEnabled && strings.TrimSpace(cfg.UpstreamURL) != "" {
				if u, err := url.Parse(strings.TrimSpace(cfg.UpstreamURL)); err == nil {
					scheme := strings.ToLower(u.Scheme)
					if scheme == "socks5" || scheme == "socks5h" {
						route = "SOCKS5 -> " + u.Host
						return dialSOCKS5(u, addr)
					}
				}
			}
			return (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, network, addr)
		},
	}

	if cfg.UpstreamEnabled && strings.TrimSpace(cfg.UpstreamURL) != "" {
		if u, err := url.Parse(strings.TrimSpace(cfg.UpstreamURL)); err == nil {
			scheme := strings.ToLower(u.Scheme)
			if scheme != "socks5" && scheme != "socks5h" {
				transport.Proxy = http.ProxyURL(u)
				route = "HTTP-BRIDGE -> " + u.Host
			}
		}
	}

	outReq := r.Clone(r.Context())
	outReq.RequestURI = ""
	outReq.Header.Del("Proxy-Connection")

	resp, err := transport.RoundTrip(outReq)
	if err != nil {
		state.pushLog(LogEntry{
			Time:   time.Now().Format("15:04:05"),
			Method: r.Method,
			Host:   r.Host,
			Route:  route,
			Status: "502 Error",
		})
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	for k, vv := range resp.Header {
		for _, v := range vv {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	n, _ := io.Copy(w, resp.Body)
	atomic.AddInt64(&state.bytesRx, n)

	state.pushLog(LogEntry{
		Time:     time.Now().Format("15:04:05"),
		Method:   r.Method,
		Host:     r.Host,
		Route:    route,
		Status:   resp.Status,
		BytesOut: n,
	})
}

func proxyHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		handleHTTPS(w, r)
	} else {
		handleHTTP(w, r)
	}
}

func startWebUI() {
	cfg := state.getConfig()
	mux := http.NewServeMux()

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(indexHTML)
	})

	mux.HandleFunc("/api/config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(state.getConfig())
			return
		}
		if r.Method == http.MethodPost {
			var next ProxyConfig
			if err := json.NewDecoder(r.Body).Decode(&next); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			curr := state.getConfig()
			next.ListenAddr = curr.ListenAddr
			next.WebUIAddr = curr.WebUIAddr
			state.setConfig(next)
			_ = json.NewEncoder(w).Encode(next)
		}
	})

	mux.HandleFunc("/api/stats", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(state.statsSnapshot())
	})

	mux.HandleFunc("/api/events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")

		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "Streaming unsupported", http.StatusInternalServerError)
			return
		}

		ch := make(chan SSEEvent, 128)
		state.clientsMu.Lock()
		state.clients[ch] = struct{}{}
		state.clientsMu.Unlock()

		defer func() {
			state.clientsMu.Lock()
			delete(state.clients, ch)
			state.clientsMu.Unlock()
		}()

		// Send immediate initial stats snapshot on connect
		initSnap := state.statsSnapshot()
		if raw, err := json.Marshal(SSEEvent{Type: "stats", Stats: &initSnap}); err == nil {
			fmt.Fprintf(w, "data: %s\n\n", raw)
			flusher.Flush()
		}

		for {
			select {
			case <-r.Context().Done():
				return
			case ev := <-ch:
				data, _ := json.Marshal(ev)
				fmt.Fprintf(w, "data: %s\n\n", data)
				flusher.Flush()
			}
		}
	})

	log.Printf("Web GUI running at http://%s\n", cfg.WebUIAddr)
	log.Fatal(http.ListenAndServe(cfg.WebUIAddr, mux))
}

func main() {
	cfg := state.getConfig()
	go startWebUI()

	_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", "http://"+cfg.WebUIAddr).Start()

	log.Printf("Proxy server listening on %s (remote DNS enabled)\n", cfg.ListenAddr)
	server := &http.Server{
		Addr:    cfg.ListenAddr,
		Handler: http.HandlerFunc(proxyHandler),
	}
	log.Fatal(server.ListenAndServe())
}
