package main

import (
	"bufio"
	"context"
	"crypto/subtle"
	"crypto/tls"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

type ProxyConfig struct {
	ListenAddr      string   `json:"listen_addr"`
	WebUIAddr       string   `json:"web_ui_addr"`
	UpstreamEnabled bool     `json:"upstream_enabled"`
	UpstreamURL     string   `json:"upstream_url"`
	ChainEnabled    bool     `json:"chain_enabled"`
	ChainURL        string   `json:"chain_url"`
	DirectHosts     []string `json:"direct_hosts"`
}

type LogEntry struct {
	Time       string `json:"time"`
	Method     string `json:"method"`
	Host       string `json:"host"`
	Route      string `json:"route"`
	Status     string `json:"status"`
	BytesTX    int64  `json:"bytes_tx"`
	BytesRX    int64  `json:"bytes_rx"`
	DurationMS int64  `json:"duration_ms"`
}

type StatsSnapshot struct {
	ActiveConns int64   `json:"active_conns"`
	TotalReqs   int64   `json:"total_reqs"`
	BytesTx     int64   `json:"bytes_tx"`
	BytesRx     int64   `json:"bytes_rx"`
	TxPerSec    int64   `json:"tx_per_sec"`
	RxPerSec    int64   `json:"rx_per_sec"`
	ReqPerSec   float64 `json:"req_per_sec"`
	AvgLatency  float64 `json:"avg_latency_ms"`
	Uptime      int64   `json:"uptime_seconds"`
}

type SSEEvent struct {
	Type  string         `json:"type"`
	Log   *LogEntry      `json:"log,omitempty"`
	Stats *StatsSnapshot `json:"stats,omitempty"`
}

type AppState struct {
	mu          sync.RWMutex
	cfg         ProxyConfig
	configPath  string
	started     time.Time
	activeConns int64
	totalReqs   int64
	bytesTx     int64
	bytesRx     int64
	totalNanos  int64
	txPerSec    int64
	rxPerSec    int64
	reqPerSec   atomic.Value // float64
	logMu       sync.RWMutex
	logs        []LogEntry
	clientsMu   sync.Mutex
	clients     map[chan SSEEvent]struct{}
}

var state = &AppState{
	cfg: ProxyConfig{
		ListenAddr:      "127.0.0.1:55555",
		WebUIAddr:       "127.0.0.1:8090",
		UpstreamEnabled: false,
		UpstreamURL:     "socks5h://127.0.0.1:1080",
	},
	started: time.Now(),
	logs:    make([]LogEntry, 0, 200),
	clients: make(map[chan SSEEvent]struct{}),
}

func init() {
	state.reqPerSec.Store(float64(0))
}

func (s *AppState) getConfig() ProxyConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cfg := s.cfg
	cfg.DirectHosts = append([]string(nil), s.cfg.DirectHosts...)
	return cfg
}

func (s *AppState) setConfig(cfg ProxyConfig) {
	s.mu.Lock()
	s.cfg = cfg
	s.mu.Unlock()
}

func (s *AppState) saveConfig(cfg ProxyConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.configPath)
	if dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
	}
	tmp := s.configPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.configPath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	s.cfg = cfg
	return nil
}

func loadConfig(path string) {
	state.configPath = path
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("Could not read config: %v", err)
		}
		return
	}
	var cfg ProxyConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		log.Printf("Ignoring invalid config file: %v", err)
		return
	}
	defaults := state.getConfig()
	if cfg.ListenAddr == "" {
		cfg.ListenAddr = defaults.ListenAddr
	}
	if cfg.WebUIAddr == "" {
		cfg.WebUIAddr = defaults.WebUIAddr
	}
	if cfg.UpstreamURL == "" {
		cfg.UpstreamURL = defaults.UpstreamURL
	}
	if err := validateConfig(cfg); err != nil {
		log.Printf("Ignoring invalid config file: %v", err)
		return
	}
	state.setConfig(cfg)
}

