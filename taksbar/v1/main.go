//go:build windows

package main

import (
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	// User32
	procRegisterClassExW     = user32.NewProc("RegisterClassExW")
	procCreateWindowExW      = user32.NewProc("CreateWindowExW")
	procDefWindowProcW       = user32.NewProc("DefWindowProcW")
	procGetMessageW          = user32.NewProc("GetMessageW")
	procTranslateMessage     = user32.NewProc("TranslateMessage")
	procDispatchMessageW     = user32.NewProc("DispatchMessageW")
	procPostQuitMessage      = user32.NewProc("PostQuitMessage")
	procShowWindow           = user32.NewProc("ShowWindow")
	procUpdateWindow         = user32.NewProc("UpdateWindow")
	procInvalidateRect       = user32.NewProc("InvalidateRect")
	procBeginPaint           = user32.NewProc("BeginPaint")
	procEndPaint             = user32.NewProc("EndPaint")
	procFillRect             = user32.NewProc("FillRect")
	procDrawTextW            = user32.NewProc("DrawTextW")
	procDrawIconEx           = user32.NewProc("DrawIconEx")
	procGetSystemMetrics     = user32.NewProc("GetSystemMetrics")
	procFindWindowW          = user32.NewProc("FindWindowW")
	procEnumWindows          = user32.NewProc("EnumWindows")
	procIsWindowVisible      = user32.NewProc("IsWindowVisible")
	procIsIconic             = user32.NewProc("IsIconic")
	procGetWindow            = user32.NewProc("GetWindow")
	procGetWindowLongPtrW    = user32.NewProc("GetWindowLongPtrW")
	procGetWindowTextW       = user32.NewProc("GetWindowTextW")
	procGetWindowTextLengthW = user32.NewProc("GetWindowTextLengthW")
	procGetForegroundWindow  = user32.NewProc("GetForegroundWindow")
	procSetForegroundWindow  = user32.NewProc("SetForegroundWindow")
	procSendMessageTimeoutW  = user32.NewProc("SendMessageTimeoutW")
	procGetClassLongPtrW     = user32.NewProc("GetClassLongPtrW")
	procSetWinEventHook      = user32.NewProc("SetWinEventHook")
	procUnhookWinEvent       = user32.NewProc("UnhookWinEvent")
	procSetTimer             = user32.NewProc("SetTimer")
	procKillTimer            = user32.NewProc("KillTimer")
	procRegisterHotKey       = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey     = user32.NewProc("UnregisterHotKey")
	procLoadCursorW          = user32.NewProc("LoadCursorW")

	// GDI32
	procCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject           = gdi32.NewProc("SelectObject")
	procDeleteObject           = gdi32.NewProc("DeleteObject")
	procDeleteDC               = gdi32.NewProc("DeleteDC")
	procBitBlt                 = gdi32.NewProc("BitBlt")
	procCreateSolidBrush       = gdi32.NewProc("CreateSolidBrush")
	procCreateFontW            = gdi32.NewProc("CreateFontW")
	procSetBkMode              = gdi32.NewProc("SetBkMode")
	procSetTextColor           = gdi32.NewProc("SetTextColor")

	// Shell32
	procSHAppBarMessage = shell32.NewProc("SHAppBarMessage")

	// Kernel32
	procGetModuleHandleW = kernel32.NewProc("GetModuleHandleW")
)

