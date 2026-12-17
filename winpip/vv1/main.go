package main

import (
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	dwmapi   = windows.NewLazySystemDLL("dwmapi.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")

	// User32 procedures
	procRegisterClassExW      = user32.NewProc("RegisterClassExW")
	procCreateWindowExW       = user32.NewProc("CreateWindowExW")
	procDefWindowProcW        = user32.NewProc("DefWindowProcW")
	procGetMessageW           = user32.NewProc("GetMessageW")
	procTranslateMessage      = user32.NewProc("TranslateMessage")
	procDispatchMessageW      = user32.NewProc("DispatchMessageW")
	procPostQuitMessage       = user32.NewProc("PostQuitMessage")
	procShowWindow            = user32.NewProc("ShowWindow")
	procUpdateWindow          = user32.NewProc("UpdateWindow")
	procDestroyWindow         = user32.NewProc("DestroyWindow")
	procSetWindowPos          = user32.NewProc("SetWindowPos")
	procGetSystemMetrics      = user32.NewProc("GetSystemMetrics")
	procWindowFromPoint       = user32.NewProc("WindowFromPoint")
	procGetAncestor           = user32.NewProc("GetAncestor")
	procScreenToClient        = user32.NewProc("ScreenToClient")
	procGetCursorPos          = user32.NewProc("GetCursorPos")
	procSetCapture            = user32.NewProc("SetCapture")
	procReleaseCapture        = user32.NewProc("ReleaseCapture")
	procInvalidateRect        = user32.NewProc("InvalidateRect")
	procBeginPaint            = user32.NewProc("BeginPaint")
	procEndPaint              = user32.NewProc("EndPaint")
	procFillRect              = user32.NewProc("FillRect")
	procFrameRect             = user32.NewProc("FrameRect")
	procRegisterHotKey        = user32.NewProc("RegisterHotKey")
	procSetLayeredWindowAttrs = user32.NewProc("SetLayeredWindowAttributes")
	procLoadCursorW           = user32.NewProc("LoadCursorW")
	// procGetClientRect         = user32.NewProc("GetClientRect")

	// GDI32 procedures
	procCreateSolidBrush = gdi32.NewProc("CreateSolidBrush")
	procDeleteObject     = gdi32.NewProc("DeleteObject")

	// DWM procedures
	procDwmRegisterThumbnail         = dwmapi.NewProc("DwmRegisterThumbnail")
	procDwmUnregisterThumbnail       = dwmapi.NewProc("DwmUnregisterThumbnail")
	procDwmUpdateThumbnailProperties = dwmapi.NewProc("DwmUpdateThumbnailProperties")

	// Kernel32
	procGetModuleHandleW = kernel32.NewProc("GetModuleHandleW")
)

const (
	WS_POPUP         = 0x80000000
	WS_VISIBLE       = 0x10000000
	WS_EX_TOPMOST    = 0x00000008
	WS_EX_TOOLWINDOW = 0x00000080
	WS_EX_LAYERED    = 0x00080000

	WM_DESTROY       = 0x0002
	WM_PAINT         = 0x000F
	WM_CLOSE         = 0x0010
	WM_HOTKEY        = 0x0312
	WM_LBUTTONDOWN   = 0x0201
	WM_LBUTTONUP     = 0x0202
	WM_MOUSEMOVE     = 0x0200
	WM_RBUTTONUP     = 0x0205
	WM_NCHITTEST     = 0x0084
	HTCAPTION        = 2
	GA_ROOT          = 2
	SM_CXSCREEN      = 0
	SM_CYSCREEN      = 1
	SWP_NOZORDER     = 0x0004
	SWP_NOACTIVATE   = 0x0010
	LWA_ALPHA        = 0x00000002
	IDC_CROSS        = 32515
	IDC_ARROW        = 32512
	MOD_CONTROL      = 0x0002
	MOD_SHIFT        = 0x0004
	VK_C             = 0x43
	HOTKEY_NEW_CLONE = 1

	DWM_TNP_RECTDESTINATION = 0x00000001
	DWM_TNP_RECTSOURCE      = 0x00000002
	DWM_TNP_OPACITY         = 0x00000004
	DWM_TNP_VISIBLE         = 0x00000008
)

type POINT struct{ X, Y int32 }
type RECT struct{ Left, Top, Right, Bottom int32 }
type SIZE struct{ CX, CY int32 }

type WNDCLASSEXW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     windows.Handle
	HIcon         windows.Handle
	HCursor       windows.Handle
	HbrBackground windows.Handle
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       windows.Handle
}

