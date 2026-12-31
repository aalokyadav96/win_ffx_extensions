package main

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"image"
	"image/jpeg"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/gorilla/websocket"
)

//go:embed index.html
var indexHTML []byte

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	dwmapi   = syscall.NewLazyDLL("dwmapi.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	procSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	procEnumWindows                   = user32.NewProc("EnumWindows")
	procIsWindow                      = user32.NewProc("IsWindow")
	procIsWindowVisible               = user32.NewProc("IsWindowVisible")
	procIsIconic                      = user32.NewProc("IsIconic")
	procShowWindow                    = user32.NewProc("ShowWindow")
	procGetWindowTextLengthW          = user32.NewProc("GetWindowTextLengthW")
	procGetWindowTextW                = user32.NewProc("GetWindowTextW")
	procGetClassNameW                 = user32.NewProc("GetClassNameW")
	procGetWindowRect                 = user32.NewProc("GetWindowRect")
	procGetWindowThreadProcessId      = user32.NewProc("GetWindowThreadProcessId")
	procGetAncestor                   = user32.NewProc("GetAncestor")
	procPrintWindow                   = user32.NewProc("PrintWindow")
	procGetDC                         = user32.NewProc("GetDC")
	procReleaseDC                     = user32.NewProc("ReleaseDC")
	procPostMessageW                  = user32.NewProc("PostMessageW")
	procScreenToClient                = user32.NewProc("ScreenToClient")
	procWindowFromPoint               = user32.NewProc("WindowFromPoint")
	procChildWindowFromPointEx        = user32.NewProc("ChildWindowFromPointEx")
	procGetForegroundWindow           = user32.NewProc("GetForegroundWindow")
	procSetForegroundWindow           = user32.NewProc("SetForegroundWindow")
	procSetCursorPos                  = user32.NewProc("SetCursorPos")
	procMouseEvent                    = user32.NewProc("mouse_event")

	procCreateCompatibleDC = gdi32.NewProc("CreateCompatibleDC")
	procDeleteDC           = gdi32.NewProc("DeleteDC")
	procCreateDIBSection   = gdi32.NewProc("CreateDIBSection")
	procSelectObject       = gdi32.NewProc("SelectObject")
	procDeleteObject       = gdi32.NewProc("DeleteObject")

	procDwmGetWindowAttribute = dwmapi.NewProc("DwmGetWindowAttribute")

	procOpenProcess               = kernel32.NewProc("OpenProcess")
	procQueryFullProcessImageName = kernel32.NewProc("QueryFullProcessImageNameW")
	procCloseHandle               = kernel32.NewProc("CloseHandle")
)

const (
	PW_RENDERFULLCONTENT = 0x00000002
	DWMWA_CLOAKED        = 14
	SW_SHOWNOACTIVATE    = 4
	CWP_SKIPINVISIBLE    = 0x0001
	GA_ROOT              = 2

	PROCESS_QUERY_LIMITED_INFORMATION = 0x1000

	BI_RGB         = 0
	DIB_RGB_COLORS = 0

	WM_MOUSEMOVE         = 0x0200
	WM_LBUTTONDOWN       = 0x0201
	WM_LBUTTONUP         = 0x0202
	WM_RBUTTONDOWN       = 0x0204
	WM_RBUTTONUP         = 0x0205
	WM_MOUSEWHEEL        = 0x020A
	WM_MOUSEHWHEEL       = 0x020E
	WM_VSCROLL           = 0x0115
	WM_HSCROLL           = 0x0114
	WM_CHAR              = 0x0102
	SB_LINEUP            = 0
	SB_LINEDOWN          = 1
	SB_LINELEFT          = 0
	SB_LINERIGHT         = 1
	MK_LBUTTON           = 0x0001
	MK_RBUTTON           = 0x0002
	MOUSEEVENTF_LEFTDOWN = 0x0002
	MOUSEEVENTF_LEFTUP   = 0x0004
	WHEEL_DELTA          = 120
)

