package main

import (
	"fmt"
	"math"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

const (
	initialLensSize = 240
	minLensSize     = 140
	maxLensSize     = 520
	lensSizeStep    = 30

	initialZoom = 2.0
	minZoom     = 1.25
	maxZoom     = 5.0
	zoomStep    = 0.25

	baseOffsetX = 150
	baseOffsetY = -150

	filterNone   = 0
	filterInvert = 1
	filterGray   = 2

	shapeCircle = 0
	shapeSquare = 1
	shapeRound  = 2

	wsPopup         = 0x80000000
	wsExTopmost     = 0x00000008
	wsExLayered     = 0x00080000
	wsExTransparent = 0x00000020
	wsExToolWindow  = 0x00000080

	lwaAlpha      = 0x00000002
	swpNoActivate = 0x0010
	hwndTopmost   = ^uintptr(0) // -1

	smXVirtualScreen  = 76
	smYVirtualScreen  = 77
	smCXVirtualScreen = 78
	smCYVirtualScreen = 79

	srccopy       = 0x00CC0020
	halftone      = 4
	psSolid       = 0
	nullBrush     = 5
	transparentBk = 1

	biRGB        = 0
	dibRGBColors = 0

	wdaExcludeFromCapture = 0x00000011

	wmDestroy       = 0x0002
	wmClose         = 0x0010
	wmPaint         = 0x000F
	wmQuit          = 0x0012
	wmCommand       = 0x0111
	wmHotkey        = 0x0312
	wmMouseWheel    = 0x020A
	wmTrayIcon      = 0x0400 + 1
	wmRButtonUp     = 0x0205
	wmMButtonUp     = 0x0208
	wmLButtonDblClk = 0x0203

	whMouseLL = 14

	vkControl  = 0x11
	vkMenu     = 0x12 // Alt key
	vk0        = 0x30
	vkD        = 0x44
	vkG        = 0x47
	vkI        = 0x49
	vkOemMinus = 0xBD
	vkOemPlus  = 0xBB

	modAlt     = 0x0001
	modControl = 0x0002
	modShift   = 0x0004

	hotkeyToggleLens = 1
	hotkeyZoomIn     = 2
	hotkeyZoomOut    = 3
	hotkeySizeUp     = 4
	hotkeySizeDown   = 5
	hotkeyDetach     = 6
	hotkeyInvert     = 7
	hotkeyGray       = 8
	hotkeyReset      = 9
	hotkeyFreeze     = 10
	hotkeyPrecision  = 11
	hotkeyIndicator  = 12
	hotkeyShape      = 13
	hotkeyOpacity    = 14
	hotkeyBorder     = 15

	nimAdd     = 0x00000000
	nimModify  = 0x00000001
	nimDelete  = 0x00000002
	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	idiApplication = 32512
	mfString       = 0x00000000
	mfChecked      = 0x00000008
	mfSeparator    = 0x00000800
	tpmReturnCmd   = 0x0100
	tpmBottomAlign = 0x0020

	cmdToggleLens   = 1000
	cmdZoomIn       = 1001
	cmdZoomOut      = 1002
	cmdSizeUp       = 1003
	cmdSizeDown     = 1004
	cmdToggleOffset = 1005
	cmdToggleInvert = 1006
	cmdToggleGray   = 1007
	cmdReset        = 1008
	cmdExit         = 1009
	cmdToggleDetach = 1010
	cmdFreeze       = 1011
	cmdPrecision    = 1012
	cmdIndicator    = 1013
	cmdShape        = 1014
	cmdOpacity      = 1015
	cmdBorder       = 1016

	swHide   = 0
	swShow   = 5
	pmRemove = 0x0001

	dtCenter     = 0x00000001
	dtVCenter    = 0x00000004
	dtSingleLine = 0x00000020

	// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = ((DPI_AWARENESS_CONTEXT)-4)
	dpiAwarenessContextPerMonitorAwareV2 = ^uintptr(3)
)

type point struct {
	x int32
	y int32
}

type rect struct {
	left   int32
	top    int32
	right  int32
	bottom int32
}

type paintStruct struct {
	hdc         uintptr
	fErase      int32
	rcPaint     rect
	fRestore    int32
	fIncUpdate  int32
	rgbReserved [32]byte
}

type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
}

type wndClassW struct {
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
}

type msLLHookStruct struct {
	pt          point
	mouseData   uint32
	flags       uint32
	time        uint32
	dwExtraInfo uintptr
}

type bitmapInfoHeader struct {
	biSize          uint32
	biWidth         int32
	biHeight        int32
	biPlanes        uint16
	biBitCount      uint16
	biCompression   uint32
	biSizeImage     uint32
	biXPelsPerMeter int32
	biYPelsPerMeter int32
	biClrUsed       uint32
	biClrImportant  uint32
}

type bitmapInfo struct {
	bmiHeader bitmapInfoHeader
	bmiColors [1]uint32
}

type notifyIconDataW struct {
	cbSize            uint32
	hWnd              uintptr
	uID               uint32
	uFlags            uint32
	uCallbackMessage  uint32
	hIcon             uintptr
	szTip             [128]uint16
	dwState           uint32
	dwStateMask       uint32
	szInfo            [256]uint16
	uTimeoutOrVersion uint32
	szInfoTitle       [64]uint16
	dwInfoFlags       uint32
	guidItem          [16]byte
	hBalloonIcon      uintptr
}

