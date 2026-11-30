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
	captureInterval = time.Second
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
	Type   string `json:"type"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

type hub struct {
	mu      sync.Mutex
	clients map[net.Conn]struct{}
}

func newHub() *hub {
	return &hub{clients: make(map[net.Conn]struct{})}
}

func (h *hub) add(c net.Conn) {
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
}

func (h *hub) remove(c net.Conn) {
	h.mu.Lock()
	if _, ok := h.clients[c]; ok {
		delete(h.clients, c)
		_ = c.Close()
	}
	h.mu.Unlock()
}

func (h *hub) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.clients)
}

func (h *hub) sendTextToConn(conn net.Conn, text string) {
	frame := encodeWSTextFrame([]byte(text))
	_ = conn.SetWriteDeadline(time.Now().Add(200 * time.Millisecond))
	if _, err := conn.Write(frame); err != nil {
		h.remove(conn)
	}
}

func (h *hub) broadcastBinary(payload []byte) {
	frame := encodeWSBinaryFrame(payload)
	h.mu.Lock()
	defer h.mu.Unlock()
	for conn := range h.clients {
		_ = conn.SetWriteDeadline(time.Now().Add(300 * time.Millisecond))
		if _, err := conn.Write(frame); err != nil {
			delete(h.clients, conn)
			_ = conn.Close()
		}
	}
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
	if metaJSON, err := json.Marshal(metaMessage{Type: "meta", Width: sw, Height: sh}); err == nil {
		h.sendTextToConn(conn, string(metaJSON))
	}

	go func() {
		defer h.remove(conn)
		tmp := make([]byte, 256)
		for {
			if _, err := conn.Read(tmp); err != nil {
				return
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

	// BGRA -> RGBA in place + FNV-1a change check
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

	// Wire header (9 bytes): width (uint16 LE), height (uint16 LE), flags (uint8), uncompressedLen (uint32 LE)
	var flags byte
	body := g.rgbaBuf

	g.compBuf.Reset()
	g.flateW.Reset(&g.compBuf)
	if _, err := g.flateW.Write(g.rgbaBuf); err == nil && g.flateW.Close() == nil {
		if g.compBuf.Len() < len(g.rgbaBuf) {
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

	ticker := time.NewTicker(captureInterval)
	defer ticker.Stop()

	for range ticker.C {
		if h.count() == 0 {
			continue
		}
		sw, sh := getScreenSize()
		if sw <= 0 || sh <= 0 {
			continue
		}
		if pkt := capturer.captureFramePacket(sw, sh); pkt != nil {
			h.broadcastBinary(pkt)
		}
	}
}

func printListenAddresses(port string) {
	fmt.Printf("Full-Frame 1Hz Share listening on http://localhost%s\n", port)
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
