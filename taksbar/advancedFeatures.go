//go:build windows

package main

import (
	"fmt"
	"strings"
	"syscall"
	"unsafe"
)

var (
	advDwm    = syscall.NewLazyDLL("dwmapi.dll")
	advKernel = syscall.NewLazyDLL("kernel32.dll")
	advUser   = syscall.NewLazyDLL("user32.dll")

	procDwmRegisterThumbnail         = advDwm.NewProc("DwmRegisterThumbnail")
	procDwmUnregisterThumbnail       = advDwm.NewProc("DwmUnregisterThumbnail")
	procDwmUpdateThumbnailProperties = advDwm.NewProc("DwmUpdateThumbnailProperties")
	procDwmQueryThumbnailSourceSize  = advDwm.NewProc("DwmQueryThumbnailSourceSize")

	procAddClipboardFormatListener    = advUser.NewProc("AddClipboardFormatListener")
	procRemoveClipboardFormatListener = advUser.NewProc("RemoveClipboardFormatListener")
	procOpenClipboard                 = advUser.NewProc("OpenClipboard")
	procCloseClipboard                = advUser.NewProc("CloseClipboard")
	procGetClipboardData              = advUser.NewProc("GetClipboardData")
	procEmptyClipboard                = advUser.NewProc("EmptyClipboard")
	procSetClipboardData              = advUser.NewProc("SetClipboardData")
	procGlobalAlloc                   = advKernel.NewProc("GlobalAlloc")
	procGlobalLock                    = advKernel.NewProc("GlobalLock")
	procGlobalUnlock                  = advKernel.NewProc("GlobalUnlock")
	procGlobalSize                    = advKernel.NewProc("GlobalSize")
	procGlobalFree                    = advKernel.NewProc("GlobalFree")
	procGetDlgItem                    = advUser.NewProc("GetDlgItem")
	// procSetWindowTextW                = advUser.NewProc("SetWindowTextW")
	// procEnableWindow                  = advUser.NewProc("EnableWindow")
	// procCheckDlgButton                = advUser.NewProc("CheckDlgButton")
	// procIsDlgButtonChecked            = advUser.NewProc("IsDlgButtonChecked")
)

const (
	WM_COMMAND_ADV          = 0x0111
	WM_CLIPBOARDUPDATE      = 0x031D
	CF_UNICODETEXT          = 13
	GMEM_MOVEABLE           = 0x0002
	BM_SETCHECK             = 0x00F1
	BM_GETCHECK             = 0x00F0
	BST_CHECKED             = 1
	BS_PUSHBUTTON           = 0x00000000
	BS_AUTOCHECKBOX         = 0x00000003
	WS_CHILD_ADV            = 0x40000000
	WS_VISIBLE_ADV          = 0x10000000
	WS_TABSTOP_ADV          = 0x00010000
	WS_OVERLAPPEDWINDOW_ADV = 0x00CF0000
	SW_SHOWNA_ADV           = 8
	SW_HIDE_ADV             = 0
	DWM_TNP_RECTDESTINATION = 0x00000001
	DWM_TNP_OPACITY         = 0x00000004
	DWM_TNP_VISIBLE         = 0x00000008
	TIMER_PREVIEW           = 4

	MENU_CMD_SETTINGS  = 1050
	MENU_CMD_CLIPBOARD = 1051

	ID_OPACITY_DOWN     = 2101
	ID_OPACITY_UP       = 2102
	ID_WIDTH_COMPACT    = 2103
	ID_WIDTH_STANDARD   = 2104
	ID_WIDTH_WIDE       = 2105
	ID_AUTOHIDE         = 2106
	ID_EDGESNAP         = 2107
	ID_CLIPBOARD        = 2108
	ID_SETTINGS_CLOSE   = 2109
	ID_SETTINGS_RESET   = 2110
	ID_CLIPBOARD_ENABLE = 2111
)

type DWM_THUMBNAIL_PROPERTIES struct {
	Flags                uint32
	Destination          RECT
	Source               RECT
	Opacity              byte
	Visible              int32
	SourceClientAreaOnly int32
}

type SIZE_ADV struct{ CX, CY int32 }

var (
	settingsHWND      uintptr
	previewHWND       uintptr
	previewThumb      uintptr
	previewSource     uintptr
	clipboardHistory  []string
	previewWndProcCB  = syscall.NewCallback(previewWndProc)
	settingsWndProcCB = syscall.NewCallback(settingsWndProc)
)

