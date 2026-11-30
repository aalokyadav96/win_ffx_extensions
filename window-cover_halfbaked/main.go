package main

import (
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	lensWidth  = 320
	lensHeight = 220
	timerID    = 1
	frameMs    = 16

	wsPopup      = 0x80000000
	wsExTopmost  = 0x00000008
	wsExToolwind = 0x00000080

	swpNoActivate  = 0x0010
	swpShowWindow  = 0x0040
	swpNoOwnerZOrd = 0x0200

	wmDestroy = 0x0002
	wmPaint   = 0x000F
	wmTimer   = 0x0113
	wmKeyDown = 0x0100
	vkEscape  = 0x1B

	csHRedraw = 0x0002
	csVRedraw = 0x0001

	srccopy   = 0x00CC0020
	dstinvert = 0x00550009
	idcArrow  = 32512

	// Requires Windows 10 version 2004 (build 19041) or newer.
	wdaExcludeFromCapture = 0x00000011

	// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 == (DPI_AWARENESS_CONTEXT)-4
	dpiAwarenessContextPerMonitorAwareV2 = ^uintptr(3)
)

type point struct {
	X int32
	Y int32
}

type rect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type wndClassExW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     windows.Handle
	HIcon         windows.Handle
	HCursor       windows.Handle
	HBrBackground windows.Handle
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       windows.Handle
}

type msg struct {
	Hwnd     windows.Handle
	Message  uint32
	WParam   uintptr
	LParam   uintptr
	Time     uint32
	Pt       point
	LPrivate uint32
}

type paintStruct struct {
	Hdc         windows.Handle
	FErase      int32
	RcPaint     rect
	FRestore    int32
	FIncUpdate  int32
	RgbReserved [32]byte
}

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procRegisterClassExW      = user32.NewProc("RegisterClassExW")
	procCreateWindowExW       = user32.NewProc("CreateWindowExW")
	procDefWindowProcW        = user32.NewProc("DefWindowProcW")
	procGetMessageW           = user32.NewProc("GetMessageW")
	procTranslateMessage      = user32.NewProc("TranslateMessage")
	procDispatchMessageW      = user32.NewProc("DispatchMessageW")
	procPostQuitMessage       = user32.NewProc("PostQuitMessage")
	procLoadCursorW           = user32.NewProc("LoadCursorW")
	procGetDC                 = user32.NewProc("GetDC")
	procReleaseDC             = user32.NewProc("ReleaseDC")
	procBeginPaint            = user32.NewProc("BeginPaint")
	procEndPaint              = user32.NewProc("EndPaint")
	procGetCursorPos          = user32.NewProc("GetCursorPos")
	procSetWindowPos          = user32.NewProc("SetWindowPos")
	procSetTimer              = user32.NewProc("SetTimer")
	procKillTimer             = user32.NewProc("KillTimer")
	procInvalidateRect        = user32.NewProc("InvalidateRect")
	procSetWindowDisplayAffin = user32.NewProc("SetWindowDisplayAffinity")
	procSetProcessDpiAwareCtx = user32.NewProc("SetProcessDpiAwarenessContext")
	procSetThreadDpiAwareCtx  = user32.NewProc("SetThreadDpiAwarenessContext")

	procCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject           = gdi32.NewProc("SelectObject")
	procDeleteObject           = gdi32.NewProc("DeleteObject")
	procDeleteDC               = gdi32.NewProc("DeleteDC")
	procBitBlt                 = gdi32.NewProc("BitBlt")

	procGetModuleHandleW = kernel32.NewProc("GetModuleHandleW")
)

func init() {
	runtime.LockOSThread()
}

func enablePerMonitorDPI() {
	if procSetProcessDpiAwareCtx.Find() == nil {
		procSetProcessDpiAwareCtx.Call(dpiAwarenessContextPerMonitorAwareV2)
	}
	if procSetThreadDpiAwareCtx.Find() == nil {
		procSetThreadDpiAwareCtx.Call(dpiAwarenessContextPerMonitorAwareV2)
	}
}

func followCursor(hwnd windows.Handle) {
	var pt point
	ret, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	if ret == 0 {
		return
	}

	x := pt.X - lensWidth/2
	y := pt.Y - lensHeight/2

	procSetWindowPos.Call(
		uintptr(hwnd),
		^uintptr(0), // HWND_TOPMOST
		uintptr(x),
		uintptr(y),
		uintptr(lensWidth),
		uintptr(lensHeight),
		uintptr(swpNoActivate|swpNoOwnerZOrd),
	)

	procInvalidateRect.Call(uintptr(hwnd), 0, 0)
}