const (
	WS_POPUP         = 0x80000000
	WS_VISIBLE       = 0x10000000
	WS_EX_TOPMOST    = 0x00000008
	WS_EX_TOOLWINDOW = 0x00000080
	WS_EX_APPWINDOW  = 0x00040000
	WS_EX_NOACTIVATE = 0x08000000

	SW_HIDE     = 0
	SW_SHOW     = 5
	SW_MINIMIZE = 6
	SW_RESTORE  = 9

	SM_CXSCREEN = 0
	SM_CYSCREEN = 1

	GW_OWNER = 4

	GWL_EXSTYLE  int32 = -20
	GCLP_HICON   int32 = -14
	GCLP_HICONSM int32 = -34

	WM_CREATE      = 0x0001
	WM_DESTROY     = 0x0002
	WM_PAINT       = 0x000F
	WM_CLOSE       = 0x0010
	WM_ERASEBKGND  = 0x0014
	WM_GETICON     = 0x007F
	WM_MOUSEMOVE   = 0x0200
	WM_LBUTTONDOWN = 0x0201
	WM_TIMER       = 0x0113
	WM_HOTKEY      = 0x0312
	WM_USER        = 0x0400

	ICON_SMALL       = 0
	ICON_BIG         = 1
	ICON_SMALL2      = 2
	SMTO_ABORTIFHUNG = 0x0002

	EVENT_SYSTEM_FOREGROUND = 0x0003
	EVENT_OBJECT_CREATE     = 0x8000
	EVENT_OBJECT_DESTROY    = 0x8001
	EVENT_OBJECT_NAMECHANGE = 0x800C
	OBJID_WINDOW            = 0x00000000
	WINEVENT_OUTOFCONTEXT   = 0x0000
	WINEVENT_SKIPOWNPROCESS = 0x0002

	ABM_NEW      = 0x00000000
	ABM_REMOVE   = 0x00000001
	ABM_QUERYPOS = 0x00000002
	ABM_SETPOS   = 0x00000003
	ABE_BOTTOM   = 3

	ABN_POSCHANGED    = 0x00000001
	ABN_FULLSCREENAPP = 0x00000002

	DT_LEFT         = 0x00000000
	DT_CENTER       = 0x00000001
	DT_VCENTER      = 0x00000004
	DT_SINGLELINE   = 0x00000020
	DT_END_ELLIPSIS = 0x00008000

	TRANSPARENT = 1
	SRCCOPY     = 0x00CC0020
	DI_NORMAL   = 0x0003
	IDC_ARROW   = 32512

	MOD_ALT     = 0x0001
	MOD_CONTROL = 0x0002
	MOD_SHIFT   = 0x0004

	HOTKEY_QUIT   = 1
	HOTKEY_TOGGLE = 2
	TIMER_CLOCK   = 1

	BAR_HEIGHT = 40
	APPBAR_MSG = WM_USER + 100
)

type WNDCLASSEXW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type POINT struct {
	X, Y int32
}

type RECT struct {
	Left, Top, Right, Bottom int32
}

type MSG struct {
	HWnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      POINT
}

type PAINTSTRUCT struct {
	HDC         uintptr
	FErase      int32
	RcPaint     RECT
	FRestore    int32
	FIncUpdate  int32
	RgbReserved [32]byte
}

type APPBARDATA struct {
	CbSize           uint32
	HWnd             uintptr
	UCallbackMessage uint32
	UEdge            uint32
	Rc               RECT
	LParam           uintptr
}

type TaskItem struct {
	HWND   uintptr
	Title  string
	Icon   uintptr
	Bounds RECT
}

var (
	mainHWND      uintptr
	screenW       int32
	screenH       int32
	tasks         []TaskItem
	hoveredIdx    = -1
	nativeHidden  = false
	appBarMounted = false
	uiFont        uintptr
	clockFont     uintptr
	hookFG        uintptr
	hookObj       uintptr
)

func rgb(r, g, b byte) uintptr {
	return uintptr(uint32(r) | (uint32(g) << 8) | (uint32(b) << 16))
}

func setNativeTaskbarVisible(show bool) {
	cmd := uintptr(SW_HIDE)
	if show {
		cmd = SW_SHOW
	}
	primaryClass, _ := syscall.UTF16PtrFromString("Shell_TrayWnd")
	if hwnd, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(primaryClass)), 0); hwnd != 0 {
		procShowWindow.Call(hwnd, cmd)
	}
	secClass, _ := syscall.UTF16PtrFromString("Shell_SecondaryTrayWnd")
	if hwnd, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(secClass)), 0); hwnd != 0 {
		procShowWindow.Call(hwnd, cmd)
	}
	nativeHidden = !show
}

func registerAppBar(hwnd uintptr) {
	abd := APPBARDATA{
		CbSize:           uint32(unsafe.Sizeof(APPBARDATA{})),
		HWnd:             hwnd,
		UCallbackMessage: APPBAR_MSG,
	}
	procSHAppBarMessage.Call(ABM_NEW, uintptr(unsafe.Pointer(&abd)))
	appBarMounted = true
	positionAppBar(hwnd)
}

