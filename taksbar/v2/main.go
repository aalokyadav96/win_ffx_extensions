//go:build windows

package main

import (
	"fmt"
	"math"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	ole32    = syscall.NewLazyDLL("ole32.dll")
	dwmapi   = syscall.NewLazyDLL("dwmapi.dll")
	d2d1     = syscall.NewLazyDLL("d2d1.dll")
	dwrite   = syscall.NewLazyDLL("dwrite.dll")

	// User32
	procRegisterClassExW     = user32.NewProc("RegisterClassExW")
	procCreateWindowExW      = user32.NewProc("CreateWindowExW")
	procDefWindowProcW       = user32.NewProc("DefWindowProcW")
	procGetMessageW          = user32.NewProc("GetMessageW")
	procTranslateMessage     = user32.NewProc("TranslateMessage")
	procDispatchMessageW     = user32.NewProc("DispatchMessageW")
	procPostMessageW         = user32.NewProc("PostMessageW")
	procDestroyWindow        = user32.NewProc("DestroyWindow")
	procPostQuitMessage      = user32.NewProc("PostQuitMessage")
	procShowWindow           = user32.NewProc("ShowWindow")
	procUpdateWindow         = user32.NewProc("UpdateWindow")
	procSetWindowPos         = user32.NewProc("SetWindowPos")
	procInvalidateRect       = user32.NewProc("InvalidateRect")
	procValidateRect         = user32.NewProc("ValidateRect")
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
	procGetWindowThreadId    = user32.NewProc("GetWindowThreadProcessId")
	procAttachThreadInput    = user32.NewProc("AttachThreadInput")
	procSendMessageTimeoutW  = user32.NewProc("SendMessageTimeoutW")
	procGetClassLongPtrW     = user32.NewProc("GetClassLongPtrW")
	procSetWinEventHook      = user32.NewProc("SetWinEventHook")
	procUnhookWinEvent       = user32.NewProc("UnhookWinEvent")
	procSetTimer             = user32.NewProc("SetTimer")
	procKillTimer            = user32.NewProc("KillTimer")
	procRegisterHotKey       = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey     = user32.NewProc("UnregisterHotKey")
	procLoadCursorW          = user32.NewProc("LoadCursorW")
	procTrackMouseEvent      = user32.NewProc("TrackMouseEvent")
	procGetDpiForWindow      = user32.NewProc("GetDpiForWindow")
	procClientToScreen       = user32.NewProc("ClientToScreen")
	procCreatePopupMenu      = user32.NewProc("CreatePopupMenu")
	procAppendMenuW          = user32.NewProc("AppendMenuW")
	procTrackPopupMenu       = user32.NewProc("TrackPopupMenu")
	procDestroyMenu          = user32.NewProc("DestroyMenu")

	// Shell32, Kernel32, Ole32, Dwmapi
	procSHAppBarMessage    = shell32.NewProc("SHAppBarMessage")
	procGetModuleHandleW   = kernel32.NewProc("GetModuleHandleW")
	procGetCurrentThreadId = kernel32.NewProc("GetCurrentThreadId")
	procCoInitializeEx     = ole32.NewProc("CoInitializeEx")
	procCoUninitialize     = ole32.NewProc("CoUninitialize")
	procCoCreateInstance   = ole32.NewProc("CoCreateInstance")
	procDwmGetWindowAttrib = dwmapi.NewProc("DwmGetWindowAttribute")

	// Direct2D & DirectWrite
	procD2D1CreateFactory = d2d1.NewProc("D2D1CreateFactory")
	procDWriteCreateFact  = dwrite.NewProc("DWriteCreateFactory")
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

	SWP_NOACTIVATE = 0x0010
	SWP_NOZORDER   = 0x0004

	SM_CXSCREEN = 0
	SM_CYSCREEN = 1

	GW_OWNER = 4

	GWL_EXSTYLE  int32 = -20
	GCLP_HICON   int32 = -14
	GCLP_HICONSM int32 = -34

	WM_CREATE        = 0x0001
	WM_DESTROY       = 0x0002
	WM_PAINT         = 0x000F
	WM_CLOSE         = 0x0010
	WM_ERASEBKGND    = 0x0014
	WM_DISPLAYCHANGE = 0x007E
	WM_GETICON       = 0x007F
	WM_TIMER         = 0x0113
	WM_MOUSEMOVE     = 0x0200
	WM_LBUTTONDOWN   = 0x0201
	WM_MOUSELEAVE    = 0x02A3
	WM_DPICHANGED    = 0x02E0
	WM_HOTKEY        = 0x0312
	WM_USER          = 0x0400

	MF_STRING    = 0x00000000
	MF_SEPARATOR = 0x00000800

	TPM_LEFTALIGN   = 0x0000
	TPM_BOTTOMALIGN = 0x0020
	TPM_RETURNCMD   = 0x0100
	TPM_NONOTIFY    = 0x0080

	MENU_CMD_NOTEPAD    = 1001
	MENU_CMD_CMD        = 1002
	MENU_CMD_EXPLORER   = 1003
	MENU_CMD_TASKMGR    = 1004
	MENU_CMD_TOGGLE_BAR = 1005
	MENU_CMD_QUIT       = 1006

	TME_LEAVE = 0x00000002

	COINIT_APARTMENTTHREADED = 0x2
	CLSCTX_INPROC_SERVER     = 0x1

	ICON_SMALL       = 0
	ICON_SMALL2      = 2
	SMTO_ABORTIFHUNG = 0x0002
	DWMWA_CLOAKED    = 14

	EVENT_SYSTEM_FOREGROUND = 0x0003
	EVENT_OBJECT_CREATE     = 0x8000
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

	IDC_ARROW = 32512

	MOD_ALT     = 0x0001
	MOD_CONTROL = 0x0002
	MOD_SHIFT   = 0x0004

	HOTKEY_RESTORE = 1
	HOTKEY_TOGGLE  = 2
	TIMER_CLOCK    = 1
	TIMER_REFRESH  = 2

	BASE_BAR_HEIGHT = 40
	APPBAR_MSG      = WM_USER + 100

	// Direct2D & DirectWrite enums
	D2D1_FACTORY_TYPE_SINGLE_THREADED = 0
	D2D1_RENDER_TARGET_TYPE_DEFAULT   = 0
	D2D1_FEATURE_LEVEL_DEFAULT        = 0
	DXGI_FORMAT_B8G8R8A8_UNORM        = 87
	D2D1_ALPHA_MODE_PREMULTIPLIED     = 1
	D2D1_PRESENT_OPTIONS_IMMEDIATELY  = 0x00000002
	D2D1_BITMAP_INTERPOLATION_LINEAR  = 1
	D2D1_DRAW_TEXT_OPTIONS_CLIP       = 0x00000002
	DWRITE_MEASURING_MODE_NATURAL     = 0

	DWRITE_FACTORY_TYPE_SHARED = 0
	DWRITE_FONT_WEIGHT_REGULAR = 400
	DWRITE_FONT_WEIGHT_SEMI_B  = 600
	DWRITE_FONT_STYLE_NORMAL   = 0
	DWRITE_FONT_STRETCH_NORMAL = 5

	DWRITE_TEXT_ALIGNMENT_LEADING = 0
	DWRITE_TEXT_ALIGNMENT_CENTER  = 2
	DWRITE_PARAGRAPH_ALIGNMENT_C  = 2
	DWRITE_WORD_WRAPPING_NO_WRAP  = 1
)

type GUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var (
	// {06152247-6f50-465a-9245-118bfd3b6007}
	IID_ID2D1Factory = GUID{0x06152247, 0x6f50, 0x465a, [8]byte{0x92, 0x45, 0x11, 0x8b, 0xfd, 0x3b, 0x60, 0x07}}
	// {b859ee5a-d838-4b5b-a2e8-1adc7d93db48}
	IID_IDWriteFactory = GUID{0xb859ee5a, 0xd838, 0x4b5b, [8]byte{0xa2, 0xe8, 0x1a, 0xdc, 0x7d, 0x93, 0xdb, 0x48}}
	// {317d06e8-5f24-433d-bdf7-79ce68d8abc2}
	CLSID_WICImagingFactory = GUID{0x317d06e8, 0x5f24, 0x433d, [8]byte{0xbd, 0xf7, 0x79, 0xce, 0x68, 0xd8, 0xab, 0xc2}}
	// {ec5ec8a9-c395-4314-9c77-54d7a935ff70}
	IID_IWICImagingFactory = GUID{0xec5ec8a9, 0xc395, 0x4314, [8]byte{0x9c, 0x77, 0x54, 0xd7, 0xa9, 0x35, 0xff, 0x70}}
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

type POINT struct{ X, Y int32 }
type RECT struct{ Left, Top, Right, Bottom int32 }

type MSG struct {
	HWnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      POINT
}

type APPBARDATA struct {
	CbSize           uint32
	HWnd             uintptr
	UCallbackMessage uint32
	UEdge            uint32
	Rc               RECT
	LParam           uintptr
}

type TRACKMOUSEEVENT struct {
	CbSize      uint32
	DwFlags     uint32
	HwndTrack   uintptr
	DwHoverTime uint32
}

type D2D1_COLOR_F struct {
	R, G, B, A float32
}

type D2D1_RECT_F struct {
	Left, Top, Right, Bottom float32
}

type D2D1_ROUNDED_RECT struct {
	Rect    D2D1_RECT_F
	RadiusX float32
	RadiusY float32
}

type D2D1_PIXEL_FORMAT struct {
	Format    uint32
	AlphaMode uint32
}

type D2D1_RENDER_TARGET_PROPERTIES struct {
	Type        uint32
	PixelFormat D2D1_PIXEL_FORMAT
	DpiX        float32
	DpiY        float32
	Usage       uint32
	MinLevel    uint32
}

type D2D1_HWND_RENDER_TARGET_PROPERTIES struct {
	Hwnd           uintptr
	PixelSize      struct{ Width, Height uint32 }
	PresentOptions uint32
}

type TaskItem struct {
	HWND   uintptr
	Title  string
	Icon   uintptr
	Bounds RECT
}

type D2DBrushes struct {
	bg       uintptr
	border   uintptr
	item     uintptr
	hover    uintptr
	active   uintptr
	accent   uintptr
	fgActive uintptr
	fgDim    uintptr
	clock    uintptr
	logoText uintptr
}

var (
	mainHWND       uintptr
	screenW        int32
	screenH        int32
	barHeight      int32   = BASE_BAR_HEIGHT
	dpiScale       float64 = 1.0
	startBounds    RECT
	tasks          []TaskItem
	taskOrder      []uintptr // Stable HWND order; prevents foreground/Z-order changes from rearranging buttons.
	hoveredIdx     = -1
	trackingMouse  = false
	nativeHidden   = false
	appBarMounted  = false
	renderReady    = false
	comInitialized = false
	cleanupDone    = false

	d2dFactory   uintptr
	dwriteFact   uintptr
	wicFactory   uintptr
	renderTarget uintptr
	uiTextFormat uintptr
	clockFormat  uintptr
	brushes      D2DBrushes
	iconCache    = make(map[uintptr]uintptr) // HICON -> *ID2D1Bitmap

	hookFG  uintptr
	hookObj uintptr

	stateMu    sync.Mutex
	tempTasks  []TaskItem
	wndProcCB  = syscall.NewCallback(wndProc)
	enumProcCB = syscall.NewCallback(enumWindowsProc)
	winEventCB = syscall.NewCallback(winEventProc)
)

// --- COM helpers ---

func comVtblPtr(obj uintptr, index uintptr) uintptr {
	vtbl := *(*uintptr)(unsafe.Pointer(obj))
	return *(*uintptr)(unsafe.Pointer(vtbl + index*unsafe.Sizeof(uintptr(0))))
}

func comRelease(obj *uintptr) {
	if obj == nil || *obj == 0 {
		return
	}
	fn := comVtblPtr(*obj, 2)
	syscall.SyscallN(fn, *obj)
	*obj = 0
}

func rgba(r, g, b byte, a float32) D2D1_COLOR_F {
	return D2D1_COLOR_F{
		R: float32(r) / 255.0,
		G: float32(g) / 255.0,
		B: float32(b) / 255.0,
		A: a,
	}
}

func f32Bits(v float32) uintptr {
	return uintptr(math.Float32bits(v))
}

func scale(v int32) int32 {
	return int32(float64(v)*dpiScale + 0.5)
}

func pointInRect(x, y int32, r RECT) bool {
	return x >= r.Left && x <= r.Right && y >= r.Top && y <= r.Bottom
}

func initCOMAndFactories() error {
	hr, _, _ := procCoInitializeEx.Call(0, COINIT_APARTMENTTHREADED)
	if int32(hr) < 0 {
		return fmt.Errorf("CoInitializeEx failed: 0x%x", uint32(hr))
	}
	comInitialized = true

	hr, _, _ = procD2D1CreateFactory.Call(
		D2D1_FACTORY_TYPE_SINGLE_THREADED,
		uintptr(unsafe.Pointer(&IID_ID2D1Factory)),
		0,
		uintptr(unsafe.Pointer(&d2dFactory)),
	)
	if int32(hr) < 0 || d2dFactory == 0 {
		return fmt.Errorf("D2D1CreateFactory failed: 0x%x", uint32(hr))
	}

	hr, _, _ = procDWriteCreateFact.Call(
		DWRITE_FACTORY_TYPE_SHARED,
		uintptr(unsafe.Pointer(&IID_IDWriteFactory)),
		uintptr(unsafe.Pointer(&dwriteFact)),
	)
	if int32(hr) < 0 || dwriteFact == 0 {
		return fmt.Errorf("DWriteCreateFactory failed: 0x%x", uint32(hr))
	}

	hr, _, _ = procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&CLSID_WICImagingFactory)),
		0,
		CLSCTX_INPROC_SERVER,
		uintptr(unsafe.Pointer(&IID_IWICImagingFactory)),
		uintptr(unsafe.Pointer(&wicFactory)),
	)
	if int32(hr) < 0 || wicFactory == 0 {
		return fmt.Errorf("CoCreateInstance(WIC) failed: 0x%x", uint32(hr))
	}
	return nil
}