var (
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")

	procGetModuleHandleW = kernel32.NewProc("GetModuleHandleW")

	procSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware            = user32.NewProc("SetProcessDPIAware")
	procGetDpiForWindow               = user32.NewProc("GetDpiForWindow")
	procGetSystemMetrics              = user32.NewProc("GetSystemMetrics")
	procRegisterClassW                = user32.NewProc("RegisterClassW")
	procCreateWindowExW               = user32.NewProc("CreateWindowExW")
	procDefWindowProcW                = user32.NewProc("DefWindowProcW")
	procPostQuitMessage               = user32.NewProc("PostQuitMessage")
	procPostMessageW                  = user32.NewProc("PostMessageW")
	procGetDC                         = user32.NewProc("GetDC")
	procReleaseDC                     = user32.NewProc("ReleaseDC")
	procBeginPaint                    = user32.NewProc("BeginPaint")
	procEndPaint                      = user32.NewProc("EndPaint")
	procGetCursorPos                  = user32.NewProc("GetCursorPos")
	procGetAsyncKeyState              = user32.NewProc("GetAsyncKeyState")
	procSetWindowPos                  = user32.NewProc("SetWindowPos")
	procSetLayeredWindowAttrs         = user32.NewProc("SetLayeredWindowAttributes")
	procSetWindowRgn                  = user32.NewProc("SetWindowRgn")
	procSetWindowDisplayAffinity      = user32.NewProc("SetWindowDisplayAffinity")
	procShowWindow                    = user32.NewProc("ShowWindow")
	procDestroyWindow                 = user32.NewProc("DestroyWindow")
	procInvalidateRect                = user32.NewProc("InvalidateRect")
	procPeekMessageW                  = user32.NewProc("PeekMessageW")
	procTranslateMessage              = user32.NewProc("TranslateMessage")
	procDispatchMessageW              = user32.NewProc("DispatchMessageW")
	procSetWindowsHookExW             = user32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx           = user32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx                = user32.NewProc("CallNextHookEx")
	procRegisterHotKey                = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey              = user32.NewProc("UnregisterHotKey")
	procLoadIconW                     = user32.NewProc("LoadIconW")
	procCreatePopupMenu               = user32.NewProc("CreatePopupMenu")
	procAppendMenuW                   = user32.NewProc("AppendMenuW")
	procTrackPopupMenu                = user32.NewProc("TrackPopupMenu")
	procDestroyMenu                   = user32.NewProc("DestroyMenu")
	procSetForegroundWindow           = user32.NewProc("SetForegroundWindow")
	procDrawTextW                     = user32.NewProc("DrawTextW")

	procCreateEllipticRgn   = gdi32.NewProc("CreateEllipticRgn")
	procCreateRectRgn       = gdi32.NewProc("CreateRectRgn")
	procCreateRoundRectRgn  = gdi32.NewProc("CreateRoundRectRgn")
	procRectangle           = gdi32.NewProc("Rectangle")
	procCreateCompatibleDC  = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBmp = gdi32.NewProc("CreateCompatibleBitmap")
	procCreateDIBSection    = gdi32.NewProc("CreateDIBSection")
	procDeleteDC            = gdi32.NewProc("DeleteDC")
	procSetStretchBltMode   = gdi32.NewProc("SetStretchBltMode")
	procSetBrushOrgEx       = gdi32.NewProc("SetBrushOrgEx")
	procStretchBlt          = gdi32.NewProc("StretchBlt")
	procBitBlt              = gdi32.NewProc("BitBlt")
	procCreatePen           = gdi32.NewProc("CreatePen")
	procCreateSolidBrush    = gdi32.NewProc("CreateSolidBrush")
	procGetStockObject      = gdi32.NewProc("GetStockObject")
	procSelectObject        = gdi32.NewProc("SelectObject")
	procEllipse             = gdi32.NewProc("Ellipse")
	procRoundRect           = gdi32.NewProc("RoundRect")
	procMoveToEx            = gdi32.NewProc("MoveToEx")
	procLineTo              = gdi32.NewProc("LineTo")
	procSetBkMode           = gdi32.NewProc("SetBkMode")
	procSetTextColor        = gdi32.NewProc("SetTextColor")
	procDeleteObject        = gdi32.NewProc("DeleteObject")

	procShellNotifyIconW = shell32.NewProc("Shell_NotifyIconW")

	lensWnd         uintptr
	mouseHook       uintptr
	lensVisible     = true
	offsetMode      = false
	detachedMode    = false
	lensCenter      point
	lensCenterSet   = false
	filterMode      = filterNone
	baseLensSize    = initialLensSize
	zoomFactor      = initialZoom
	appliedDiameter int32

	targetZoom         = initialZoom
	zoomIndicator      = true
	freezeFrame        = false
	precisionMode      = false
	lensShape          = shapeCircle
	lensOpacity        = uint8(255)
	borderThickness    = 2
	borderColor        = uint32(0x00F6823B)
	lastPaintCenter    point
	lastPaintSet       bool
	frameCaptured      bool
	lastPaintZoom      = initialZoom
	lastPaintFilter    = -1
	lastMouseMove      time.Time
	lastFrame          time.Time
	bufferDC           uintptr
	bufferBitmap       uintptr
	bufferOldBitmap    uintptr
	bufferDiameter     int32
	filterDC           uintptr
	filterBitmap       uintptr
	filterOldBitmap    uintptr
	filterBits         unsafe.Pointer
	filterDiameter     int32
	borderPenHandle    uintptr
	precisionPenHandle uintptr
	badgeBrushHandle   uintptr
	badgePenHandle     uintptr
)

func init() {
	runtime.LockOSThread()
}

func enableDpiAwareness() {
	if procSetProcessDpiAwarenessContext.Find() == nil {
		ret, _, _ := procSetProcessDpiAwarenessContext.Call(dpiAwarenessContextPerMonitorAwareV2)
		if ret != 0 {
			return
		}
	}
	if procSetProcessDPIAware.Find() == nil {
		procSetProcessDPIAware.Call()
	}
}

func currentDpiScale(hwnd uintptr) float64 {
	dpi := uint32(96)
	if procGetDpiForWindow.Find() == nil && hwnd != 0 {
		if d, _, _ := procGetDpiForWindow.Call(hwnd); d != 0 {
			dpi = uint32(d)
		}
	}
	return float64(dpi) / 96.0
}

func currentLensDiameter(hwnd uintptr) int32 {
	scaled := float64(baseLensSize) * currentDpiScale(hwnd)
	return int32(math.Round(scaled))
}