func (s *AppState) statsSnapshot() StatsSnapshot {
	total := atomic.LoadInt64(&s.totalReqs)
	avg := float64(0)
	if total > 0 {
		avg = float64(atomic.LoadInt64(&s.totalNanos)) / float64(total) / float64(time.Millisecond)
	}
	reqRate, _ := s.reqPerSec.Load().(float64)
	return StatsSnapshot{
		ActiveConns: atomic.LoadInt64(&s.activeConns),
		TotalReqs:   total,
		BytesTx:     atomic.LoadInt64(&s.bytesTx),
		BytesRx:     atomic.LoadInt64(&s.bytesRx),
		TxPerSec:    atomic.LoadInt64(&s.txPerSec),
		RxPerSec:    atomic.LoadInt64(&s.rxPerSec),
		ReqPerSec:   reqRate,
		AvgLatency:  avg,
		Uptime:      int64(time.Since(s.started).Seconds()),
	}
}

func (s *AppState) emit(ev SSEEvent) {
	s.clientsMu.Lock()
	defer s.clientsMu.Unlock()
	for ch := range s.clients {
		select {
		case ch <- ev:
		default:
			// A slow browser must not block proxy traffic.
		}
	}
}

func (s *AppState) pushStats() {
	snap := s.statsSnapshot()
	s.emit(SSEEvent{Type: "stats", Stats: &snap})
}

func (s *AppState) pushLog(entry LogEntry) {
	s.logMu.Lock()
	s.logs = append(s.logs, entry)
	if len(s.logs) > 500 {
		s.logs = append([]LogEntry(nil), s.logs[len(s.logs)-500:]...)
	}
	s.logMu.Unlock()
	s.emit(SSEEvent{Type: "log", Log: &entry})
	s.pushStats()
}

func (s *AppState) logSnapshot() []LogEntry {
	s.logMu.RLock()
	defer s.logMu.RUnlock()
	out := make([]LogEntry, len(s.logs))
	copy(out, s.logs)
	return out
}

func statsLoop() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	lastTX, lastRX, lastReq := int64(0), int64(0), int64(0)
	for range ticker.C {
		tx := atomic.LoadInt64(&state.bytesTx)
		rx := atomic.LoadInt64(&state.bytesRx)
		req := atomic.LoadInt64(&state.totalReqs)
		atomic.StoreInt64(&state.txPerSec, tx-lastTX)
		atomic.StoreInt64(&state.rxPerSec, rx-lastRX)
		state.reqPerSec.Store(float64(req - lastReq))
		lastTX, lastRX, lastReq = tx, rx, req
		state.pushStats()
	}
}

func validateConfig(cfg ProxyConfig) error {
	if cfg.UpstreamEnabled {
		u, err := url.Parse(strings.TrimSpace(cfg.UpstreamURL))
		if err != nil {
			return fmt.Errorf("invalid upstream URL: %w", err)
		}
		scheme := strings.ToLower(u.Scheme)
		switch scheme {
		case "socks5", "socks5h", "http", "https":
		default:
			return errors.New("upstream scheme must be socks5, socks5h, http or https")
		}
		if u.Hostname() == "" {
			return errors.New("upstream URL must include a hostname")
		}
		if u.Port() != "" {
			p, err := strconv.Atoi(u.Port())
			if err != nil || p < 1 || p > 65535 {
				return errors.New("upstream port must be between 1 and 65535")
			}
		}
		if u.User != nil {
			username := u.User.Username()
			password, _ := u.User.Password()
			if strings.ContainsAny(username+password, "\r\n") {
				return errors.New("upstream credentials contain invalid characters")
			}
		}
		if cfg.ChainEnabled {
			if !cfg.UpstreamEnabled {
				return errors.New("enable the primary upstream before enabling proxy chaining")
			}
			u, err := url.Parse(strings.TrimSpace(cfg.ChainURL))
			if err != nil {
				return fmt.Errorf("invalid second upstream URL: %w", err)
			}
			switch strings.ToLower(u.Scheme) {
			case "socks5", "socks5h", "http", "https":
			default:
				return errors.New("second upstream scheme must be socks5, socks5h, http or https")
			}
			if u.Hostname() == "" {
				return errors.New("second upstream URL must include a hostname")
			}
			if u.Port() != "" {
				p, err := strconv.Atoi(u.Port())
				if err != nil || p < 1 || p > 65535 {
					return errors.New("second upstream port must be between 1 and 65535")
				}
			}
			if u.User != nil {
				username := u.User.Username()
				password, _ := u.User.Password()
				if strings.ContainsAny(username+password, "\r\n") {
					return errors.New("second upstream credentials contain invalid characters")
				}
			}
		}
	}
	for _, host := range cfg.DirectHosts {
		host = strings.TrimSpace(strings.ToLower(host))
		if host == "" || strings.ContainsAny(host, " /\\:*?[]") {
			return fmt.Errorf("invalid direct-route hostname: %q", host)
		}
	}
	return nil
}