func positionAppBar(hwnd uintptr) {
	screenW = int32(getSystemMetrics(SM_CXSCREEN))
	screenH = int32(getSystemMetrics(SM_CYSCREEN))

	abd := APPBARDATA{
		CbSize: uint32(unsafe.Sizeof(APPBARDATA{})),
		HWnd:   hwnd,
		UEdge:  ABE_BOTTOM,
		Rc: RECT{
			Left:   0,
			Top:    screenH - BAR_HEIGHT,
			Right:  screenW,
			Bottom: screenH,
		},
	}
	procSHAppBarMessage.Call(ABM_QUERYPOS, uintptr(unsafe.Pointer(&abd)))
	abd.Rc.Top = abd.Rc.Bottom - BAR_HEIGHT
	procSHAppBarMessage.Call(ABM_SETPOS, uintptr(unsafe.Pointer(&abd)))
}

func unregisterAppBar(hwnd uintptr) {
	if !appBarMounted {
		return
	}
	abd := APPBARDATA{
		CbSize: uint32(unsafe.Sizeof(APPBARDATA{})),
		HWnd:   hwnd,
	}
	procSHAppBarMessage.Call(ABM_REMOVE, uintptr(unsafe.Pointer(&abd)))
	appBarMounted = false
}

func getSystemMetrics(idx int) uintptr {
	ret, _, _ := procGetSystemMetrics.Call(uintptr(idx))
	return ret
}

func win32Long(value int32) uintptr {
	return uintptr(uint32(value))
}

func getWindowIcon(hwnd uintptr) uintptr {
	var hIcon uintptr
	procSendMessageTimeoutW.Call(hwnd, WM_GETICON, ICON_SMALL2, 0, SMTO_ABORTIFHUNG, 50, uintptr(unsafe.Pointer(&hIcon)))
	if hIcon != 0 {
		return hIcon
	}
	procSendMessageTimeoutW.Call(hwnd, WM_GETICON, ICON_SMALL, 0, SMTO_ABORTIFHUNG, 50, uintptr(unsafe.Pointer(&hIcon)))
	if hIcon != 0 {
		return hIcon
	}
	hIcon, _, _ = procGetClassLongPtrW.Call(hwnd, win32Long(GCLP_HICONSM))
	if hIcon != 0 {
		return hIcon
	}
	hIcon, _, _ = procGetClassLongPtrW.Call(hwnd, win32Long(GCLP_HICON))
	return hIcon
}

func refreshTaskList() {
	var list []TaskItem

	cb := syscall.NewCallback(func(hwnd uintptr, lparam uintptr) uintptr {
		if hwnd == mainHWND {
			return 1
		}
		vis, _, _ := procIsWindowVisible.Call(hwnd)
		if vis == 0 {
			return 1
		}
		owner, _, _ := procGetWindow.Call(hwnd, GW_OWNER)
		exStyle, _, _ := procGetWindowLongPtrW.Call(hwnd, win32Long(GWL_EXSTYLE))

		if exStyle&WS_EX_TOOLWINDOW != 0 || exStyle&WS_EX_NOACTIVATE != 0 {
			return 1
		}
		if owner != 0 && (exStyle&WS_EX_APPWINDOW == 0) {
			return 1
		}

		length, _, _ := procGetWindowTextLengthW.Call(hwnd)
		if length == 0 {
			return 1
		}
		buf := make([]uint16, length+1)
		procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), length+1)
		title := syscall.UTF16ToString(buf)
		if title == "" || title == "Program Manager" {
			return 1
		}

		list = append(list, TaskItem{
			HWND:  hwnd,
			Title: title,
			Icon:  getWindowIcon(hwnd),
		})
		return 1
	})

	procEnumWindows.Call(cb, 0)
	tasks = list
}