type RECT struct {
	Left, Top, Right, Bottom int32
}

type POINT struct {
	X, Y int32
}

type BITMAPINFOHEADER struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

type BITMAPINFO struct {
	BmiHeader BITMAPINFOHEADER
}

type WindowInfo struct {
	HWND      uintptr `json:"hwnd"`
	PID       uint32  `json:"pid"`
	Process   string  `json:"process"`
	Class     string  `json:"class"`
	Title     string  `json:"title"`
	Width     int32   `json:"width"`
	Height    int32   `json:"height"`
	Minimized bool    `json:"minimized"`
}

type InputEvent struct {
	Type       string  `json:"type"`                 // "click", "rclick", "scroll", "hscroll", "char", "restore"
	X          float64 `json:"x"`                    // normalized 0..1
	Y          float64 `json:"y"`                    // normalized 0..1
	Delta      int     `json:"delta,omitempty"`      // wheel delta
	Text       string  `json:"text,omitempty"`       // for "char"
	ClickMode  string  `json:"clickMode,omitempty"`  // "post" or "activate"
	ScrollMode string  `json:"scrollMode,omitempty"` // "auto", "wheel", "vscroll", "parked-fg"
}

type FrameMeta struct {
	Type        string `json:"type"` // "meta"
	Width       int    `json:"width"`
	Height      int    `json:"height"`
	Ms          int64  `json:"ms"`
	HWND        uint64 `json:"hwnd"`
	TargetHWND  uint64 `json:"targetHwnd"`
	TargetClass string `json:"targetClass"`
	LastAction  string `json:"lastAction"`
	Dropped     uint64 `json:"dropped"`
}

type captureBuffer struct {
	screenDC uintptr
	memDC    uintptr
	hBitmap  uintptr
	oldObj   uintptr
	bits     unsafe.Pointer
	w, h     int
	rgba     *image.RGBA
}

func newCaptureBuffer() *captureBuffer {
	screenDC, _, _ := procGetDC.Call(0)
	memDC, _, _ := procCreateCompatibleDC.Call(screenDC)
	return &captureBuffer{screenDC: screenDC, memDC: memDC}
}

func (c *captureBuffer) ensureSize(w, h int) error {
	if c.hBitmap != 0 && c.w == w && c.h == h {
		return nil
	}
	c.releaseBitmap()

	bi := BITMAPINFO{
		BmiHeader: BITMAPINFOHEADER{
			BiSize:        uint32(unsafe.Sizeof(BITMAPINFOHEADER{})),
			BiWidth:       int32(w),
			BiHeight:      -int32(h),
			BiPlanes:      1,
			BiBitCount:    32,
			BiCompression: BI_RGB,
		},
	}
	var bits unsafe.Pointer
	hBitmap, _, _ := procCreateDIBSection.Call(
		c.memDC,
		uintptr(unsafe.Pointer(&bi)),
		DIB_RGB_COLORS,
		uintptr(unsafe.Pointer(&bits)),
		0,
		0,
	)
	if hBitmap == 0 {
		return fmt.Errorf("CreateDIBSection failed")
	}
	oldObj, _, _ := procSelectObject.Call(c.memDC, hBitmap)
	c.hBitmap = hBitmap
	c.oldObj = oldObj
	c.bits = bits
	c.w, c.h = w, h
	c.rgba = image.NewRGBA(image.Rect(0, 0, w, h))
	return nil
}

func (c *captureBuffer) releaseBitmap() {
	if c.hBitmap != 0 {
		procSelectObject.Call(c.memDC, c.oldObj)
		procDeleteObject.Call(c.hBitmap)
		c.hBitmap = 0
		c.oldObj = 0
		c.bits = nil
	}
}

func (c *captureBuffer) close() {
	c.releaseBitmap()
	if c.memDC != 0 {
		procDeleteDC.Call(c.memDC)
		c.memDC = 0
	}
	if c.screenDC != 0 {
		procReleaseDC.Call(0, c.screenDC)
		c.screenDC = 0
	}
}