func hostOnly(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err == nil {
		return strings.Trim(host, "[]")
	}
	return strings.Trim(addr, "[]")
}

func isDirectHost(target string, hosts []string) bool {
	host := strings.ToLower(strings.TrimSuffix(hostOnly(target), "."))
	for _, item := range hosts {
		rule := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(item), "."))
		if rule == "" {
			continue
		}
		if host == rule || strings.HasSuffix(host, "."+rule) {
			return true
		}
	}
	return false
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

func writeAll(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}

type bufferedConn struct {
	net.Conn
	reader *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) {
	return c.reader.Read(p)
}

// dialProxyHandshake negotiates a proxy protocol over an already-open connection.
// This is what makes multi-hop proxy chains possible: each hop tunnels to the
// next proxy, rather than opening a separate direct connection.
func dialProxyHandshake(ctx context.Context, conn net.Conn, proxyURL *url.URL, targetAddr string) (net.Conn, error) {
	if conn == nil {
		return nil, errors.New("nil proxy connection")
	}
	ok := false
	defer func() {
		if !ok {
			_ = conn.Close()
		}
	}()

	deadline := time.Now().Add(15 * time.Second)
	if dl, exists := ctx.Deadline(); exists && dl.Before(deadline) {
		deadline = dl
	}
	_ = conn.SetDeadline(deadline)

	switch strings.ToLower(proxyURL.Scheme) {
	case "socks5", "socks5h":
		hasAuth := proxyURL.User != nil
		if hasAuth {
			if err := writeAll(conn, []byte{0x05, 0x02, 0x00, 0x02}); err != nil {
				return nil, err
			}
		} else if err := writeAll(conn, []byte{0x05, 0x01, 0x00}); err != nil {
			return nil, err
		}

		var greeting [2]byte
		if _, err := io.ReadFull(conn, greeting[:]); err != nil {
			return nil, err
		}
		if greeting[0] != 0x05 {
			return nil, errors.New("invalid SOCKS5 version")
		}
		switch greeting[1] {
		case 0x00:
		case 0x02:
			if proxyURL.User == nil {
				return nil, errors.New("SOCKS5 requires credentials")
			}
			user := proxyURL.User.Username()
			pass, _ := proxyURL.User.Password()
			if len(user) == 0 || len(user) > 255 || len(pass) > 255 {
				return nil, errors.New("SOCKS5 credentials must have a username and be at most 255 bytes")
			}
			auth := []byte{0x01, byte(len(user))}
			auth = append(auth, user...)
			auth = append(auth, byte(len(pass)))
			auth = append(auth, pass...)
			if err := writeAll(conn, auth); err != nil {
				return nil, err
			}
			var authResp [2]byte
			if _, err := io.ReadFull(conn, authResp[:]); err != nil {
				return nil, err
			}
			if authResp[1] != 0x00 {
				return nil, errors.New("SOCKS5 authentication failed")
			}
		default:
			return nil, fmt.Errorf("unsupported SOCKS5 auth method: 0x%x", greeting[1])
		}

		host, port, err := splitHostPortDefault(targetAddr, "443")
		if err != nil {
			return nil, err
		}

		// socks5 resolves names locally; socks5h delegates DNS to the proxy.
		if strings.EqualFold(proxyURL.Scheme, "socks5") && net.ParseIP(host) == nil {
			ips, lookupErr := net.DefaultResolver.LookupIP(ctx, "ip", host)
			if lookupErr != nil {
				return nil, fmt.Errorf("local DNS lookup for %q failed: %w", host, lookupErr)
			}
			if len(ips) == 0 {
				return nil, fmt.Errorf("local DNS lookup for %q returned no addresses", host)
			}
			host = ips[0].String()
		}

		req := []byte{0x05, 0x01, 0x00}
		if ip := net.ParseIP(host); ip != nil {
			if v4 := ip.To4(); v4 != nil {
				req = append(req, 0x01)
				req = append(req, v4...)
			} else {
				req = append(req, 0x04)
				req = append(req, ip.To16()...)
			}
		} else {
			if len(host) == 0 || len(host) > 255 {
				return nil, errors.New("target hostname must be between 1 and 255 bytes")
			}
			req = append(req, 0x03, byte(len(host)))
			req = append(req, host...)
		}
		var portBytes [2]byte
		binary.BigEndian.PutUint16(portBytes[:], port)
		req = append(req, portBytes[:]...)
		if err := writeAll(conn, req); err != nil {
			return nil, err
		}

		var hdr [4]byte
		if _, err := io.ReadFull(conn, hdr[:]); err != nil {
			return nil, err
		}
		if hdr[0] != 0x05 || hdr[1] != 0x00 {
			return nil, fmt.Errorf("SOCKS5 CONNECT rejected (rep=0x%x)", hdr[1])
		}
		switch hdr[3] {
		case 0x01:
			var discard [6]byte
			_, err = io.ReadFull(conn, discard[:])
		case 0x04:
			var discard [18]byte
			_, err = io.ReadFull(conn, discard[:])
		case 0x03:
			var n [1]byte
			if _, err = io.ReadFull(conn, n[:]); err == nil {
				discard := make([]byte, int(n[0])+2)
				_, err = io.ReadFull(conn, discard)
			}
		default:
			err = fmt.Errorf("unknown SOCKS5 address type: %d", hdr[3])
		}
		if err != nil {
			return nil, err
		}
		_ = conn.SetDeadline(time.Time{})
		ok = true
		return conn, nil

	case "http", "https":
		if strings.EqualFold(proxyURL.Scheme, "https") {
			tlsConn := tls.Client(conn, &tls.Config{
				ServerName: proxyURL.Hostname(),
				MinVersion: tls.VersionTLS12,
			})
			if err := tlsConn.HandshakeContext(ctx); err != nil {
				return nil, fmt.Errorf("TLS to HTTPS proxy failed: %w", err)
			}
			conn = tlsConn
		}

		req := fmt.Sprintf("CONNECT %s HTTP/1.1\r\nHost: %s\r\n", targetAddr, targetAddr)
		if proxyURL.User != nil {
			password, _ := proxyURL.User.Password()
			token := base64.StdEncoding.EncodeToString([]byte(proxyURL.User.Username() + ":" + password))
			req += "Proxy-Authorization: Basic " + token + "\r\n"
		}
		req += "Proxy-Connection: Keep-Alive\r\n\r\n"
		if err := writeAll(conn, []byte(req)); err != nil {
			return nil, err
		}
		reader := bufio.NewReader(conn)
		tp := textproto.NewReader(reader)
		statusLine, err := tp.ReadLine()
		if err != nil {
			return nil, err
		}
		fields := strings.Fields(statusLine)
		if len(fields) < 2 || !strings.HasPrefix(fields[0], "HTTP/") {
			return nil, fmt.Errorf("invalid upstream response: %q", statusLine)
		}
		code, err := strconv.Atoi(fields[1])
		if err != nil {
			return nil, fmt.Errorf("invalid upstream status: %q", statusLine)
		}
		if _, err := tp.ReadMIMEHeader(); err != nil {
			return nil, err
		}
		if code != http.StatusOK {
			return nil, fmt.Errorf("upstream rejected CONNECT: %s", statusLine)
		}
		_ = conn.SetDeadline(time.Time{})
		ok = true
		return &bufferedConn{Conn: conn, reader: reader}, nil
	default:
		return nil, fmt.Errorf("unsupported proxy scheme %q", proxyURL.Scheme)
	}
}

