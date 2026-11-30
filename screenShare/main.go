package main

import (
	"bufio"
	"context"
	"embed"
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
	"sync"
	"syscall"
	"time"
)

//go:embed web/*
var webFS embed.FS

const (
	defaultFPS   = 24
	defaultScale = 0.75
	initCapBytes = 256 * 1024
)

type streamConfig struct {
	FPS   int
	Scale float64
}

func normalizeConfig(fpsStr, scaleStr string) streamConfig {
	fps := defaultFPS
	if v, err := strconv.Atoi(fpsStr); err == nil {
		switch v {
		case 1, 2, 4, 15, 24, 30:
			fps = v
		}
	}

	scale := defaultScale
	if f, err := strconv.ParseFloat(scaleStr, 64); err == nil {
		switch {
		case math.Abs(f-0.5) < 0.05:
			scale = 0.5
		case math.Abs(f-0.75) < 0.05:
			scale = 0.75
		case math.Abs(f-1.0) < 0.05:
			scale = 1.0
		}
	}

	return streamConfig{FPS: fps, Scale: scale}
}

func evenScaledFilter(scale float64) string {
	if math.Abs(scale-1.0) < 0.05 {
		return "scale=iw-mod(iw\\,2):ih-mod(ih\\,2)"
	}
	expr := fmt.Sprintf("trunc(iw*%.2f/2)*2:trunc(ih*%.2f/2)*2", scale, scale)
	return "scale=" + expr
}

type fmp4Broadcaster struct {
	mu      sync.Mutex
	cfg     streamConfig
	subs    map[chan []byte]struct{}
	initSeg []byte
	running bool
	cancel  context.CancelFunc
	cmd     *exec.Cmd
}

func newFMP4Broadcaster(cfg streamConfig) *fmp4Broadcaster {
	return &fmp4Broadcaster{
		cfg:  cfg,
		subs: make(map[chan []byte]struct{}),
	}
}

func (b *fmp4Broadcaster) subscribe() (chan []byte, []byte) {
	ch := make(chan []byte, 48)
	b.mu.Lock()
	b.subs[ch] = struct{}{}
	initCopy := append([]byte(nil), b.initSeg...)
	shouldStart := !b.running
	b.mu.Unlock()

	if shouldStart {
		b.startEncoderLockedCheck()
	}
	return ch, initCopy
}

func (b *fmp4Broadcaster) unsubscribe(ch chan []byte) {
	b.mu.Lock()
	if _, ok := b.subs[ch]; ok {
		delete(b.subs, ch)
		close(ch)
	}
	empty := len(b.subs) == 0
	b.mu.Unlock()

	if empty {
		b.stopEncoder()
	}
}

func (b *fmp4Broadcaster) startEncoderLockedCheck() {
	b.mu.Lock()
	if b.running || len(b.subs) == 0 {
		b.mu.Unlock()
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	gop := b.cfg.FPS
	if gop < 1 {
		gop = 1
	}

	args := []string{
		"-loglevel", "error",
		"-f", "gdigrab",
		"-framerate", strconv.Itoa(b.cfg.FPS),
		"-draw_mouse", "1",
		"-i", "desktop",
		"-vf", evenScaledFilter(b.cfg.Scale),
		"-c:v", "libx264",
		"-preset", "ultrafast",
		"-tune", "zerolatency",
		"-pix_fmt", "yuv420p",
		"-g", strconv.Itoa(gop),
		"-keyint_min", strconv.Itoa(gop),
		"-sc_threshold", "0",
		"-movflags", "frag_keyframe+empty_moov+default_base_moof",
		"-f", "mp4",
		"pipe:1",
	}

	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		b.mu.Unlock()
		log.Printf("ffmpeg stdout pipe error: %v", err)
		return
	}

	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		b.mu.Unlock()
		log.Printf("ffmpeg stderr pipe error: %v", err)
		return
	}

	if err := cmd.Start(); err != nil {
		cancel()
		b.mu.Unlock()
		log.Printf("failed to start ffmpeg (ensure ffmpeg is in PATH): %v", err)
		return
	}

	b.running = true
	b.cancel = cancel
	b.cmd = cmd
	b.initSeg = b.initSeg[:0]
	b.mu.Unlock()

	go func() {
		scanner := bufio.NewScanner(stderr)
		for scanner.Scan() {
			log.Printf("ffmpeg: %s", scanner.Text())
		}
	}()

	go b.pumpStdout(stdout, cmd)
}