type MSG struct {
	HWnd    windows.HWND
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      POINT
}

type PAINTSTRUCT struct {
	HDC         windows.Handle
	FErase      int32
	RcPaint     RECT
	FRestore    int32
	FIncUpdate  int32
	RgbReserved [32]byte
}

type DWM_THUMBNAIL_PROPERTIES struct {
	DwFlags               uint32
	RcDestination         RECT
	RcSource              RECT
	Opacity               byte
	FVisible              int32
	FSourceClientAreaOnly int32
}

// PiPItem represents a single floating cropped clone
type PiPItem struct {
	HWND      windows.HWND
	Thumb     windows.Handle
	SrcHWND   windows.HWND
	SrcRect   RECT
	Width     int32
	Height    int32
	PinnedPos bool // True if user manually dragged it out of the toast stack
}

// StackManager handles toast-style vertical stacking of PiP windows
type StackManager struct {
	mu    sync.Mutex
	items []*PiPItem
}

var manager = &StackManager{}

func (sm *StackManager) Add(item *PiPItem) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	sm.items = append(sm.items, item)
	sm.reflowLocked()
}

func (sm *StackManager) Remove(hwnd windows.HWND) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	for i, it := range sm.items {
		if it.HWND == hwnd {
			if it.Thumb != 0 {
				procDwmUnregisterThumbnail.Call(uintptr(it.Thumb))
			}
			sm.items = append(sm.items[:i], sm.items[i+1:]...)
			break
		}
	}
	sm.reflowLocked()
}

func (sm *StackManager) MarkPinned(hwnd windows.HWND) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	for _, it := range sm.items {
		if it.HWND == hwnd {
			it.PinnedPos = true
			break
		}
	}
}

// reflowLocked stacks unpinned PiP windows from bottom-right upwards like toast notifications
func (sm *StackManager) reflowLocked() {
	screenW, _, _ := procGetSystemMetrics.Call(SM_CXSCREEN)
	screenH, _, _ := procGetSystemMetrics.Call(SM_CYSCREEN)

	const (
		marginRight  int32 = 20
		marginBottom int32 = 54 // Leave room for taskbar
		gap          int32 = 12
	)

	currentY := int32(screenH) - marginBottom

	for _, it := range sm.items {
		if it.PinnedPos {
			continue
		}
		x := int32(screenW) - marginRight - it.Width
		y := currentY - it.Height
		if y < 20 {
			y = 20
		}

		procSetWindowPos.Call(
			uintptr(it.HWND),
			0,
			uintptr(x),
			uintptr(y),
			uintptr(it.Width),
			uintptr(it.Height),
			SWP_NOZORDER|SWP_NOACTIVATE,
		)
		currentY = y - gap
	}
}

// Overlay selection state
var (
	overlayHWND windows.HWND
	isDragging  bool
	startPt     POINT
	currPt      POINT
	hInst       windows.Handle
)

func main() {
	// Win32 message loops require OS thread affinity
	runtime.LockOSThread()

	ret, _, _ := procGetModuleHandleW.Call(0)
	hInst = windows.Handle(ret)

	registerClasses()

	// Create hidden controller window to receive global hotkeys
	ctrlClass, _ := windows.UTF16PtrFromString("WinPiPController")
	ctrlTitle, _ := windows.UTF16PtrFromString("WinPiP")
	ctrlHWND, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(ctrlClass)),
		uintptr(unsafe.Pointer(ctrlTitle)),
		0, 0, 0, 0, 0, 0, 0,
		uintptr(hInst), 0,
	)

	// Register Global Hotkey: Ctrl + Shift + C to snip a new PiP region
	ok, _, _ := procRegisterHotKey.Call(
		ctrlHWND,
		HOTKEY_NEW_CLONE,
		MOD_CONTROL|MOD_SHIFT,
		VK_C,
	)
	if ok == 0 {
		fmt.Println("Warning: Could not register Ctrl+Shift+C hotkey.")
	} else {
		fmt.Println("WinPiP running! Press [Ctrl + Shift + C] to select a window region to clone.")
		fmt.Println("Drag any PiP window to detach it from the toast stack. Right-click a PiP window to close it.")
	}

	var msg MSG
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