func proxyAddress(u *url.URL) (string, error) {
	port := u.Port()
	if port == "" {
		switch strings.ToLower(u.Scheme) {
		case "socks5", "socks5h":
			port = "1080"
		case "https":
			port = "443"
		default:
			port = "80"
		}
	}
	if u.Hostname() == "" {
		return "", errors.New("proxy URL must include a hostname")
	}
	return net.JoinHostPort(u.Hostname(), port), nil
}

func dialProxy(ctx context.Context, proxyURL *url.URL, targetAddr string) (net.Conn, error) {
	addr, err := proxyAddress(proxyURL)
	if err != nil {
		return nil, err
	}
	conn, err := (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("dial proxy %s failed: %w", addr, err)
	}
	return dialProxyHandshake(ctx, conn, proxyURL, targetAddr)
}

// func dialSOCKS5(ctx context.Context, proxyURL *url.URL, targetAddr string) (net.Conn, error) {
// 	return dialProxy(ctx, proxyURL, targetAddr)
// }

// func dialHTTPConnect(ctx context.Context, proxyURL *url.URL, targetAddr string) (net.Conn, error) {
// 	return dialProxy(ctx, proxyURL, targetAddr)
// }

func dialTarget(ctx context.Context, targetAddr string, cfg ProxyConfig) (net.Conn, string, error) {
	if isDirectHost(targetAddr, cfg.DirectHosts) {
		conn, err := (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext(ctx, "tcp", targetAddr)
		return conn, "DIRECT (RULE)", err
	}
	if !cfg.UpstreamEnabled {
		conn, err := (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext(ctx, "tcp", targetAddr)
		return conn, "DIRECT (LOCAL DNS)", err
	}

	first, err := url.Parse(strings.TrimSpace(cfg.UpstreamURL))
	if err != nil {
		return nil, "UPSTREAM ERROR", fmt.Errorf("invalid upstream URL: %w", err)
	}
	if !cfg.ChainEnabled {
		conn, err := dialProxy(ctx, first, targetAddr)
		return conn, strings.ToUpper(first.Scheme) + " -> " + first.Host, err
	}

	second, err := url.Parse(strings.TrimSpace(cfg.ChainURL))
	if err != nil {
		return nil, "CHAIN ERROR", fmt.Errorf("invalid second upstream URL: %w", err)
	}
	secondAddr, err := proxyAddress(second)
	if err != nil {
		return nil, "CHAIN ERROR", err
	}

	// Establish hop 1 directly, then ask hop 1 to tunnel to hop 2.
	firstAddr, err := proxyAddress(first)
	if err != nil {
		return nil, "UPSTREAM ERROR", err
	}
	conn, err := (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext(ctx, "tcp", firstAddr)
	if err != nil {
		return nil, "UPSTREAM ERROR", fmt.Errorf("dial first proxy: %w", err)
	}
	conn, err = dialProxyHandshake(ctx, conn, first, secondAddr)
	if err != nil {
		return nil, "UPSTREAM ERROR", fmt.Errorf("first proxy could not reach second proxy: %w", err)
	}
	conn, err = dialProxyHandshake(ctx, conn, second, targetAddr)
	if err != nil {
		return nil, "CHAIN ERROR", fmt.Errorf("second proxy could not reach destination: %w", err)
	}
	return conn, strings.ToUpper(first.Scheme) + " -> " + strings.ToUpper(second.Scheme) + " -> " + targetAddr, nil
}

type countingReadCloser struct {
	body io.ReadCloser
	n    *int64
}

func (c *countingReadCloser) Read(p []byte) (int, error) {
	n, err := c.body.Read(p)
	atomic.AddInt64(c.n, int64(n))
	return n, err
}
func (c *countingReadCloser) Close() error { return c.body.Close() }

func beginRequest() time.Time {
	atomic.AddInt64(&state.totalReqs, 1)
	atomic.AddInt64(&state.activeConns, 1)
	state.pushStats()
	return time.Now()
}

func endRequest(start time.Time) {
	atomic.AddInt64(&state.activeConns, -1)
	atomic.AddInt64(&state.totalNanos, time.Since(start).Nanoseconds())
	state.pushStats()
}

func handleConnect(w http.ResponseWriter, r *http.Request) {
	start := beginRequest()
	defer endRequest(start)

	cfg := state.getConfig()
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	destConn, route, err := dialTarget(ctx, r.Host, cfg)
	cancel()
	if err != nil {
		state.pushLog(LogEntry{Time: time.Now().Format("15:04:05"), Method: "CONNECT", Host: r.Host, Route: route, Status: "502 Bad Gateway", DurationMS: time.Since(start).Milliseconds()})
		http.Error(w, "upstream connection failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer destConn.Close()

	hijacker, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "Hijacking not supported", http.StatusInternalServerError)
		return
	}
	clientConn, rw, err := hijacker.Hijack()
	if err != nil {
		return
	}
	defer clientConn.Close()
	if _, err := rw.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	if err := rw.Flush(); err != nil {
		return
	}

	var tx, rx int64
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		n, _ := io.Copy(destConn, rw)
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
		Time: time.Now().Format("15:04:05"), Method: "CONNECT", Host: r.Host,
		Route: route, Status: "200 OK", BytesTX: tx, BytesRX: rx,
		DurationMS: time.Since(start).Milliseconds(),
	})
}

var transportCache = struct {
	sync.Mutex
	items map[string]*http.Transport
}{items: make(map[string]*http.Transport)}

func newTransport(cfg ProxyConfig) (*http.Transport, string, error) {
	key := "direct"
	route := "DIRECT (LOCAL DNS)"
	if cfg.UpstreamEnabled {
		key = strings.TrimSpace(cfg.UpstreamURL)
		route = "UPSTREAM -> " + key
		if cfg.ChainEnabled {
			key += "|" + strings.TrimSpace(cfg.ChainURL)
			route += " -> " + strings.TrimSpace(cfg.ChainURL)
		}
	}
	// Direct-host rules affect the DialContext closure, so they must be part
	// of the cache key too. Otherwise a config update could reuse stale routes.
	key += "|direct:" + strings.Join(cfg.DirectHosts, ",")

	transportCache.Lock()
	defer transportCache.Unlock()
	if existing := transportCache.items[key]; existing != nil {
		return existing, route, nil
	}

	transport := &http.Transport{
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   10,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			conn, _, err := dialTarget(ctx, addr, cfg)
			return conn, err
		},
	}
	transportCache.items[key] = transport
	return transport, route, nil
}