func createSolidBrush(rt uintptr, c D2D1_COLOR_F) uintptr {
	var brush uintptr
	fn := comVtblPtr(rt, 8) // ID2D1RenderTarget::CreateSolidColorBrush
	hr, _, _ := syscall.SyscallN(fn, rt, uintptr(unsafe.Pointer(&c)), 0, uintptr(unsafe.Pointer(&brush)))
	if int32(hr) < 0 {
		return 0
	}
	return brush
}

func clearIconCache() {
	for hIcon, bmp := range iconCache {
		comRelease(&bmp)
		delete(iconCache, hIcon)
	}
}

func discardDeviceResources() {
	renderReady = false
	clearIconCache()
	comRelease(&brushes.bg)
	comRelease(&brushes.border)
	comRelease(&brushes.item)
	comRelease(&brushes.hover)
	comRelease(&brushes.active)
	comRelease(&brushes.accent)
	comRelease(&brushes.fgActive)
	comRelease(&brushes.fgDim)
	comRelease(&brushes.clock)
	comRelease(&brushes.logoText)
	brushes = D2DBrushes{}
	comRelease(&renderTarget)
}

func ensureDeviceResources(hwnd uintptr) error {
	if renderTarget != 0 {
		return nil
	}
	if screenW <= 0 || barHeight <= 0 {
		return fmt.Errorf("invalid dimensions: %dx%d", screenW, barHeight)
	}

	rtProps := D2D1_RENDER_TARGET_PROPERTIES{
		Type: D2D1_RENDER_TARGET_TYPE_DEFAULT,
		PixelFormat: D2D1_PIXEL_FORMAT{
			Format:    DXGI_FORMAT_B8G8R8A8_UNORM,
			AlphaMode: D2D1_ALPHA_MODE_PREMULTIPLIED,
		},
		DpiX:     float32(96.0 * dpiScale),
		DpiY:     float32(96.0 * dpiScale),
		Usage:    0,
		MinLevel: D2D1_FEATURE_LEVEL_DEFAULT,
	}

	hwndProps := D2D1_HWND_RENDER_TARGET_PROPERTIES{
		Hwnd:           hwnd,
		PresentOptions: D2D1_PRESENT_OPTIONS_IMMEDIATELY,
	}
	hwndProps.PixelSize.Width = uint32(screenW)
	hwndProps.PixelSize.Height = uint32(barHeight)

	fn := comVtblPtr(d2dFactory, 14) // ID2D1Factory::CreateHwndRenderTarget
	hr, _, _ := syscall.SyscallN(
		fn,
		d2dFactory,
		uintptr(unsafe.Pointer(&rtProps)),
		uintptr(unsafe.Pointer(&hwndProps)),
		uintptr(unsafe.Pointer(&renderTarget)),
	)
	if int32(hr) < 0 || renderTarget == 0 {
		return fmt.Errorf("CreateHwndRenderTarget failed: 0x%x", uint32(hr))
	}

	brushes = D2DBrushes{
		bg:       createSolidBrush(renderTarget, rgba(22, 24, 34, 1.0)),
		border:   createSolidBrush(renderTarget, rgba(45, 50, 72, 1.0)),
		item:     createSolidBrush(renderTarget, rgba(32, 36, 52, 1.0)),
		hover:    createSolidBrush(renderTarget, rgba(46, 52, 74, 1.0)),
		active:   createSolidBrush(renderTarget, rgba(56, 65, 95, 1.0)),
		accent:   createSolidBrush(renderTarget, rgba(122, 162, 247, 1.0)),
		fgActive: createSolidBrush(renderTarget, rgba(255, 255, 255, 1.0)),
		fgDim:    createSolidBrush(renderTarget, rgba(169, 177, 214, 1.0)),
		clock:    createSolidBrush(renderTarget, rgba(205, 214, 244, 1.0)),
		logoText: createSolidBrush(renderTarget, rgba(22, 24, 34, 1.0)),
	}
	if brushes.bg == 0 || brushes.border == 0 || brushes.item == 0 || brushes.hover == 0 ||
		brushes.active == 0 || brushes.accent == 0 || brushes.fgActive == 0 || brushes.fgDim == 0 ||
		brushes.clock == 0 || brushes.logoText == 0 {
		discardDeviceResources()
		return fmt.Errorf("failed to create one or more D2D solid color brushes")
	}
	return nil
}

