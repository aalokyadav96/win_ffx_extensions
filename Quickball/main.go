package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func init() {
	runtime.LockOSThread()
}

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procGetModuleHandleW        = kernel32.NewProc("GetModuleHandleW")
	procRegisterClassExW        = user32.NewProc("RegisterClassExW")
	procCreateWindowExW         = user32.NewProc("CreateWindowExW")
	procDefWindowProcW          = user32.NewProc("DefWindowProcW")
	procGetMessageW             = user32.NewProc("GetMessageW")
	procTranslateMessage        = user32.NewProc("TranslateMessage")
	procDispatchMessageW        = user32.NewProc("DispatchMessageW")
	procPostQuitMessage         = user32.NewProc("PostQuitMessage")
	procDestroyWindow           = user32.NewProc("DestroyWindow")
	procBeginPaint              = user32.NewProc("BeginPaint")
	procEndPaint                = user32.NewProc("EndPaint")
	procInvalidateRect          = user32.NewProc("InvalidateRect")
	procSetWindowPos            = user32.NewProc("SetWindowPos")
	procGetCursorPos            = user32.NewProc("GetCursorPos")
	procSetCapture              = user32.NewProc("SetCapture")
	procReleaseCapture          = user32.NewProc("ReleaseCapture")
	procLoadCursorW             = user32.NewProc("LoadCursorW")
	procSetLayeredWindowAttribs = user32.NewProc("SetLayeredWindowAttributes")
	procSetTimer                = user32.NewProc("SetTimer")
	procKillTimer               = user32.NewProc("KillTimer")
	procGetSystemMetrics        = user32.NewProc("GetSystemMetrics")
	procFillRect                = user32.NewProc("FillRect")
	procTrackMouseEvent         = user32.NewProc("TrackMouseEvent")
	procRegisterHotKey          = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey        = user32.NewProc("UnregisterHotKey")
	procKeybdEvent              = user32.NewProc("keybd_event")
	procLockWorkStation         = user32.NewProc("LockWorkStation")
	procOpenClipboard           = user32.NewProc("OpenClipboard")
	procCloseClipboard          = user32.NewProc("CloseClipboard")
	procEmptyClipboard          = user32.NewProc("EmptyClipboard")
	procSetClipboardData        = user32.NewProc("SetClipboardData")
	procGlobalAlloc             = kernel32.NewProc("GlobalAlloc")
	procGlobalLock              = kernel32.NewProc("GlobalLock")
	procGlobalUnlock            = kernel32.NewProc("GlobalUnlock")

	procCreateSolidBrush    = gdi32.NewProc("CreateSolidBrush")
	procCreatePen           = gdi32.NewProc("CreatePen")
	procSelectObject        = gdi32.NewProc("SelectObject")
	procDeleteObject        = gdi32.NewProc("DeleteObject")
	procEllipse             = gdi32.NewProc("Ellipse")
	procRoundRect           = gdi32.NewProc("RoundRect")
	procSetBkMode           = gdi32.NewProc("SetBkMode")
	procSetTextColor        = gdi32.NewProc("SetTextColor")
	procDrawTextW           = user32.NewProc("DrawTextW")
	procCreateFontW         = gdi32.NewProc("CreateFontW")
	procCreateCompatibleDC  = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBmp = gdi32.NewProc("CreateCompatibleBitmap")
	procDeleteDC            = gdi32.NewProc("DeleteDC")
	procBitBlt              = gdi32.NewProc("BitBlt")
)