func computeLensBounds(hwnd uintptr, pt point, diameter int32) rect {
	centerX := pt.x
	centerY := pt.y

	if offsetMode {
		scale := currentDpiScale(hwnd)
		ox := int32(math.Round(float64(baseOffsetX) * scale))
		oy := int32(math.Round(float64(baseOffsetY) * scale))
		centerX += ox
		centerY += oy

		// Use the virtual desktop so monitors left/above the primary display
		// (which have negative coordinates) are handled correctly.
		vx, _, _ := procGetSystemMetrics.Call(smXVirtualScreen)
		vy, _, _ := procGetSystemMetrics.Call(smYVirtualScreen)
		vw, _, _ := procGetSystemMetrics.Call(smCXVirtualScreen)
		vh, _, _ := procGetSystemMetrics.Call(smCYVirtualScreen)
		if vw > 0 {
			minCX := int32(vx) + diameter/2
			maxCX := int32(vx+vw) - diameter/2
			if centerX > maxCX {
				centerX = maxCX
			}
			if centerX < minCX {
				centerX = minCX
			}
		}
		if vh > 0 {
			minCY := int32(vy) + diameter/2
			maxCY := int32(vy+vh) - diameter/2
			if centerY > maxCY {
				centerY = maxCY
			}
			if centerY < minCY {
				centerY = minCY
			}
		}
	}

	left := centerX - diameter/2
	top := centerY - diameter/2
	return rect{
		left:   left,
		top:    top,
		right:  left + diameter,
		bottom: top + diameter,
	}
}

func repositionAndPaintLens(hwnd uintptr) {
	if hwnd == 0 || !lensVisible {
		return
	}
	diameter := currentLensDiameter(hwnd)
	if diameter != appliedDiameter {
		appliedDiameter = diameter
		frameCaptured = false
		var rgn uintptr
		switch lensShape {
		case shapeSquare:
			rgn, _, _ = procCreateRectRgn.Call(0, 0, uintptr(diameter), uintptr(diameter))
		case shapeRound:
			radius := uintptr(diameter / 5)
			rgn, _, _ = procCreateRoundRectRgn.Call(0, 0, uintptr(diameter), uintptr(diameter), radius, radius)
		default:
			rgn, _, _ = procCreateEllipticRgn.Call(0, 0, uintptr(diameter), uintptr(diameter))
		}
		if rgn != 0 {
			// Windows owns the region only when SetWindowRgn succeeds.
			if ret, _, _ := procSetWindowRgn.Call(hwnd, rgn, 1); ret == 0 {
				procDeleteObject.Call(rgn)
			}
		}
	}

	var pt point
	if detachedMode && lensCenterSet {
		pt = lensCenter
	} else {
		if ret, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); ret == 0 {
			return
		}
		lensCenter = pt
		lensCenterSet = true
	}
	bounds := computeLensBounds(hwnd, pt, diameter)

	procSetWindowPos.Call(
		hwnd,
		hwndTopmost,
		uintptr(bounds.left),
		uintptr(bounds.top),
		uintptr(diameter),
		uintptr(diameter),
		swpNoActivate,
	)
	if !lastPaintSet || pt.x != lastPaintCenter.x || pt.y != lastPaintCenter.y {
		lastPaintCenter = pt
		lastPaintSet = true
		procInvalidateRect.Call(hwnd, 0, 0)
	}
}

func toggleLens(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	lensVisible = !lensVisible
	if lensVisible {
		procShowWindow.Call(hwnd, swShow)
		appliedDiameter = 0
		repositionAndPaintLens(hwnd)
	} else {
		procShowWindow.Call(hwnd, swHide)
	}
	updateTrayTip(hwnd)
}

func toggleDetach(hwnd uintptr) {
	if !detachedMode {
		// Capture the current cursor location before detaching.
		if ret, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&lensCenter))); ret == 0 {
			return
		}
		lensCenterSet = true
		detachedMode = true
	} else {
		detachedMode = false
	}
	repositionAndPaintLens(hwnd)
	updateTrayTip(hwnd)
}

func pointInsideLens(hwnd uintptr, pt point) bool {
	if hwnd == 0 || !lensVisible {
		return false
	}
	d := currentLensDiameter(hwnd)
	center := lensCenter
	if !lensCenterSet {
		if ret, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&center))); ret == 0 {
			return false
		}
	}
	b := computeLensBounds(hwnd, center, d)
	cx := b.left + d/2
	cy := b.top + d/2
	dx := int64(pt.x - cx)
	dy := int64(pt.y - cy)
	r := int64(d / 2)
	return dx*dx+dy*dy <= r*r
}

func clampZoom(z float64) float64 {
	z = math.Round(z*100) / 100
	if z < minZoom {
		return minZoom
	}
	if z > maxZoom {
		return maxZoom
	}
	return z
}

func clampLensSize(s int) int {
	if s < minLensSize {
		return minLensSize
	}
	if s > maxLensSize {
		return maxLensSize
	}
	return s
}

func filterLabel() string {
	switch filterMode {
	case filterInvert:
		return "INV"
	case filterGray:
		return "GRY"
	default:
		return "CLR"
	}
}

func tipSlice(ptr *uint16) []uint16 {
	if ptr == nil {
		return nil
	}
	var out []uint16
	for p := ptr; *p != 0; p = (*uint16)(unsafe.Pointer(uintptr(unsafe.Pointer(p)) + 2)) {
		out = append(out, *p)
	}
	return out
}