func renderLens(hdcDest windows.Handle) {
	var pt point
	if ret, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); ret == 0 {
		return
	}

	srcX := pt.X - lensWidth/2
	srcY := pt.Y - lensHeight/2

	hdcScreen, _, _ := procGetDC.Call(0)
	if hdcScreen == 0 {
		return
	}
	defer procReleaseDC.Call(0, hdcScreen)

	hdcMem, _, _ := procCreateCompatibleDC.Call(hdcScreen)
	if hdcMem == 0 {
		return
	}
	defer procDeleteDC.Call(hdcMem)

	hbmMem, _, _ := procCreateCompatibleBitmap.Call(hdcScreen, uintptr(lensWidth), uintptr(lensHeight))
	if hbmMem == 0 {
		return
	}
	defer procDeleteObject.Call(hbmMem)

	oldObj, _, _ := procSelectObject.Call(hdcMem, hbmMem)
	if oldObj != 0 {
		defer procSelectObject.Call(hdcMem, oldObj)
	}

	// Capture screen pixels underneath; the lens excludes itself via WDA_EXCLUDEFROMCAPTURE.
	procBitBlt.Call(
		hdcMem,
		0, 0,
		uintptr(lensWidth), uintptr(lensHeight),
		hdcScreen,
		uintptr(srcX), uintptr(srcY),
		uintptr(srccopy),
	)

	// Invert colors in the offscreen bitmap.
	procBitBlt.Call(
		hdcMem,
		0, 0,
		uintptr(lensWidth), uintptr(lensHeight),
		hdcMem,
		0, 0,
		uintptr(dstinvert),
	)

	// Copy transformed frame into the lens window.
	procBitBlt.Call(
		uintptr(hdcDest),
		0, 0,
		uintptr(lensWidth), uintptr(lensHeight),
		hdcMem,
		0, 0,
		uintptr(srccopy),
	)
}

func wndProc(hwnd windows.Handle, uMsg uint32, wParam uintptr, lParam uintptr) uintptr {
	switch uMsg {
	case wmTimer:
		if wParam == timerID {
			followCursor(hwnd)
		}
		return 0

	case wmPaint:
		var ps paintStruct
		hdc, _, _ := procBeginPaint.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&ps)))
		if hdc != 0 {
			renderLens(windows.Handle(hdc))
			procEndPaint.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&ps)))
		}
		return 0

	case wmKeyDown:
		if wParam == vkEscape {
			procKillTimer.Call(uintptr(hwnd), timerID)
			procPostQuitMessage.Call(0)
		}
		return 0

	case wmDestroy:
		procKillTimer.Call(uintptr(hwnd), timerID)
		procPostQuitMessage.Call(0)
		return 0
	}

	ret, _, _ := procDefWindowProcW.Call(uintptr(hwnd), uintptr(uMsg), wParam, lParam)
	return ret
}

func main() {
	enablePerMonitorDPI()

	hInst, _, _ := procGetModuleHandleW.Call(0)
	className, err := windows.UTF16PtrFromString("PureGoWin32LensClass")
	if err != nil {
		panic(err)
	}
	windowTitle, err := windows.UTF16PtrFromString("Pure Go Win32 Lens")
	if err != nil {
		panic(err)
	}

	cursor, _, _ := procLoadCursorW.Call(0, uintptr(idcArrow))

	wc := wndClassExW{
		Style:         csHRedraw | csVRedraw,
		LpfnWndProc:   windows.NewCallback(wndProc),
		HInstance:     windows.Handle(hInst),
		HCursor:       windows.Handle(cursor),
		LpszClassName: className,
	}
	wc.CbSize = uint32(unsafe.Sizeof(wc))

	atom, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	if atom == 0 {
		panic(fmt.Errorf("RegisterClassExW failed: %w", err))
	}

	exStyle := uintptr(wsExTopmost | wsExToolwind)
	style := uintptr(wsPopup)

	hwndVal, _, err := procCreateWindowExW.Call(
		exStyle,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(windowTitle)),
		style,
		0, 0,
		uintptr(lensWidth), uintptr(lensHeight),
		0, 0,
		hInst,
		0,
	)
	if hwndVal == 0 {
		panic(fmt.Errorf("CreateWindowExW failed: %w", err))
	}
	hwnd := windows.Handle(hwndVal)

	ok, _, err := procSetWindowDisplayAffin.Call(uintptr(hwnd), uintptr(wdaExcludeFromCapture))
	if ok == 0 {
		panic(fmt.Errorf("SetWindowDisplayAffinity(WDA_EXCLUDEFROMCAPTURE) failed: %w", err))
	}

	procSetWindowPos.Call(
		uintptr(hwnd),
		^uintptr(0), // HWND_TOPMOST
		0, 0,
		uintptr(lensWidth), uintptr(lensHeight),
		uintptr(swpShowWindow|swpNoActivate),
	)

	procSetTimer.Call(uintptr(hwnd), timerID, uintptr(frameMs), 0)

	var m msg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}