const (
	WS_POPUP      = 0x80000000
	WS_VISIBLE    = 0x10000000
	WS_EX_TOPMOST = 0x00000008
	WS_EX_TOOLWIN = 0x00000080
	WS_EX_LAYERED = 0x00080000

	LWA_COLORKEY = 0x00000001

	WM_DESTROY     = 0x0002
	WM_PAINT       = 0x000F
	WM_ACTIVATE    = 0x0006
	WM_KEYDOWN     = 0x0100
	WM_TIMER       = 0x0113
	WM_HOTKEY      = 0x0312
	WM_MOUSEMOVE   = 0x0200
	WM_LBUTTONDOWN = 0x0201
	WM_LBUTTONUP   = 0x0202
	WM_RBUTTONUP   = 0x0205
	WM_MOUSELEAVE  = 0x02A3

	WA_INACTIVE = 0

	SWP_NOSIZE     = 0x0001
	SWP_NOZORDER   = 0x0004
	SWP_NOACTIVATE = 0x0010

	IDC_HAND       = 32649
	TRANSPARENT_BK = 1
	DT_CENTER      = 0x00000001
	DT_VCENTER     = 0x00000004
	DT_SINGLELINE  = 0x00000020

	PS_SOLID = 0
	SRCCOPY  = 0x00CC0020

	SM_CXSCREEN = 0
	SM_CYSCREEN = 1

	VK_ESCAPE             = 0x1B
	VK_VOLUME_MUTE        = 0xAD
	VK_MEDIA_PLAY_PAUSE   = 0xB3
	KEYEVENTF_EXTENDEDKEY = 0x0001
	KEYEVENTF_KEYUP       = 0x0002

	MOD_ALT     = 0x0001
	MOD_CONTROL = 0x0002
	MOD_SHIFT   = 0x0004
	HOTKEY_ID   = 101

	CF_UNICODETEXT = 13
	GMEM_MOVEABLE  = 0x0002

	TME_LEAVE     = 0x00000002
	ANIM_TIMER_ID = 1
	ANIM_INTERVAL = 16
	COLOR_KEY_BGR = 0x00FF00FF
)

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

type POINT struct {
	X, Y int32
}

type RECT struct {
	Left, Top, Right, Bottom int32
}

type PAINTSTRUCT struct {
	Hdc         windows.Handle
	FErase      int32
	RcPaint     RECT
	FRestore    int32
	FIncUpdate  int32
	RgbReserved [32]byte
}

type MSG struct {
	Hwnd    windows.Handle
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      POINT
}

type TRACKMOUSEEVENT struct {
	CbSize      uint32
	DwFlags     uint32
	HwndTrack   windows.Handle
	DwHoverTime uint32
}

// ActionConfig defines a configurable quick action loaded from config.json.
// Supported types: "app", "url", "folder", "media", "volume", "lock", "clipboard", "page_next", "quit".
type ActionConfig struct {
	Label   string `json:"label"`
	Tooltip string `json:"tooltip"`
	Color   string `json:"color"` // Hex "#RRGGBB"
	Type    string `json:"type"`
	Target  string `json:"target"`
}

type AppConfig struct {
	PosX  int32            `json:"pos_x"`
	PosY  int32            `json:"pos_y"`
	Pages [][]ActionConfig `json:"pages"`
}

var (
	expanded     = false
	animProgress = 0.0
	currentPage  = 0

	dragging  = false
	movedFar  = false
	dragStart POINT
	winPos    = POINT{X: 1180, Y: 380}

	hoveredIdx  = -2 // -2 = none, -1 = main ball, 0..N-1 = active page action
	tracking    = false
	handCursor  windows.Handle
	uiFont      windows.Handle
	tooltipFont windows.Handle

	ballRadius = int32(28)
	subRadius  = int32(23)
	arcDist    = 88.0
	winW       = int32(340)
	winH       = int32(300)

	appConfig AppConfig
)

