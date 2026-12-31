package main

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"log"
	"net/http"
	"strconv"
	"syscall"
	"time"
	"unsafe"

	"github.com/gorilla/websocket"
)

//go:embed index.html
var indexHTML []byte

var (
	user32 = syscall.NewLazyDLL("user32.dll")
	gdi32  = syscall.NewLazyDLL("gdi32.dll")

	procSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	procEnumWindows                   = user32.NewProc("EnumWindows")
	procIsWindowVisible               = user32.NewProc("IsWindowVisible")
	procIsIconic                      = user32.NewProc("IsIconic")
	procGetWindowTextLengthW          = user32.NewProc("GetWindowTextLengthW")
	procGetWindowTextW                = user32.NewProc("GetWindowTextW")
	procGetWindowRect                 = user32.NewProc("GetWindowRect")
	procPrintWindow                   = user32.NewProc("PrintWindow")
	procGetDC                         = user32.NewProc("GetDC")
	procReleaseDC                     = user32.NewProc("ReleaseDC")
	procPostMessageW                  = user32.NewProc("PostMessageW")
	procScreenToClient                = user32.NewProc("ScreenToClient")

	procCreateCompatibleDC = gdi32.NewProc("CreateCompatibleDC")
	procDeleteDC           = gdi32.NewProc("DeleteDC")
	procCreateDIBSection   = gdi32.NewProc("CreateDIBSection")
	procSelectObject       = gdi32.NewProc("SelectObject")
	procDeleteObject       = gdi32.NewProc("DeleteObject")
)

const (
	PW_RENDERFULLCONTENT = 0x00000002
	BI_RGB               = 0
	DIB_RGB_COLORS       = 0

	WM_LBUTTONDOWN = 0x0201
	WM_LBUTTONUP   = 0x0202
	WM_MOUSEWHEEL  = 0x020A
	MK_LBUTTON     = 0x0001
	WHEEL_DELTA    = 120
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
	HWND   uintptr `json:"hwnd"`
	Title  string  `json:"title"`
	Width  int32   `json:"width"`
	Height int32   `json:"height"`
}

type InputEvent struct {
	Type  string  `json:"type"`            // "click" or "scroll"
	X     float64 `json:"x"`               // normalized 0..1
	Y     float64 `json:"y"`               // normalized 0..1
	Delta int     `json:"delta,omitempty"` // positive = up, negative = down
}

var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool { return true },
}

func makeLParam(x, y int32) uintptr {
	return uintptr(uint32(uint16(x)) | (uint32(uint16(y)) << 16))
}

func enumVisibleWindows() []WindowInfo {
	var list []WindowInfo

	cb := syscall.NewCallback(func(hwnd uintptr, lparam uintptr) uintptr {
		vis, _, _ := procIsWindowVisible.Call(hwnd)
		if vis == 0 {
			return 1
		}
		// Skip minimized windows (PrintWindow freezes/blanks on minimized windows)
		iconic, _, _ := procIsIconic.Call(hwnd)
		if iconic != 0 {
			return 1
		}

		length, _, _ := procGetWindowTextLengthW.Call(hwnd)
		if length == 0 {
			return 1
		}

		buf := make([]uint16, length+1)
		procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(length+1))
		title := syscall.UTF16ToString(buf)

		var r RECT
		procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
		w, h := r.Right-r.Left, r.Bottom-r.Top
		if w <= 50 || h <= 50 {
			return 1
		}

		list = append(list, WindowInfo{
			HWND:   hwnd,
			Title:  title,
			Width:  w,
			Height: h,
		})
		return 1
	})

	procEnumWindows.Call(cb, 0)
	return list
}