func (c *captureBuffer) captureJPEG(hwnd uintptr, scale float64, quality int) ([]byte, int, int, error) {
	var r RECT
	if ret, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r))); ret == 0 {
		return nil, 0, 0, fmt.Errorf("GetWindowRect failed")
	}
	w, h := int(r.Right-r.Left), int(r.Bottom-r.Top)
	if w <= 0 || h <= 0 {
		return nil, 0, 0, fmt.Errorf("invalid rect")
	}
	if err := c.ensureSize(w, h); err != nil {
		return nil, 0, 0, err
	}

	ok, _, _ := procPrintWindow.Call(hwnd, c.memDC, PW_RENDERFULLCONTENT)
	if ok == 0 {
		procPrintWindow.Call(hwnd, c.memDC, 0)
	}

	size := w * h * 4
	bgra := unsafe.Slice((*byte)(c.bits), size)
	for i := 0; i < size; i += 4 {
		c.rgba.Pix[i+0] = bgra[i+2]
		c.rgba.Pix[i+1] = bgra[i+1]
		c.rgba.Pix[i+2] = bgra[i+0]
		c.rgba.Pix[i+3] = 255
	}

	outW, outH := w, h
	var imgToEncode image.Image = c.rgba
	if scale > 0.1 && scale < 0.99 {
		outW = max(1, int(float64(w)*scale))
		outH = max(1, int(float64(h)*scale))
		dst := image.NewRGBA(image.Rect(0, 0, outW, outH))
		for y := 0; y < outH; y++ {
			sy := y * h / outH
			for x := 0; x < outW; x++ {
				sx := x * w / outW
				si := sy*c.rgba.Stride + sx*4
				di := y*dst.Stride + x*4
				copy(dst.Pix[di:di+4], c.rgba.Pix[si:si+4])
			}
		}
		imgToEncode = dst
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, imgToEncode, &jpeg.Options{Quality: quality}); err != nil {
		return nil, 0, 0, err
	}
	return buf.Bytes(), outW, outH, nil
}

var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool { return true },
}

var authToken = os.Getenv("WINPHONE_TOKEN")

func authorized(r *http.Request) bool {
	if authToken == "" {
		return true
	}
	return r.URL.Query().Get("token") == authToken
}

func makeLParam(x, y int32) uintptr {
	return uintptr(uint32(uint16(x)) | (uint32(uint16(y)) << 16))
}

func getClassName(hwnd uintptr) string {
	buf := make([]uint16, 128)
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

func isCloaked(hwnd uintptr) bool {
	var cloaked uint32
	hr, _, _ := procDwmGetWindowAttribute.Call(
		hwnd,
		DWMWA_CLOAKED,
		uintptr(unsafe.Pointer(&cloaked)),
		unsafe.Sizeof(cloaked),
	)
	return hr == 0 && cloaked != 0
}

func processName(pid uint32) string {
	hProc, _, _ := procOpenProcess.Call(PROCESS_QUERY_LIMITED_INFORMATION, 0, uintptr(pid))
	if hProc == 0 {
		return ""
	}
	defer procCloseHandle.Call(hProc)

	buf := make([]uint16, 260)
	size := uint32(len(buf))
	ok, _, _ := procQueryFullProcessImageName.Call(
		hProc,
		0,
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)),
	)
	if ok == 0 {
		return ""
	}
	return filepath.Base(syscall.UTF16ToString(buf[:size]))
}