func registerAdvancedWindowClasses(hInst uintptr) {
	cursor, _, _ := procLoadCursorW.Call(0, IDC_ARROW)
	previewName, _ := syscall.UTF16PtrFromString("GoDockPreviewHost")
	previewClass := WNDCLASSEXW{CbSize: uint32(unsafe.Sizeof(WNDCLASSEXW{})), LpfnWndProc: previewWndProcCB, HInstance: hInst, HCursor: cursor, LpszClassName: previewName}
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&previewClass)))
	settingsName, _ := syscall.UTF16PtrFromString("GoDockSettingsWindow")
	settingsClass := WNDCLASSEXW{CbSize: uint32(unsafe.Sizeof(WNDCLASSEXW{})), LpfnWndProc: settingsWndProcCB, HInstance: hInst, HCursor: cursor, LpszClassName: settingsName}
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&settingsClass)))
}

func previewWndProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch msg {
	case WM_MOUSEMOVE:
		tme := TRACKMOUSEEVENT{CbSize: uint32(unsafe.Sizeof(TRACKMOUSEEVENT{})), DwFlags: TME_LEAVE, HwndTrack: hwnd}
		procTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tme)))
	case WM_MOUSELEAVE:
		hideTaskPreview()
	case WM_LBUTTONDOWN:
		if previewSource != 0 {
			activateWindow(previewSource)
		}
		hideTaskPreview()
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return ret
}

func hideTaskPreview() {
	if previewThumb != 0 {
		procDwmUnregisterThumbnail.Call(previewThumb)
		previewThumb = 0
	}
	previewSource = 0
	if previewHWND != 0 {
		procShowWindow.Call(previewHWND, SW_HIDE_ADV)
	}
}

func showTaskPreview() {
	if hoveredIdx < 0 {
		hideTaskPreview()
		return
	}
	stateMu.Lock()
	if hoveredIdx >= len(tasks) {
		stateMu.Unlock()
		hideTaskPreview()
		return
	}
	source := tasks[hoveredIdx].HWND
	stateMu.Unlock()
	if source == 0 || source == mainHWND {
		hideTaskPreview()
		return
	}
	iconic, _, _ := procIsIconic.Call(source)
	if iconic != 0 {
		hideTaskPreview()
		return
	}

	hInst, _, _ := procGetModuleHandleW.Call(0)
	if previewHWND == 0 {
		cls, _ := syscall.UTF16PtrFromString("GoDockPreviewHost")
		title, _ := syscall.UTF16PtrFromString("Window preview")
		previewHWND, _, _ = procCreateWindowExW.Call(
			WS_EX_TOPMOST|WS_EX_TOOLWINDOW|WS_EX_NOACTIVATE,
			uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(title)), WS_POPUP|WS_VISIBLE,
			0, 0, 360, 220, 0, 0, hInst, 0,
		)
		if previewHWND == 0 {
			return
		}
	}
	if previewSource != source {
		hideTaskPreview()
		var thumb uintptr
		hr, _, _ := procDwmRegisterThumbnail.Call(previewHWND, source, uintptr(unsafe.Pointer(&thumb)))
		if int32(hr) < 0 || thumb == 0 {
			return
		}
		previewThumb, previewSource = thumb, source
	}
	var sourceSize SIZE_ADV
	hr, _, _ := procDwmQueryThumbnailSourceSize.Call(previewThumb, uintptr(unsafe.Pointer(&sourceSize)))
	if int32(hr) < 0 || sourceSize.CX <= 0 || sourceSize.CY <= 0 {
		return
	}
	maxW, maxH := int32(420), int32(260)
	w, h := sourceSize.CX, sourceSize.CY
	ratio := float64(w) / float64(h)
	if w > maxW {
		w = maxW
		h = int32(float64(w) / ratio)
	}
	if h > maxH {
		h = maxH
		w = int32(float64(h) * ratio)
	}
	var dock RECT
	procGetWindowRect.Call(mainHWND, uintptr(unsafe.Pointer(&dock)))
	var taskRect RECT
	stateMu.Lock()
	if hoveredIdx >= 0 && hoveredIdx < len(tasks) {
		taskRect = tasks[hoveredIdx].Bounds
	}
	stateMu.Unlock()
	anchor := POINT{X: taskRect.Left, Y: taskRect.Top}
	procClientToScreen.Call(mainHWND, uintptr(unsafe.Pointer(&anchor)))
	x := anchor.X + (taskRect.Right-taskRect.Left-w)/2
	y := dock.Top - h - 12
	sw, sh := int32(getSystemMetrics(SM_CXSCREEN)), int32(getSystemMetrics(SM_CYSCREEN))
	if x+w > sw-8 {
		x = sw - w - 8
	}
	if x < 8 {
		x = 8
	}
	if y < 8 {
		y = anchor.Y + int32(barHeight) + 12
	}
	if y+h > sh-8 {
		y = sh - h - 8
	}
	procSetWindowPos.Call(previewHWND, ^uintptr(0), uintptr(x), uintptr(y), uintptr(w), uintptr(h), 0x0010)
	props := DWM_THUMBNAIL_PROPERTIES{Flags: DWM_TNP_RECTDESTINATION | DWM_TNP_OPACITY | DWM_TNP_VISIBLE, Destination: RECT{Left: 0, Top: 0, Right: w, Bottom: h}, Opacity: 245, Visible: 1}
	hr, _, _ = procDwmUpdateThumbnailProperties.Call(previewThumb, uintptr(unsafe.Pointer(&props)))
	if int32(hr) < 0 {
		hideTaskPreview()
		return
	}
	procShowWindow.Call(previewHWND, SW_SHOWNA_ADV)
}