func updateTrayTip(hwnd uintptr) {
	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = hwnd
	nid.uID = 1
	nid.uFlags = nifTip
	state := "Hidden"
	if lensVisible {
		state = "Active"
	}
	mode := "Follow"
	if detachedMode {
		mode = "Detached"
	}
	if offsetMode {
		mode += "/Offset"
	}
	tip, _ := syscall.UTF16PtrFromString(
		fmt.Sprintf("Go Magnifier [%s·%s·%s] %.2gx · %dpx", state, mode, filterLabel(), zoomFactor, baseLensSize),
	)
	copy(nid.szTip[:], tipSlice(tip))
	procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

func handleCommand(hwnd uintptr, cmd uint16) {
	switch cmd {
	case cmdToggleLens:
		toggleLens(hwnd)
	case cmdZoomIn:
		targetZoom = clampZoom(targetZoom + zoomStep)
		updateTrayTip(hwnd)
		procInvalidateRect.Call(hwnd, 0, 0)
	case cmdZoomOut:
		targetZoom = clampZoom(targetZoom - zoomStep)
		updateTrayTip(hwnd)
		procInvalidateRect.Call(hwnd, 0, 0)
	case cmdSizeUp:
		baseLensSize = clampLensSize(baseLensSize + lensSizeStep)
		repositionAndPaintLens(hwnd)
		updateTrayTip(hwnd)
	case cmdSizeDown:
		baseLensSize = clampLensSize(baseLensSize - lensSizeStep)
		repositionAndPaintLens(hwnd)
		updateTrayTip(hwnd)
	case cmdToggleOffset:
		offsetMode = !offsetMode
		repositionAndPaintLens(hwnd)
		updateTrayTip(hwnd)
	case cmdToggleDetach:
		toggleDetach(hwnd)
	case cmdToggleInvert:
		if filterMode == filterInvert {
			filterMode = filterNone
		} else {
			filterMode = filterInvert
		}
		updateTrayTip(hwnd)
		procInvalidateRect.Call(hwnd, 0, 0)
	case cmdToggleGray:
		if filterMode == filterGray {
			filterMode = filterNone
		} else {
			filterMode = filterGray
		}
		updateTrayTip(hwnd)
		procInvalidateRect.Call(hwnd, 0, 0)
	case cmdReset:
		zoomFactor = initialZoom
		targetZoom = initialZoom
		baseLensSize = initialLensSize
		freezeFrame = false
		frameCaptured = false
		precisionMode = false
		zoomIndicator = true
		lensShape = shapeCircle
		lensOpacity = 255
		borderThickness = 2
		procSetLayeredWindowAttrs.Call(hwnd, 0, 255, lwaAlpha)
		offsetMode = false
		detachedMode = false
		lensCenterSet = false
		filterMode = filterNone
		appliedDiameter = 0
		repositionAndPaintLens(hwnd)
		updateTrayTip(hwnd)
	case cmdFreeze:
		freezeFrame = !freezeFrame
		if !freezeFrame {
			frameCaptured = false
		}
		procInvalidateRect.Call(hwnd, 0, 0)
	case cmdPrecision:
		precisionMode = !precisionMode
		procInvalidateRect.Call(hwnd, 0, 0)
	case cmdIndicator:
		zoomIndicator = !zoomIndicator
		procInvalidateRect.Call(hwnd, 0, 0)
	case cmdShape:
		cycleLensShape(hwnd)
	case cmdOpacity:
		changeOpacity(hwnd)
	case cmdBorder:
		cycleBorder()
		procInvalidateRect.Call(hwnd, 0, 0)
	case cmdExit:
		procPostQuitMessage.Call(0)
	}
}

func showTrayMenu(hwnd uintptr) {
	hMenu, _, _ := procCreatePopupMenu.Call()
	if hMenu == 0 {
		return
	}
	defer procDestroyMenu.Call(hMenu)

	toggleText := "Hide Lens (Ctrl+Alt+M)"
	if !lensVisible {
		toggleText = "Show Lens (Ctrl+Alt+M)"
	}

	offsetFlags := uintptr(mfString)
	if offsetMode {
		offsetFlags |= mfChecked
	}

	invertFlags := uintptr(mfString)
	if filterMode == filterInvert {
		invertFlags |= mfChecked
	}

	grayFlags := uintptr(mfString)
	if filterMode == filterGray {
		grayFlags |= mfChecked
	}

	lToggle, _ := syscall.UTF16PtrFromString(toggleText)
	lOffset, _ := syscall.UTF16PtrFromString("Floating Offset Mode")
	detachText := "Detach From Mouse (Ctrl+Alt+D)"
	if detachedMode {
		detachText = "Follow Mouse (Ctrl+Alt+D)"
	}
	lDetach, _ := syscall.UTF16PtrFromString(detachText)
	lInvert, _ := syscall.UTF16PtrFromString("Invert Colors")
	lGray, _ := syscall.UTF16PtrFromString("Grayscale Filter")
	lZoomIn, _ := syscall.UTF16PtrFromString("Zoom In (+0.25x)  Ctrl+Alt+=")
	lZoomOut, _ := syscall.UTF16PtrFromString("Zoom Out (-0.25x)  Ctrl+Alt+-")
	lSizeUp, _ := syscall.UTF16PtrFromString("Increase Lens Size (+30px)  Ctrl+Alt+Shift+=")
	lSizeDown, _ := syscall.UTF16PtrFromString("Decrease Lens Size (-30px)  Ctrl+Alt+Shift+-")
	lFreeze, _ := syscall.UTF16PtrFromString("Freeze / Unfreeze Image (Ctrl+Alt+F)")
	lPrecision, _ := syscall.UTF16PtrFromString("Precision Mode (Ctrl+Alt+P)")
	lIndicator, _ := syscall.UTF16PtrFromString("Show / Hide Zoom (Ctrl+Alt+H)")
	lShape, _ := syscall.UTF16PtrFromString("Cycle Lens Shape (Ctrl+Alt+L)")
	lOpacity, _ := syscall.UTF16PtrFromString("Cycle Lens Transparency (Ctrl+Alt+T)")
	lBorder, _ := syscall.UTF16PtrFromString("Cycle Border Thickness (Ctrl+Alt+B)")
	lReset, _ := syscall.UTF16PtrFromString("Reset All (Ctrl+Alt+0)")
	lExit, _ := syscall.UTF16PtrFromString("Exit Magnifier")

	procAppendMenuW.Call(hMenu, mfString, cmdToggleLens, uintptr(unsafe.Pointer(lToggle)))
	procAppendMenuW.Call(hMenu, offsetFlags, cmdToggleOffset, uintptr(unsafe.Pointer(lOffset)))
	procAppendMenuW.Call(hMenu, mfString, cmdToggleDetach, uintptr(unsafe.Pointer(lDetach)))
	procAppendMenuW.Call(hMenu, mfSeparator, 0, 0)
	procAppendMenuW.Call(hMenu, invertFlags, cmdToggleInvert, uintptr(unsafe.Pointer(lInvert)))
	procAppendMenuW.Call(hMenu, grayFlags, cmdToggleGray, uintptr(unsafe.Pointer(lGray)))
	procAppendMenuW.Call(hMenu, mfSeparator, 0, 0)
	procAppendMenuW.Call(hMenu, mfString, cmdZoomIn, uintptr(unsafe.Pointer(lZoomIn)))
	procAppendMenuW.Call(hMenu, mfString, cmdZoomOut, uintptr(unsafe.Pointer(lZoomOut)))
	procAppendMenuW.Call(hMenu, mfString, cmdSizeUp, uintptr(unsafe.Pointer(lSizeUp)))
	procAppendMenuW.Call(hMenu, mfString, cmdSizeDown, uintptr(unsafe.Pointer(lSizeDown)))
	procAppendMenuW.Call(hMenu, mfString, cmdFreeze, uintptr(unsafe.Pointer(lFreeze)))
	procAppendMenuW.Call(hMenu, mfString, cmdPrecision, uintptr(unsafe.Pointer(lPrecision)))
	procAppendMenuW.Call(hMenu, mfString, cmdIndicator, uintptr(unsafe.Pointer(lIndicator)))
	procAppendMenuW.Call(hMenu, mfString, cmdShape, uintptr(unsafe.Pointer(lShape)))
	procAppendMenuW.Call(hMenu, mfString, cmdOpacity, uintptr(unsafe.Pointer(lOpacity)))
	procAppendMenuW.Call(hMenu, mfString, cmdBorder, uintptr(unsafe.Pointer(lBorder)))
	procAppendMenuW.Call(hMenu, mfString, cmdReset, uintptr(unsafe.Pointer(lReset)))
	procAppendMenuW.Call(hMenu, mfSeparator, 0, 0)
	procAppendMenuW.Call(hMenu, mfString, cmdExit, uintptr(unsafe.Pointer(lExit)))

	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))

	procSetForegroundWindow.Call(hwnd)
	cmd, _, _ := procTrackPopupMenu.Call(
		hMenu,
		tpmReturnCmd|tpmBottomAlign,
		uintptr(pt.x),
		uintptr(pt.y),
		0,
		hwnd,
		0,
	)

	if cmd != 0 {
		handleCommand(hwnd, uint16(cmd))
	}
}

