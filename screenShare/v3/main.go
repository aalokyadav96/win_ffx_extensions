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
	"math"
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
	procStretchBlt             = gdi32.NewProc("StretchBlt")
	procSetStretchBltMode      = gdi32.NewProc("SetStretchBltMode")
	procSetBrushOrgEx          = gdi32.NewProc("SetBrushOrgEx")
	procGetDIBits              = gdi32.NewProc("GetDIBits")
	procDeleteObject           = gdi32.NewProc("DeleteObject")
	procDeleteDC               = gdi32.NewProc("DeleteDC")
)

const (
	smCxScreen     = 0
	smCyScreen     = 1
	srccopy        = 0x00CC0020
	colorOnColor   = 3
	halftone       = 4
	dibRGBColors   = 0
	biRGB          = 0
	flagDeflate    = 1 << 0
	defaultModeKey = "1s"
	defaultScale   = 1.0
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
	Type   string  `json:"type"`
	Width  int     `json:"width"`
	Height int     `json:"height"`
	Mode   string  `json:"mode"`
	Scale  float64 `json:"scale"`
}

type clientCommand struct {
	Type  string  `json:"type"`
	Mode  string  `json:"mode"`
	Scale float64 `json:"scale"`
}

func modeToDuration(mode string) (string, time.Duration) {
	switch mode {
	case "24fps":
		return "24fps", time.Second / 24
	case "250ms":
		return "250ms", 250 * time.Millisecond
	case "500ms":
		return "500ms", 500 * time.Millisecond
	case "1s":
		return "1s", time.Second
	default:
		return defaultModeKey, time.Second
	}
}

func normalizeScale(scale float64) float64 {
	switch {
	case math.Abs(scale-0.5) < 0.05:
		return 0.5
	case math.Abs(scale-0.75) < 0.05:
		return 0.75
	case math.Abs(scale-1.0) < 0.05:
		return 1.0
	default:
		return defaultScale
	}
}

func scaledDimensions(screenW, screenH int, scale float64) (int, int) {
	s := normalizeScale(scale)
	w := int(math.Round(float64(screenW) * s))
	h := int(math.Round(float64(screenH) * s))
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	return w, h
}

type clientState struct {
	mode     string
	scale    float64
	lastSent time.Time
	lastSeq  uint64
}

type hub struct {
	mu          sync.Mutex
	clients     map[net.Conn]*clientState
	lastPayload []byte
	wsFrameBuf  []byte
	frameSeq    uint64
	busy        bool
}

func newHub() *hub {
	return &hub{
		clients: make(map[net.Conn]*clientState),
	}
}

func (h *hub) add(c net.Conn) {
	h.mu.Lock()
	h.clients[c] = &clientState{mode: defaultModeKey, scale: defaultScale}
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

func (h *hub) updateSettings(c net.Conn, mode string, hasMode bool, scale float64, hasScale bool) (string, float64) {
	h.mu.Lock()
	st, ok := h.clients[c]
	if !ok {
		h.mu.Unlock()
		return defaultModeKey, defaultScale
	}
	if hasMode {
		normMode, _ := modeToDuration(mode)
		st.mode = normMode
	}
	if hasScale {
		st.scale = normalizeScale(scale)
	}
	st.lastSent = time.Time{}
	st.lastSeq = 0
	outMode, outScale := st.mode, st.scale
	h.mu.Unlock()
	return outMode, outScale
}

func (h *hub) fastestPeriod() time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.clients) == 0 {
		_, d := modeToDuration(defaultModeKey)
		return d
	}
	fastest := time.Second
	for _, st := range h.clients {
		_, d := modeToDuration(st.mode)
		if d < fastest {
			fastest = d
		}
	}
	return fastest
}

func (h *hub) activeScale() float64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	active := 0.5
	for _, st := range h.clients {
		if st.scale > active {
			active = st.scale
		}
	}
	return active
}

func (h *hub) clientCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.clients)
}

func (h *hub) sendTextToConn(conn net.Conn, text string) {
	frame := encodeWSTextFrame([]byte(text))
	h.mu.Lock()
	_ = conn.SetWriteDeadline(time.Now().Add(500 * time.Millisecond))
	_, err := conn.Write(frame)
	if err != nil {
		delete(h.clients, conn)
		_ = conn.Close()
	}
	h.mu.Unlock()
}