func getD2DBitmapForIcon(hIcon uintptr) uintptr {
	if hIcon == 0 || renderTarget == 0 || wicFactory == 0 {
		return 0
	}
	if existing, ok := iconCache[hIcon]; ok {
		return existing
	}

	var wicBitmap uintptr
	createFromHIcon := comVtblPtr(wicFactory, 21)
	hr, _, _ := syscall.SyscallN(createFromHIcon, wicFactory, hIcon, uintptr(unsafe.Pointer(&wicBitmap)))
	if int32(hr) < 0 || wicBitmap == 0 {
		return 0
	}
	defer comRelease(&wicBitmap)

	var d2dBitmap uintptr
	createBmp := comVtblPtr(renderTarget, 5)
	hr, _, _ = syscall.SyscallN(createBmp, renderTarget, wicBitmap, 0, uintptr(unsafe.Pointer(&d2dBitmap)))
	if int32(hr) < 0 || d2dBitmap == 0 {
		return 0
	}

	iconCache[hIcon] = d2dBitmap
	return d2dBitmap
}

func rebuildTextFormats() {
	comRelease(&uiTextFormat)
	comRelease(&clockFormat)

	if dwriteFact == 0 {
		return
	}

	fontFamily, _ := syscall.UTF16PtrFromString("Segoe UI")
	locale, _ := syscall.UTF16PtrFromString("en-US")
	fontSize := float32(13.0)
	createTF := comVtblPtr(dwriteFact, 15)

	hr, _, _ := syscall.SyscallN(
		createTF,
		dwriteFact,
		uintptr(unsafe.Pointer(fontFamily)),
		0,
		DWRITE_FONT_WEIGHT_REGULAR,
		DWRITE_FONT_STYLE_NORMAL,
		DWRITE_FONT_STRETCH_NORMAL,
		f32Bits(fontSize),
		uintptr(unsafe.Pointer(locale)),
		uintptr(unsafe.Pointer(&uiTextFormat)),
	)
	if int32(hr) >= 0 && uiTextFormat != 0 {
		syscall.SyscallN(comVtblPtr(uiTextFormat, 3), uiTextFormat, DWRITE_TEXT_ALIGNMENT_LEADING)
		syscall.SyscallN(comVtblPtr(uiTextFormat, 4), uiTextFormat, DWRITE_PARAGRAPH_ALIGNMENT_C)
		syscall.SyscallN(comVtblPtr(uiTextFormat, 5), uiTextFormat, DWRITE_WORD_WRAPPING_NO_WRAP)
	}

	hr, _, _ = syscall.SyscallN(
		createTF,
		dwriteFact,
		uintptr(unsafe.Pointer(fontFamily)),
		0,
		DWRITE_FONT_WEIGHT_SEMI_B,
		DWRITE_FONT_STYLE_NORMAL,
		DWRITE_FONT_STRETCH_NORMAL,
		f32Bits(fontSize),
		uintptr(unsafe.Pointer(locale)),
		uintptr(unsafe.Pointer(&clockFormat)),
	)
	if int32(hr) >= 0 && clockFormat != 0 {
		syscall.SyscallN(comVtblPtr(clockFormat, 3), clockFormat, DWRITE_TEXT_ALIGNMENT_CENTER)
		syscall.SyscallN(comVtblPtr(clockFormat, 4), clockFormat, DWRITE_PARAGRAPH_ALIGNMENT_C)
		syscall.SyscallN(comVtblPtr(clockFormat, 5), clockFormat, DWRITE_WORD_WRAPPING_NO_WRAP)
	}
}

func updateDPI(hwnd uintptr, explicitDPI uint32) {
	dpi := explicitDPI
	if dpi == 0 && procGetDpiForWindow.Find() == nil && hwnd != 0 {
		if ret, _, _ := procGetDpiForWindow.Call(hwnd); ret > 0 {
			dpi = uint32(ret)
		}
	}
	if dpi == 0 {
		dpi = 96
	}
	dpiScale = float64(dpi) / 96.0
	barHeight = scale(BASE_BAR_HEIGHT)
	if barHeight < 32 {
		barHeight = 32
	}
	discardDeviceResources()
	rebuildTextFormats()
}

// --- Win32 AppBar & Window Management ---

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

