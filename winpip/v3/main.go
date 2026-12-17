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
	procUnregisterHotKey      = user32.NewProc("UnregisterHotKey")
	procSetLayeredWindowAttrs = user32.NewProc("SetLayeredWindowAttributes")
	procLoadCursorW           = user32.NewProc("LoadCursorW")
	procSetCursor             = user32.NewProc("SetCursor")
	procGetKeyState           = user32.NewProc("GetKeyState")

	// GDI32 procedures
	procMoveToEx         = gdi32.NewProc("MoveToEx")
	procLineTo           = gdi32.NewProc("LineTo")
	procCreatePen        = gdi32.NewProc("CreatePen")
	procSelectObject     = gdi32.NewProc("SelectObject")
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
	WM_SIZE          = 0x0005
	WM_PAINT         = 0x000F
	WM_CLOSE         = 0x0010
	WM_HOTKEY        = 0x0312
	WM_MOUSEMOVE     = 0x0200
	WM_LBUTTONDOWN   = 0x0201
	WM_LBUTTONUP     = 0x0202
	WM_RBUTTONUP     = 0x0205
	WM_MBUTTONDOWN   = 0x0207
	WM_MBUTTONUP     = 0x0208
	WM_MOUSEWHEEL    = 0x020A
	WM_NCHITTEST     = 0x0084
	WM_NCLBUTTONDOWN = 0x00A1
	WM_NCRBUTTONUP   = 0x00A5
	WM_NCMBUTTONDOWN = 0x00A7
	WM_NCMBUTTONUP   = 0x00A8

	VK_MENU = 0x12 // Alt key

	HTCLIENT         = 1
	HTCAPTION        = 2
	GA_ROOT          = 2
	SM_CXSCREEN      = 0
	SM_CYSCREEN      = 1
	SWP_NOZORDER     = 0x0004
	SWP_NOACTIVATE   = 0x0010
	LWA_COLORKEY     = 0x00000001
	LWA_ALPHA        = 0x00000002
	IDC_CROSS        = 32515
	IDC_ARROW        = 32512
	IDC_HAND         = 32649
	PS_SOLID         = 0
	MOD_CONTROL      = 0x0002
	MOD_SHIFT        = 0x0004
	VK_C             = 0x43
	HOTKEY_NEW_CLONE = 1

	// Rare BGR color used as transparent key for the DWM body area
	transparentColorKey uintptr = 0x00010203

	headerHeight int32 = 28
	closeBtnSize int32 = 20
	closeBtnPad  int32 = 4
	minCropSpan  int32 = 16
	maxCropSpan  int32 = 4096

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

// PiPItem represents a single floating cropped clone with header drag, close, pan, and zoom state
type PiPItem struct {
	HWND      windows.HWND
	Thumb     windows.Handle
	SrcHWND   windows.HWND
	SrcRect   RECT
	Width     int32
	Height    int32
	PinnedPos bool // True if user manually dragged it out of the toast stack

	panning     bool
	panStartPt  POINT
	origSrcRect RECT
	hoverClose  bool
}

func (it *PiPItem) bodyTop() int32 {
	if it.Height > headerHeight {
		return headerHeight
	}
	return 0
}

func (it *PiPItem) inHeader(x, y int32) bool {
	return x >= 0 && x < it.Width && y >= 0 && y < headerHeight
}

func (it *PiPItem) closeButtonRect() RECT {
	right := it.Width - closeBtnPad
	left := right - closeBtnSize
	top := (headerHeight - closeBtnSize) / 2
	return RECT{Left: left, Top: top, Right: right, Bottom: top + closeBtnSize}
}

func (it *PiPItem) inCloseButton(x, y int32) bool {
	r := it.closeButtonRect()
	return x >= r.Left && x <= r.Right && y >= r.Top && y <= r.Bottom
}