func (h *hub) recordFrame(payload []byte) {
	h.mu.Lock()
	if cap(h.lastPayload) < len(payload) {
		h.lastPayload = make([]byte, len(payload))
	} else {
		h.lastPayload = h.lastPayload[:len(payload)]
	}
	copy(h.lastPayload, payload)
	h.frameSeq++
	h.mu.Unlock()
}

func (h *hub) flushDueClients(now time.Time) {
	h.mu.Lock()
	if len(h.clients) == 0 || len(h.lastPayload) == 0 || h.frameSeq == 0 {
		h.mu.Unlock()
		return
	}

	h.wsFrameBuf = appendWSBinaryFrame(h.wsFrameBuf[:0], h.lastPayload)
	frame := h.wsFrameBuf
	seq := h.frameSeq

	for conn, st := range h.clients {
		if st.lastSeq == seq {
			continue
		}
		_, period := modeToDuration(st.mode)
		tolerance := period / 6
		if tolerance > 15*time.Millisecond {
			tolerance = 15 * time.Millisecond
		}
		if !st.lastSent.IsZero() && now.Sub(st.lastSent) < period-tolerance {
			continue
		}
		_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
		if _, err := conn.Write(frame); err != nil {
			delete(h.clients, conn)
			_ = conn.Close()
			continue
		}
		st.lastSent = now
		st.lastSeq = seq
	}
	h.mu.Unlock()
}

func appendWSFrame(dst []byte, opcode byte, data []byte) []byte {
	n := len(data)
	b0 := byte(0x80) | opcode
	switch {
	case n <= 125:
		dst = append(dst, b0, byte(n))
	case n <= 65535:
		var ext [2]byte
		binary.BigEndian.PutUint16(ext[:], uint16(n))
		dst = append(dst, b0, 126, ext[0], ext[1])
	default:
		var ext [8]byte
		binary.BigEndian.PutUint64(ext[:], uint64(n))
		dst = append(dst, b0, 127)
		dst = append(dst, ext[:]...)
	}
	return append(dst, data...)
}

func encodeWSTextFrame(data []byte) []byte {
	return appendWSFrame(nil, 0x1, data)
}

