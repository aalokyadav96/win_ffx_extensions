package main

import (
	"crypto/sha1"
	"embed"
	"encoding/base64"
	"encoding/binary"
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
	smCxScreen   = 0
	smCyScreen   = 1
	srccopy      = 0x00CC0020
	dibRGBColors = 0
	biRGB        = 0
	stripCount   = 32 // 32 strips per second (~31.25ms per strip)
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

func (h *hub) broadcastBinary(payload []byte) {
	frame := encodeWSBinaryFrame(payload)
	h.mu.Lock()
	defer h.mu.Unlock()
	for conn := range h.clients {
		_ = conn.SetWriteDeadline(time.Now().Add(200 * time.Millisecond))
		if _, err := conn.Write(frame); err != nil {
			delete(h.clients, conn)
			_ = conn.Close()
		}
	}
}

func encodeWSBinaryFrame(data []byte) []byte {
	n := len(data)
	var header []byte
	switch {
	case n <= 125:
		header = []byte{0x82, byte(n)}
	case n <= 65535:
		header = make([]byte, 4)
		header[0] = 0x82
		header[1] = 126
		binary.BigEndian.PutUint16(header[2:4], uint16(n))
	default:
		header = make([]byte, 10)
		header[0] = 0x82
		header[1] = 127
		binary.BigEndian.PutUint64(header[2:10], uint64(n))
	}
	frame := make([]byte, len(header)+n)
	copy(frame, header)
	copy(frame[len(header):], data)
	return frame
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

func captureLoop(h *hub) {
	ticker := time.NewTicker(time.Second / stripCount)
	defer ticker.Stop()

	var stripIdx uint16
	var prevHashes [stripCount]uint64

	for range ticker.C {
		if h.count() == 0 {
			continue
		}

		screenW, screenH := getScreenSize()
		if screenW <= 0 || screenH <= 0 {
			continue
		}

		baseH := screenH / stripCount
		y := int(stripIdx) * baseH
		stripH := baseH
		if int(stripIdx) == stripCount-1 {
			stripH = screenH - y
		}

		packet := captureStripPacket(stripIdx, y, screenW, stripH, &prevHashes[stripIdx])
		if packet != nil {
			h.broadcastBinary(packet)
		}

		stripIdx = (stripIdx + 1) % stripCount
	}
}

func captureStripPacket(idx uint16, y, width, height int, lastHash *uint64) []byte {
	hdcScreen, _, _ := procGetDC.Call(0)
	if hdcScreen == 0 {
		return nil
	}
	defer procReleaseDC.Call(0, hdcScreen)

	hdcMem, _, _ := procCreateCompatibleDC.Call(hdcScreen)
	if hdcMem == 0 {
		return nil
	}
	defer procDeleteDC.Call(hdcMem)

	hBitmap, _, _ := procCreateCompatibleBitmap.Call(hdcScreen, uintptr(width), uintptr(height))
	if hBitmap == 0 {
		return nil
	}
	defer procDeleteObject.Call(hBitmap)

	oldObj, _, _ := procSelectObject.Call(hdcMem, hBitmap)
	defer procSelectObject.Call(hdcMem, oldObj)

	procBitBlt.Call(
		hdcMem,
		0, 0,
		uintptr(width), uintptr(height),
		hdcScreen,
		0, uintptr(y),
		srccopy,
	)

	pixelBytes := width * height * 4
	packet := make([]byte, 8+pixelBytes)

	// 8-byte header: stripIndex, y, width, height (uint16 little-endian)
	binary.LittleEndian.PutUint16(packet[0:2], idx)
	binary.LittleEndian.PutUint16(packet[2:4], uint16(y))
	binary.LittleEndian.PutUint16(packet[4:6], uint16(width))
	binary.LittleEndian.PutUint16(packet[6:8], uint16(height))

	bmi := bitmapInfo{
		Header: bitmapInfoHeader{
			Size:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
			Width:       int32(width),
			Height:      -int32(height), // Top-down scanlines
			Planes:      1,
			BitCount:    32,
			Compression: biRGB,
		},
	}

	pixels := packet[8:]
	ret, _, _ := procGetDIBits.Call(
		hdcMem,
		hBitmap,
		0,
		uintptr(height),
		uintptr(unsafe.Pointer(&pixels[0])),
		uintptr(unsafe.Pointer(&bmi)),
		dibRGBColors,
	)
	if ret == 0 {
		return nil
	}

	// Convert BGRA -> RGBA in place & compute fast FNV-1a hash to skip unchanged strips
	var hash uint64 = 14695981039346656037
	for i := 0; i < len(pixels); i += 4 {
		b := pixels[i]
		r := pixels[i+2]
		pixels[i] = r
		pixels[i+2] = b
		pixels[i+3] = 255

		hash ^= uint64(r) | (uint64(pixels[i+1]) << 8) | (uint64(b) << 16)
		hash *= 1099511628211
	}

	if hash == *lastHash {
		return nil // Unchanged strip: save bandwidth
	}
	*lastHash = hash

	return packet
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

	addr := ":8090"
	fmt.Printf("Scanline Share running at http://localhost%s\n", addr)
	log.Fatal(http.ListenAndServe(addr, mux))
}