func installWinEventHooks(hInst uintptr) {
	cb := syscall.NewCallback(func(hWinEventHook, event, hwnd, idObject, idChild, idEventThread, dwmsEventTime uintptr) uintptr {
		switch event {
		case EVENT_SYSTEM_FOREGROUND:
			if mainHWND != 0 {
				procInvalidateRect.Call(mainHWND, 0, 0)
			}
		case EVENT_OBJECT_CREATE, EVENT_OBJECT_DESTROY, EVENT_OBJECT_NAMECHANGE:
			if int32(idObject) == OBJID_WINDOW && hwnd != 0 && hwnd != mainHWND {
				refreshTaskList()
				if mainHWND != 0 {
					procInvalidateRect.Call(mainHWND, 0, 0)
				}
			}
		}
		return 0
	})

	hookFG, _, _ = procSetWinEventHook.Call(
		EVENT_SYSTEM_FOREGROUND,
		EVENT_SYSTEM_FOREGROUND,
		0,
		cb,
		0,
		0,
		WINEVENT_OUTOFCONTEXT|WINEVENT_SKIPOWNPROCESS,
	)
	hookObj, _, _ = procSetWinEventHook.Call(
		EVENT_OBJECT_CREATE,
		EVENT_OBJECT_NAMECHANGE,
		0,
		cb,
		0,
		0,
		WINEVENT_OUTOFCONTEXT|WINEVENT_SKIPOWNPROCESS,
	)
	_ = hInst
}

func uninstallWinEventHooks() {
	if hookFG != 0 {
		procUnhookWinEvent.Call(hookFG)
		hookFG = 0
	}
	if hookObj != 0 {
		procUnhookWinEvent.Call(hookObj)
		hookObj = 0
	}
}

func renderBar(hwnd uintptr) {
	var ps PAINTSTRUCT
	hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	defer procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))

	memDC, _, _ := procCreateCompatibleDC.Call(hdc)
	memBmp, _, _ := procCreateCompatibleBitmap.Call(hdc, uintptr(screenW), BAR_HEIGHT)
	oldBmp, _, _ := procSelectObject.Call(memDC, memBmp)
	defer func() {
		procSelectObject.Call(memDC, oldBmp)
		procDeleteObject.Call(memBmp)
		procDeleteDC.Call(memDC)
	}()

	bgBrush, _, _ := procCreateSolidBrush.Call(rgb(22, 24, 34))
	borderBrush, _, _ := procCreateSolidBrush.Call(rgb(45, 50, 72))
	itemBrush, _, _ := procCreateSolidBrush.Call(rgb(32, 36, 52))
	hoverBrush, _, _ := procCreateSolidBrush.Call(rgb(46, 52, 74))
	activeBrush, _, _ := procCreateSolidBrush.Call(rgb(56, 65, 95))
	accentBrush, _, _ := procCreateSolidBrush.Call(rgb(122, 162, 247))
	defer func() {
		procDeleteObject.Call(bgBrush)
		procDeleteObject.Call(borderBrush)
		procDeleteObject.Call(itemBrush)
		procDeleteObject.Call(hoverBrush)
		procDeleteObject.Call(activeBrush)
		procDeleteObject.Call(accentBrush)
	}()

	fullRc := RECT{0, 0, screenW, BAR_HEIGHT}
	procFillRect.Call(memDC, uintptr(unsafe.Pointer(&fullRc)), bgBrush)
	topLine := RECT{0, 0, screenW, 1}
	procFillRect.Call(memDC, uintptr(unsafe.Pointer(&topLine)), borderBrush)

	procSetBkMode.Call(memDC, TRANSPARENT)

	// Start/Launcher Pill
	startRc := RECT{8, 5, 44, BAR_HEIGHT - 5}
	procFillRect.Call(memDC, uintptr(unsafe.Pointer(&startRc)), accentBrush)
	procSelectObject.Call(memDC, clockFont)
	procSetTextColor.Call(memDC, rgb(22, 24, 34))
	logoTxt, _ := syscall.UTF16PtrFromString("GO")
	procDrawTextW.Call(memDC, uintptr(unsafe.Pointer(logoTxt)), ^uintptr(0), uintptr(unsafe.Pointer(&startRc)), DT_CENTER|DT_VCENTER|DT_SINGLELINE)

	// Clock Area (Right)
	clockWidth := int32(115)
	clockRc := RECT{screenW - clockWidth - 8, 5, screenW - 8, BAR_HEIGHT - 5}
	procSetTextColor.Call(memDC, rgb(205, 214, 244))
	nowStr, _ := syscall.UTF16PtrFromString(time.Now().Format("15:04 · 02 Jan"))
	procDrawTextW.Call(memDC, uintptr(unsafe.Pointer(nowStr)), ^uintptr(0), uintptr(unsafe.Pointer(&clockRc)), DT_CENTER|DT_VCENTER|DT_SINGLELINE)

	// Task Buttons
	fgHWND, _, _ := procGetForegroundWindow.Call()
	procSelectObject.Call(memDC, uiFont)

	startX := int32(54)
	availW := screenW - startX - clockWidth - 20
	count := int32(len(tasks))
	if count > 0 {
		btnW := availW/count - 6
		if btnW > 190 {
			btnW = 190
		}
		if btnW < 60 {
			btnW = 60
		}

		for i := range tasks {
			x1 := startX + int32(i)*(btnW+6)
			x2 := x1 + btnW
			if x2 > screenW-clockWidth-14 {
				break
			}
			rc := RECT{x1, 5, x2, BAR_HEIGHT - 5}
			tasks[i].Bounds = rc

			isActive := tasks[i].HWND == fgHWND
			brush := itemBrush
			if isActive {
				brush = activeBrush
			} else if i == hoveredIdx {
				brush = hoverBrush
			}
			procFillRect.Call(memDC, uintptr(unsafe.Pointer(&rc)), brush)

			if isActive {
				indicator := RECT{x1 + 8, BAR_HEIGHT - 7, x2 - 8, BAR_HEIGHT - 5}
				procFillRect.Call(memDC, uintptr(unsafe.Pointer(&indicator)), accentBrush)
			}

			textLeft := x1 + 10
			if tasks[i].Icon != 0 {
				procDrawIconEx.Call(memDC, uintptr(x1+8), uintptr((BAR_HEIGHT-16)/2), tasks[i].Icon, 16, 16, 0, 0, DI_NORMAL)
				textLeft = x1 + 30
			}

			if isActive {
				procSetTextColor.Call(memDC, rgb(255, 255, 255))
			} else {
				procSetTextColor.Call(memDC, rgb(169, 177, 214))
			}

			txtRc := RECT{textLeft, 5, x2 - 8, BAR_HEIGHT - 5}
			tPtr, _ := syscall.UTF16PtrFromString(tasks[i].Title)
			procDrawTextW.Call(memDC, uintptr(unsafe.Pointer(tPtr)), ^uintptr(0), uintptr(unsafe.Pointer(&txtRc)), DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
		}
	}

	procBitBlt.Call(hdc, 0, 0, uintptr(screenW), BAR_HEIGHT, memDC, 0, 0, SRCCOPY)
}

func wndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	switch msg {
	case WM_CREATE:
		fontName, _ := syscall.UTF16PtrFromString("Segoe UI")
		uiFont, _, _ = procCreateFontW.Call(
			win32Long(-13), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(fontName)),
		)
		clockFont, _, _ = procCreateFontW.Call(
			win32Long(-13), 0, 0, 0, 600, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(fontName)),
		)
		procSetTimer.Call(hwnd, TIMER_CLOCK, 1000, 0)
		procRegisterHotKey.Call(hwnd, HOTKEY_QUIT, MOD_CONTROL|MOD_ALT|MOD_SHIFT, 'Q')
		procRegisterHotKey.Call(hwnd, HOTKEY_TOGGLE, MOD_CONTROL|MOD_ALT|MOD_SHIFT, 'T')
		return 0

	case WM_ERASEBKGND:
		return 1

	case WM_PAINT:
		renderBar(hwnd)
		return 0

	case WM_TIMER:
		if wParam == TIMER_CLOCK {
			procInvalidateRect.Call(hwnd, 0, 0)
		}
		return 0

	case WM_MOUSEMOVE:
		x := int32(int16(lParam & 0xFFFF))
		y := int32(int16((lParam >> 16) & 0xFFFF))
		newHover := -1
		for i, t := range tasks {
			if x >= t.Bounds.Left && x <= t.Bounds.Right && y >= t.Bounds.Top && y <= t.Bounds.Bottom {
				newHover = i
				break
			}
		}
		if newHover != hoveredIdx {
			hoveredIdx = newHover
			procInvalidateRect.Call(hwnd, 0, 0)
		}
		return 0

	case WM_LBUTTONDOWN:
		x := int32(int16(lParam & 0xFFFF))
		y := int32(int16((lParam >> 16) & 0xFFFF))
		for _, t := range tasks {
			if x >= t.Bounds.Left && x <= t.Bounds.Right && y >= t.Bounds.Top && y <= t.Bounds.Bottom {
				fg, _, _ := procGetForegroundWindow.Call()
				iconic, _, _ := procIsIconic.Call(t.HWND)
				if iconic != 0 {
					procShowWindow.Call(t.HWND, SW_RESTORE)
					procSetForegroundWindow.Call(t.HWND)
				} else if fg == t.HWND {
					procShowWindow.Call(t.HWND, SW_MINIMIZE)
				} else {
					procSetForegroundWindow.Call(t.HWND)
				}
				refreshTaskList()
				procInvalidateRect.Call(hwnd, 0, 0)
				break
			}
		}
		return 0

	case APPBAR_MSG:
		if wParam == ABN_POSCHANGED {
			positionAppBar(hwnd)
		}
		return 0

	case WM_HOTKEY:
		switch wParam {
		case HOTKEY_QUIT:
			procPostQuitMessage.Call(0)
		case HOTKEY_TOGGLE:
			setNativeTaskbarVisible(nativeHidden)
		}
		return 0

	case WM_CLOSE, WM_DESTROY:
		procKillTimer.Call(hwnd, TIMER_CLOCK)
		uninstallWinEventHooks()
		procUnregisterHotKey.Call(hwnd, HOTKEY_QUIT)
		procUnregisterHotKey.Call(hwnd, HOTKEY_TOGGLE)
		unregisterAppBar(hwnd)
		setNativeTaskbarVisible(true)
		if uiFont != 0 {
			procDeleteObject.Call(uiFont)
		}
		if clockFont != 0 {
			procDeleteObject.Call(clockFont)
		}
		procPostQuitMessage.Call(0)
		return 0
	}

	ret, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return ret
}