func hideNativeTaskbarIfReady() {
	if renderReady && appBarMounted && !nativeHidden {
		setNativeTaskbarVisible(false)
	}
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
	if hwnd == 0 {
		return
	}
	prevW, prevH := screenW, barHeight
	screenW = int32(getSystemMetrics(SM_CXSCREEN))
	screenH = int32(getSystemMetrics(SM_CYSCREEN))

	abd := APPBARDATA{
		CbSize: uint32(unsafe.Sizeof(APPBARDATA{})),
		HWnd:   hwnd,
		UEdge:  ABE_BOTTOM,
		Rc: RECT{
			Left:   0,
			Top:    screenH - barHeight,
			Right:  screenW,
			Bottom: screenH,
		},
	}
	procSHAppBarMessage.Call(ABM_QUERYPOS, uintptr(unsafe.Pointer(&abd)))
	abd.Rc.Top = abd.Rc.Bottom - barHeight
	procSHAppBarMessage.Call(ABM_SETPOS, uintptr(unsafe.Pointer(&abd)))

	w := abd.Rc.Right - abd.Rc.Left
	h := abd.Rc.Bottom - abd.Rc.Top
	if w > 0 && h > 0 {
		screenW = w
		barHeight = h
		procSetWindowPos.Call(
			hwnd,
			0,
			uintptr(abd.Rc.Left),
			uintptr(abd.Rc.Top),
			uintptr(w),
			uintptr(h),
			SWP_NOACTIVATE|SWP_NOZORDER,
		)
		if (w != prevW || h != prevH) && renderTarget != 0 {
			var pxSize struct{ Width, Height uint32 }
			pxSize.Width = uint32(w)
			pxSize.Height = uint32(h)
			syscall.SyscallN(comVtblPtr(renderTarget, 58), renderTarget, uintptr(unsafe.Pointer(&pxSize)))
		}
	}
}

func unregisterAppBar(hwnd uintptr) {
	if !appBarMounted || hwnd == 0 {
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

func isWindowCloaked(hwnd uintptr) bool {
	if procDwmGetWindowAttrib.Find() != nil {
		return false
	}
	var cloaked uint32
	hr, _, _ := procDwmGetWindowAttrib.Call(
		hwnd,
		DWMWA_CLOAKED,
		uintptr(unsafe.Pointer(&cloaked)),
		unsafe.Sizeof(cloaked),
	)
	return hr == 0 && cloaked != 0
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

func enumWindowsProc(hwnd uintptr, lparam uintptr) uintptr {
	if hwnd == mainHWND {
		return 1
	}
	vis, _, _ := procIsWindowVisible.Call(hwnd)
	if vis == 0 || isWindowCloaked(hwnd) {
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

	tempTasks = append(tempTasks, TaskItem{
		HWND:  hwnd,
		Title: title,
		Icon:  getWindowIcon(hwnd),
	})
	return 1
}

func refreshTaskList() {
	stateMu.Lock()
	defer stateMu.Unlock()

	// EnumWindows returns windows in current Z-order, which changes as the user
	// switches between apps. Use that order only for the initial list and for
	// newly discovered windows. Existing buttons retain their previous positions.
	tempTasks = nil
	procEnumWindows.Call(enumProcCB, 0)
	enumerated := tempTasks
	tempTasks = nil

	current := make(map[uintptr]TaskItem, len(enumerated))
	for _, item := range enumerated {
		current[item.HWND] = item
	}

	next := make([]TaskItem, 0, len(enumerated))
	seen := make(map[uintptr]bool, len(enumerated))
	newOrder := make([]uintptr, 0, len(enumerated))

	// Keep surviving windows in their established order.
	for _, hwnd := range taskOrder {
		if item, ok := current[hwnd]; ok && !seen[hwnd] {
			next = append(next, item)
			newOrder = append(newOrder, hwnd)
			seen[hwnd] = true
		}
	}

	// Append newly opened windows at the end instead of letting Z-order move
	// every existing button around.
	for _, item := range enumerated {
		if !seen[item.HWND] {
			next = append(next, item)
			newOrder = append(newOrder, item.HWND)
			seen[item.HWND] = true
		}
	}

	tasks = next
	taskOrder = newOrder // Also drops windows that have been closed.
	hoveredIdx = -1
}

func scheduleRefresh(hwnd uintptr) {
	if hwnd != 0 {
		procSetTimer.Call(hwnd, TIMER_REFRESH, 50, 0)
	}
}

func winEventProc(hWinEventHook, event, hwnd, idObject, idChild, idEventThread, dwmsEventTime uintptr) uintptr {
	switch event {
	case EVENT_SYSTEM_FOREGROUND:
		if mainHWND != 0 {
			procInvalidateRect.Call(mainHWND, 0, 0)
		}
	case EVENT_OBJECT_CREATE, EVENT_OBJECT_NAMECHANGE:
		if int32(idObject) == OBJID_WINDOW && hwnd != 0 && hwnd != mainHWND {
			scheduleRefresh(mainHWND)
		}
	}
	return 0
}

func installWinEventHooks() {
	hookFG, _, _ = procSetWinEventHook.Call(
		EVENT_SYSTEM_FOREGROUND,
		EVENT_SYSTEM_FOREGROUND,
		0,
		winEventCB,
		0,
		0,
		WINEVENT_OUTOFCONTEXT|WINEVENT_SKIPOWNPROCESS,
	)
	hookObj, _, _ = procSetWinEventHook.Call(
		EVENT_OBJECT_CREATE,
		EVENT_OBJECT_NAMECHANGE,
		0,
		winEventCB,
		0,
		0,
		WINEVENT_OUTOFCONTEXT|WINEVENT_SKIPOWNPROCESS,
	)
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

func activateWindow(target uintptr) {
	fg, _, _ := procGetForegroundWindow.Call()
	iconic, _, _ := procIsIconic.Call(target)
	if iconic != 0 {
		procShowWindow.Call(target, SW_RESTORE)
	} else if fg == target {
		procShowWindow.Call(target, SW_MINIMIZE)
		return
	}

	var fgThread, curThread uintptr
	if fg != 0 {
		fgThread, _, _ = procGetWindowThreadId.Call(fg, 0)
	}
	curThread, _, _ = procGetCurrentThreadId.Call()
	if fgThread != 0 && fgThread != curThread {
		procAttachThreadInput.Call(curThread, fgThread, 1)
		defer procAttachThreadInput.Call(curThread, fgThread, 0)
	}
	procSetForegroundWindow.Call(target)
}

func launchCommand(name string, args ...string) {
	cmd := exec.Command(name, args...)
	_ = cmd.Start()
}

func openLauncherMenu(hwnd uintptr) {
	hMenu, _, _ := procCreatePopupMenu.Call()
	if hMenu == 0 {
		return
	}
	defer procDestroyMenu.Call(hMenu)

	appendItem := func(id uintptr, label string) {
		u16, _ := syscall.UTF16PtrFromString(label)
		procAppendMenuW.Call(hMenu, MF_STRING, id, uintptr(unsafe.Pointer(u16)))
	}

	appendItem(MENU_CMD_NOTEPAD, "Notepad")
	appendItem(MENU_CMD_CMD, "Command Prompt")
	appendItem(MENU_CMD_EXPLORER, "File Explorer")
	appendItem(MENU_CMD_TASKMGR, "Task Manager")
	procAppendMenuW.Call(hMenu, MF_SEPARATOR, 0, 0)
	if nativeHidden {
		appendItem(MENU_CMD_TOGGLE_BAR, "Show Windows Taskbar")
	} else {
		appendItem(MENU_CMD_TOGGLE_BAR, "Hide Windows Taskbar")
	}
	appendItem(MENU_CMD_QUIT, "Exit Go Taskbar")

	pt := POINT{X: startBounds.Left, Y: startBounds.Top}
	procClientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&pt)))

	procSetForegroundWindow.Call(hwnd)
	cmd, _, _ := procTrackPopupMenu.Call(
		hMenu,
		TPM_LEFTALIGN|TPM_BOTTOMALIGN|TPM_RETURNCMD|TPM_NONOTIFY,
		uintptr(pt.X),
		uintptr(pt.Y),
		0,
		hwnd,
		0,
	)

	switch cmd {
	case MENU_CMD_NOTEPAD:
		launchCommand("notepad.exe")
	case MENU_CMD_CMD:
		launchCommand("cmd.exe")
	case MENU_CMD_EXPLORER:
		launchCommand("explorer.exe")
	case MENU_CMD_TASKMGR:
		launchCommand("taskmgr.exe")
	case MENU_CMD_TOGGLE_BAR:
		setNativeTaskbarVisible(nativeHidden)
	case MENU_CMD_QUIT:
		procPostMessageW.Call(hwnd, WM_CLOSE, 0, 0)
	}
}

func trackMouseLeave(hwnd uintptr) {
	if trackingMouse || hwnd == 0 {
		return
	}
	tme := TRACKMOUSEEVENT{
		CbSize:    uint32(unsafe.Sizeof(TRACKMOUSEEVENT{})),
		DwFlags:   TME_LEAVE,
		HwndTrack: hwnd,
	}
	ret, _, _ := procTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tme)))
	if ret != 0 {
		trackingMouse = true
	}
}