func isKeyDown(vk uintptr) bool {
	state, _, _ := procGetAsyncKeyState.Call(vk)
	return (state & 0x8000) != 0
}

func readMouseHookData(ptr unsafe.Pointer) msLLHookStruct {
	if ptr == nil {
		return msLLHookStruct{}
	}
	return *(*msLLHookStruct)(ptr)
}

func lowLevelMouseProc(nCode int32, wParam uintptr, lParam uintptr) uintptr {
	if nCode >= 0 && lParam != 0 && lensWnd != 0 {
		hookData := readMouseHookData(unsafe.Pointer(lParam))

		// Middle-click anywhere toggles the magnifier on or off.
		if wParam == wmMButtonUp {
			toggleLens(lensWnd)
			return 1
		}

		// Right-click closes the app only when it lands inside the lens.
		if wParam == wmRButtonUp && lensVisible && pointInsideLens(lensWnd, hookData.pt) {
			procPostMessageW.Call(lensWnd, wmClose, 0, 0)
			return 1
		}

		if wParam == wmMouseWheel && lensVisible {
			delta := int16((hookData.mouseData >> 16) & 0xFFFF)
			dir := 0
			if delta > 0 {
				dir = 1
			} else if delta < 0 {
				dir = -1
			}

			if dir != 0 {
				ctrlDown := isKeyDown(vkControl)
				altDown := isKeyDown(vkMenu)

				// Ctrl+Alt+wheel changes lens diameter. Alt+wheel changes zoom.
				if ctrlDown && altDown {
					baseLensSize = clampLensSize(baseLensSize + dir*lensSizeStep)
					repositionAndPaintLens(lensWnd)
					updateTrayTip(lensWnd)
					return 1
				}
				if altDown && !ctrlDown {
					targetZoom = clampZoom(targetZoom + float64(dir)*zoomStep)
					updateTrayTip(lensWnd)
					procInvalidateRect.Call(lensWnd, 0, 0)
					return 1
				}
			}
		}
	}
	ret, _, _ := procCallNextHookEx.Call(0, uintptr(nCode), wParam, lParam)
	return ret
}

func drawLensOverlay(memDC uintptr, diameter int32) {
	if !zoomIndicator {
		return
	}
	// Minimal overlay: only the zoom factor is displayed.
	zoomText := fmt.Sprintf("%.2gx", zoomFactor)
	zoomW := int32(58)
	zoomH := int32(22)
	left := (diameter - zoomW) / 2
	bottom := diameter - 14
	top := bottom - zoomH
	right := left + zoomW

	if badgeBrushHandle == 0 {
		badgeBrushHandle, _, _ = procCreateSolidBrush.Call(0x00241C16)
	}
	if badgePenHandle == 0 {
		badgePenHandle, _, _ = procCreatePen.Call(psSolid, 1, 0x00F6823B)
	}
	oldBrush, _, _ := procSelectObject.Call(memDC, badgeBrushHandle)
	oldPen, _, _ := procSelectObject.Call(memDC, badgePenHandle)
	procRoundRect.Call(memDC, uintptr(left), uintptr(top), uintptr(right), uintptr(bottom), 10, 10)

	procSetBkMode.Call(memDC, transparentBk)
	procSetTextColor.Call(memDC, 0x00F8FAFC)
	zoomPtr, _ := syscall.UTF16PtrFromString(zoomText)
	zoomRect := rect{left: left, top: top, right: right, bottom: bottom}
	procDrawTextW.Call(
		memDC,
		uintptr(unsafe.Pointer(zoomPtr)),
		uintptr(len([]rune(zoomText))),
		uintptr(unsafe.Pointer(&zoomRect)),
		dtCenter|dtVCenter|dtSingleLine,
	)

	procSelectObject.Call(memDC, oldPen)
	procSelectObject.Call(memDC, oldBrush)
}