func appendWSBinaryFrame(dst []byte, data []byte) []byte {
	return appendWSFrame(dst, 0x2, data)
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
	outW, outH := scaledDimensions(sw, sh, defaultScale)
	if metaJSON, err := json.Marshal(metaMessage{
		Type:   "meta",
		Width:  outW,
		Height: outH,
		Mode:   defaultModeKey,
		Scale:  defaultScale,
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
				pong := appendWSFrame(nil, 0xA, data)
				h.mu.Lock()
				_ = conn.SetWriteDeadline(time.Now().Add(500 * time.Millisecond))
				_, _ = conn.Write(pong)
				h.mu.Unlock()
			case 0x1:
				var cmd clientCommand
				if err := json.Unmarshal(data, &cmd); err == nil && cmd.Type == "config" {
					appliedMode, appliedScale := h.updateSettings(
						conn,
						cmd.Mode, cmd.Mode != "",
						cmd.Scale, cmd.Scale > 0,
					)
					curSW, curSH := getScreenSize()
					curW, curH := scaledDimensions(curSW, curSH, appliedScale)
					if ack, err := json.Marshal(metaMessage{
						Type:   "config_ack",
						Width:  curW,
						Height: curH,
						Mode:   appliedMode,
						Scale:  appliedScale,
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
	outW      int
	outH      int
	hdcMem    uintptr
	hBitmap   uintptr
	oldObj    uintptr
	rgbaBuf   []byte
	packetBuf []byte
	compBuf   bytes.Buffer
	flateW    *flate.Writer
	lastHash  uint64
}

func newGDICapturer() (*gdiCapturer, error) {
	fw, err := flate.NewWriter(nil, flate.BestSpeed)
	if err != nil {
		return nil, err
	}
	return &gdiCapturer{flateW: fw}, nil
}

func (g *gdiCapturer) ensureResources(width, height int) bool {
	if g.outW == width && g.outH == height && g.hdcMem != 0 && g.hBitmap != 0 {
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
	g.outW = width
	g.outH = height
	g.rgbaBuf = make([]byte, width*height*4)
	g.packetBuf = make([]byte, 9+len(g.rgbaBuf))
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
	g.outW = 0
	g.outH = 0
}

func (g *gdiCapturer) captureFramePacket(srcW, srcH int, scale float64, allowCompress bool) []byte {
	dstW, dstH := scaledDimensions(srcW, srcH, scale)
	if !g.ensureResources(dstW, dstH) {
		return nil
	}

	hdcScreen, _, _ := procGetDC.Call(0)
	if hdcScreen == 0 {
		return nil
	}
	defer procReleaseDC.Call(0, hdcScreen)

	if dstW == srcW && dstH == srcH {
		ret, _, _ := procBitBlt.Call(
			g.hdcMem,
			0, 0,
			uintptr(dstW), uintptr(dstH),
			hdcScreen,
			0, 0,
			srccopy,
		)
		if ret == 0 {
			return nil
		}
	} else {
		procSetStretchBltMode.Call(g.hdcMem, colorOnColor)
		procSetBrushOrgEx.Call(g.hdcMem, 0, 0, 0)
		ret, _, _ := procStretchBlt.Call(
			g.hdcMem,
			0, 0,
			uintptr(dstW), uintptr(dstH),
			hdcScreen,
			0, 0,
			uintptr(srcW), uintptr(srcH),
			srccopy,
		)
		if ret == 0 {
			return nil
		}
	}

	bmi := bitmapInfo{
		Header: bitmapInfoHeader{
			Size:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
			Width:       int32(dstW),
			Height:      -int32(dstH),
			Planes:      1,
			BitCount:    32,
			Compression: biRGB,
		},
	}

	dibRet, _, _ := procGetDIBits.Call(
		g.hdcMem,
		g.hBitmap,
		0,
		uintptr(dstH),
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

	if allowCompress {
		g.compBuf.Reset()
		g.flateW.Reset(&g.compBuf)
		if _, err := g.flateW.Write(g.rgbaBuf); err == nil {
			if closeErr := g.flateW.Close(); closeErr == nil && g.compBuf.Len() < len(g.rgbaBuf) {
				flags |= flagDeflate
				body = g.compBuf.Bytes()
			}
		}
	}

	totalLen := 9 + len(body)
	if cap(g.packetBuf) < totalLen {
		g.packetBuf = make([]byte, totalLen)
	} else {
		g.packetBuf = g.packetBuf[:totalLen]
	}

	binary.LittleEndian.PutUint16(g.packetBuf[0:2], uint16(dstW))
	binary.LittleEndian.PutUint16(g.packetBuf[2:4], uint16(dstH))
	g.packetBuf[4] = flags
	binary.LittleEndian.PutUint32(g.packetBuf[5:9], uint32(len(g.rgbaBuf)))
	copy(g.packetBuf[9:], body)
	return g.packetBuf
}

func captureLoop(h *hub) {
	capturer, err := newGDICapturer()
	if err != nil {
		log.Fatal(err)
	}
	defer capturer.release()

	currentPeriod := h.fastestPeriod()
	ticker := time.NewTicker(currentPeriod)
	defer ticker.Stop()

	for range ticker.C {
		desired := h.fastestPeriod()
		if desired != currentPeriod {
			currentPeriod = desired
			ticker.Reset(currentPeriod)
		}

		if h.clientCount() == 0 {
			continue
		}

		h.mu.Lock()
		if h.busy {
			h.mu.Unlock()
			continue
		}
		h.busy = true
		h.mu.Unlock()

		sw, sh := getScreenSize()
		if sw > 0 && sh > 0 {
			scale := h.activeScale()
			allowCompress := currentPeriod >= 500*time.Millisecond
			if pkt := capturer.captureFramePacket(sw, sh, scale, allowCompress); pkt != nil {
				h.recordFrame(pkt)
			}
			h.flushDueClients(time.Now())
		}

		h.mu.Lock()
		h.busy = false
		h.mu.Unlock()
	}
}

func printListenAddresses(port string) {
	fmt.Printf("v3.0 Screen Share listening on http://localhost%s\n", port)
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
