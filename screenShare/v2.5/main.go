package main

import (
	"bytes"
	"compress/flate"
	"crypto/sha1"
	"embed"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

//go:embed web/*
var webFS embed.FS

var (
	user32                     = syscall.NewLazyDLL("user32.dll")
	gdi32                      = syscall.NewLazyDLL("gdi32.dll")
	procSetProcessDPIAware     = user32.NewProc("SetProcessDPIAware")
	procGetSystemMetrics       = user32.NewProc("GetSystemMetrics")
	procGetDC                  = user32.NewProc("GetDC")
	procReleaseDC              = user32.NewProc("ReleaseDC")
	procCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject           = gdi32.NewProc("SelectObject")
	procBitBlt                 = gdi32.NewProc("BitBlt")
	procGetDIBits              = gdi32.NewProc("GetDIBits")
	procDeleteObject           = gdi32.NewProc("DeleteObject")
	procDeleteDC               = gdi32.NewProc("DeleteDC")
)

const (
	smCxScreen      = 0
	smCyScreen      = 1
	srccopy         = 0x00CC0020
	dibRGBColors    = 0
	biRGB           = 0
	flagDeflate     = 1 << 0
	defaultInterval = 1
)

type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

type bitmapInfo struct {
	Header bitmapInfoHeader
	Colors [1]uint32
}

type metaMessage struct {
	Type     string `json:"type"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Interval int    `json:"interval"`
}

type clientCommand struct {
	Type    string `json:"type"`
	Seconds int    `json:"seconds"`
}

type hub struct {
	mu          sync.Mutex
	clients     map[net.Conn]int
	lastSent    map[net.Conn]time.Time
	lastPayload []byte
}

func newHub() *hub {
	return &hub{
		clients:  make(map[net.Conn]int),
		lastSent: make(map[net.Conn]time.Time),
	}
}

func normalizeInterval(sec int) int {
	switch sec {
	case 1, 2, 5:
		return sec
	default:
		return defaultInterval
	}
}

func (h *hub) add(c net.Conn) {
	h.mu.Lock()
	h.clients[c] = defaultInterval
	h.lastSent[c] = time.Time{}
	h.mu.Unlock()
}

func (h *hub) remove(c net.Conn) {
	h.mu.Lock()
	if _, ok := h.clients[c]; ok {
		delete(h.clients, c)
		delete(h.lastSent, c)
		_ = c.Close()
	}
	h.mu.Unlock()
}

func (h *hub) setInterval(c net.Conn, sec int) int {
	norm := normalizeInterval(sec)
	h.mu.Lock()
	if _, ok := h.clients[c]; ok {
		h.clients[c] = norm
	}
	h.mu.Unlock()
	return norm
}

func (h *hub) fastestInterval() time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.clients) == 0 {
		return time.Duration(defaultInterval) * time.Second
	}
	minSec := 5
	for _, sec := range h.clients {
		if sec < minSec {
			minSec = sec
		}
	}
	return time.Duration(minSec) * time.Second
}

func (h *hub) clientCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.clients)
}

func (h *hub) sendTextToConn(conn net.Conn, text string) {
	frame := encodeWSTextFrame([]byte(text))
	h.mu.Lock()
	_ = conn.SetWriteDeadline(time.Now().Add(200 * time.Millisecond))
	_, err := conn.Write(frame)
	if err != nil {
		delete(h.clients, conn)
		delete(h.lastSent, conn)
		_ = conn.Close()
	}
	h.mu.Unlock()
}

func (h *hub) recordFrame(payload []byte) {
	h.mu.Lock()
	copied := make([]byte, len(payload))
	copy(copied, payload)
	h.lastPayload = copied
	h.mu.Unlock()
}

func (h *hub) flushDueClients(now time.Time) {
	h.mu.Lock()
	if len(h.clients) == 0 || len(h.lastPayload) == 0 {
		h.mu.Unlock()
		return
	}
	frame := encodeWSBinaryFrame(h.lastPayload)
	for conn, sec := range h.clients {
		interval := time.Duration(sec) * time.Second
		prev := h.lastSent[conn]
		if !prev.IsZero() && now.Sub(prev) < interval-50*time.Millisecond {
			continue
		}
		_ = conn.SetWriteDeadline(time.Now().Add(500 * time.Millisecond))
		if _, err := conn.Write(frame); err != nil {
			delete(h.clients, conn)
			delete(h.lastSent, conn)
			_ = conn.Close()
			continue
		}
		h.lastSent[conn] = now
	}
	h.mu.Unlock()
}

func encodeWSFrame(opcode byte, data []byte) []byte {
	n := len(data)
	var header []byte
	b0 := byte(0x80) | opcode
	switch {
	case n <= 125:
		header = []byte{b0, byte(n)}
	case n <= 65535:
		header = make([]byte, 4)
		header[0] = b0
		header[1] = 126
		binary.BigEndian.PutUint16(header[2:4], uint16(n))
	default:
		header = make([]byte, 10)
		header[0] = b0
		header[1] = 127
		binary.BigEndian.PutUint64(header[2:10], uint64(n))
	}
	frame := make([]byte, len(header)+n)
	copy(frame, header)
	copy(frame[len(header):], data)
	return frame
}

func encodeWSTextFrame(data []byte) []byte {
	return encodeWSFrame(0x1, data)
}

func encodeWSBinaryFrame(data []byte) []byte {
	return encodeWSFrame(0x2, data)
}

func readWSFrame(r io.Reader) (opcode byte, payload []byte, err error) {
	var head [2]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return 0, nil, err
	}
	opcode = head[0] & 0x0F
	masked := (head[1] & 0x80) != 0
	length := uint64(head[1] & 0x7F)

	switch length {
	case 126:
		var ext [2]byte
		if _, err := io.ReadFull(r, ext[:]); err != nil {
			return 0, nil, err
		}
		length = uint64(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err := io.ReadFull(r, ext[:]); err != nil {
			return 0, nil, err
		}
		length = binary.BigEndian.Uint64(ext[:])
	}

	if length > 1<<20 {
		return 0, nil, fmt.Errorf("frame too large: %d", length)
	}

	var maskKey [4]byte
	if masked {
		if _, err := io.ReadFull(r, maskKey[:]); err != nil {
			return 0, nil, err
		}
	}

	payload = make([]byte, length)
	if length > 0 {
		if _, err := io.ReadFull(r, payload); err != nil {
			return 0, nil, err
		}
		if masked {
			for i := uint64(0); i < length; i++ {
				payload[i] ^= maskKey[i%4]
			}
		}
	}

	return opcode, payload, nil
}

func handleWS(h *hub, w http.ResponseWriter, r *http.Request) {
	key := r.Header.Get("Sec-WebSocket-Key")
	if key == "" {
		http.Error(w, "websocket key required", http.StatusBadRequest)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "hijack unsupported", http.StatusInternalServerError)
		return
	}
	conn, buf, err := hj.Hijack()
	if err != nil {
		return
	}

	sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	accept := base64.StdEncoding.EncodeToString(sum[:])

	resp := "HTTP/1.1 101 Switching Protocols\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " + accept + "\r\n\r\n"

	if _, err := buf.WriteString(resp); err != nil {
		_ = conn.Close()
		return
	}
	_ = buf.Flush()

	h.add(conn)

	sw, sh := getScreenSize()
	if metaJSON, err := json.Marshal(metaMessage{
		Type:     "meta",
		Width:    sw,
		Height:   sh,
		Interval: defaultInterval,
	}); err == nil {
		h.sendTextToConn(conn, string(metaJSON))
	}

	go func() {
		defer h.remove(conn)
		for {
			opcode, data, err := readWSFrame(buf)
			if err != nil {
				return
			}
			switch opcode {
			case 0x8:
				return
			case 0x9:
				pong := encodeWSFrame(0xA, data)
				h.mu.Lock()
				_ = conn.SetWriteDeadline(time.Now().Add(200 * time.Millisecond))
				_, _ = conn.Write(pong)
				h.mu.Unlock()
			case 0x1:
				var cmd clientCommand
				if err := json.Unmarshal(data, &cmd); err == nil && cmd.Type == "interval" {
					applied := h.setInterval(conn, cmd.Seconds)
					curW, curH := getScreenSize()
					if ack, err := json.Marshal(metaMessage{
						Type:     "interval_ack",
						Width:    curW,
						Height:   curH,
						Interval: applied,
					}); err == nil {
						h.sendTextToConn(conn, string(ack))
					}
				}
			}
		}
	}()
}

func getScreenSize() (int, int) {
	w, _, _ := procGetSystemMetrics.Call(smCxScreen)
	h, _, _ := procGetSystemMetrics.Call(smCyScreen)
	return int(w), int(h)
}

type gdiCapturer struct {
	width    int
	height   int
	hdcMem   uintptr
	hBitmap  uintptr
	oldObj   uintptr
	rgbaBuf  []byte
	compBuf  bytes.Buffer
	flateW   *flate.Writer
	lastHash uint64
}

func newGDICapturer() (*gdiCapturer, error) {
	fw, err := flate.NewWriter(nil, flate.BestSpeed)
	if err != nil {
		return nil, err
	}
	return &gdiCapturer{flateW: fw}, nil
}

func (g *gdiCapturer) ensureResources(width, height int) bool {
	if g.width == width && g.height == height && g.hdcMem != 0 && g.hBitmap != 0 {
		return true
	}
	g.release()

	hdcScreen, _, _ := procGetDC.Call(0)
	if hdcScreen == 0 {
		return false
	}
	defer procReleaseDC.Call(0, hdcScreen)

	hdcMem, _, _ := procCreateCompatibleDC.Call(hdcScreen)
	if hdcMem == 0 {
		return false
	}

	hBitmap, _, _ := procCreateCompatibleBitmap.Call(hdcScreen, uintptr(width), uintptr(height))
	if hBitmap == 0 {
		procDeleteDC.Call(hdcMem)
		return false
	}

	oldObj, _, _ := procSelectObject.Call(hdcMem, hBitmap)
	g.hdcMem = hdcMem
	g.hBitmap = hBitmap
	g.oldObj = oldObj
	g.width = width
	g.height = height
	g.rgbaBuf = make([]byte, width*height*4)
	g.lastHash = 0
	return true
}

func (g *gdiCapturer) release() {
	if g.hdcMem != 0 {
		if g.oldObj != 0 {
			procSelectObject.Call(g.hdcMem, g.oldObj)
			g.oldObj = 0
		}
		if g.hBitmap != 0 {
			procDeleteObject.Call(g.hBitmap)
			g.hBitmap = 0
		}
		procDeleteDC.Call(g.hdcMem)
		g.hdcMem = 0
	}
	g.width = 0
	g.height = 0
}

func (g *gdiCapturer) captureFramePacket(width, height int) []byte {
	if !g.ensureResources(width, height) {
		return nil
	}

	hdcScreen, _, _ := procGetDC.Call(0)
	if hdcScreen == 0 {
		return nil
	}
	defer procReleaseDC.Call(0, hdcScreen)

	ret, _, _ := procBitBlt.Call(
		g.hdcMem,
		0, 0,
		uintptr(width), uintptr(height),
		hdcScreen,
		0, 0,
		srccopy,
	)
	if ret == 0 {
		return nil
	}

	bmi := bitmapInfo{
		Header: bitmapInfoHeader{
			Size:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
			Width:       int32(width),
			Height:      -int32(height),
			Planes:      1,
			BitCount:    32,
			Compression: biRGB,
		},
	}

	dibRet, _, _ := procGetDIBits.Call(
		g.hdcMem,
		g.hBitmap,
		0,
		uintptr(height),
		uintptr(unsafe.Pointer(&g.rgbaBuf[0])),
		uintptr(unsafe.Pointer(&bmi)),
		dibRGBColors,
	)
	if dibRet == 0 {
		return nil
	}

	var hash uint64 = 14695981039346656037
	for i := 0; i < len(g.rgbaBuf); i += 4 {
		b := g.rgbaBuf[i]
		r := g.rgbaBuf[i+2]
		g.rgbaBuf[i] = r
		g.rgbaBuf[i+2] = b
		g.rgbaBuf[i+3] = 255

		hash ^= uint64(r) | (uint64(g.rgbaBuf[i+1]) << 8) | (uint64(b) << 16)
		hash *= 1099511628211
	}

	if hash == g.lastHash {
		return nil
	}
	g.lastHash = hash

	var flags byte
	body := g.rgbaBuf

	g.compBuf.Reset()
	g.flateW.Reset(&g.compBuf)
	if _, err := g.flateW.Write(g.rgbaBuf); err == nil {
		if closeErr := g.flateW.Close(); closeErr == nil && g.compBuf.Len() < len(g.rgbaBuf) {
			flags |= flagDeflate
			body = g.compBuf.Bytes()
		}
	}

	packet := make([]byte, 9+len(body))
	binary.LittleEndian.PutUint16(packet[0:2], uint16(width))
	binary.LittleEndian.PutUint16(packet[2:4], uint16(height))
	packet[4] = flags
	binary.LittleEndian.PutUint32(packet[5:9], uint32(len(g.rgbaBuf)))
	copy(packet[9:], body)
	return packet
}

func captureLoop(h *hub) {
	capturer, err := newGDICapturer()
	if err != nil {
		log.Fatal(err)
	}
	defer capturer.release()

	currentPeriod := h.fastestInterval()
	ticker := time.NewTicker(currentPeriod)
	defer ticker.Stop()

	for range ticker.C {
		desired := h.fastestInterval()
		if desired != currentPeriod {
			currentPeriod = desired
			ticker.Reset(currentPeriod)
		}

		if h.clientCount() == 0 {
			continue
		}

		sw, sh := getScreenSize()
		if sw <= 0 || sh <= 0 {
			continue
		}

		now := time.Now()
		if pkt := capturer.captureFramePacket(sw, sh); pkt != nil {
			h.recordFrame(pkt)
		}
		h.flushDueClients(now)
	}
}

func printListenAddresses(port string) {
	fmt.Printf("Full-Frame Share listening on http://localhost%s\n", port)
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
	procSetProcessDPIAware.Call()

	h := newHub()
	go captureLoop(h)

	staticFiles, err := fs.Sub(webFS, "web")
	if err != nil {
		log.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.Handle("/", http.FileServer(http.FS(staticFiles)))
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		handleWS(h, w, r)
	})

	port := ":8090"
	printListenAddresses(port)
	log.Fatal(http.ListenAndServe(port, mux))
}