func handleHTTP(w http.ResponseWriter, r *http.Request) {
	start := beginRequest()
	defer endRequest(start)
	cfg := state.getConfig()

	target := r.URL.Host
	if target == "" {
		target = r.Host
	}
	route := "DIRECT (LOCAL DNS)"
	if isDirectHost(target, cfg.DirectHosts) {
		route = "DIRECT (RULE)"
		cfg.UpstreamEnabled = false
	}

	transport, selectedRoute, err := newTransport(cfg)
	if err != nil {
		state.pushLog(LogEntry{Time: time.Now().Format("15:04:05"), Method: r.Method, Host: target, Route: "UPSTREAM ERROR", Status: "502 Bad Gateway", DurationMS: time.Since(start).Milliseconds()})
		http.Error(w, "invalid upstream configuration: "+err.Error(), http.StatusBadGateway)
		return
	}
	if route != "DIRECT (RULE)" {
		route = selectedRoute
	}

	outReq := r.Clone(r.Context())
	outReq.RequestURI = ""
	outReq.Header.Del("Proxy-Connection")
	outReq.Header.Del("Proxy-Authorization")
	outReq.Header.Del("Connection")
	var tx int64
	if outReq.Body != nil {
		outReq.Body = &countingReadCloser{body: outReq.Body, n: &tx}
	}
	resp, err := transport.RoundTrip(outReq)
	if err != nil {
		atomic.AddInt64(&state.bytesTx, atomic.LoadInt64(&tx))
		state.pushLog(LogEntry{Time: time.Now().Format("15:04:05"), Method: r.Method, Host: target, Route: route, Status: "502 Bad Gateway", BytesTX: atomic.LoadInt64(&tx), DurationMS: time.Since(start).Milliseconds()})
		http.Error(w, "proxy request failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for k, values := range resp.Header {
		for _, value := range values {
			w.Header().Add(k, value)
		}
	}
	w.WriteHeader(resp.StatusCode)
	rx, copyErr := io.Copy(w, resp.Body)
	atomic.AddInt64(&state.bytesTx, tx)
	atomic.AddInt64(&state.bytesRx, rx)
	status := resp.Status
	if copyErr != nil {
		status += " (client write interrupted)"
	}
	state.pushLog(LogEntry{
		Time: time.Now().Format("15:04:05"), Method: r.Method, Host: target,
		Route: route, Status: status, BytesTX: tx, BytesRX: rx,
		DurationMS: time.Since(start).Milliseconds(),
	})
}

func proxyHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		handleConnect(w, r)
		return
	}
	handleHTTP(w, r)
}