func ensureBuffers(hdc uintptr, diameter int32) bool {
	if diameter <= 0 {
		return false
	}
	if bufferDC != 0 && bufferDiameter == diameter {
		return true
	}
	if bufferDC != 0 {
		if bufferOldBitmap != 0 {
			procSelectObject.Call(bufferDC, bufferOldBitmap)
		}
		if bufferBitmap != 0 {
			procDeleteObject.Call(bufferBitmap)
		}
		procDeleteDC.Call(bufferDC)
	}
	bufferDC, _, _ = procCreateCompatibleDC.Call(hdc)
	if bufferDC == 0 {
		return false
	}
	bufferBitmap, _, _ = procCreateCompatibleBmp.Call(hdc, uintptr(diameter), uintptr(diameter))
	if bufferBitmap == 0 {
		procDeleteDC.Call(bufferDC)
		bufferDC = 0
		return false
	}
	bufferOldBitmap, _, _ = procSelectObject.Call(bufferDC, bufferBitmap)
	if bufferOldBitmap == 0 || bufferOldBitmap == ^uintptr(0) {
		procDeleteObject.Call(bufferBitmap)
		procDeleteDC.Call(bufferDC)
		bufferDC, bufferBitmap, bufferOldBitmap = 0, 0, 0
		return false
	}
	bufferDiameter = diameter
	return true
}

