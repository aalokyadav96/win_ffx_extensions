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
	procGetWindowRect         = user32.NewProc("GetWindowRect")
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
	procGetKeyState           = user32.NewProc("GetKeyState")
	procMoveToEx              = gdi32.NewProc("MoveToEx")
	procLineTo                = gdi32.NewProc("LineTo")
	procCreatePen             = gdi32.NewProc("CreatePen")
	procSelectObject          = gdi32.NewProc("SelectObject")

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

	WM_DESTROY      = 0x0002
	WM_SIZE         = 0x0005
	WM_PAINT        = 0x000F
	WM_CLOSE        = 0x0010
	WM_HOTKEY       = 0x0312
	WM_LBUTTONDOWN  = 0x0201
	WM_LBUTTONUP    = 0x0202
	WM_MOUSEMOVE    = 0x0200
	WM_RBUTTONUP    = 0x0205
	WM_MBUTTONDOWN  = 0x0207
	WM_MBUTTONUP    = 0x0208
	WM_MOUSEWHEEL   = 0x020A
	WM_EXITSIZEMOVE = 0x0232
	VK_MENU         = 0x12 // Alt key

	GA_ROOT          = 2
	SM_CXSCREEN      = 0
	SM_CYSCREEN      = 1
	SWP_NOZORDER     = 0x0004
	SWP_NOACTIVATE   = 0x0010
	LWA_ALPHA        = 0x00000002
	IDC_CROSS        = 32515
	IDC_ARROW        = 32512
	IDC_SIZENWSE     = 32642
	IDC_HAND         = 32649
	PS_SOLID         = 0
	MOD_CONTROL      = 0x0002
	MOD_SHIFT        = 0x0004
	VK_C             = 0x43
	HOTKEY_NEW_CLONE = 1

	closeBtnSize int32 = 22
	closeBtnPad  int32 = 6
	resizeGripPx int32 = 18
	minPiPWidth  int32 = 90
	minPiPHeight int32 = 50
	minCropSpan  int32 = 16

	DWM_TNP_RECTDESTINATION = 0x00000001
	DWM_TNP_RECTSOURCE      = 0x00000002
	DWM_TNP_OPACITY         = 0x00000004
	DWM_TNP_VISIBLE         = 0x00000008
)

type POINT struct{ X, Y int32 }
type RECT struct{ Left, Top, Right, Bottom int32 }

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

type dragMode int

const (
	dragNone dragMode = iota
	dragMove
	dragResize
	dragPan
)

// PiPItem represents a single floating cropped clone with zoom, pan, resize, and close state
type PiPItem struct {
	HWND      windows.HWND
	Thumb     windows.Handle
	SrcHWND   windows.HWND
	SrcRect   RECT
	Width     int32
	Height    int32
	PinnedPos bool

	mode        dragMode
	dragStartPt POINT
	origWinRect RECT
	origSrcRect RECT
	hoverClose  bool
}

func (it *PiPItem) closeButtonRect() RECT {
	right := it.Width - closeBtnPad
	left := right - closeBtnSize
	top := closeBtnPad
	bottom := top + closeBtnSize
	return RECT{Left: left, Top: top, Right: right, Bottom: bottom}
}

func (it *PiPItem) inCloseButton(x, y int32) bool {
	r := it.closeButtonRect()
	return x >= r.Left && x <= r.Right && y >= r.Top && y <= r.Bottom
}

func (it *PiPItem) inResizeGrip(x, y int32) bool {
	return x >= it.Width-resizeGripPx && y >= it.Height-resizeGripPx &&
		x <= it.Width && y <= it.Height
}