// --- Direct2D + DirectWrite Rendering ---

func dip(px int32) float32 {
	return float32(px) / float32(dpiScale)
}

func drawTextD2D(text string, rect D2D1_RECT_F, fmtPtr uintptr, brush uintptr) {
	if text == "" || fmtPtr == 0 || brush == 0 || renderTarget == 0 {
		return
	}
	u16, err := syscall.UTF16FromString(text)
	if err != nil || len(u16) <= 1 {
		return
	}
	drawFn := comVtblPtr(renderTarget, 27)
	syscall.SyscallN(
		drawFn,
		renderTarget,
		uintptr(unsafe.Pointer(&u16[0])),
		uintptr(len(u16)-1),
		fmtPtr,
		uintptr(unsafe.Pointer(&rect)),
		brush,
		D2D1_DRAW_TEXT_OPTIONS_CLIP,
		DWRITE_MEASURING_MODE_NATURAL,
	)
}

func failRenderAndRestoreNative(reason string) {
	fmt.Println("Render error:", reason)
	renderReady = false
	discardDeviceResources()
	setNativeTaskbarVisible(true)
}

func renderBarD2D(hwnd uintptr) bool {
	procValidateRect.Call(hwnd, 0)
	if err := ensureDeviceResources(hwnd); err != nil {
		failRenderAndRestoreNative(err.Error())
		return false
	}
	if renderTarget == 0 {
		failRenderAndRestoreNative("Direct2D render target is unavailable")
		return false
	}

	// ID2D1RenderTarget vtable slots (including IUnknown's first 3 entries).
	beginDraw := comVtblPtr(renderTarget, 48)
	endDraw := comVtblPtr(renderTarget, 49)
	clearFn := comVtblPtr(renderTarget, 47)
	fillRect := comVtblPtr(renderTarget, 17)
	fillRound := comVtblPtr(renderTarget, 19)
	drawBmp := comVtblPtr(renderTarget, 26)

	syscall.SyscallN(beginDraw, renderTarget)
	bgClear := rgba(22, 24, 34, 1.0)
	syscall.SyscallN(clearFn, renderTarget, uintptr(unsafe.Pointer(&bgClear)))

	wDIP := dip(screenW)
	hDIP := dip(barHeight)
	padY := float32(5.0)
	gap := float32(6.0)

	// Top 1px border
	topBorder := D2D1_RECT_F{Left: 0, Top: 0, Right: wDIP, Bottom: 1.0}
	syscall.SyscallN(fillRect, renderTarget, uintptr(unsafe.Pointer(&topBorder)), brushes.border)

	// Start/Launcher Pill
	startPill := D2D1_ROUNDED_RECT{
		Rect:    D2D1_RECT_F{Left: 8, Top: padY, Right: 44, Bottom: hDIP - padY},
		RadiusX: 6,
		RadiusY: 6,
	}
	startBounds = RECT{
		Left:   scale(8),
		Top:    scale(int32(padY)),
		Right:  scale(44),
		Bottom: scale(int32(hDIP - padY)),
	}
	syscall.SyscallN(fillRound, renderTarget, uintptr(unsafe.Pointer(&startPill)), brushes.accent)
	drawTextD2D("GO", startPill.Rect, clockFormat, brushes.logoText)

	// Clock Area (Right)
	clockW := float32(125.0)
	clockRect := D2D1_RECT_F{Left: wDIP - clockW - 8, Top: padY, Right: wDIP - 8, Bottom: hDIP - padY}
	drawTextD2D(time.Now().Format("15:04 · 02 Jan"), clockRect, clockFormat, brushes.clock)

	// Task Buttons
	fgHWND, _, _ := procGetForegroundWindow.Call()
	startX := startPill.Rect.Right + 10
	availW := clockRect.Left - startX - 6

	stateMu.Lock()
	count := float32(len(tasks))
	if count > 0 && availW > 0 {
		btnW := availW/count - gap
		if btnW > 190 {
			btnW = 190
		}
		if btnW < 60 {
			btnW = 60
		}

		for i := range tasks {
			x1 := startX + float32(i)*(btnW+gap)
			x2 := x1 + btnW
			if x2 > clockRect.Left-gap {
				break
			}

			rDIP := D2D1_RECT_F{Left: x1, Top: padY, Right: x2, Bottom: hDIP - padY}
			tasks[i].Bounds = RECT{
				Left:   scale(int32(x1)),
				Top:    scale(int32(padY)),
				Right:  scale(int32(x2)),
				Bottom: scale(int32(hDIP - padY)),
			}

			isActive := tasks[i].HWND == fgHWND
			brush := brushes.item
			if isActive {
				brush = brushes.active
			} else if i == hoveredIdx {
				brush = brushes.hover
			}

			roundBtn := D2D1_ROUNDED_RECT{Rect: rDIP, RadiusX: 6, RadiusY: 6}
			syscall.SyscallN(fillRound, renderTarget, uintptr(unsafe.Pointer(&roundBtn)), brush)

			if isActive {
				indRect := D2D1_RECT_F{Left: x1 + 10, Top: hDIP - padY - 2.5, Right: x2 - 10, Bottom: hDIP - padY - 0.5}
				syscall.SyscallN(fillRect, renderTarget, uintptr(unsafe.Pointer(&indRect)), brushes.accent)
			}

			textLeft := x1 + 10
			if bmp := getD2DBitmapForIcon(tasks[i].Icon); bmp != 0 {
				iconSize := float32(16.0)
				iconTop := (hDIP - iconSize) / 2.0
				dstRect := D2D1_RECT_F{
					Left:   x1 + 8,
					Top:    iconTop,
					Right:  x1 + 8 + iconSize,
					Bottom: iconTop + iconSize,
				}
				syscall.SyscallN(
					drawBmp,
					renderTarget,
					bmp,
					uintptr(unsafe.Pointer(&dstRect)),
					f32Bits(1.0),
					D2D1_BITMAP_INTERPOLATION_LINEAR,
					0,
				)
				textLeft = x1 + 8 + iconSize + 6
			}

			fgBrush := brushes.fgDim
			if isActive {
				fgBrush = brushes.fgActive
			}
			txtRect := D2D1_RECT_F{Left: textLeft, Top: padY, Right: x2 - 8, Bottom: hDIP - padY}
			drawTextD2D(tasks[i].Title, txtRect, uiTextFormat, fgBrush)
		}
	}
	stateMu.Unlock()

	hr, _, _ := syscall.SyscallN(endDraw, renderTarget, 0, 0)
	if int32(hr) < 0 {
		failRenderAndRestoreNative(fmt.Sprintf("EndDraw failed: 0x%x", uint32(hr)))
		return false
	}
	renderReady = true
	return true
}