func defaultConfig() AppConfig {
	home, _ := os.UserHomeDir()
	downloads := filepath.Join(home, "Downloads")
	return AppConfig{
		PosX: 1180,
		PosY: 380,
		Pages: [][]ActionConfig{
			{
				{Label: "SET", Tooltip: "Settings", Color: "#3E566E", Type: "app", Target: "ms-settings:"},
				{Label: "TXT", Tooltip: "Notepad", Color: "#325B7A", Type: "app", Target: "notepad.exe"},
				{Label: "CALC", Tooltip: "Calculator", Color: "#30686A", Type: "app", Target: "calc.exe"},
				{Label: "DIR", Tooltip: "Downloads Folder", Color: "#466B52", Type: "folder", Target: downloads},
				{Label: "...", Tooltip: "More Actions (Page 2)", Color: "#5A4E6E", Type: "page_next", Target: ""},
			},
			{
				{Label: "PLAY", Tooltip: "Media Play / Pause", Color: "#386378", Type: "media", Target: "play_pause"},
				{Label: "MUTE", Tooltip: "Toggle Mute", Color: "#6E4A3A", Type: "volume", Target: "mute"},
				{Label: "COPY", Tooltip: "Copy Greeting Snippet", Color: "#3E695B", Type: "clipboard", Target: "Hello! Ready when you are."},
				{Label: "LOCK", Tooltip: "Lock PC", Color: "#6E3E48", Type: "lock", Target: ""},
				{Label: "...", Tooltip: "Back to Page 1", Color: "#5A4E6E", Type: "page_next", Target: ""},
			},
		},
	}
}

func configPath() string {
	base, err := os.UserConfigDir()
	if err != nil {
		return "config.json"
	}
	return filepath.Join(base, "QuickBall", "config.json")
}

func loadConfig() {
	appConfig = defaultConfig()
	path := configPath()
	data, err := os.ReadFile(path)
	if err != nil {
		saveConfig()
		return
	}
	var loaded AppConfig
	if err := json.Unmarshal(data, &loaded); err == nil && len(loaded.Pages) > 0 {
		appConfig = loaded
	}
	winPos = POINT{X: appConfig.PosX, Y: appConfig.PosY}
}

func saveConfig() {
	appConfig.PosX = winPos.X
	appConfig.PosY = winPos.Y
	path := configPath()
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	if raw, err := json.MarshalIndent(appConfig, "", "  "); err == nil {
		_ = os.WriteFile(path, raw, 0o644)
	}
}

func activeActions() []ActionConfig {
	if len(appConfig.Pages) == 0 {
		return nil
	}
	if currentPage < 0 || currentPage >= len(appConfig.Pages) {
		currentPage = 0
	}
	return appConfig.Pages[currentPage]
}

func parseHexToBGR(hexStr string) uint32 {
	var r, g, b uint8
	if _, err := fmt.Sscanf(hexStr, "#%02x%02x%02x", &r, &g, &b); err != nil {
		return 0x00604A3A
	}
	return (uint32(b) << 16) | (uint32(g) << 8) | uint32(r)
}

func sendMediaKey(vk byte) {
	ext := uintptr(0)
	if vk == VK_MEDIA_PLAY_PAUSE || vk == VK_VOLUME_MUTE {
		ext = KEYEVENTF_EXTENDEDKEY
	}
	_, _, _ = procKeybdEvent.Call(uintptr(vk), 0, ext, 0)
	_, _, _ = procKeybdEvent.Call(uintptr(vk), 0, ext|KEYEVENTF_KEYUP, 0)
}

func setClipboardText(text string) error {
	u16, err := syscall.UTF16FromString(text)
	if err != nil {
		return err
	}
	byteLen := uintptr(len(u16) * 2)

	hMem, _, _ := procGlobalAlloc.Call(GMEM_MOVEABLE, byteLen)
	if hMem == 0 {
		return fmt.Errorf("GlobalAlloc failed")
	}
	ptr, _, _ := procGlobalLock.Call(hMem)
	if ptr == 0 {
		return fmt.Errorf("GlobalLock failed")
	}
	dst := unsafe.Slice((*uint16)(unsafe.Pointer(ptr)), len(u16))
	copy(dst, u16)
	_, _, _ = procGlobalUnlock.Call(hMem)

	ok, _, _ := procOpenClipboard.Call(0)
	if ok == 0 {
		return fmt.Errorf("OpenClipboard failed")
	}
	defer procCloseClipboard.Call()
	_, _, _ = procEmptyClipboard.Call()
	_, _, _ = procSetClipboardData.Call(CF_UNICODETEXT, hMem)
	return nil
}