func scheduleTaskPreview(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	procKillTimer.Call(hwnd, TIMER_PREVIEW)
	if hoveredIdx >= 0 {
		procSetTimer.Call(hwnd, TIMER_PREVIEW, 420, 0)
	} else {
		hideTaskPreview()
	}
}

func captureClipboardText() {
	if !clipboardCaptureEnabled {
		return
	}
	opened, _, _ := procOpenClipboard.Call(mainHWND)
	if opened == 0 {
		return
	}
	defer procCloseClipboard.Call()
	h, _, _ := procGetClipboardData.Call(CF_UNICODETEXT)
	if h == 0 {
		return
	}
	p, _, _ := procGlobalLock.Call(h)
	if p == 0 {
		return
	}
	size, _, _ := procGlobalSize.Call(h)
	maxUnits := int(size / 2)
	if maxUnits > 1<<18 {
		maxUnits = 1 << 18
	}
	if maxUnits <= 0 {
		procGlobalUnlock.Call(h)
		return
	}
	raw := unsafe.Slice((*uint16)(unsafe.Pointer(p)), maxUnits)
	n := 0
	for n < len(raw) && raw[n] != 0 {
		n++
	}
	value := strings.TrimSpace(syscall.UTF16ToString(raw[:n]))
	procGlobalUnlock.Call(h)
	if value == "" || len(value) > 256*1024 {
		return
	}
	if len(clipboardHistory) > 0 && clipboardHistory[0] == value {
		return
	}
	next := []string{value}
	for _, old := range clipboardHistory {
		if old != value && len(next) < 25 {
			next = append(next, old)
		}
	}
	clipboardHistory = next
}

func copyTextToClipboard(text string) error {
	u16, err := syscall.UTF16FromString(text)
	if err != nil {
		return err
	}
	opened, _, _ := procOpenClipboard.Call(mainHWND)
	if opened == 0 {
		return fmt.Errorf("clipboard is busy")
	}
	defer procCloseClipboard.Call()
	procEmptyClipboard.Call()
	bytes := uintptr(len(u16) * 2)
	h, _, _ := procGlobalAlloc.Call(GMEM_MOVEABLE, bytes)
	if h == 0 {
		return fmt.Errorf("GlobalAlloc failed")
	}
	p, _, _ := procGlobalLock.Call(h)
	if p == 0 {
		procGlobalFree.Call(h)
		return fmt.Errorf("GlobalLock failed")
	}
	dst := unsafe.Slice((*uint16)(unsafe.Pointer(p)), len(u16))
	copy(dst, u16)
	procGlobalUnlock.Call(h)
	if ret, _, _ := procSetClipboardData.Call(CF_UNICODETEXT, h); ret == 0 {
		procGlobalFree.Call(h)
		return fmt.Errorf("SetClipboardData failed")
	}
	return nil
}

