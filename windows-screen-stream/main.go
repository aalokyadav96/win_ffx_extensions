//go:build windows

package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed web/*
var webFS embed.FS

const (
	defaultFPS       = 24
	defaultScale     = 0.75
	maxMP4BoxBytes   = 64 << 20
	clientQueueDepth = 32
)

type streamConfig struct {
	FPS   int
	Scale float64
}

func normalizeConfig(fpsText, scaleText string) streamConfig {
	cfg := streamConfig{FPS: defaultFPS, Scale: defaultScale}

	if fps, err := strconv.Atoi(fpsText); err == nil {
		switch fps {
		case 1, 2, 4, 15, 24, 30:
			cfg.FPS = fps
		}
	}

	if scale, err := strconv.ParseFloat(scaleText, 64); err == nil && !math.IsNaN(scale) && !math.IsInf(scale, 0) {
		switch {
		case math.Abs(scale-0.5) < 0.001:
			cfg.Scale = 0.5
		case math.Abs(scale-0.75) < 0.001:
			cfg.Scale = 0.75
		case math.Abs(scale-1.0) < 0.001:
			cfg.Scale = 1.0
		}
	}

	return cfg
}

func evenScaledFilter(scale float64) string {
	if math.Abs(scale-1) < 0.001 {
		return "scale=trunc(iw/2)*2:trunc(ih/2)*2"
	}
	return fmt.Sprintf("scale=trunc(iw*%.2f/2)*2:trunc(ih*%.2f/2)*2", scale, scale)
}

type streamClient struct {
	ch chan []byte
}

type fmp4Broadcaster struct {
	cfg streamConfig

	mu        sync.Mutex
	clients   map[*streamClient]struct{}
	initSeg   []byte
	running   bool
	startedAt time.Time
	closed    bool
	cancel    context.CancelFunc
}

func newFMP4Broadcaster(cfg streamConfig) *fmp4Broadcaster {
	return &fmp4Broadcaster{
		cfg:     cfg,
		clients: make(map[*streamClient]struct{}),
	}
}

func (b *fmp4Broadcaster) subscribe() (*streamClient, error) {
	client := &streamClient{ch: make(chan []byte, clientQueueDepth)}

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil, errors.New("stream broadcaster is closed")
	}
	b.clients[client] = struct{}{}

	if len(b.initSeg) > 0 {
		select {
		case client.ch <- append([]byte(nil), b.initSeg...):
		default:
			delete(b.clients, client)
			close(client.ch)
			b.mu.Unlock()
			return nil, errors.New("unable to queue MP4 initialization segment")
		}
	}

	if !b.running {
		b.startLocked()
	}
	b.mu.Unlock()

	return client, nil
}

func (b *fmp4Broadcaster) unsubscribe(client *streamClient) {
	b.mu.Lock()
	if _, ok := b.clients[client]; ok {
		delete(b.clients, client)
		close(client.ch)
	}
	if len(b.clients) == 0 && b.cancel != nil {
		b.cancel()
	}
	b.mu.Unlock()
}

func (b *fmp4Broadcaster) startLocked() {
	if b.running || b.closed || len(b.clients) == 0 {
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	b.cancel = cancel
	b.running = true
	b.startedAt = time.Now()
	go b.run(ctx)
}

func (b *fmp4Broadcaster) run(ctx context.Context) {
	defer func() {
		b.mu.Lock()
		b.running = false
		b.cancel = nil
		if len(b.clients) > 0 && !b.closed {
			b.startLocked()
		}
		b.mu.Unlock()
	}()

	retryDelay := time.Second

	for {
		if ctx.Err() != nil {
			return
		}

		err := b.runFFmpeg(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			log.Printf("FFmpeg stopped: %v", err)
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(retryDelay):
		}

		if retryDelay < 8*time.Second {
			retryDelay *= 2
		}
	}
}

func (b *fmp4Broadcaster) runFFmpeg(ctx context.Context) error {
	gop := b.cfg.FPS * 2
	if gop < 2 {
		gop = 2
	}

	args := []string{
		"-hide_banner",
		"-loglevel", "warning",
		"-f", "gdigrab",
		"-framerate", strconv.Itoa(b.cfg.FPS),
		"-draw_mouse", "1",
		"-i", "desktop",
		"-an",
		"-vf", evenScaledFilter(b.cfg.Scale),
		"-c:v", "libx264",
		"-preset", "ultrafast",
		"-tune", "zerolatency",
		"-pix_fmt", "yuv420p",
		"-g", strconv.Itoa(gop),
		"-keyint_min", strconv.Itoa(gop),
		"-sc_threshold", "0",
		"-movflags", "+frag_keyframe+empty_moov+default_base_moof",
		"-flush_packets", "1",
		"-f", "mp4",
		"pipe:1",
	}

	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("create stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return fmt.Errorf("create stderr pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start ffmpeg (install FFmpeg and add ffmpeg.exe to PATH): %w", err)
	}

	go scanFFmpegLogs(stderr)

	streamErr := readFragmentedMP4(stdout, b)
	waitErr := cmd.Wait()

	if ctx.Err() != nil {
		return ctx.Err()
	}
	if streamErr != nil && !errors.Is(streamErr, io.EOF) {
		return streamErr
	}
	if waitErr != nil {
		return waitErr
	}
	return errors.New("FFmpeg exited unexpectedly")
}

func scanFFmpegLogs(r io.Reader) {
	// FFmpeg diagnostics are not protocol data. A bounded line reader avoids
	// Scanner's small default token limit.
	buf := make([]byte, 0, 4096)
	tmp := make([]byte, 1024)
	for {
		n, err := r.Read(tmp)
		if n > 0 {
			for _, c := range tmp[:n] {
				if c == '\n' {
					line := strings.TrimSpace(string(buf))
					if line != "" {
						log.Printf("ffmpeg: %s", line)
					}
					buf = buf[:0]
				} else if len(buf) < 64<<10 {
					buf = append(buf, c)
				}
			}
		}
		if err != nil {
			if len(buf) > 0 {
				log.Printf("ffmpeg: %s", strings.TrimSpace(string(buf)))
			}
			return
		}
	}
}

type mp4Box struct {
	kind string
	data []byte
}

// readMP4Box reads one complete top-level ISO-BMFF box. The size limit prevents
// a broken encoder or unexpected input from allocating unbounded memory.
func readMP4Box(r io.Reader) (mp4Box, error) {
	header := make([]byte, 8)
	if _, err := io.ReadFull(r, header); err != nil {
		return mp4Box{}, err
	}

	size := uint64(header[0])<<24 | uint64(header[1])<<16 | uint64(header[2])<<8 | uint64(header[3])
	headerSize := uint64(8)

	if size == 1 {
		extended := make([]byte, 8)
		if _, err := io.ReadFull(r, extended); err != nil {
			return mp4Box{}, err
		}
		size = uint64(extended[0])<<56 | uint64(extended[1])<<48 |
			uint64(extended[2])<<40 | uint64(extended[3])<<32 |
			uint64(extended[4])<<24 | uint64(extended[5])<<16 |
			uint64(extended[6])<<8 | uint64(extended[7])
		header = append(header, extended...)
		headerSize = 16
	}

	if size == 0 {
		return mp4Box{}, errors.New("MP4 box with size 0 is unsupported in a live stream")
	}
	if size < headerSize || size > maxMP4BoxBytes {
		return mp4Box{}, fmt.Errorf("invalid MP4 box size: %d", size)
	}

	data := make([]byte, int(size))
	copy(data, header)
	if _, err := io.ReadFull(r, data[len(header):]); err != nil {
		return mp4Box{}, err
	}

	kind := string(data[4:8])
	return mp4Box{kind: kind, data: data}, nil
}

// readFragmentedMP4 converts arbitrary pipe reads into protocol-safe units.
// The initialization segment is ftyp+moov. Media is published as complete
// moof+mdat fragments, including any boxes immediately preceding moof.
func readFragmentedMP4(r io.Reader, b *fmp4Broadcaster) error {
	var initData []byte
	var pending []byte
	haveMoov := false
	haveMoof := false

	for {
		box, err := readMP4Box(r)
		if err != nil {
			return err
		}

		if !haveMoov {
			initData = append(initData, box.data...)
			if box.kind == "moov" {
				haveMoov = true
				b.publishInit(initData)
				initData = nil
			}
			continue
		}

		if !haveMoof {
			pending = append(pending, box.data...)
			if box.kind == "moof" {
				haveMoof = true
			}
			continue
		}

		pending = append(pending, box.data...)
		if box.kind == "mdat" {
			b.publishFragment(pending)
			pending = nil
			haveMoof = false
		}
	}
}

func (b *fmp4Broadcaster) publishInit(data []byte) {
	if len(data) == 0 {
		return
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	b.initSeg = append(b.initSeg[:0], data...)
	for client := range b.clients {
		// A restarted encoder starts a new MP4 timeline. Discard queued data
		// from the previous timeline before sending the new init segment.
		for {
			select {
			case <-client.ch:
			default:
				goto drained
			}
		}
	drained:
		select {
		case client.ch <- append([]byte(nil), data...):
		default:
			delete(b.clients, client)
			close(client.ch)
		}
	}
}

func (b *fmp4Broadcaster) publishFragment(data []byte) {
	if len(data) == 0 {
		return
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	for client := range b.clients {
		chunk := append([]byte(nil), data...)
		select {
		case client.ch <- chunk:
		default:
			// Never drop arbitrary MP4 bytes. A slow client is removed so
			// the remaining viewers and encoder can continue uninterrupted.
			delete(b.clients, client)
			close(client.ch)
		}
	}
}

func (b *fmp4Broadcaster) close() {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	if b.cancel != nil {
		b.cancel()
	}
	for client := range b.clients {
		delete(b.clients, client)
		close(client.ch)
	}
	b.mu.Unlock()
}

type streamManager struct {
	mu          sync.Mutex
	broadcaster *fmp4Broadcaster
}

func (m *streamManager) getOrSwitch(cfg streamConfig) *fmp4Broadcaster {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.broadcaster != nil && m.broadcaster.cfg == cfg {
		return m.broadcaster
	}
	if m.broadcaster != nil {
		m.broadcaster.close()
	}
	m.broadcaster = newFMP4Broadcaster(cfg)
	return m.broadcaster
}

func (m *streamManager) close() {
	m.mu.Lock()
	b := m.broadcaster
	m.broadcaster = nil
	m.mu.Unlock()
	if b != nil {
		b.close()
	}
}

func authorized(r *http.Request, password string) bool {
	if password == "" {
		return true
	}
	user, pass, ok := r.BasicAuth()
	if !ok || user != "viewer" {
		return false
	}
	// Constant-time comparison avoids leaking password length/content through
	// the comparison operation.
	if len(pass) != len(password) {
		return false
	}
	var diff byte
	for i := range pass {
		diff |= pass[i] ^ password[i]
	}
	return diff == 0
}

func handleStream(mgr *streamManager, password string, w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !authorized(r, password) {
		w.Header().Set("WWW-Authenticate", `Basic realm="Screen Stream"`)
		http.Error(w, "authentication required", http.StatusUnauthorized)
		return
	}

	cfg := normalizeConfig(r.URL.Query().Get("fps"), r.URL.Query().Get("scale"))
	b := mgr.getOrSwitch(cfg)
	client, err := b.subscribe()
	if err != nil {
		http.Error(w, "stream unavailable", http.StatusServiceUnavailable)
		return
	}
	defer b.unsubscribe(client)

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming is not supported by this server", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate, no-transform")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	for {
		select {
		case <-r.Context().Done():
			return
		case chunk, open := <-client.ch:
			if !open {
				return
			}
			if _, err := w.Write(chunk); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func handleStatus(mgr *streamManager, password string, w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !authorized(r, password) {
		w.Header().Set("WWW-Authenticate", `Basic realm="Screen Stream"`)
		http.Error(w, "authentication required", http.StatusUnauthorized)
		return
	}

	mgr.mu.Lock()
	b := mgr.broadcaster
	mgr.mu.Unlock()

	payload := map[string]any{
		"ok":            true,
		"fps":           0,
		"scale":         0.0,
		"viewers":       0,
		"uptime":        "0s",
		"encoder_ready": false,
	}
	if b != nil {
		fps, scale, viewers, uptime, ready := b.snapshot()
		payload["fps"] = fps
		payload["scale"] = scale
		payload["viewers"] = viewers
		payload["uptime"] = uptime
		payload["encoder_ready"] = ready
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(payload)
}

func printListenAddresses(addr string) {
	port := strings.TrimPrefix(addr, ":")
	fmt.Printf("\nWindows fMP4 Screen Stream\n")
	fmt.Printf("  Local: http://localhost:%s\n", port)

	interfaces, err := net.Interfaces()
	if err != nil {
		return
	}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, address := range addrs {
			ip, _, err := net.ParseCIDR(address.String())
			if err == nil && ip.To4() != nil {
				fmt.Printf("  LAN:   http://%s:%s\n", ip.String(), port)
			}
		}
	}
	fmt.Println()
}

func main() {
	log.SetFlags(log.Ldate | log.Ltime | log.Lmicroseconds)

	if _, err := exec.LookPath("ffmpeg"); err != nil {
		log.Fatal("ffmpeg.exe was not found. Install FFmpeg and add its bin folder to PATH.")
	}

	addr := envOr("STREAM_ADDR", ":8090")
	password := os.Getenv("STREAM_PASSWORD")
	if password == "" {
		log.Println("WARNING: STREAM_PASSWORD is empty. Anyone on a reachable network can view your screen.")
	} else {
		log.Println("HTTP Basic authentication is enabled (username: viewer). Use HTTPS or a trusted LAN; Basic auth is not encrypted over plain HTTP.")
	}

	staticFiles, err := fs.Sub(webFS, "web")
	if err != nil {
		log.Fatal(err)
	}

	mgr := &streamManager{}
	mux := http.NewServeMux()
	mux.HandleFunc("/stream", func(w http.ResponseWriter, r *http.Request) {
		handleStream(mgr, password, w, r)
	})
	mux.HandleFunc("/api/status", func(w http.ResponseWriter, r *http.Request) {
		handleStatus(mgr, password, w, r)
	})
	mux.Handle("/", http.FileServer(http.FS(staticFiles)))

	server := &http.Server{
		Addr:              addr,
		Handler:           securityHeaders(mux),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
		// WriteTimeout must remain zero for long-lived media streams.
	}

	printListenAddresses(addr)

	serverErr := make(chan error, 1)
	go func() {
		err := server.ListenAndServe()
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		} else {
			serverErr <- nil
		}
	}()

	sigCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	select {
	case <-sigCtx.Done():
		log.Println("Shutdown requested")
	case err := <-serverErr:
		if err != nil {
			log.Printf("HTTP server error: %v", err)
		}
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Printf("Graceful HTTP shutdown timed out: %v", err)
		_ = server.Close()
	}
	mgr.close()
	log.Println("Server stopped")
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		next.ServeHTTP(w, r)
	})
}

func envOr(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func (b *fmp4Broadcaster) snapshot() (fps int, scale float64, viewers int, uptime string, encoderReady bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	uptimeSeconds := 0
	if b.running && !b.startedAt.IsZero() {
		uptimeSeconds = int(time.Since(b.startedAt).Seconds())
	}
	return b.cfg.FPS, b.cfg.Scale, len(b.clients), fmt.Sprintf("%ds", uptimeSeconds), len(b.initSeg) > 0
}