func (it *PiPItem) syncThumbnail() {
	if it.Thumb == 0 {
		return
	}
	props := DWM_THUMBNAIL_PROPERTIES{
		DwFlags:               DWM_TNP_RECTDESTINATION | DWM_TNP_RECTSOURCE | DWM_TNP_OPACITY | DWM_TNP_VISIBLE,
		RcDestination:         RECT{Left: 0, Top: 0, Right: it.Width, Bottom: it.Height},
		RcSource:              it.SrcRect,
		Opacity:               255,
		FVisible:              1,
		FSourceClientAreaOnly: 1,
	}
	procDwmUpdateThumbnailProperties.Call(uintptr(it.Thumb), uintptr(unsafe.Pointer(&props)))
}

func (it *PiPItem) zoomAt(clientX, clientY int32, wheelDelta int16) {
	srcW := it.SrcRect.Right - it.SrcRect.Left
	srcH := it.SrcRect.Bottom - it.SrcRect.Top
	if srcW <= 0 || srcH <= 0 || it.Width <= 0 || it.Height <= 0 {
		return
	}

	// Zoom in shrinks SrcRect (magnifies); zoom out expands SrcRect (scales out)
	factor := 0.88
	if wheelDelta < 0 {
		factor = 1.0 / 0.88
	}

	newW := int32(float64(srcW) * factor)
	newH := int32(float64(srcH) * factor)

	if newW < minCropSpan {
		newW = minCropSpan
	}
	if newH < minCropSpan {
		newH = minCropSpan
	}
	if newW > 4096 {
		newW = 4096
	}
	if newH > 4096 {
		newH = 4096
	}

	// Keep cursor anchor point stable inside the cropped region
	normX := float64(clientX) / float64(it.Width)
	normY := float64(clientY) / float64(it.Height)
	if normX < 0 {
		normX = 0
	} else if normX > 1 {
		normX = 1
	}
	if normY < 0 {
		normY = 0
	} else if normY > 1 {
		normY = 1
	}

	anchorSrcX := float64(it.SrcRect.Left) + normX*float64(srcW)
	anchorSrcY := float64(it.SrcRect.Top) + normY*float64(srcH)

	newLeft := int32(anchorSrcX - normX*float64(newW))
	newTop := int32(anchorSrcY - normY*float64(newH))

	it.SrcRect = RECT{
		Left:   newLeft,
		Top:    newTop,
		Right:  newLeft + newW,
		Bottom: newTop + newH,
	}
	it.syncThumbnail()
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

func (sm *StackManager) Get(hwnd windows.HWND) *PiPItem {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	for _, it := range sm.items {
		if it.HWND == hwnd {
			return it
		}
	}
	return nil
}

func (sm *StackManager) Remove(hwnd windows.HWND) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	for i, it := range sm.items {
		if it.HWND == hwnd {
			if it.Thumb != 0 {
				procDwmUnregisterThumbnail.Call(uintptr(it.Thumb))
				it.Thumb = 0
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

func (sm *StackManager) reflowLocked() {
	screenW, _, _ := procGetSystemMetrics.Call(SM_CXSCREEN)
	screenH, _, _ := procGetSystemMetrics.Call(SM_CYSCREEN)

	const (
		marginRight  int32 = 20
		marginBottom int32 = 54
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
	runtime.LockOSThread()

	ret, _, _ := procGetModuleHandleW.Call(0)
	hInst = windows.Handle(ret)

	registerClasses()

	ctrlClass, _ := windows.UTF16PtrFromString("WinPiPController")
	ctrlTitle, _ := windows.UTF16PtrFromString("WinPiP")
	ctrlHWND, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(ctrlClass)),
		uintptr(unsafe.Pointer(ctrlTitle)),
		0, 0, 0, 0, 0, 0, 0,
		uintptr(hInst), 0,
	)

	ok, _, _ := procRegisterHotKey.Call(
		ctrlHWND,
		HOTKEY_NEW_CLONE,
		MOD_CONTROL|MOD_SHIFT,
		VK_C,
	)
	if ok == 0 {
		fmt.Println("Warning: Could not register Ctrl+Shift+C hotkey.")
	} else {
		fmt.Println("WinPiP running! [Ctrl + Shift + C] to clone a window region.")
		fmt.Println("Controls: [×] button or Right-click to close | Bottom-right corner to resize | Scroll to zoom | Middle-drag or Alt+Left-drag to pan | Left-drag to move.")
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

	ctrlName, _ := windows.UTF16PtrFromString("WinPiPController")
	wcCtrl := WNDCLASSEXW{
		CbSize:        uint32(unsafe.Sizeof(WNDCLASSEXW{})),
		LpfnWndProc:   syscall.NewCallback(controllerWndProc),
		HInstance:     hInst,
		LpszClassName: ctrlName,
	}
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wcCtrl)))

	ovName, _ := windows.UTF16PtrFromString("WinPiPOverlay")
	wcOv := WNDCLASSEXW{
		CbSize:        uint32(unsafe.Sizeof(WNDCLASSEXW{})),
		LpfnWndProc:   syscall.NewCallback(overlayWndProc),
		HInstance:     hInst,
		HCursor:       windows.Handle(crossCursor),
		LpszClassName: ovName,
	}
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wcOv)))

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
		isDragging = false
		procReleaseCapture.Call()
		procDestroyWindow.Call(uintptr(hwnd))
		overlayHWND = 0
		return 0

	case WM_PAINT:
		var ps PAINTSTRUCT
		hdc, _, _ := procBeginPaint.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&ps)))

		bgBrush, _, _ := procCreateSolidBrush.Call(0x00111111)
		procFillRect.Call(hdc, uintptr(unsafe.Pointer(&ps.RcPaint)), bgBrush)
		procDeleteObject.Call(bgBrush)

		if isDragging {
			sel := normalizeRect(startPt, currPt)
			highlightBrush, _, _ := procCreateSolidBrush.Call(0x00FFFFFF)
			borderBrush, _, _ := procCreateSolidBrush.Call(0x0000D4FF)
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

	center := POINT{
		X: sel.Left + w/2,
		Y: sel.Top + h/2,
	}
	ptArg := uintptr(uint32(center.X)) | (uintptr(uint32(center.Y)) << 32)
	childHWND, _, _ := procWindowFromPoint.Call(ptArg)
	if childHWND == 0 {
		return
	}
	rootHWND, _, _ := procGetAncestor.Call(childHWND, GA_ROOT)
	if rootHWND == 0 {
		rootHWND = childHWND
	}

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

	pipName, _ := windows.UTF16PtrFromString("WinPiPClone")
	pipHWND, _, _ := procCreateWindowExW.Call(
		WS_EX_TOPMOST|WS_EX_TOOLWINDOW|WS_EX_LAYERED,
		uintptr(unsafe.Pointer(pipName)),
		0,
		WS_POPUP|WS_VISIBLE,
		0, 0, uintptr(w), uintptr(h),
		0, 0, uintptr(hInst), 0,
	)
	if pipHWND == 0 {
		return
	}
	// Make color key 0x00010203 transparent so only painted controls (close button, grip) show over DWM thumbnail
	procSetLayeredWindowAttrs.Call(pipHWND, 0x00010203, 255, 0x00000001)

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

	item := &PiPItem{
		HWND:    windows.HWND(pipHWND),
		Thumb:   thumb,
		SrcHWND: windows.HWND(rootHWND),
		SrcRect: srcRect,
		Width:   w,
		Height:  h,
	}
	item.syncThumbnail()
	manager.Add(item)
}