func registerClasses() {
	crossCursor, _, _ := procLoadCursorW.Call(0, IDC_CROSS)
	arrowCursor, _, _ := procLoadCursorW.Call(0, IDC_ARROW)

	// 1. Controller Class
	ctrlName, _ := windows.UTF16PtrFromString("WinPiPController")
	wcCtrl := WNDCLASSEXW{
		CbSize:        uint32(unsafe.Sizeof(WNDCLASSEXW{})),
		LpfnWndProc:   syscall.NewCallback(controllerWndProc),
		HInstance:     hInst,
		LpszClassName: ctrlName,
	}
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wcCtrl)))

	// 2. Snipping Overlay Class
	ovName, _ := windows.UTF16PtrFromString("WinPiPOverlay")
	wcOv := WNDCLASSEXW{
		CbSize:        uint32(unsafe.Sizeof(WNDCLASSEXW{})),
		LpfnWndProc:   syscall.NewCallback(overlayWndProc),
		HInstance:     hInst,
		HCursor:       windows.Handle(crossCursor),
		LpszClassName: ovName,
	}
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wcOv)))

	// 3. Floating PiP Window Class
	pipName, _ := windows.UTF16PtrFromString("WinPiPClone")
	wcPip := WNDCLASSEXW{
		CbSize:        uint32(unsafe.Sizeof(WNDCLASSEXW{})),
		LpfnWndProc:   syscall.NewCallback(pipWndProc),
		HInstance:     hInst,
		HCursor:       windows.Handle(arrowCursor),
		LpszClassName: pipName,
	}
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wcPip)))
}

func controllerWndProc(hwnd windows.HWND, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case WM_HOTKEY:
		if wParam == HOTKEY_NEW_CLONE {
			launchSnipOverlay()
		}
		return 0
	case WM_DESTROY:
		procPostQuitMessage.Call(0)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(uintptr(hwnd), uintptr(msg), wParam, lParam)
	return ret
}

func launchSnipOverlay() {
	if overlayHWND != 0 {
		return
	}
	screenW, _, _ := procGetSystemMetrics.Call(SM_CXSCREEN)
	screenH, _, _ := procGetSystemMetrics.Call(SM_CYSCREEN)

	ovName, _ := windows.UTF16PtrFromString("WinPiPOverlay")
	h, _, _ := procCreateWindowExW.Call(
		WS_EX_TOPMOST|WS_EX_TOOLWINDOW|WS_EX_LAYERED,
		uintptr(unsafe.Pointer(ovName)),
		0,
		WS_POPUP|WS_VISIBLE,
		0, 0, screenW, screenH,
		0, 0, uintptr(hInst), 0,
	)
	overlayHWND = windows.HWND(h)
	// Dim screen to ~25% opacity for selection
	procSetLayeredWindowAttrs.Call(h, 0, 70, LWA_ALPHA)
	procShowWindow.Call(h, 5)
	procUpdateWindow.Call(h)
}

func overlayWndProc(hwnd windows.HWND, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case WM_LBUTTONDOWN:
		isDragging = true
		procGetCursorPos.Call(uintptr(unsafe.Pointer(&startPt)))
		currPt = startPt
		procSetCapture.Call(uintptr(hwnd))
		return 0

	case WM_MOUSEMOVE:
		if isDragging {
			procGetCursorPos.Call(uintptr(unsafe.Pointer(&currPt)))
			procInvalidateRect.Call(uintptr(hwnd), 0, 1)
		}
		return 0

	case WM_LBUTTONUP:
		if isDragging {
			isDragging = false
			procReleaseCapture.Call()
			procDestroyWindow.Call(uintptr(hwnd))
			overlayHWND = 0
			createPiPFromSelection(startPt, currPt)
		}
		return 0

	case WM_RBUTTONUP:
		// Cancel selection
		isDragging = false
		procReleaseCapture.Call()
		procDestroyWindow.Call(uintptr(hwnd))
		overlayHWND = 0
		return 0

	case WM_PAINT:
		var ps PAINTSTRUCT
		hdc, _, _ := procBeginPaint.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&ps)))

		// Dark background
		bgBrush, _, _ := procCreateSolidBrush.Call(0x00111111)
		procFillRect.Call(hdc, uintptr(unsafe.Pointer(&ps.RcPaint)), bgBrush)
		procDeleteObject.Call(bgBrush)

		if isDragging {
			sel := normalizeRect(startPt, currPt)
			highlightBrush, _, _ := procCreateSolidBrush.Call(0x00FFFFFF)
			borderBrush, _, _ := procCreateSolidBrush.Call(0x0000D4FF) // Cyan border
			procFillRect.Call(hdc, uintptr(unsafe.Pointer(&sel)), highlightBrush)
			procFrameRect.Call(hdc, uintptr(unsafe.Pointer(&sel)), borderBrush)
			procDeleteObject.Call(highlightBrush)
			procDeleteObject.Call(borderBrush)
		}

		procEndPaint.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&ps)))
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(uintptr(hwnd), uintptr(msg), wParam, lParam)
	return ret
}