func enumWindowsList(matchPID uint32) []WindowInfo {
	var list []WindowInfo
	cb := syscall.NewCallback(func(hwnd uintptr, lparam uintptr) uintptr {
		vis, _, _ := procIsWindowVisible.Call(hwnd)
		if vis == 0 || isCloaked(hwnd) {
			return 1
		}
		length, _, _ := procGetWindowTextLengthW.Call(hwnd)
		if length == 0 {
			return 1
		}
		var pid uint32
		procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
		if matchPID != 0 && pid != matchPID {
			return 1
		}

		var r RECT
		procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
		w, h := r.Right-r.Left, r.Bottom-r.Top
		if w <= 50 || h <= 50 {
			return 1
		}

		buf := make([]uint16, length+1)
		procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(length+1))
		iconic, _, _ := procIsIconic.Call(hwnd)

		list = append(list, WindowInfo{
			HWND:      hwnd,
			PID:       pid,
			Process:   processName(pid),
			Class:     getClassName(hwnd),
			Title:     syscall.UTF16ToString(buf),
			Width:     w,
			Height:    h,
			Minimized: iconic != 0,
		})
		return 1
	})
	procEnumWindows.Call(cb, 0)
	return list
}

// resolvePinnedSubWindow hits the deepest visible child inside rootHWND,
// refusing to bleed into an overlapping foreground window.
func resolvePinnedSubWindow(rootHWND uintptr, pt POINT) uintptr {
	packed := uintptr(uint64(uint32(pt.X)) | (uint64(uint32(pt.Y)) << 32))
	hit, _, _ := procWindowFromPoint.Call(packed)
	if hit == 0 {
		return rootHWND
	}
	rootOfHit, _, _ := procGetAncestor.Call(hit, GA_ROOT)
	if rootOfHit != rootHWND {
		return rootHWND
	}
	cur := hit
	for i := 0; i < 8; i++ {
		clientPt := pt
		procScreenToClient.Call(cur, uintptr(unsafe.Pointer(&clientPt)))
		child, _, _ := procChildWindowFromPointEx.Call(
			cur,
			uintptr(clientPt.X),
			uintptr(clientPt.Y),
			CWP_SKIPINVISIBLE,
		)
		if child == 0 || child == cur {
			break
		}
		cur = child
	}
	return cur
}

func isBrowserClass(cls string) bool {
	l := strings.ToLower(cls)
	return strings.Contains(l, "mozilla") || strings.Contains(l, "chrome_widgetwin")
}

type diagState struct {
	mu          sync.Mutex
	targetHWND  uint64
	targetClass string
	lastAction  string
	dropped     uint64
}

func (d *diagState) record(target uintptr, action string) {
	cls := getClassName(target)
	d.mu.Lock()
	d.targetHWND = uint64(target)
	d.targetClass = cls
	d.lastAction = action
	d.mu.Unlock()
}

func (d *diagState) incDropped() uint64 {
	d.mu.Lock()
	d.dropped++
	v := d.dropped
	d.mu.Unlock()
	return v
}

func (d *diagState) snapshot() (uint64, string, string, uint64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.targetHWND, d.targetClass, d.lastAction, d.dropped
}