func openClipboardHistory(hwnd uintptr) {
	if len(clipboardHistory) == 0 {
		captureClipboardText()
	}
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)
	if len(clipboardHistory) == 0 {
		u, _ := syscall.UTF16PtrFromString("Clipboard history is empty")
		procAppendMenuW.Call(menu, MF_STRING|0x0001, 0, uintptr(unsafe.Pointer(u)))
	} else {
		for i, item := range clipboardHistory {
			label := strings.ReplaceAll(item, "\r", " ")
			label = strings.ReplaceAll(label, "\n", " ")
			if len(label) > 75 {
				label = label[:72] + "..."
			}
			u, _ := syscall.UTF16PtrFromString(fmt.Sprintf("%02d  %s", i+1, label))
			procAppendMenuW.Call(menu, MF_STRING, uintptr(3000+i), uintptr(unsafe.Pointer(u)))
		}
	}
	var pt POINT
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWindow.Call(hwnd)
	cmd, _, _ := procTrackPopupMenu.Call(menu, TPM_LEFTALIGN|TPM_RETURNCMD|TPM_NONOTIFY, uintptr(pt.X), uintptr(pt.Y), 0, hwnd, 0)
	idx := int(cmd) - 3000
	if idx >= 0 && idx < len(clipboardHistory) {
		_ = copyTextToClipboard(clipboardHistory[idx])
	}
}

func createSettingsControl(parent uintptr, class, label string, id, x, y, w, h int32, style uintptr) uintptr {
	cls, _ := syscall.UTF16PtrFromString(class)
	txt, _ := syscall.UTF16PtrFromString(label)
	hInst, _, _ := procGetModuleHandleW.Call(0)
	hwnd, _, _ := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(txt)), style|WS_CHILD_ADV|WS_VISIBLE_ADV|WS_TABSTOP_ADV,
		uintptr(x), uintptr(y), uintptr(w), uintptr(h), parent, uintptr(id), hInst, 0)
	return hwnd
}

func openSettingsWindow(owner uintptr) {
	if settingsHWND != 0 {
		procShowWindow.Call(settingsHWND, 5)
		procSetForegroundWindow.Call(settingsHWND)
		return
	}
	hInst, _, _ := procGetModuleHandleW.Call(0)
	cls, _ := syscall.UTF16PtrFromString("GoDockSettingsWindow")
	title, _ := syscall.UTF16PtrFromString("Floating Dock Settings")
	settingsHWND, _, _ = procCreateWindowExW.Call(WS_EX_TOOLWINDOW, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(title)), WS_OVERLAPPEDWINDOW_ADV|WS_VISIBLE,
		0x80000000, 0x80000000, 540, 430, owner, 0, hInst, 0)
	if settingsHWND == 0 {
		return
	}
	createSettingsControl(settingsHWND, "STATIC", "PERSONALIZE YOUR FLOATING DOCK", 0, 24, 18, 470, 28, 0)
	createSettingsControl(settingsHWND, "STATIC", "Transparency", 0, 24, 64, 160, 24, 0)
	createSettingsControl(settingsHWND, "BUTTON", "Less", ID_OPACITY_DOWN, 190, 58, 90, 32, BS_PUSHBUTTON)
	createSettingsControl(settingsHWND, "BUTTON", "More", ID_OPACITY_UP, 290, 58, 90, 32, BS_PUSHBUTTON)
	createSettingsControl(settingsHWND, "STATIC", "Dock width", 0, 24, 112, 160, 24, 0)
	createSettingsControl(settingsHWND, "BUTTON", "Compact", ID_WIDTH_COMPACT, 190, 106, 90, 32, BS_PUSHBUTTON)
	createSettingsControl(settingsHWND, "BUTTON", "Standard", ID_WIDTH_STANDARD, 290, 106, 90, 32, BS_PUSHBUTTON)
	createSettingsControl(settingsHWND, "BUTTON", "Wide", ID_WIDTH_WIDE, 390, 106, 90, 32, BS_PUSHBUTTON)
	createSettingsControl(settingsHWND, "BUTTON", "Automatically hide dock", ID_AUTOHIDE, 24, 164, 220, 30, BS_AUTOCHECKBOX)
	createSettingsControl(settingsHWND, "BUTTON", "Snap to nearest screen edge", ID_EDGESNAP, 24, 202, 260, 30, BS_AUTOCHECKBOX)
	createSettingsControl(settingsHWND, "BUTTON", "Enable clipboard text history (memory only)", ID_CLIPBOARD_ENABLE, 24, 248, 340, 30, BS_AUTOCHECKBOX)
	createSettingsControl(settingsHWND, "STATIC", "Stores up to 25 recent text items. Contents are not saved to disk.", 0, 24, 282, 470, 28, 0)
	createSettingsControl(settingsHWND, "BUTTON", "Open clipboard history", ID_CLIPBOARD, 24, 330, 190, 34, BS_PUSHBUTTON)
	createSettingsControl(settingsHWND, "BUTTON", "Reset position", ID_SETTINGS_RESET, 230, 330, 130, 34, BS_PUSHBUTTON)
	createSettingsControl(settingsHWND, "BUTTON", "Close", ID_SETTINGS_CLOSE, 390, 330, 90, 34, BS_PUSHBUTTON)
	procSendMessageW.Call(procGetDlgItemValue(settingsHWND, ID_AUTOHIDE), BM_SETCHECK, boolWord(autoHide), 0)
	procSendMessageW.Call(procGetDlgItemValue(settingsHWND, ID_EDGESNAP), BM_SETCHECK, boolWord(edgeSnap), 0)
	procSendMessageW.Call(procGetDlgItemValue(settingsHWND, ID_CLIPBOARD_ENABLE), BM_SETCHECK, boolWord(clipboardCaptureEnabled), 0)
	_ = hInst
}