func main() {
	runtime.LockOSThread()

	defer func() {
		uninstallWinEventHooks()
		unregisterAppBar(mainHWND)
		setNativeTaskbarVisible(true)
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigCh
		uninstallWinEventHooks()
		unregisterAppBar(mainHWND)
		setNativeTaskbarVisible(true)
		os.Exit(0)
	}()

	hInst, _, _ := procGetModuleHandleW.Call(0)
	className, _ := syscall.UTF16PtrFromString("GoCustomTaskbarClass")
	cursor, _, _ := procLoadCursorW.Call(0, IDC_ARROW)

	wc := WNDCLASSEXW{
		CbSize:        uint32(unsafe.Sizeof(WNDCLASSEXW{})),
		LpfnWndProc:   syscall.NewCallback(wndProc),
		HInstance:     hInst,
		HCursor:       cursor,
		LpszClassName: className,
	}

	atom, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	if atom == 0 {
		fmt.Println("RegisterClassExW failed:", err)
		return
	}

	screenW = int32(getSystemMetrics(SM_CXSCREEN))
	screenH = int32(getSystemMetrics(SM_CYSCREEN))

	setNativeTaskbarVisible(false)

	title, _ := syscall.UTF16PtrFromString("GoTaskbar")
	mainHWND, _, err = procCreateWindowExW.Call(
		WS_EX_TOPMOST|WS_EX_TOOLWINDOW,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(title)),
		WS_POPUP|WS_VISIBLE,
		0,
		uintptr(screenH-BAR_HEIGHT),
		uintptr(screenW),
		BAR_HEIGHT,
		0, 0, hInst, 0,
	)
	if mainHWND == 0 {
		setNativeTaskbarVisible(true)
		fmt.Println("CreateWindowExW failed:", err)
		return
	}

	registerAppBar(mainHWND)
	installWinEventHooks(hInst)
	refreshTaskList()

	procShowWindow.Call(mainHWND, SW_SHOW)
	procUpdateWindow.Call(mainHWND)

	var msg MSG
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}