func ensureFilterBuffer(hdc uintptr, diameter int32) bool {
	if filterDC != 0 && filterDiameter == diameter && filterBits != nil {
		return true
	}
	if filterDC != 0 {
		if filterOldBitmap != 0 {
			procSelectObject.Call(filterDC, filterOldBitmap)
		}
		if filterBitmap != 0 {
			procDeleteObject.Call(filterBitmap)
		}
		procDeleteDC.Call(filterDC)
	}
	filterDC, _, _ = procCreateCompatibleDC.Call(hdc)
	if filterDC == 0 {
		return false
	}
	var bmi bitmapInfo
	bmi.bmiHeader.biSize = uint32(unsafe.Sizeof(bmi.bmiHeader))
	bmi.bmiHeader.biWidth = diameter
	bmi.bmiHeader.biHeight = -diameter
	bmi.bmiHeader.biPlanes = 1
	bmi.bmiHeader.biBitCount = 32
	bmi.bmiHeader.biCompression = biRGB
	var bits unsafe.Pointer
	filterBitmap, _, _ = procCreateDIBSection.Call(filterDC, uintptr(unsafe.Pointer(&bmi)), dibRGBColors, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if filterBitmap == 0 || bits == nil {
		procDeleteDC.Call(filterDC)
		filterDC = 0
		filterBitmap = 0
		return false
	}
	filterOldBitmap, _, _ = procSelectObject.Call(filterDC, filterBitmap)
	filterBits = bits
	filterDiameter = diameter
	return true
}

func releaseBuffers() {
	if bufferDC != 0 {
		if bufferOldBitmap != 0 {
			procSelectObject.Call(bufferDC, bufferOldBitmap)
		}
		if bufferBitmap != 0 {
			procDeleteObject.Call(bufferBitmap)
		}
		procDeleteDC.Call(bufferDC)
	}
	if filterDC != 0 {
		if filterOldBitmap != 0 {
			procSelectObject.Call(filterDC, filterOldBitmap)
		}
		if filterBitmap != 0 {
			procDeleteObject.Call(filterBitmap)
		}
		procDeleteDC.Call(filterDC)
	}
	bufferDC, bufferBitmap, bufferOldBitmap, bufferDiameter = 0, 0, 0, 0
	filterDC, filterBitmap, filterOldBitmap, filterDiameter = 0, 0, 0, 0
	filterBits = nil
	for _, obj := range []uintptr{borderPenHandle, precisionPenHandle, badgeBrushHandle, badgePenHandle} {
		if obj != 0 {
			procDeleteObject.Call(obj)
		}
	}
	borderPenHandle, precisionPenHandle, badgeBrushHandle, badgePenHandle = 0, 0, 0, 0
}

func applyCachedColorFilter(memDC uintptr, diameter int32) {
	if filterMode == filterNone || !ensureFilterBuffer(memDC, diameter) {
		return
	}
	procBitBlt.Call(filterDC, 0, 0, uintptr(diameter), uintptr(diameter), memDC, 0, 0, srccopy)
	buf := unsafe.Slice((*byte)(filterBits), int(diameter)*int(diameter)*4)
	for i := 0; i < len(buf); i += 4 {
		b, g, r := buf[i], buf[i+1], buf[i+2]
		switch filterMode {
		case filterInvert:
			buf[i], buf[i+1], buf[i+2] = 255-b, 255-g, 255-r
		case filterGray:
			lum := uint8(math.Round(0.299*float64(r) + 0.587*float64(g) + 0.114*float64(b)))
			buf[i], buf[i+1], buf[i+2] = lum, lum, lum
		}
	}
	procBitBlt.Call(memDC, 0, 0, uintptr(diameter), uintptr(diameter), filterDC, 0, 0, srccopy)
}

func drawLensBorder(hdc uintptr, diameter int32) {
	if borderThickness <= 0 {
		return
	}
	if borderPenHandle == 0 {
		borderPenHandle, _, _ = procCreatePen.Call(psSolid, uintptr(borderThickness), uintptr(borderColor))
	}
	if borderPenHandle == 0 {
		return
	}
	oldPen, _, _ := procSelectObject.Call(hdc, borderPenHandle)
	stockBrush, _, _ := procGetStockObject.Call(nullBrush)
	oldBrush, _, _ := procSelectObject.Call(hdc, stockBrush)
	switch lensShape {
	case shapeSquare:
		procRectangle.Call(hdc, 0, 0, uintptr(diameter), uintptr(diameter))
	case shapeRound:
		r := uintptr(diameter / 5)
		procRoundRect.Call(hdc, 0, 0, uintptr(diameter), uintptr(diameter), r, r)
	default:
		procEllipse.Call(hdc, 0, 0, uintptr(diameter), uintptr(diameter))
	}
	procSelectObject.Call(hdc, oldBrush)
	procSelectObject.Call(hdc, oldPen)
}

func drawPrecisionOverlay(hdc uintptr, diameter int32) {
	if !precisionMode {
		return
	}
	if precisionPenHandle == 0 {
		precisionPenHandle, _, _ = procCreatePen.Call(psSolid, 1, 0x0000FFFF)
	}
	if precisionPenHandle == 0 {
		return
	}
	oldPen, _, _ := procSelectObject.Call(hdc, precisionPenHandle)
	stockBrush, _, _ := procGetStockObject.Call(nullBrush)
	oldBrush, _, _ := procSelectObject.Call(hdc, stockBrush)
	c := diameter / 2
	procMoveToEx.Call(hdc, uintptr(c-12), uintptr(c), 0)
	procLineTo.Call(hdc, uintptr(c+13), uintptr(c))
	procMoveToEx.Call(hdc, uintptr(c), uintptr(c-12), 0)
	procLineTo.Call(hdc, uintptr(c), uintptr(c+13))
	procEllipse.Call(hdc, uintptr(c-3), uintptr(c-3), uintptr(c+4), uintptr(c+4))
	procSelectObject.Call(hdc, oldBrush)
	procSelectObject.Call(hdc, oldPen)
}

func animateZoom(now time.Time) bool {
	if math.Abs(zoomFactor-targetZoom) < 0.005 {
		changed := zoomFactor != targetZoom
		zoomFactor = targetZoom
		return changed
	}
	dt := now.Sub(lastFrame).Seconds()
	if dt <= 0 {
		dt = 0.016
	}
	// Exponential easing, independent of frame rate.
	alpha := 1 - math.Exp(-14*dt)
	zoomFactor += (targetZoom - zoomFactor) * alpha
	return true
}

func cycleLensShape(hwnd uintptr) {
	lensShape = (lensShape + 1) % 3
	appliedDiameter = 0
	repositionAndPaintLens(hwnd)
}

func changeOpacity(hwnd uintptr) {
	switch lensOpacity {
	case 255:
		lensOpacity = 220
	case 220:
		lensOpacity = 180
	case 180:
		lensOpacity = 140
	default:
		lensOpacity = 255
	}
	procSetLayeredWindowAttrs.Call(hwnd, 0, uintptr(lensOpacity), lwaAlpha)
	procInvalidateRect.Call(hwnd, 0, 0)
}

func cycleBorder() {
	borderThickness = (borderThickness + 1) % 6
	if borderPenHandle != 0 {
		procDeleteObject.Call(borderPenHandle)
		borderPenHandle = 0
	}
}

func wndProc(hwnd uintptr, uMsg uint32, wParam, lParam uintptr) uintptr {
	switch uMsg {
	case wmHotkey:
		switch wParam {
		case hotkeyToggleLens:
			toggleLens(hwnd)
		case hotkeyZoomIn:
			handleCommand(hwnd, cmdZoomIn)
		case hotkeyZoomOut:
			handleCommand(hwnd, cmdZoomOut)
		case hotkeySizeUp:
			handleCommand(hwnd, cmdSizeUp)
		case hotkeySizeDown:
			handleCommand(hwnd, cmdSizeDown)
		case hotkeyDetach:
			toggleDetach(hwnd)
		case hotkeyInvert:
			handleCommand(hwnd, cmdToggleInvert)
		case hotkeyGray:
			handleCommand(hwnd, cmdToggleGray)
		case hotkeyReset:
			handleCommand(hwnd, cmdReset)
		case hotkeyFreeze:
			handleCommand(hwnd, cmdFreeze)
		case hotkeyPrecision:
			handleCommand(hwnd, cmdPrecision)
		case hotkeyIndicator:
			handleCommand(hwnd, cmdIndicator)
		case hotkeyShape:
			handleCommand(hwnd, cmdShape)
		case hotkeyOpacity:
			handleCommand(hwnd, cmdOpacity)
		case hotkeyBorder:
			handleCommand(hwnd, cmdBorder)
		}
		return 0

	case wmClose:
		procShowWindow.Call(hwnd, swHide)
		// DestroyWindow triggers WM_DESTROY and exits the message loop.
		procDestroyWindow.Call(hwnd)
		return 0

	case wmTrayIcon:
		event := uint32(lParam)
		if event == wmRButtonUp || event == wmLButtonDblClk {
			showTrayMenu(hwnd)
			return 0
		}

	case wmCommand:
		handleCommand(hwnd, uint16(wParam&0xFFFF))
		return 0

	case wmPaint:
		var ps paintStruct
		hdcWin, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		if hdcWin == 0 {
			return 0
		}
		hdcScr, _, _ := procGetDC.Call(0)
		if hdcScr == 0 {
			procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
			return 0
		}
		pt := lensCenter
		if !lensCenterSet || !detachedMode {
			if ret, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); ret != 0 {
				lensCenter = pt
				lensCenterSet = true
			}
		}
		diameter := currentLensDiameter(hwnd)
		if !ensureBuffers(hdcWin, diameter) {
			procReleaseDC.Call(0, hdcScr)
			procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
			return 0
		}
		if !freezeFrame || !frameCaptured {
			srcSize := int32(math.Round(float64(diameter) / zoomFactor))
			if srcSize < 1 {
				srcSize = 1
			}
			srcX, srcY := pt.x-srcSize/2, pt.y-srcSize/2
			procSetStretchBltMode.Call(bufferDC, halftone)
			procSetBrushOrgEx.Call(bufferDC, 0, 0, 0)
			procStretchBlt.Call(bufferDC, 0, 0, uintptr(diameter), uintptr(diameter), hdcScr, uintptr(srcX), uintptr(srcY), uintptr(srcSize), uintptr(srcSize), srccopy)
			applyCachedColorFilter(bufferDC, diameter)
			frameCaptured = true
			lastPaintZoom = zoomFactor
			lastPaintCenter = pt
			lastPaintFilter = filterMode
		}
		procBitBlt.Call(hdcWin, 0, 0, uintptr(diameter), uintptr(diameter), bufferDC, 0, 0, srccopy)
		drawLensOverlay(hdcWin, diameter)
		drawLensBorder(hdcWin, diameter)
		drawPrecisionOverlay(hdcWin, diameter)
		procReleaseDC.Call(0, hdcScr)
		procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		return 0

	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}

	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(uMsg), wParam, lParam)
	return ret
}