func procGetDlgItemValue(parent uintptr, id int32) uintptr {
	h, _, _ := procGetDlgItem.Call(parent, uintptr(id))
	return h
}
func boolWord(v bool) uintptr {
	if v {
		return BST_CHECKED
	}
	return 0
}

func settingsWndProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch msg {
	case WM_COMMAND_ADV:
		id := int32(wp & 0xFFFF)
		switch id {
		case ID_OPACITY_DOWN:
			a := int(dockAlpha) - 15
			if a < 100 {
				a = 100
			}
			setDockAlpha(byte(a))
		case ID_OPACITY_UP:
			a := int(dockAlpha) + 15
			if a > 255 {
				a = 255
			}
			setDockAlpha(byte(a))
		case ID_WIDTH_COMPACT:
			setDockWidth(650)
		case ID_WIDTH_STANDARD:
			setDockWidth(850)
		case ID_WIDTH_WIDE:
			setDockWidth(1050)
		case ID_AUTOHIDE:
			autoHide = procSendMessageWResult(procGetDlgItemValue(hwnd, ID_AUTOHIDE), BM_GETCHECK) == BST_CHECKED
			dockHidden = false
			procShowWindow.Call(mainHWND, SW_SHOW)
			saveDockConfig()
		case ID_EDGESNAP:
			edgeSnap = procSendMessageWResult(procGetDlgItemValue(hwnd, ID_EDGESNAP), BM_GETCHECK) == BST_CHECKED
			saveDockConfig()
		case ID_CLIPBOARD:
			openClipboardHistory(mainHWND)
		case ID_CLIPBOARD_ENABLE:
			clipboardCaptureEnabled = procSendMessageWResult(procGetDlgItemValue(hwnd, ID_CLIPBOARD_ENABLE), BM_GETCHECK) == BST_CHECKED
			if !clipboardCaptureEnabled {
				clipboardHistory = nil
			}
			saveDockConfig()
		case ID_SETTINGS_RESET:
			screenW = int32(getSystemMetrics(SM_CXSCREEN))
			screenH = int32(getSystemMetrics(SM_CYSCREEN))
			windowX = (screenW - dockWidth) / 2
			windowY = screenH - barHeight - 88
			procSetWindowPos.Call(mainHWND, ^uintptr(0), uintptr(windowX), uintptr(windowY), uintptr(dockWidth), uintptr(barHeight), 0x0010)
			saveDockConfig()
		case ID_SETTINGS_CLOSE:
			procDestroyWindow.Call(hwnd)
		}
		if mainHWND != 0 {
			procInvalidateRect.Call(mainHWND, 0, 0)
		}
		return 0
	case WM_CLOSE:
		procDestroyWindow.Call(hwnd)
		return 0
	case WM_DESTROY:
		settingsHWND = 0
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return ret
}

func procSendMessageWResult(hwnd uintptr, msg uintptr) uintptr {
	if hwnd == 0 {
		return 0
	}
	ret, _, _ := procSendMessageW.Call(hwnd, msg, 0, 0)
	return ret
}

func cleanupAdvancedFeatures(hwnd uintptr) {
	if hwnd != 0 {
		procRemoveClipboardFormatListener.Call(hwnd)
		procKillTimer.Call(hwnd, TIMER_PREVIEW)
	}
	hideTaskPreview()
	if previewHWND != 0 {
		procDestroyWindow.Call(previewHWND)
		previewHWND = 0
	}
	if settingsHWND != 0 {
		procDestroyWindow.Call(settingsHWND)
		settingsHWND = 0
	}
}