func clientPointFromLParam(lParam uintptr) (int32, int32) {
	x := int32(int16(uint16(lParam & 0xFFFF)))
	y := int32(int16(uint16((lParam >> 16) & 0xFFFF)))
	return x, y
}

func isAltDown() bool {
	state, _, _ := procGetKeyState.Call(VK_MENU)
	return (state & 0x8000) != 0
}

func pipWndProc(hwnd windows.HWND, msg uint32, wParam, lParam uintptr) uintptr {
	item := manager.Get(hwnd)

	switch msg {
	case WM_MOUSEMOVE:
		if item == nil {
			break
		}
		cx, cy := clientPointFromLParam(lParam)

		switch item.mode {
		case dragMove:
			var pt POINT
			procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
			newX := item.origWinRect.Left + (pt.X - item.dragStartPt.X)
			newY := item.origWinRect.Top + (pt.Y - item.dragStartPt.Y)
			procSetWindowPos.Call(
				uintptr(hwnd), 0,
				uintptr(newX), uintptr(newY),
				uintptr(item.Width), uintptr(item.Height),
				SWP_NOZORDER|SWP_NOACTIVATE,
			)
			return 0

		case dragResize:
			var pt POINT
			procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
			newW := item.origWinRect.Right - item.origWinRect.Left + (pt.X - item.dragStartPt.X)
			newH := item.origWinRect.Bottom - item.origWinRect.Top + (pt.Y - item.dragStartPt.Y)
			if newW < minPiPWidth {
				newW = minPiPWidth
			}
			if newH < minPiPHeight {
				newH = minPiPHeight
			}
			procSetWindowPos.Call(
				uintptr(hwnd), 0,
				uintptr(item.origWinRect.Left), uintptr(item.origWinRect.Top),
				uintptr(newW), uintptr(newH),
				SWP_NOZORDER|SWP_NOACTIVATE,
			)
			return 0

		case dragPan:
			var pt POINT
			procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
			srcW := item.origSrcRect.Right - item.origSrcRect.Left
			srcH := item.origSrcRect.Bottom - item.origSrcRect.Top
			if item.Width > 0 && item.Height > 0 {
				dxSrc := int32(float64(pt.X-item.dragStartPt.X) * float64(srcW) / float64(item.Width))
				dySrc := int32(float64(pt.Y-item.dragStartPt.Y) * float64(srcH) / float64(item.Height))
				item.SrcRect = RECT{
					Left:   item.origSrcRect.Left - dxSrc,
					Top:    item.origSrcRect.Top - dySrc,
					Right:  item.origSrcRect.Right - dxSrc,
					Bottom: item.origSrcRect.Bottom - dySrc,
				}
				item.syncThumbnail()
			}
			return 0
		}

		// Update hover state and cursor
		prevHover := item.hoverClose
		item.hoverClose = item.inCloseButton(cx, cy)
		if prevHover != item.hoverClose {
			procInvalidateRect.Call(uintptr(hwnd), 0, 1)
		}

		var cur uintptr = IDC_ARROW
		if item.hoverClose {
			cur = IDC_HAND
		} else if item.inResizeGrip(cx, cy) {
			cur = IDC_SIZENWSE
		}
		hCur, _, _ := procLoadCursorW.Call(0, cur)
		syscall.SetCursor(syscall.Handle(hCur))
		return 0

	case WM_LBUTTONDOWN:
		if item == nil {
			break
		}
		cx, cy := clientPointFromLParam(lParam)
		if item.inCloseButton(cx, cy) {
			manager.Remove(hwnd)
			procDestroyWindow.Call(uintptr(hwnd))
			return 0
		}

		var pt POINT
		procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
		var winRect RECT
		procGetWindowRect.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&winRect)))

		item.dragStartPt = pt
		item.origWinRect = winRect
		item.origSrcRect = item.SrcRect

		if isAltDown() {
			item.mode = dragPan
		} else if item.inResizeGrip(cx, cy) {
			item.mode = dragResize
		} else {
			item.mode = dragMove
			item.PinnedPos = true
		}
		procSetCapture.Call(uintptr(hwnd))
		return 0

	case WM_LBUTTONUP:
		if item != nil && item.mode != dragNone {
			item.mode = dragNone
			procReleaseCapture.Call()
		}
		return 0

	case WM_MBUTTONDOWN:
		if item == nil {
			break
		}
		var pt POINT
		procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
		item.mode = dragPan
		item.dragStartPt = pt
		item.origSrcRect = item.SrcRect
		procSetCapture.Call(uintptr(hwnd))
		return 0

	case WM_MBUTTONUP:
		if item != nil && item.mode == dragPan {
			item.mode = dragNone
			procReleaseCapture.Call()
		}
		return 0

	case WM_MOUSEWHEEL:
		if item == nil {
			break
		}
		cx, cy := clientPointFromLParam(lParam)
		// Convert screen wheel coords to client coords
		pt := POINT{X: cx, Y: cy}
		procScreenToClient.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&pt)))
		delta := int16(uint16((wParam >> 16) & 0xFFFF))
		item.zoomAt(pt.X, pt.Y, delta)
		return 0

	case WM_SIZE:
		if item != nil {
			w := int32(uint16(lParam & 0xFFFF))
			h := int32(uint16((lParam >> 16) & 0xFFFF))
			if w > 0 && h > 0 {
				item.Width = w
				item.Height = h
				item.syncThumbnail()
				procInvalidateRect.Call(uintptr(hwnd), 0, 1)
			}
		}
		return 0

	case WM_EXITSIZEMOVE:
		if item != nil {
			item.mode = dragNone
		}
		return 0

	case WM_RBUTTONUP:
		manager.Remove(hwnd)
		procDestroyWindow.Call(uintptr(hwnd))
		return 0

	case WM_PAINT:
		var ps PAINTSTRUCT
		hdc, _, _ := procBeginPaint.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&ps)))

		// Fill with transparent color key 0x00010203
		keyBrush, _, _ := procCreateSolidBrush.Call(0x00010203)
		procFillRect.Call(hdc, uintptr(unsafe.Pointer(&ps.RcPaint)), keyBrush)
		procDeleteObject.Call(keyBrush)

		if item != nil {
			// Draw subtle border and bottom-right resize corner lines
			borderPen, _, _ := procCreatePen.Call(PS_SOLID, 1, 0x00444444)
			oldPen, _, _ := procSelectObject.Call(hdc, borderPen)

			// Grip diagonal ticks at bottom-right
			for i := int32(1); i <= 3; i++ {
				off := i * 5
				procMoveToEx.Call(hdc, uintptr(item.Width-off), uintptr(item.Height-3), 0)
				procLineTo.Call(hdc, uintptr(item.Width-3), uintptr(item.Height-off), 0)
			}

			// Draw close button [x] badge in top-right
			btn := item.closeButtonRect()
			btnColor := uintptr(0x00222222)
			if item.hoverClose {
				btnColor = 0x003B3BE5 // Reddish highlight on hover
			}
			btnBrush, _, _ := procCreateSolidBrush.Call(btnColor)
			procFillRect.Call(hdc, uintptr(unsafe.Pointer(&btn)), btnBrush)
			procDeleteObject.Call(btnBrush)

			xPen, _, _ := procCreatePen.Call(PS_SOLID, 2, 0x00FFFFFF)
			procSelectObject.Call(hdc, xPen)
			pad := int32(6)
			procMoveToEx.Call(hdc, uintptr(btn.Left+pad), uintptr(btn.Top+pad), 0)
			procLineTo.Call(hdc, uintptr(btn.Right-pad), uintptr(btn.Bottom-pad), 0)
			procMoveToEx.Call(hdc, uintptr(btn.Right-pad), uintptr(btn.Top+pad), 0)
			procLineTo.Call(hdc, uintptr(btn.Left+pad), uintptr(btn.Bottom-pad), 0)

			procSelectObject.Call(hdc, oldPen)
			procDeleteObject.Call(borderPen)
			procDeleteObject.Call(xPen)
		}

		procEndPaint.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&ps)))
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