func executeAction(hwnd windows.Handle, act ActionConfig) {
	switch act.Type {
	case "app", "url":
		if act.Target != "" {
			_ = exec.Command("cmd", "/c", "start", "", act.Target).Start()
		}
	case "folder":
		target := act.Target
		if target == "" {
			target, _ = os.UserHomeDir()
		}
		_ = exec.Command("explorer.exe", target).Start()
	case "media":
		sendMediaKey(VK_MEDIA_PLAY_PAUSE)
	case "volume":
		sendMediaKey(VK_VOLUME_MUTE)
	case "lock":
		_, _, _ = procLockWorkStation.Call()
	case "clipboard":
		_ = setClipboardText(act.Target)
	case "page_next":
		if len(appConfig.Pages) > 1 {
			currentPage = (currentPage + 1) % len(appConfig.Pages)
			hoveredIdx = -2
			setExpanded(hwnd, true)
			_, _, _ = procInvalidateRect.Call(uintptr(hwnd), 0, 0)
		}
	case "quit":
		_, _, _ = procDestroyWindow.Call(uintptr(hwnd))
	}
}

func centerInWin() POINT {
	return POINT{X: winW / 2, Y: winH / 2}
}

func easeOutCubic(t float64) float64 {
	return 1 - math.Pow(1-t, 3)
}

func subButtonCenter(idx, total int, progress float64) POINT {
	c := centerInWin()
	screenW, _, _ := procGetSystemMetrics.Call(SM_CXSCREEN)
	fanRight := (winPos.X + c.X) < int32(screenW)/2

	var startDeg, endDeg float64
	if fanRight {
		startDeg, endDeg = -82.0, 82.0
	} else {
		startDeg, endDeg = 98.0, 262.0
	}

	var deg float64
	if total <= 1 {
		if fanRight {
			deg = 0
		} else {
			deg = 180
		}
	} else {
		deg = startDeg + (endDeg-startDeg)*float64(idx)/float64(total-1)
	}

	dist := arcDist * easeOutCubic(progress)
	rad := deg * math.Pi / 180.0
	return POINT{
		X: c.X + int32(math.Round(math.Cos(rad)*dist)),
		Y: c.Y + int32(math.Round(math.Sin(rad)*dist)),
	}
}

func hitCircle(pt, center POINT, radius int32) bool {
	dx := float64(pt.X - center.X)
	dy := float64(pt.Y - center.Y)
	return (dx*dx + dy*dy) <= float64(radius*radius)
}

func brightenBGR(bgr uint32, delta int) uint32 {
	b := int((bgr >> 16) & 0xFF)
	g := int((bgr >> 8) & 0xFF)
	r := int(bgr & 0xFF)
	clamp := func(v int) uint32 {
		if v > 255 {
			return 255
		}
		if v < 0 {
			return 0
		}
		return uint32(v)
	}
	return (clamp(b+delta) << 16) | (clamp(g+delta) << 8) | clamp(r+delta)
}

func setExpanded(hwnd windows.Handle, open bool) {
	expanded = open
	_, _, _ = procSetTimer.Call(uintptr(hwnd), ANIM_TIMER_ID, ANIM_INTERVAL, 0)
}

func clampToScreen() {
	screenW, _, _ := procGetSystemMetrics.Call(SM_CXSCREEN)
	screenH, _, _ := procGetSystemMetrics.Call(SM_CYSCREEN)
	c := centerInWin()

	minX := ballRadius - c.X + 8
	maxX := int32(screenW) - c.X - ballRadius - 8
	minY := ballRadius - c.Y + 8
	maxY := int32(screenH) - c.Y - ballRadius - 8

	if winPos.X < minX {
		winPos.X = minX
	} else if winPos.X > maxX {
		winPos.X = maxX
	}
	if winPos.Y < minY {
		winPos.Y = minY
	} else if winPos.Y > maxY {
		winPos.Y = maxY
	}
}