func captureWindowJPEG(hwnd uintptr, jpegQuality int) ([]byte, error) {
	var r RECT
	ret, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	if ret == 0 {
		return nil, fmt.Errorf("GetWindowRect failed")
	}
	w, h := int(r.Right-r.Left), int(r.Bottom-r.Top)
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("invalid window dimensions: %dx%d", w, h)
	}

	screenDC, _, _ := procGetDC.Call(0)
	defer procReleaseDC.Call(0, screenDC)

	memDC, _, _ := procCreateCompatibleDC.Call(screenDC)
	defer procDeleteDC.Call(memDC)

	// Negative height creates a top-down DIB so pixels start at top-left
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
		memDC,
		uintptr(unsafe.Pointer(&bi)),
		DIB_RGB_COLORS,
		uintptr(unsafe.Pointer(&bits)),
		0,
		0,
	)
	if hBitmap == 0 {
		return nil, fmt.Errorf("CreateDIBSection failed")
	}
	defer procDeleteObject.Call(hBitmap)

	oldObj, _, _ := procSelectObject.Call(memDC, hBitmap)
	defer procSelectObject.Call(memDC, oldObj)

	ok, _, _ := procPrintWindow.Call(hwnd, memDC, PW_RENDERFULLCONTENT)
	if ok == 0 {
		// Fallback without flag
		procPrintWindow.Call(hwnd, memDC, 0)
	}

	// Map DIBSection memory (BGRA) and convert to RGBA for image/jpeg
	size := w * h * 4
	bgra := unsafe.Slice((*byte)(bits), size)
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < size; i += 4 {
		img.Pix[i+0] = bgra[i+2] // R
		img.Pix[i+1] = bgra[i+1] // G
		img.Pix[i+2] = bgra[i+0] // B
		img.Pix[i+3] = 255       // A
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: jpegQuality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func injectInput(hwnd uintptr, ev InputEvent) {
	var r RECT
	if ret, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r))); ret == 0 {
		return
	}
	w := float64(r.Right - r.Left)
	h := float64(r.Bottom - r.Top)

	screenX := r.Left + int32(ev.X*w)
	screenY := r.Top + int32(ev.Y*h)

	switch ev.Type {
	case "scroll":
		// WM_MOUSEWHEEL uses SCREEN coordinates in lParam
		delta := ev.Delta
		if delta == 0 {
			return
		}
		wParam := uintptr(uint32(uint16(int16(delta))) << 16)
		lParam := makeLParam(screenX, screenY)
		procPostMessageW.Call(hwnd, WM_MOUSEWHEEL, wParam, lParam)

	case "click":
		// WM_LBUTTONDOWN/UP use CLIENT coordinates in lParam
		pt := POINT{X: screenX, Y: screenY}
		procScreenToClient.Call(hwnd, uintptr(unsafe.Pointer(&pt)))
		lParam := makeLParam(pt.X, pt.Y)
		procPostMessageW.Call(hwnd, WM_LBUTTONDOWN, MK_LBUTTON, lParam)
		procPostMessageW.Call(hwnd, WM_LBUTTONUP, 0, lParam)
	}
}

func handleWindows(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(enumVisibleWindows())
}

func handleWS(w http.ResponseWriter, r *http.Request) {
	hwndStr := r.URL.Query().Get("hwnd")
	hwndVal, err := strconv.ParseUint(hwndStr, 10, 64)
	if err != nil || hwndVal == 0 {
		http.Error(w, "invalid hwnd", http.StatusBadRequest)
		return
	}
	hwnd := uintptr(hwndVal)

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	// Reader goroutine for touch/scroll/click input from phone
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
				injectInput(hwnd, ev)
			}
		}
	}()

	// Writer loop: capture & stream ~15 FPS
	ticker := time.NewTicker(66 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			frame, err := captureWindowJPEG(hwnd, 65)
			if err != nil {
				continue
			}
			if err := conn.WriteMessage(websocket.BinaryMessage, frame); err != nil {
				return
			}
		}
	}
}

func main() {
	// Per-Monitor DPI Aware V2 (-4) so GetWindowRect and PrintWindow match physical pixels
	procSetProcessDpiAwarenessContext.Call(^uintptr(3))

	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(indexHTML)
	})
	http.HandleFunc("/windows", handleWindows)
	http.HandleFunc("/ws", handleWS)

	addr := ":8080"
	log.Printf("Serving on http://0.0.0.0%s", addr)
	log.Fatal(http.ListenAndServe(addr, nil))
}