func cleanupAll(hwnd uintptr) {
	if cleanupDone {
		return
	}
	cleanupDone = true
	renderReady = false
	if hwnd != 0 {
		procKillTimer.Call(hwnd, TIMER_CLOCK)
		procKillTimer.Call(hwnd, TIMER_REFRESH)
		procUnregisterHotKey.Call(hwnd, HOTKEY_RESTORE)
		procUnregisterHotKey.Call(hwnd, HOTKEY_TOGGLE)
		unregisterAppBar(hwnd)
	}
	uninstallWinEventHooks()
	setNativeTaskbarVisible(true)
	discardDeviceResources()
	comRelease(&uiTextFormat)
	comRelease(&clockFormat)
	comRelease(&wicFactory)
	comRelease(&dwriteFact)
	comRelease(&d2dFactory)
	if comInitialized {
		procCoUninitialize.Call()
		comInitialized = false
	}
}

func wndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	switch msg {
	case WM_CREATE:
		updateDPI(hwnd, 0)
		procSetTimer.Call(hwnd, TIMER_CLOCK, 1000, 0)
		okQ, _, _ := procRegisterHotKey.Call(hwnd, HOTKEY_RESTORE, MOD_CONTROL|MOD_ALT|MOD_SHIFT, 'Q')
		okT, _, _ := procRegisterHotKey.Call(hwnd, HOTKEY_TOGGLE, MOD_CONTROL|MOD_ALT|MOD_SHIFT, 'T')
		if okQ == 0 {
			fmt.Println("Warning: failed to register Ctrl+Alt+Shift+Q (restore original Windows taskbar)")
		}
		if okT == 0 {
			fmt.Println("Warning: failed to register Ctrl+Alt+Shift+T")
		}
		return 0

	case WM_ERASEBKGND:
		return 1

	case WM_PAINT:
		if renderBarD2D(hwnd) {
			hideNativeTaskbarIfReady()
		}
		return 0

	case WM_TIMER:
		switch wParam {
		case TIMER_CLOCK:
			procInvalidateRect.Call(hwnd, 0, 0)
		case TIMER_REFRESH:
			procKillTimer.Call(hwnd, TIMER_REFRESH)
			refreshTaskList()
			procInvalidateRect.Call(hwnd, 0, 0)
		}
		return 0

	case WM_DISPLAYCHANGE:
		positionAppBar(hwnd)
		procInvalidateRect.Call(hwnd, 0, 0)
		return 0

	case WM_DPICHANGED:
		dpi := uint32(wParam & 0xFFFF)
		updateDPI(hwnd, dpi)
		positionAppBar(hwnd)
		procInvalidateRect.Call(hwnd, 0, 0)
		return 0

	case WM_MOUSEMOVE:
		trackMouseLeave(hwnd)
		x := int32(int16(lParam & 0xFFFF))
		y := int32(int16((lParam >> 16) & 0xFFFF))

		stateMu.Lock()
		newHover := -1
		for i, t := range tasks {
			if pointInRect(x, y, t.Bounds) {
				newHover = i
				break
			}
		}
		changed := newHover != hoveredIdx
		hoveredIdx = newHover
		stateMu.Unlock()

		if changed {
			procInvalidateRect.Call(hwnd, 0, 0)
		}
		return 0

	case WM_MOUSELEAVE:
		trackingMouse = false
		stateMu.Lock()
		changed := hoveredIdx != -1
		hoveredIdx = -1
		stateMu.Unlock()
		if changed {
			procInvalidateRect.Call(hwnd, 0, 0)
		}
		return 0

	case WM_LBUTTONDOWN:
		x := int32(int16(lParam & 0xFFFF))
		y := int32(int16((lParam >> 16) & 0xFFFF))

		if pointInRect(x, y, startBounds) {
			openLauncherMenu(hwnd)
			return 0
		}

		var clickedHWND uintptr
		stateMu.Lock()
		for _, t := range tasks {
			if pointInRect(x, y, t.Bounds) {
				clickedHWND = t.HWND
				break
			}
		}
		stateMu.Unlock()

		if clickedHWND != 0 {
			activateWindow(clickedHWND)
			refreshTaskList()
			procInvalidateRect.Call(hwnd, 0, 0)
		}
		return 0

	case APPBAR_MSG:
		switch wParam {
		case ABN_POSCHANGED:
			positionAppBar(hwnd)
			procInvalidateRect.Call(hwnd, 0, 0)
		case ABN_FULLSCREENAPP:
			if lParam != 0 {
				procShowWindow.Call(hwnd, SW_HIDE)
			} else {
				procShowWindow.Call(hwnd, SW_SHOW)
				positionAppBar(hwnd)
			}
		}
		return 0

	case WM_HOTKEY:
		switch wParam {
		case HOTKEY_RESTORE:
			// Restore the stock Windows taskbar before exiting this replacement.
			setNativeTaskbarVisible(true)
			procPostMessageW.Call(hwnd, WM_CLOSE, 0, 0)
		case HOTKEY_TOGGLE:
			setNativeTaskbarVisible(nativeHidden)
		}
		return 0

	case WM_CLOSE:
		procDestroyWindow.Call(hwnd)
		return 0

	case WM_DESTROY:
		cleanupAll(hwnd)
		mainHWND = 0
		procPostQuitMessage.Call(0)
		return 0
	}

	ret, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return ret
}