func isLoopbackRequest(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true // loopback-only listener is the primary boundary
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(strings.ToLower(u.Host)), []byte(strings.ToLower(r.Host))) == 1
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(value)
}

func startWebUI(addr string) error {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		_, _ = w.Write(indexHTML)
	})

	mux.HandleFunc("/api/config", func(w http.ResponseWriter, r *http.Request) {
		if !isLoopbackRequest(r) {
			http.Error(w, "loopback access only", http.StatusForbidden)
			return
		}
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, state.getConfig())
		case http.MethodPost:
			if !sameOrigin(r) {
				http.Error(w, "origin check failed", http.StatusForbidden)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 64*1024)
			var next ProxyConfig
			dec := json.NewDecoder(r.Body)
			dec.DisallowUnknownFields()
			if err := dec.Decode(&next); err != nil {
				http.Error(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
				return
			}
			current := state.getConfig()
			next.ListenAddr = current.ListenAddr
			next.WebUIAddr = current.WebUIAddr
			if err := validateConfig(next); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if err := state.saveConfig(next); err != nil {
				http.Error(w, "could not save config: "+err.Error(), http.StatusInternalServerError)
				return
			}
			writeJSON(w, next)
		default:
			w.Header().Set("Allow", "GET, POST")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})

	mux.HandleFunc("/api/test", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !isLoopbackRequest(r) || !sameOrigin(r) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		cfg := state.getConfig()
		cfg.DirectHosts = nil // The diagnostic must exercise the upstream, not a bypass rule.
		if !cfg.UpstreamEnabled {
			writeJSON(w, map[string]any{"ok": false, "message": "Enable the upstream proxy before testing it."})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		start := time.Now()
		conn, route, err := dialTarget(ctx, "example.com:443", cfg)
		if err != nil {
			writeJSON(w, map[string]any{"ok": false, "route": route, "duration_ms": time.Since(start).Milliseconds(), "message": err.Error()})
			return
		}
		_ = conn.Close()
		writeJSON(w, map[string]any{"ok": true, "route": route, "duration_ms": time.Since(start).Milliseconds(), "message": "TCP connection to example.com:443 succeeded."})
	})

	mux.HandleFunc("/api/stats", func(w http.ResponseWriter, r *http.Request) {
		if !isLoopbackRequest(r) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		writeJSON(w, state.statsSnapshot())
	})

	mux.HandleFunc("/api/logs", func(w http.ResponseWriter, r *http.Request) {
		if !isLoopbackRequest(r) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		writeJSON(w, state.logSnapshot())
	})

	mux.HandleFunc("/api/events", func(w http.ResponseWriter, r *http.Request) {
		if !isLoopbackRequest(r) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache, no-transform")
		w.Header().Set("X-Accel-Buffering", "no")
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		ch := make(chan SSEEvent, 256)
		state.clientsMu.Lock()
		state.clients[ch] = struct{}{}
		state.clientsMu.Unlock()
		defer func() {
			state.clientsMu.Lock()
			delete(state.clients, ch)
			close(ch)
			state.clientsMu.Unlock()
		}()

		snap := state.statsSnapshot()
		if raw, err := json.Marshal(SSEEvent{Type: "stats", Stats: &snap}); err == nil {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", raw)
			flusher.Flush()
		}
		heartbeat := time.NewTicker(20 * time.Second)
		defer heartbeat.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case ev := <-ch:
				raw, err := json.Marshal(ev)
				if err != nil {
					continue
				}
				if _, err := fmt.Fprintf(w, "data: %s\n\n", raw); err != nil {
					return
				}
				flusher.Flush()
			case <-heartbeat.C:
				if _, err := io.WriteString(w, ": keep-alive\n\n"); err != nil {
					return
				}
				flusher.Flush()
			}
		}
	})

	server := &http.Server{
		Addr:              addr,
		Handler:           securityHeaders(mux),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	log.Printf("Web dashboard listening at http://%s", addr)
	return server.ListenAndServe()
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func main() {
	configPath := "config.json"
	if len(os.Args) > 1 && os.Args[1] != "" {
		configPath = os.Args[1]
	}
	loadConfig(configPath)
	cfg := state.getConfig()

	go statsLoop()
	go func() {
		if err := startWebUI(cfg.WebUIAddr); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("Web UI failed: %v", err)
		}
	}()

	proxyServer := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           http.HandlerFunc(proxyHandler),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       90 * time.Second,
	}
	go func() {
		log.Printf("HTTP proxy listening on %s", cfg.ListenAddr)
		if err := proxyServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("Proxy server failed: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = proxyServer.Shutdown(ctx)
	log.Println("GoProxy Bridge stopped.")
}

//go:embed index.html
var indexHTML []byte