func registerHotkeys(hwnd uintptr) []int {
	mods := uintptr(modControl | modAlt)
	bindings := []struct {
		id             int
		modifiers, key uintptr
	}{
		{hotkeyToggleLens, mods, 'M'},
		{hotkeyZoomIn, mods, vkOemPlus},
		{hotkeyZoomOut, mods, vkOemMinus},
		{hotkeySizeUp, mods | modShift, vkOemPlus},
		{hotkeySizeDown, mods | modShift, vkOemMinus},
		{hotkeyDetach, mods, vkD},
		{hotkeyInvert, mods, vkI},
		{hotkeyGray, mods, vkG},
		{hotkeyReset, mods, vk0},
		{hotkeyFreeze, mods, 'F'},
		{hotkeyPrecision, mods, 'P'},
		{hotkeyIndicator, mods, 'H'},
		{hotkeyShape, mods, 'L'},
		{hotkeyOpacity, mods, 'T'},
		{hotkeyBorder, mods, 'B'},
	}
	registered := make([]int, 0, len(bindings))
	for _, b := range bindings {
		if ret, _, _ := procRegisterHotKey.Call(hwnd, uintptr(b.id), b.modifiers, b.key); ret != 0 {
			registered = append(registered, b.id)
		}
	}
	return registered
}

func unregisterHotkeys(hwnd uintptr, ids []int) {
	for _, id := range ids {
		procUnregisterHotKey.Call(hwnd, uintptr(id))
	}
}

func addTrayIcon(hwnd uintptr) {
	icon, _, _ := procLoadIconW.Call(0, idiApplication)
	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = hwnd
	nid.uID = 1
	nid.uFlags = nifMessage | nifIcon | nifTip
	nid.uCallbackMessage = wmTrayIcon
	nid.hIcon = icon
	tip, _ := syscall.UTF16PtrFromString(
		fmt.Sprintf("Go Magnifier [Active·Follow·%s] %.2gx · %dpx", filterLabel(), zoomFactor, baseLensSize),
	)
	copy(nid.szTip[:], tipSlice(tip))
	procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
}

func removeTrayIcon(hwnd uintptr) {
	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = hwnd
	nid.uID = 1
	procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
}

func main() {
	enableDpiAwareness()

	className, _ := syscall.UTF16PtrFromString("GoCircularMagnifierV9")
	emptyTitle, _ := syscall.UTF16PtrFromString("")

	var hInstance uintptr
	if mod, _, _ := procGetModuleHandleW.Call(0); mod != 0 {
		hInstance = mod
	}

	wc := wndClassW{
		lpfnWndProc:   syscall.NewCallback(wndProc),
		hInstance:     hInstance,
		lpszClassName: className,
	}
	if atom, _, _ := procRegisterClassW.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 {
		return
	}

	exStyle := uintptr(wsExTopmost | wsExLayered | wsExTransparent | wsExToolWindow)
	hwnd, _, _ := procCreateWindowExW.Call(
		exStyle,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(emptyTitle)),
		uintptr(wsPopup),
		0, 0, initialLensSize, initialLensSize,
		0, 0, hInstance, 0,
	)
	if hwnd == 0 {
		return
	}
	lensWnd = hwnd
	defer releaseBuffers()

	procSetLayeredWindowAttrs.Call(hwnd, 0, uintptr(lensOpacity), lwaAlpha)
	procSetWindowDisplayAffinity.Call(hwnd, wdaExcludeFromCapture)
	repositionAndPaintLens(hwnd)
	procShowWindow.Call(hwnd, swShow)

	registeredHotkeys := registerHotkeys(hwnd)
	defer unregisterHotkeys(hwnd, registeredHotkeys)

	addTrayIcon(hwnd)
	defer removeTrayIcon(hwnd)

	hook, _, _ := procSetWindowsHookExW.Call(
		whMouseLL,
		syscall.NewCallback(lowLevelMouseProc),
		hInstance,
		0,
	)
	mouseHook = hook
	if mouseHook == 0 {
		// The magnifier still works, but right-click-close and wheel shortcuts
		// require the low-level mouse hook.
	}
	defer func() {
		if mouseHook != 0 {
			procUnhookWindowsHookEx.Call(mouseHook)
		}
	}()

	var m msg
	lastTick := time.Now()
	lastFrame = lastTick
	lastMouseMove = lastTick
	var previousCursor point
	var havePreviousCursor bool

	for {
		for {
			hasMsg, _, _ := procPeekMessageW.Call(
				uintptr(unsafe.Pointer(&m)),
				0, 0, 0, pmRemove,
			)
			if hasMsg == 0 {
				break
			}
			if m.message == wmQuit {
				return
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}

		now := time.Now()
		var cursor point
		if ret, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&cursor))); ret != 0 {
			if !havePreviousCursor || cursor.x != previousCursor.x || cursor.y != previousCursor.y {
				lastMouseMove = now
				previousCursor = cursor
				havePreviousCursor = true
			}
		}
		animating := animateZoom(now)
		interval := 120 * time.Millisecond
		if now.Sub(lastMouseMove) < 700*time.Millisecond || animating {
			interval = 8 * time.Millisecond
		}
		if now.Sub(lastTick) >= interval {
			lastTick = now
			lastFrame = now
			if animating {
				procInvalidateRect.Call(hwnd, 0, 0)
			}
			repositionAndPaintLens(hwnd)
		}

		time.Sleep(time.Millisecond)
	}
}