func drawCircleWithLabel(hdc windows.Handle, center POINT, r int32, bgColor, borderColor uint32, label string) {
	if r <= 2 {
		return
	}
	brush, _, _ := procCreateSolidBrush.Call(uintptr(bgColor))
	pen, _, _ := procCreatePen.Call(PS_SOLID, 2, uintptr(borderColor))
	oldBrush, _, _ := procSelectObject.Call(uintptr(hdc), brush)
	oldPen, _, _ := procSelectObject.Call(uintptr(hdc), pen)

	_, _, _ = procEllipse.Call(
		uintptr(hdc),
		uintptr(center.X-r), uintptr(center.Y-r),
		uintptr(center.X+r), uintptr(center.Y+r),
	)

	_, _, _ = procSelectObject.Call(uintptr(hdc), oldPen)
	_, _, _ = procSelectObject.Call(uintptr(hdc), oldBrush)
	_, _, _ = procDeleteObject.Call(pen)
	_, _, _ = procDeleteObject.Call(brush)

	_, _, _ = procSetBkMode.Call(uintptr(hdc), TRANSPARENT_BK)
	_, _, _ = procSetTextColor.Call(uintptr(hdc), 0x00FFFFFF)
	oldFont, _, _ := procSelectObject.Call(uintptr(hdc), uintptr(uiFont))

	rc := RECT{Left: center.X - r, Top: center.Y - r, Right: center.X + r, Bottom: center.Y + r}
	u16, _ := syscall.UTF16PtrFromString(label)
	_, _, _ = procDrawTextW.Call(
		uintptr(hdc),
		uintptr(unsafe.Pointer(u16)),
		uintptr(len(syscall.StringToUTF16(label))-1),
		uintptr(unsafe.Pointer(&rc)),
		DT_CENTER|DT_VCENTER|DT_SINGLELINE,
	)
	_, _, _ = procSelectObject.Call(uintptr(hdc), oldFont)
}

func drawTooltip(hdc windows.Handle, anchor POINT, text string) {
	if text == "" {
		return
	}
	runes := []rune(text)
	boxW := int32(len(runes)*8 + 20)
	boxH := int32(26)

	left := anchor.X - boxW/2
	top := anchor.Y - subRadius - boxH - 8
	if left < 6 {
		left = 6
	}
	if left+boxW > winW-6 {
		left = winW - 6 - boxW
	}
	if top < 6 {
		top = anchor.Y + subRadius + 8
	}

	brush, _, _ := procCreateSolidBrush.Call(0x00241E18)
	pen, _, _ := procCreatePen.Call(PS_SOLID, 1, 0x007C6A58)
	oldBrush, _, _ := procSelectObject.Call(uintptr(hdc), brush)
	oldPen, _, _ := procSelectObject.Call(uintptr(hdc), pen)

	_, _, _ = procRoundRect.Call(
		uintptr(hdc),
		uintptr(left), uintptr(top),
		uintptr(left+boxW), uintptr(top+boxH),
		10, 10,
	)

	_, _, _ = procSelectObject.Call(uintptr(hdc), oldPen)
	_, _, _ = procSelectObject.Call(uintptr(hdc), oldBrush)
	_, _, _ = procDeleteObject.Call(pen)
	_, _, _ = procDeleteObject.Call(brush)

	_, _, _ = procSetBkMode.Call(uintptr(hdc), TRANSPARENT_BK)
	_, _, _ = procSetTextColor.Call(uintptr(hdc), 0x00F5F5F5)
	oldFont, _, _ := procSelectObject.Call(uintptr(hdc), uintptr(tooltipFont))

	rc := RECT{Left: left, Top: top, Right: left + boxW, Bottom: top + boxH}
	u16, _ := syscall.UTF16PtrFromString(text)
	_, _, _ = procDrawTextW.Call(
		uintptr(hdc),
		uintptr(unsafe.Pointer(u16)),
		uintptr(len(runes)),
		uintptr(unsafe.Pointer(&rc)),
		DT_CENTER|DT_VCENTER|DT_SINGLELINE,
	)
	_, _, _ = procSelectObject.Call(uintptr(hdc), oldFont)
}