func main() {
	runtime.LockOSThread()

	if err := initCOMAndFactories(); err != nil {
		cleanupAll(0)
		fmt.Println("Init failed:", err)
		return
	}

	hInst, _, _ := procGetModuleHandleW.Call(0)
	className, _ := syscall.UTF16PtrFromString("GoD2DTaskbarClass")
	cursor, _, _ := procLoadCursorW.Call(0, IDC_ARROW)

	wc := WNDCLASSEXW{
		CbSize:        uint32(unsafe.Sizeof(WNDCLASSEXW{})),
		LpfnWndProc:   wndProcCB,
		HInstance:     hInst,
		HCursor:       cursor,
		LpszClassName: className,
	}

	atom, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	if atom == 0 {
		cleanupAll(0)
		fmt.Println("RegisterClassExW failed:", err)
		return
	}

	screenW = int32(getSystemMetrics(SM_CXSCREEN))
	screenH = int32(getSystemMetrics(SM_CYSCREEN))

	// Do NOT hide the native Windows taskbar until our window, AppBar, and D2D render succeed.
	title, _ := syscall.UTF16PtrFromString("GoD2DTaskbar")
	mainHWND, _, err = procCreateWindowExW.Call(
		WS_EX_TOPMOST|WS_EX_TOOLWINDOW,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(title)),
		WS_POPUP|WS_VISIBLE,
		0,
		uintptr(screenH-barHeight),
		uintptr(screenW),
		uintptr(barHeight),
		0, 0, hInst, 0,
	)
	if mainHWND == 0 {
		cleanupAll(0)
		fmt.Println("CreateWindowExW failed:", err)
		return
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigCh
		if mainHWND != 0 {
			procPostMessageW.Call(mainHWND, WM_CLOSE, 0, 0)
		}
	}()

	registerAppBar(mainHWND)
	installWinEventHooks()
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