func createPiPFromSelection(p1, p2 POINT) {
	sel := normalizeRect(p1, p2)
	w := sel.Right - sel.Left
	h := sel.Bottom - sel.Top
	if w < 20 || h < 20 {
		return
	}

	// Find the target window underneath the center of the selected region
	center := POINT{
		X: sel.Left + w/2,
		Y: sel.Top + h/2,
	}
	// Pack POINT into uint64 for WindowFromPoint ABI on x64
	ptArg := uintptr(uint32(center.X)) | (uintptr(uint32(center.Y)) << 32)
	childHWND, _, _ := procWindowFromPoint.Call(ptArg)
	if childHWND == 0 {
		return
	}
	rootHWND, _, _ := procGetAncestor.Call(childHWND, GA_ROOT)
	if rootHWND == 0 {
		rootHWND = childHWND
	}

	// Convert screen coordinates to target window's client coordinates
	topLeft := POINT{X: sel.Left, Y: sel.Top}
	bottomRight := POINT{X: sel.Right, Y: sel.Bottom}
	procScreenToClient.Call(rootHWND, uintptr(unsafe.Pointer(&topLeft)))
	procScreenToClient.Call(rootHWND, uintptr(unsafe.Pointer(&bottomRight)))

	srcRect := RECT{
		Left:   topLeft.X,
		Top:    topLeft.Y,
		Right:  bottomRight.X,
		Bottom: bottomRight.Y,
	}

	// Create the floating PiP host window
	pipName, _ := windows.UTF16PtrFromString("WinPiPClone")
	pipHWND, _, _ := procCreateWindowExW.Call(
		WS_EX_TOPMOST|WS_EX_TOOLWINDOW,
		uintptr(unsafe.Pointer(pipName)),
		0,
		WS_POPUP|WS_VISIBLE,
		0, 0, uintptr(w), uintptr(h),
		0, 0, uintptr(hInst), 0,
	)
	if pipHWND == 0 {
		return
	}

	// Register live DWM thumbnail
	var thumb windows.Handle
	hr, _, _ := procDwmRegisterThumbnail.Call(
		pipHWND,
		rootHWND,
		uintptr(unsafe.Pointer(&thumb)),
	)
	if hr != 0 || thumb == 0 {
		procDestroyWindow.Call(pipHWND)
		return
	}

	props := DWM_THUMBNAIL_PROPERTIES{
		DwFlags:               DWM_TNP_RECTDESTINATION | DWM_TNP_RECTSOURCE | DWM_TNP_OPACITY | DWM_TNP_VISIBLE,
		RcDestination:         RECT{Left: 0, Top: 0, Right: w, Bottom: h},
		RcSource:              srcRect,
		Opacity:               255,
		FVisible:              1,
		FSourceClientAreaOnly: 1,
	}
	procDwmUpdateThumbnailProperties.Call(uintptr(thumb), uintptr(unsafe.Pointer(&props)))

	item := &PiPItem{
		HWND:    windows.HWND(pipHWND),
		Thumb:   thumb,
		SrcHWND: windows.HWND(rootHWND),
		SrcRect: srcRect,
		Width:   w,
		Height:  h,
	}
	manager.Add(item)
}

func pipWndProc(hwnd windows.HWND, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case WM_NCHITTEST:
		// Allow dragging anywhere on the PiP window; mark it as manually positioned
		manager.MarkPinned(hwnd)
		return HTCAPTION

	case WM_RBUTTONUP:
		// Right-click closes this PiP clone and reflows the toast stack
		manager.Remove(hwnd)
		procDestroyWindow.Call(uintptr(hwnd))
		return 0

	case WM_CLOSE, WM_DESTROY:
		manager.Remove(hwnd)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(uintptr(hwnd), uintptr(msg), wParam, lParam)
	return ret
}

func normalizeRect(p1, p2 POINT) RECT {
	r := RECT{Left: p1.X, Top: p1.Y, Right: p2.X, Bottom: p2.Y}
	if r.Left > r.Right {
		r.Left, r.Right = r.Right, r.Left
	}
	if r.Top > r.Bottom {
		r.Top, r.Bottom = r.Bottom, r.Top
	}
	return r
}