func (it *PiPItem) syncThumbnail() {
	top := it.bodyTop()
	if it.Thumb == 0 || it.Width <= 0 || it.Height <= top {
		return
	}
	props := DWM_THUMBNAIL_PROPERTIES{
		DwFlags:               DWM_TNP_RECTDESTINATION | DWM_TNP_RECTSOURCE | DWM_TNP_OPACITY | DWM_TNP_VISIBLE,
		RcDestination:         RECT{Left: 0, Top: top, Right: it.Width, Bottom: it.Height},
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
	bodyTop := it.bodyTop()
	bodyH := it.Height - bodyTop
	if srcW <= 0 || srcH <= 0 || it.Width <= 0 || bodyH <= 0 {
		return
	}

	factor := 0.88
	if wheelDelta < 0 {
		factor = 1.0 / 0.88
	}

	// Keep aspect ratio consistent when clamping crop span
	scale := factor
	if float64(srcW)*scale < float64(minCropSpan) {
		scale = float64(minCropSpan) / float64(srcW)
	}
	if float64(srcH)*scale < float64(minCropSpan) {
		if m := float64(minCropSpan) / float64(srcH); m > scale {
			scale = m
		}
	}
	if float64(srcW)*scale > float64(maxCropSpan) {
		scale = float64(maxCropSpan) / float64(srcW)
	}
	if float64(srcH)*scale > float64(maxCropSpan) {
		if m := float64(maxCropSpan) / float64(srcH); m < scale {
			scale = m
		}
	}

	newW := max(minCropSpan, int32(float64(srcW)*scale))
	newH := max(minCropSpan, int32(float64(srcH)*scale))

	normX := clampFloat(float64(clientX)/float64(it.Width), 0, 1)
	normY := clampFloat(float64(clientY-bodyTop)/float64(bodyH), 0, 1)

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

type windowPlacement struct {
	hwnd windows.HWND
	x    int32
	y    int32
	w    int32
	h    int32
}

// StackManager handles toast-style vertical stacking of PiP windows
type StackManager struct {
	mu    sync.Mutex
	items []*PiPItem
}

var manager = &StackManager{}

func (sm *StackManager) Add(item *PiPItem) {
	sm.mu.Lock()
	sm.items = append(sm.items, item)
	placements := sm.computePlacementsLocked()
	sm.mu.Unlock()
	applyPlacements(placements)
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
	var thumbToUnreg windows.Handle
	sm.mu.Lock()
	for i, it := range sm.items {
		if it.HWND == hwnd {
			thumbToUnreg = it.Thumb
			it.Thumb = 0
			sm.items = append(sm.items[:i], sm.items[i+1:]...)
			break
		}
	}
	placements := sm.computePlacementsLocked()
	sm.mu.Unlock()

	if thumbToUnreg != 0 {
		procDwmUnregisterThumbnail.Call(uintptr(thumbToUnreg))
	}
	applyPlacements(placements)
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

// computePlacementsLocked calculates target positions without calling Win32 APIs under lock
func (sm *StackManager) computePlacementsLocked() []windowPlacement {
	screenW, _, _ := procGetSystemMetrics.Call(SM_CXSCREEN)
	screenH, _, _ := procGetSystemMetrics.Call(SM_CYSCREEN)

	const (
		marginRight  int32 = 20
		marginBottom int32 = 54 // Leave room for taskbar
		gap          int32 = 12
	)

	currentY := int32(screenH) - marginBottom
	var out []windowPlacement

	for _, it := range sm.items {
		if it.PinnedPos {
			continue
		}
		x := int32(screenW) - marginRight - it.Width
		y := currentY - it.Height
		if y < 20 {
			y = 20
		}
		out = append(out, windowPlacement{
			hwnd: it.HWND,
			x:    x,
			y:    y,
			w:    it.Width,
			h:    it.Height,
		})
		currentY = y - gap
	}
	return out
}

func applyPlacements(placements []windowPlacement) {
	for _, p := range placements {
		procSetWindowPos.Call(
			uintptr(p.hwnd),
			0,
			uintptr(p.x),
			uintptr(p.y),
			uintptr(p.w),
			uintptr(p.h),
			SWP_NOZORDER|SWP_NOACTIVATE,
		)
	}
}

func closePiPWindow(hwnd windows.HWND) {
	manager.Remove(hwnd)
	procDestroyWindow.Call(uintptr(hwnd))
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
	defer procUnregisterHotKey.Call(ctrlHWND, HOTKEY_NEW_CLONE)

	if ok == 0 {
		fmt.Println("Warning: Could not register Ctrl+Shift+C hotkey.")
	} else {
		fmt.Println("WinPiP running! Press [Ctrl + Shift + C] to select a window region to clone.")
		fmt.Println("Controls: Drag top header to move/detach | Click [x] or Right-click to close | Scroll wheel to zoom | Middle-drag or Alt+Left-drag to pan.")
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

	totalH := h + headerHeight
	pipName, _ := windows.UTF16PtrFromString("WinPiPClone")
	pipHWND, _, _ := procCreateWindowExW.Call(
		WS_EX_TOPMOST|WS_EX_TOOLWINDOW|WS_EX_LAYERED,
		uintptr(unsafe.Pointer(pipName)),
		0,
		WS_POPUP|WS_VISIBLE,
		0, 0, uintptr(w), uintptr(totalH),
		0, 0, uintptr(hInst), 0,
	)
	if pipHWND == 0 {
		return
	}

	// Key out transparentColorKey in the body area so the DWM thumbnail shows below the header
	procSetLayeredWindowAttrs.Call(pipHWND, transparentColorKey, 255, LWA_COLORKEY)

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

	item := &PiPItem{
		HWND:    windows.HWND(pipHWND),
		Thumb:   thumb,
		SrcHWND: windows.HWND(rootHWND),
		SrcRect: srcRect,
		Width:   w,
		Height:  totalH,
	}
	item.syncThumbnail()
	manager.Add(item)
}

func isAltDown() bool {
	state, _, _ := procGetKeyState.Call(VK_MENU)
	return (state & 0x8000) != 0
}

func startPan(hwnd windows.HWND, item *PiPItem) {
	var pt POINT
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	item.panning = true
	item.panStartPt = pt
	item.origSrcRect = item.SrcRect
	procSetCapture.Call(uintptr(hwnd))
}

func stopPan(item *PiPItem) {
	if item != nil && item.panning {
		item.panning = false
		procReleaseCapture.Call()
	}
}

func pipWndProc(hwnd windows.HWND, msg uint32, wParam, lParam uintptr) uintptr {
	item := manager.Get(hwnd)

	switch msg {
	case WM_MOUSEMOVE:
		if item == nil {
			break
		}
		if item.panning && item.Width > 0 {
			bodyH := item.Height - item.bodyTop()
			if bodyH > 0 {
				var pt POINT
				procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
				srcW := item.origSrcRect.Right - item.origSrcRect.Left
				srcH := item.origSrcRect.Bottom - item.origSrcRect.Top
				dxSrc := int32(float64(pt.X-item.panStartPt.X) * float64(srcW) / float64(item.Width))
				dySrc := int32(float64(pt.Y-item.panStartPt.Y) * float64(srcH) / float64(bodyH))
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

		cx := int32(int16(uint16(lParam & 0xFFFF)))
		cy := int32(int16(uint16((lParam >> 16) & 0xFFFF)))
		prevHover := item.hoverClose
		item.hoverClose = item.inCloseButton(cx, cy)
		if prevHover != item.hoverClose {
			procInvalidateRect.Call(uintptr(hwnd), 0, 1)
		}
		if item.hoverClose {
			hCur, _, _ := procLoadCursorW.Call(0, IDC_HAND)
			procSetCursor.Call(hCur)
			return 0
		}

	case WM_LBUTTONDOWN:
		if item != nil {
			cx := int32(int16(uint16(lParam & 0xFFFF)))
			cy := int32(int16(uint16((lParam >> 16) & 0xFFFF)))
			if item.inCloseButton(cx, cy) {
				closePiPWindow(hwnd)
				return 0
			}
			if isAltDown() {
				startPan(hwnd, item)
				return 0
			}
		}

	case WM_LBUTTONUP:
		if item != nil && item.panning {
			stopPan(item)
			return 0
		}

	case WM_MBUTTONDOWN, WM_NCMBUTTONDOWN:
		if item != nil {
			startPan(hwnd, item)
			return 0
		}

	case WM_MBUTTONUP, WM_NCMBUTTONUP:
		if item != nil && item.panning {
			stopPan(item)
			return 0
		}

	case WM_NCLBUTTONDOWN:
		if wParam == HTCAPTION {
			manager.MarkPinned(hwnd)
		}

	case WM_NCHITTEST:
		if item != nil && !item.panning {
			sx := int32(int16(uint16(lParam & 0xFFFF)))
			sy := int32(int16(uint16((lParam >> 16) & 0xFFFF)))
			pt := POINT{X: sx, Y: sy}
			procScreenToClient.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&pt)))
			if item.inCloseButton(pt.X, pt.Y) {
				return HTCLIENT
			}
			if item.inHeader(pt.X, pt.Y) {
				return HTCAPTION
			}
		}

	case WM_MOUSEWHEEL:
		if item != nil {
			sx := int32(int16(uint16(lParam & 0xFFFF)))
			sy := int32(int16(uint16((lParam >> 16) & 0xFFFF)))
			pt := POINT{X: sx, Y: sy}
			procScreenToClient.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&pt)))
			delta := int16(uint16((wParam >> 16) & 0xFFFF))
			item.zoomAt(pt.X, pt.Y, delta)
			return 0
		}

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

	case WM_RBUTTONUP, WM_NCRBUTTONUP:
		closePiPWindow(hwnd)
		return 0

	case WM_PAINT:
		var ps PAINTSTRUCT
		hdc, _, _ := procBeginPaint.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&ps)))

		// Fill entire client rect with transparent key first
		keyBrush, _, _ := procCreateSolidBrush.Call(transparentColorKey)
		procFillRect.Call(hdc, uintptr(unsafe.Pointer(&ps.RcPaint)), keyBrush)
		procDeleteObject.Call(keyBrush)

		if item != nil {
			// Draw solid dark header bar at top
			hdrRect := RECT{Left: 0, Top: 0, Right: item.Width, Bottom: item.bodyTop()}
			hdrBrush, _, _ := procCreateSolidBrush.Call(0x001E1E1E)
			procFillRect.Call(hdc, uintptr(unsafe.Pointer(&hdrRect)), hdrBrush)
			procDeleteObject.Call(hdrBrush)

			// Draw [x] close button inside header bar
			btn := item.closeButtonRect()
			btnColor := uintptr(0x002D2D2D)
			if item.hoverClose {
				btnColor = 0x003B3BE5
			}
			btnBrush, _, _ := procCreateSolidBrush.Call(btnColor)
			procFillRect.Call(hdc, uintptr(unsafe.Pointer(&btn)), btnBrush)
			procDeleteObject.Call(btnBrush)

			xPen, _, _ := procCreatePen.Call(PS_SOLID, 2, 0x00FFFFFF)
			oldPen, _, _ := procSelectObject.Call(hdc, xPen)
			pad := int32(5)
			procMoveToEx.Call(hdc, uintptr(btn.Left+pad), uintptr(btn.Top+pad), 0)
			procLineTo.Call(hdc, uintptr(btn.Right-pad), uintptr(btn.Bottom-pad), 0)
			procMoveToEx.Call(hdc, uintptr(btn.Right-pad), uintptr(btn.Top+pad), 0)
			procLineTo.Call(hdc, uintptr(btn.Left+pad), uintptr(btn.Bottom-pad), 0)
			procSelectObject.Call(hdc, oldPen)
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

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