func injectInput(hwnd uintptr, ev InputEvent, diag *diagState) {
	if ev.Type == "restore" {
		procShowWindow.Call(hwnd, SW_SHOWNOACTIVATE)
		diag.record(hwnd, "restore")
		return
	}
	if ev.Type == "char" {
		for _, r := range ev.Text {
			procPostMessageW.Call(hwnd, WM_CHAR, uintptr(r), 0)
		}
		diag.record(hwnd, "char")
		return
	}

	var r RECT
	if ret, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r))); ret == 0 {
		return
	}
	screenX := r.Left + int32(ev.X*float64(r.Right-r.Left))
	screenY := r.Top + int32(ev.Y*float64(r.Bottom-r.Top))
	pt := POINT{X: screenX, Y: screenY}
	target := resolvePinnedSubWindow(hwnd, pt)

	switch ev.Type {
	case "scroll":
		if ev.Delta == 0 {
			return
		}
		mode := ev.ScrollMode
		if mode == "" {
			mode = "auto"
		}
		wParam := uintptr(uint32(uint16(int16(ev.Delta))) << 16)
		lp := makeLParam(screenX, screenY)

		switch mode {
		case "parked-fg":
			prevFG, _, _ := procGetForegroundWindow.Call()
			procSetCursorPos.Call(uintptr(screenX), uintptr(screenY))
			procSetForegroundWindow.Call(hwnd)
			procMouseEvent.Call(0x0800, 0, 0, uintptr(uint32(int32(ev.Delta))), 0) // MOUSEEVENTF_WHEEL
			if prevFG != 0 && prevFG != hwnd {
				procSetForegroundWindow.Call(prevFG)
			}
			diag.record(target, "scroll:parked-fg")
		case "vscroll":
			code := uintptr(SB_LINEDOWN)
			if ev.Delta > 0 {
				code = SB_LINEUP
			}
			steps := max(1, absInt(ev.Delta)/WHEEL_DELTA)
			for i := 0; i < steps; i++ {
				procPostMessageW.Call(target, WM_VSCROLL, code, 0)
			}
			diag.record(target, "scroll:vscroll")
		case "wheel":
			procPostMessageW.Call(target, WM_MOUSEWHEEL, wParam, lp)
			diag.record(target, "scroll:wheel")
		default: // "auto"
			procPostMessageW.Call(target, WM_MOUSEWHEEL, wParam, lp)
			if !isBrowserClass(getClassName(target)) {
				code := uintptr(SB_LINEDOWN)
				if ev.Delta > 0 {
					code = SB_LINEUP
				}
				procPostMessageW.Call(target, WM_VSCROLL, code, 0)
			}
			diag.record(target, "scroll:auto")
		}

	case "hscroll":
		if ev.Delta == 0 {
			return
		}
		wParam := uintptr(uint32(uint16(int16(ev.Delta))) << 16)
		procPostMessageW.Call(target, WM_MOUSEHWHEEL, wParam, makeLParam(screenX, screenY))
		code := uintptr(SB_LINERIGHT)
		if ev.Delta > 0 {
			code = SB_LINELEFT
		}
		procPostMessageW.Call(target, WM_HSCROLL, code, 0)
		diag.record(target, "hscroll")

	case "click":
		if ev.ClickMode == "activate" {
			prevFG, _, _ := procGetForegroundWindow.Call()
			procSetCursorPos.Call(uintptr(screenX), uintptr(screenY))
			procSetForegroundWindow.Call(hwnd)
			procMouseEvent.Call(MOUSEEVENTF_LEFTDOWN, 0, 0, 0, 0)
			procMouseEvent.Call(MOUSEEVENTF_LEFTUP, 0, 0, 0, 0)
			if prevFG != 0 && prevFG != hwnd {
				procSetForegroundWindow.Call(prevFG)
			}
			diag.record(hwnd, "click:activate")
			return
		}
		clientPt := pt
		procScreenToClient.Call(target, uintptr(unsafe.Pointer(&clientPt)))
		lp := makeLParam(clientPt.X, clientPt.Y)
		procPostMessageW.Call(target, WM_MOUSEMOVE, 0, lp)
		procPostMessageW.Call(target, WM_LBUTTONDOWN, MK_LBUTTON, lp)
		procPostMessageW.Call(target, WM_LBUTTONUP, 0, lp)
		diag.record(target, "click:post")

	case "rclick":
		clientPt := pt
		procScreenToClient.Call(target, uintptr(unsafe.Pointer(&clientPt)))
		lp := makeLParam(clientPt.X, clientPt.Y)
		procPostMessageW.Call(target, WM_MOUSEMOVE, 0, lp)
		procPostMessageW.Call(target, WM_RBUTTONDOWN, MK_RBUTTON, lp)
		procPostMessageW.Call(target, WM_RBUTTONUP, 0, lp)
		diag.record(target, "rclick:post")
	}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

type safeWS struct {
	conn *websocket.Conn
	mu   sync.Mutex
}

func (s *safeWS) writeJSON(v any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn.WriteJSON(v)
}

