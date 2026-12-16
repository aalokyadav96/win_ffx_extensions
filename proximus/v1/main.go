package main

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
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
	UpstreamURL     string `json:"upstream_url"` // e.g., http://user:pass@127.0.0.1:8080 or http://127.0.0.1:10809
	FirefoxPath     string `json:"firefox_path"`
}

type LogEntry struct {
	Time     string `json:"time"`
	Method   string `json:"method"`
	Host     string `json:"host"`
	Route    string `json:"route"`
	Status   string `json:"status"`
	BytesOut int64  `json:"bytes_out"`
}

type AppState struct {
	mu          sync.RWMutex
	cfg         ProxyConfig
	activeConns int64
	totalReqs   int64
	bytesTx     int64
	bytesRx     int64
	clients     map[chan LogEntry]struct{}
	clientsMu   sync.Mutex
}

var state = &AppState{
	cfg: ProxyConfig{
		ListenAddr:      "127.0.0.1:8888",
		WebUIAddr:       "127.0.0.1:8090",
		UpstreamEnabled: false,
		UpstreamURL:     "http://127.0.0.1:8080",
		FirefoxPath:     `C:\Program Files\Firefox Nightly\firefox.exe`,
	},
	clients: make(map[chan LogEntry]struct{}),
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

func (s *AppState) broadcast(entry LogEntry) {
	s.clientsMu.Lock()
	defer s.clientsMu.Unlock()
	for ch := range s.clients {
		select {
		case ch <- entry:
		default: // drop if UI client is slow
		}
	}
}

// dialTarget connects either directly to targetAddr or tunnels through the configured upstream HTTP proxy.
func dialTarget(targetAddr string) (net.Conn, string, error) {
	cfg := state.getConfig()
	if !cfg.UpstreamEnabled || cfg.UpstreamURL == "" {
		conn, err := net.DialTimeout("tcp", targetAddr, 10*time.Second)
		return conn, "DIRECT", err
	}

	u, err := url.Parse(cfg.UpstreamURL)
	if err != nil {
		return nil, "UPSTREAM_ERR", fmt.Errorf("invalid upstream URL: %w", err)
	}

	upstreamHost := u.Host
	if u.Port() == "" {
		upstreamHost = net.JoinHostPort(u.Hostname(), "80")
	}

	conn, err := net.DialTimeout("tcp", upstreamHost, 10*time.Second)
	if err != nil {
		return nil, "UPSTREAM_ERR", fmt.Errorf("dial upstream failed: %w", err)
	}

	// Send HTTP CONNECT to upstream proxy to establish a tunnel to targetAddr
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

	return conn, "BRIDGE -> " + upstreamHost, nil
}

// handleHTTPS handles CONNECT requests from Firefox
func handleHTTPS(w http.ResponseWriter, r *http.Request) {
	atomic.AddInt64(&state.totalReqs, 1)
	atomic.AddInt64(&state.activeConns, 1)
	defer atomic.AddInt64(&state.activeConns, -1)

	destConn, route, err := dialTarget(r.Host)
	if err != nil {
		state.broadcast(LogEntry{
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

	state.broadcast(LogEntry{
		Time:     time.Now().Format("15:04:05"),
		Method:   "CONNECT",
		Host:     r.Host,
		Route:    route,
		Status:   "200 OK",
		BytesOut: atomic.LoadInt64(&rx),
	})
}

// handleHTTP handles plain HTTP proxy requests
func handleHTTP(w http.ResponseWriter, r *http.Request) {
	atomic.AddInt64(&state.totalReqs, 1)
	cfg := state.getConfig()

	transport := &http.Transport{
		DialContext: (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
	}

	route := "DIRECT"
	if cfg.UpstreamEnabled && cfg.UpstreamURL != "" {
		if u, err := url.Parse(cfg.UpstreamURL); err == nil {
			transport.Proxy = http.ProxyURL(u)
			route = "BRIDGE -> " + u.Host
		}
	}

	outReq := r.Clone(r.Context())
	outReq.RequestURI = ""
	outReq.Header.Del("Proxy-Connection")

	resp, err := transport.RoundTrip(outReq)
	if err != nil {
		state.broadcast(LogEntry{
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

	state.broadcast(LogEntry{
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

// launchFirefoxNightly creates an isolated profile configured to use our Go proxy and launches Nightly.
func launchFirefoxNightly(exePath, proxyAddr string) error {
	if _, err := os.Stat(exePath); err != nil {
		return fmt.Errorf("firefox nightly not found at %s", exePath)
	}

	host, port, err := net.SplitHostPort(proxyAddr)
	if err != nil {
		return err
	}

	profileDir := filepath.Join(os.TempDir(), "ff-nightly-goproxy-profile")
	if err := os.MkdirAll(profileDir, 0755); err != nil {
		return err
	}

	// user.js forces Firefox Nightly to route HTTP, HTTPS, and DNS-over-SOCKS/HTTP through our proxy
	userJS := fmt.Sprintf(`
user_pref("network.proxy.type", 1);
user_pref("network.proxy.http", "%s");
user_pref("network.proxy.http_port", %s);
user_pref("network.proxy.ssl", "%s");
user_pref("network.proxy.ssl_port", %s);
user_pref("network.proxy.share_proxy_settings", true);
user_pref("network.proxy.no_proxies_on", "127.0.0.1, localhost");
`, host, port, host, port)

	if err := os.WriteFile(filepath.Join(profileDir, "user.js"), []byte(userJS), 0644); err != nil {
		return err
	}

	cmd := exec.Command(exePath, "-no-remote", "-profile", profileDir)
	return cmd.Start()
}

func startWebUI() {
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
		_ = json.NewEncoder(w).Encode(map[string]int64{
			"active_conns": atomic.LoadInt64(&state.activeConns),
			"total_reqs":   atomic.LoadInt64(&state.totalReqs),
			"bytes_tx":     atomic.LoadInt64(&state.bytesTx),
			"bytes_rx":     atomic.LoadInt64(&state.bytesRx),
		})
	})

	mux.HandleFunc("/api/launch-firefox", func(w http.ResponseWriter, r *http.Request) {
		cfg := state.getConfig()
		if err := launchFirefoxNightly(cfg.FirefoxPath, cfg.ListenAddr); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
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

		ch := make(chan LogEntry, 64)
		state.clientsMu.Lock()
		state.clients[ch] = struct{}{}
		state.clientsMu.Unlock()

		defer func() {
			state.clientsMu.Lock()
			delete(state.clients, ch)
			state.clientsMu.Unlock()
		}()

		for {
			select {
			case <-r.Context().Done():
				return
			case entry := <-ch:
				data, _ := json.Marshal(entry)
				fmt.Fprintf(w, "data: %s\n\n", data)
				flusher.Flush()
			}
		}
	})

	log.Printf("Web GUI running at http://%s\n", state.cfg.WebUIAddr)
	log.Fatal(http.ListenAndServe(state.cfg.WebUIAddr, mux))
}

func main() {
	go startWebUI()

	// Auto-open Web GUI in default browser on startup
	_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", "http://"+state.cfg.WebUIAddr).Start()

	log.Printf("Proxy server listening on %s\n", state.cfg.ListenAddr)
	server := &http.Server{
		Addr:    state.cfg.ListenAddr,
		Handler: http.HandlerFunc(proxyHandler),
	}
	log.Fatal(server.ListenAndServe())
}