func updateHover(hwnd windows.Handle, pt POINT) {
	newHover := -2
	if hitCircle(pt, centerInWin(), ballRadius) {
		newHover = -1
	} else if animProgress > 0.85 {
		acts := activeActions()
		for i := range acts {
			sc := subButtonCenter(i, len(acts), animProgress)
			if hitCircle(pt, sc, subRadius) {
				newHover = i
				break
			}
		}
	}

	if newHover != hoveredIdx {
		hoveredIdx = newHover
		_, _, _ = procInvalidateRect.Call(uintptr(hwnd), 0, 0)
	}
}

func wndProc(hwnd windows.Handle, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case WM_HOTKEY:
		if wParam == HOTKEY_ID {
			var cur POINT
			_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&cur)))
			c := centerInWin()
			winPos = POINT{X: cur.X - c.X, Y: cur.Y - c.Y}
			clampToScreen()
			_, _, _ = procSetWindowPos.Call(
				uintptr(hwnd), 0,
				uintptr(winPos.X), uintptr(winPos.Y),
				0, 0,
				SWP_NOSIZE|SWP_NOZORDER|SWP_NOACTIVATE,
			)
			setExpanded(hwnd, !expanded)
		}
		return 0

	case WM_TIMER:
		if wParam == ANIM_TIMER_ID {
			step := 0.14
			if expanded {
				animProgress += step
				if animProgress >= 1.0 {
					animProgress = 1.0
					_, _, _ = procKillTimer.Call(uintptr(hwnd), ANIM_TIMER_ID)
				}
			} else {
				animProgress -= step
				if animProgress <= 0.0 {
					animProgress = 0.0
					hoveredIdx = -2
					_, _, _ = procKillTimer.Call(uintptr(hwnd), ANIM_TIMER_ID)
				}
			}
			_, _, _ = procInvalidateRect.Call(uintptr(hwnd), 0, 0)
		}
		return 0

	case WM_ACTIVATE:
		if (wParam&0xFFFF) == WA_INACTIVE && expanded {
			setExpanded(hwnd, false)
		}
		return 0

	case WM_KEYDOWN:
		if wParam == VK_ESCAPE && expanded {
			setExpanded(hwnd, false)
		}
		return 0

	case WM_LBUTTONDOWN:
		localX := int32(int16(lParam & 0xFFFF))
		localY := int32(int16((lParam >> 16) & 0xFFFF))
		clickPt := POINT{X: localX, Y: localY}

		onMain := hitCircle(clickPt, centerInWin(), ballRadius)
		onSub := false
		if animProgress > 0.5 {
			acts := activeActions()
			for i := range acts {
				if hitCircle(clickPt, subButtonCenter(i, len(acts), animProgress), subRadius) {
					onSub = true
					break
				}
			}
		}

		if !onMain && !onSub {
			if expanded {
				setExpanded(hwnd, false)
			}
			return 0
		}

		var pt POINT
		_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
		dragStart = pt
		dragging = true
		movedFar = false
		_, _, _ = procSetCapture.Call(uintptr(hwnd))
		return 0

	case WM_MOUSEMOVE:
		if !tracking {
			tme := TRACKMOUSEEVENT{
				CbSize:    uint32(unsafe.Sizeof(TRACKMOUSEEVENT{})),
				DwFlags:   TME_LEAVE,
				HwndTrack: hwnd,
			}
			_, _, _ = procTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tme)))
			tracking = true
		}

		if dragging {
			var cur POINT
			_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&cur)))
			dx := cur.X - dragStart.X
			dy := cur.Y - dragStart.Y
			if dx*dx+dy*dy > 25 {
				movedFar = true
			}
			if movedFar {
				winPos.X += dx
				winPos.Y += dy
				clampToScreen()
				dragStart = cur
				_, _, _ = procSetWindowPos.Call(
					uintptr(hwnd), 0,
					uintptr(winPos.X), uintptr(winPos.Y),
					0, 0,
					SWP_NOSIZE|SWP_NOZORDER|SWP_NOACTIVATE,
				)
				if expanded || animProgress > 0 {
					_, _, _ = procInvalidateRect.Call(uintptr(hwnd), 0, 0)
				}
			}
			return 0
		}

		localX := int32(int16(lParam & 0xFFFF))
		localY := int32(int16((lParam >> 16) & 0xFFFF))
		updateHover(hwnd, POINT{X: localX, Y: localY})
		return 0

	case WM_MOUSELEAVE:
		tracking = false
		if hoveredIdx != -2 {
			hoveredIdx = -2
			_, _, _ = procInvalidateRect.Call(uintptr(hwnd), 0, 0)
		}
		return 0

	case WM_LBUTTONUP:
		if dragging {
			dragging = false
			_, _, _ = procReleaseCapture.Call()
			if movedFar {
				saveConfig()
				return 0
			}

			localX := int32(int16(lParam & 0xFFFF))
			localY := int32(int16((lParam >> 16) & 0xFFFF))
			clickPt := POINT{X: localX, Y: localY}

			if animProgress > 0.5 {
				acts := activeActions()
				for i, act := range acts {
					sc := subButtonCenter(i, len(acts), animProgress)
					if hitCircle(clickPt, sc, subRadius) {
						if act.Type != "page_next" {
							setExpanded(hwnd, false)
						}
						go executeAction(hwnd, act)
						return 0
					}
				}
			}

			if hitCircle(clickPt, centerInWin(), ballRadius) {
				setExpanded(hwnd, !expanded)
			}
		}
		return 0

	case WM_RBUTTONUP:
		localX := int32(int16(lParam & 0xFFFF))
		localY := int32(int16((lParam >> 16) & 0xFFFF))
		if hitCircle(POINT{X: localX, Y: localY}, centerInWin(), ballRadius) {
			setExpanded(hwnd, !expanded)
		}
		return 0

	case WM_PAINT:
		var ps PAINTSTRUCT
		hdcVal, _, _ := procBeginPaint.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&ps)))
		hdc := windows.Handle(hdcVal)

		memDCVal, _, _ := procCreateCompatibleDC.Call(uintptr(hdc))
		memDC := windows.Handle(memDCVal)
		memBmp, _, _ := procCreateCompatibleBmp.Call(uintptr(hdc), uintptr(winW), uintptr(winH))
		oldBmp, _, _ := procSelectObject.Call(uintptr(memDC), memBmp)

		bgBrush, _, _ := procCreateSolidBrush.Call(COLOR_KEY_BGR)
		fullRect := RECT{Left: 0, Top: 0, Right: winW, Bottom: winH}
		_, _, _ = procFillRect.Call(uintptr(memDC), uintptr(unsafe.Pointer(&fullRect)), bgBrush)
		_, _, _ = procDeleteObject.Call(bgBrush)

		acts := activeActions()
		var tipText string
		var tipAnchor POINT

		if animProgress > 0.01 {
			scaledR := int32(math.Round(float64(subRadius) * easeOutCubic(animProgress)))
			for i, act := range acts {
				sc := subButtonCenter(i, len(acts), animProgress)
				bg := parseHexToBGR(act.Color)
				border := brightenBGR(bg, 45)
				if hoveredIdx == i {
					bg = brightenBGR(bg, 30)
					border = 0x00FFFFFF
					tipText = act.Tooltip
					tipAnchor = sc
				}
				drawCircleWithLabel(memDC, sc, scaledR, bg, border, act.Label)
			}
		}

		mainBG := uint32(0x003D2E22)
		mainBorder := uint32(0x008A735E)
		mainIcon := "O"
		if expanded {
			mainIcon = "X"
			mainBG = 0x004F3C2D
		}
		if hoveredIdx == -1 {
			mainBG = brightenBGR(mainBG, 22)
			mainBorder = 0x00FFFFFF
			if expanded {
				tipText = "Close Menu"
			} else {
				tipText = fmt.Sprintf("Page %d/%d", currentPage+1, maxInt(1, len(appConfig.Pages)))
			}
			tipAnchor = centerInWin()
		}
		drawCircleWithLabel(memDC, centerInWin(), ballRadius, mainBG, mainBorder, mainIcon)

		if animProgress > 0.85 && tipText != "" {
			drawTooltip(memDC, tipAnchor, tipText)
		}

		_, _, _ = procBitBlt.Call(
			uintptr(hdc), 0, 0, uintptr(winW), uintptr(winH),
			uintptr(memDC), 0, 0, SRCCOPY,
		)

		_, _, _ = procSelectObject.Call(uintptr(memDC), oldBmp)
		_, _, _ = procDeleteObject.Call(memBmp)
		_, _, _ = procDeleteDC.Call(uintptr(memDC))

		_, _, _ = procEndPaint.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&ps)))
		return 0

	case WM_DESTROY:
		saveConfig()
		_, _, _ = procUnregisterHotKey.Call(uintptr(hwnd), HOTKEY_ID)
		if uiFont != 0 {
			_, _, _ = procDeleteObject.Call(uintptr(uiFont))
		}
		if tooltipFont != 0 {
			_, _, _ = procDeleteObject.Call(uintptr(tooltipFont))
		}
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}

	ret, _, _ := procDefWindowProcW.Call(uintptr(hwnd), uintptr(msg), wParam, lParam)
	return ret
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func main() {
	loadConfig()

	hInstValue, _, _ := procGetModuleHandleW.Call(0)
	hInst := windows.Handle(hInstValue)
	className, _ := syscall.UTF16PtrFromString("QuickBallWndClass")

	handVal, _, _ := procLoadCursorW.Call(0, uintptr(IDC_HAND))
	handCursor = windows.Handle(handVal)

	fontName, _ := syscall.UTF16PtrFromString("Segoe UI")
	fontVal, _, _ := procCreateFontW.Call(
		uintptr(^uint32(19)),
		0, 0, 0, 600,
		0, 0, 0, 1, 0, 0, 5, 0,
		uintptr(unsafe.Pointer(fontName)),
	)
	uiFont = windows.Handle(fontVal)

	tipFontName, _ := syscall.UTF16PtrFromString("Segoe UI")
	tipFontVal, _, _ := procCreateFontW.Call(
		uintptr(^uint32(13)),
		0, 0, 0, 600,
		0, 0, 0, 1, 0, 0, 5, 0,
		uintptr(unsafe.Pointer(tipFontName)),
	)
	tooltipFont = windows.Handle(tipFontVal)

	wc := WNDCLASSEXW{
		CbSize:        uint32(unsafe.Sizeof(WNDCLASSEXW{})),
		LpfnWndProc:   syscall.NewCallback(wndProc),
		HInstance:     hInst,
		HCursor:       handCursor,
		LpszClassName: className,
	}

	if atom, _, _ := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 {
		panic("RegisterClassExW failed")
	}

	clampToScreen()

	title, _ := syscall.UTF16PtrFromString("QuickBall")
	hwndVal, _, _ := procCreateWindowExW.Call(
		WS_EX_TOPMOST|WS_EX_TOOLWIN|WS_EX_LAYERED,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(title)),
		WS_POPUP|WS_VISIBLE,
		uintptr(winPos.X), uintptr(winPos.Y),
		uintptr(winW), uintptr(winH),
		0, 0, uintptr(hInst), 0,
	)
	if hwndVal == 0 {
		panic("CreateWindowExW failed")
	}
	hwnd := windows.Handle(hwndVal)

	_, _, _ = procSetLayeredWindowAttribs.Call(uintptr(hwnd), COLOR_KEY_BGR, 0, LWA_COLORKEY)

	// Register global hotkey: Ctrl + Alt + Shift + Q
	okHK, _, _ := procRegisterHotKey.Call(
		uintptr(hwnd),
		HOTKEY_ID,
		MOD_CONTROL|MOD_ALT|MOD_SHIFT,
		uintptr('Q'),
	)
	if okHK == 0 {
		fmt.Println("Warning: Could not register Ctrl+Alt+Shift+Q (another app may use it).")
	}

	fmt.Printf("QuickBall running. Config: %s | Hotkey: Ctrl+Alt+Shift+Q\n", configPath())

	var msg MSG
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

/*

Place this config.json file at %AppData%\QuickBall\config.json

*/