func (s *safeWS) writeBinary(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn.WriteMessage(websocket.BinaryMessage, data)
}

type pendingFrame struct {
	meta  FrameMeta
	frame []byte
}

func handleWindows(w http.ResponseWriter, r *http.Request) {
	if !authorized(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(enumWindowsList(0))
}

func handleWS(w http.ResponseWriter, r *http.Request) {
	if !authorized(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	hwndVal, err := strconv.ParseUint(r.URL.Query().Get("hwnd"), 10, 64)
	if err != nil || hwndVal == 0 {
		http.Error(w, "invalid hwnd", http.StatusBadRequest)
		return
	}
	scale, err := strconv.ParseFloat(r.URL.Query().Get("scale"), 64)
	if err != nil || scale <= 0.1 || scale > 1.0 {
		scale = 0.65
	}
	quality, err := strconv.Atoi(r.URL.Query().Get("q"))
	if err != nil || quality < 25 || quality > 95 {
		quality = 62
	}

	hwnd := uintptr(hwndVal)
	var pid uint32
	procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	ws := &safeWS{conn: conn}
	defer conn.Close()

	diag := &diagState{}
	var hwndMu sync.RWMutex
	getHWND := func() uintptr {
		hwndMu.RLock()
		defer hwndMu.RUnlock()
		return hwnd
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			_, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var ev InputEvent
			if err := json.Unmarshal(msg, &ev); err == nil {
				injectInput(getHWND(), ev, diag)
			}
		}
	}()

	// 1-slot sender with backpressure drop so slow Wi-Fi never builds frame lag.
	sendCh := make(chan pendingFrame, 1)
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		for pf := range sendCh {
			if err := ws.writeJSON(pf.meta); err != nil {
				return
			}
			if err := ws.writeBinary(pf.frame); err != nil {
				return
			}
		}
	}()
	defer func() {
		close(sendCh)
		<-writerDone
	}()

	capBuf := newCaptureBuffer()
	defer capBuf.close()

	var lastHash uint64
	ticker := time.NewTicker(66 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-done:
			return
		case <-writerDone:
			return
		case <-ticker.C:
			cur := getHWND()
			if ok, _, _ := procIsWindow.Call(cur); ok == 0 && pid != 0 {
				if matches := enumWindowsList(pid); len(matches) > 0 {
					hwndMu.Lock()
					hwnd = matches[0].HWND
					cur = hwnd
					hwndMu.Unlock()
				}
			}

			t0 := time.Now()
			frame, outW, outH, err := capBuf.captureJPEG(cur, scale, quality)
			if err != nil {
				continue
			}

			h := fnv.New64a()
			_, _ = h.Write(frame)
			sum := h.Sum64()
			if sum == lastHash {
				continue
			}
			lastHash = sum

			targetHWND, targetClass, lastAction, dropped := diag.snapshot()
			pf := pendingFrame{
				meta: FrameMeta{
					Type:        "meta",
					Width:       outW,
					Height:      outH,
					Ms:          time.Since(t0).Milliseconds(),
					HWND:        uint64(cur),
					TargetHWND:  targetHWND,
					TargetClass: targetClass,
					LastAction:  lastAction,
					Dropped:     dropped,
				},
				frame: frame,
			}

			select {
			case sendCh <- pf:
			default:
				// Replace queued stale frame and count the drop.
				select {
				case <-sendCh:
				default:
				}
				diag.incDropped()
				select {
				case sendCh <- pf:
				default:
				}
			}
		}
	}
}

func main() {
	procSetProcessDpiAwarenessContext.Call(^uintptr(3))
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(indexHTML)
	})
	http.HandleFunc("/windows", handleWindows)
	http.HandleFunc("/ws", handleWS)

	addr := ":8080"
	srv := &http.Server{Addr: addr}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigCh
		log.Println("Shutting down WinPhone v3...")
		_ = srv.Close()
	}()

	log.Printf("WinPhone v3 listening on http://0.0.0.0%s", addr)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