func (b *fmp4Broadcaster) pumpStdout(stdout io.ReadCloser, cmd *exec.Cmd) {
	defer func() {
		_ = stdout.Close()
		_ = cmd.Wait()
		b.mu.Lock()
		b.running = false
		b.cancel = nil
		b.cmd = nil
		b.mu.Unlock()
	}()

	buf := make([]byte, 32*1024)
	for {
		n, err := stdout.Read(buf)
		if n > 0 {
			b.publish(buf[:n])
		}
		if err != nil {
			if err != io.EOF {
				log.Printf("ffmpeg stream read ended: %v", err)
			}
			return
		}
	}
}

func (b *fmp4Broadcaster) publish(chunk []byte) {
	b.mu.Lock()
	if len(b.initSeg) < initCapBytes {
		remain := initCapBytes - len(b.initSeg)
		if len(chunk) <= remain {
			b.initSeg = append(b.initSeg, chunk...)
		} else {
			b.initSeg = append(b.initSeg, chunk[:remain]...)
		}
	}

	for ch := range b.subs {
		copied := make([]byte, len(chunk))
		copy(copied, chunk)
		select {
		case ch <- copied:
		default:
			// Drop chunk for slow client so encoder stream stays live
		}
	}
	b.mu.Unlock()
}

func (b *fmp4Broadcaster) stopEncoder() {
	b.mu.Lock()
	cancel := b.cancel
	cmd := b.cmd
	b.cancel = nil
	b.cmd = nil
	b.running = false
	b.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

type streamManager struct {
	mu          sync.Mutex
	broadcaster *fmp4Broadcaster
}

func newStreamManager() *streamManager {
	return &streamManager{}
}

func (m *streamManager) getOrSwitch(cfg streamConfig) *fmp4Broadcaster {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.broadcaster != nil && m.broadcaster.cfg == cfg {
		return m.broadcaster
	}
	if m.broadcaster != nil {
		m.broadcaster.stopEncoder()
	}
	b := newFMP4Broadcaster(cfg)
	m.broadcaster = b
	return b
}

func (m *streamManager) stopAll() {
	m.mu.Lock()
	b := m.broadcaster
	m.mu.Unlock()
	if b != nil {
		b.stopEncoder()
	}
}

func handleStream(mgr *streamManager, w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	cfg := normalizeConfig(q.Get("fps"), q.Get("scale"))
	b := mgr.getOrSwitch(cfg)

	ch, initSeg := b.subscribe()
	defer b.unsubscribe(ch)

	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)

	flusher, canFlush := w.(http.Flusher)

	if len(initSeg) > 0 {
		if _, err := w.Write(initSeg); err != nil {
			return
		}
		if canFlush {
			flusher.Flush()
		}
	}

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case chunk, ok := <-ch:
			if !ok {
				return
			}
			if _, err := w.Write(chunk); err != nil {
				return
			}
			if canFlush {
				flusher.Flush()
			}
		}
	}
}

func printListenAddresses(port string) {
	fmt.Printf("v4 fMP4 Screen Stream listening on http://localhost%s\n", port)
	ifaces, err := net.Interfaces()
	if err != nil {
		return
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			if ipNet, ok := addr.(*net.IPNet); ok && ipNet.IP.To4() != nil {
				fmt.Printf("  LAN: http://%s%s\n", ipNet.IP.String(), port)
			}
		}
	}
}

func main() {
	mgr := newStreamManager()
	defer mgr.stopAll()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigCh
		mgr.stopAll()
		os.Exit(0)
	}()

	staticFiles, err := fs.Sub(webFS, "web")
	if err != nil {
		log.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.Handle("/", http.FileServer(http.FS(staticFiles)))
	mux.HandleFunc("/stream", func(w http.ResponseWriter, r *http.Request) {
		handleStream(mgr, w, r)
	})

	port := ":8090"
	printListenAddresses(port)

	srv := &http.Server{
		Addr:              port,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Fatal(srv.ListenAndServe())
}
