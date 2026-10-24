//go:build windows

// The settings window the tray menu's "Settings..." opens: the GUI for the
// options that otherwise only existed as command-line flags, so a
// login-resident win-win-ime can be reconfigured without editing its
// registered command line.
package main

import (
	"fmt"
	"syscall"
	"unsafe"
)

const (
	wsCaption   = 0x00C00000
	wsSysMenu   = 0x00080000
	wsTabStop   = 0x00010000
	wsGroup     = 0x00020000
	bsGroupBox  = 0x00000007
	bsAutoRadio = 0x00000009
	bsAutoCheck = 0x00000003
	bsPush      = 0x00000000
	bsDefPush   = 0x00000001
	bsMultiline = 0x00002000

	bmGetCheck = 0x00F0
	bmSetCheck = 0x00F1
	bstChecked = 1

	idOK     = 1
	idCancel = 2

	idPrefixCtrl  = 101
	idPrefixShift = 102
	idPrefixAlt   = 103
	idAutoOff     = 110
	idStartup     = 112

	colorBtnFace = 15
	logPixelsY   = 90
	fwNormal     = 400
	smCXScreen   = 0
	smCYScreen   = 1
	mbIconError  = 0x10

	settingsWindowTitle = "win-win-ime settings"

	// Client-area size and layout, in 96-DPI pixels (see dpiScale).
	settingsClientW = 380
	settingsClientH = 198
)

var (
	procIsDialogMessageW   = user32.NewProc("IsDialogMessageW")
	procAdjustWindowRectEx = user32.NewProc("AdjustWindowRectEx")
	procGetDC              = user32.NewProc("GetDC")
	procReleaseDC          = user32.NewProc("ReleaseDC")
	procMessageBoxW        = user32.NewProc("MessageBoxW")
	procGetDlgItem         = user32.NewProc("GetDlgItem")
	procGetDeviceCaps      = gdi32.NewProc("GetDeviceCaps")
	procCreateFontW        = gdi32.NewProc("CreateFontW")

	settingsWindowClassRegistered bool
	// settingsWindow is the open settings window, or 0 when it's closed.
	// The message loop passes it to IsDialogMessageW, which is what gives
	// it Tab navigation, Enter for OK and Esc for Cancel.
	settingsWindow uintptr
	settingsFont   uintptr
	settingsDPI    = 96
)

type rect struct{ Left, Top, Right, Bottom int32 }

func dpiScale(v int) int {
	return v * settingsDPI / 96
}

func openSettingsWindow() {
	if settingsWindow != 0 {
		procSetForegroundWindow.Call(settingsWindow)
		return
	}
	if err := createSettingsWindow(); err != nil {
		showError(0, "failed to open the settings window: "+err.Error())
	}
}

func createSettingsWindow() error {
	className, err := syscall.UTF16PtrFromString("WinWinIMESettingsWindow")
	if err != nil {
		return err
	}
	if !settingsWindowClassRegistered {
		cursor, _, _ := procLoadCursorW.Call(0, idcArrow)
		wc := wndClassExW{
			LpfnWndProc:   syscall.NewCallback(settingsWndProc),
			HInstance:     trayInstance,
			HIcon:         trayIcon,
			HCursor:       cursor,
			HbrBackground: colorBtnFace + 1,
			LpszClassName: className,
		}
		wc.CbSize = uint32(unsafe.Sizeof(wc))
		if ret, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); ret == 0 {
			return fmt.Errorf("RegisterClassExW: %w", err)
		}
		settingsWindowClassRegistered = true
	}

	if dc, _, _ := procGetDC.Call(0); dc != 0 {
		dpi, _, _ := procGetDeviceCaps.Call(dc, logPixelsY)
		procReleaseDC.Call(0, dc)
		if dpi != 0 {
			settingsDPI = int(dpi)
		}
	}
	if settingsFont == 0 {
		face, _ := syscall.UTF16PtrFromString("Yu Gothic UI")
		height := -(9 * settingsDPI / 72)
		settingsFont, _, _ = procCreateFontW.Call(
			uintptr(height), 0, 0, 0, fwNormal,
			0, 0, 0, 1, // DEFAULT_CHARSET
			0, 0, 0, 0,
			uintptr(unsafe.Pointer(face)),
		)
	}

	const style = wsCaption | wsSysMenu
	r := rect{Right: int32(dpiScale(settingsClientW)), Bottom: int32(dpiScale(settingsClientH))}
	procAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(&r)), style, 0, 0)
	w, h := int(r.Right-r.Left), int(r.Bottom-r.Top)
	screenW, _, _ := procGetSystemMetrics.Call(smCXScreen)
	screenH, _, _ := procGetSystemMetrics.Call(smCYScreen)

	title, err := syscall.UTF16PtrFromString(settingsWindowTitle)
	if err != nil {
		return err
	}
	hwnd, _, err := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(title)),
		style,
		uintptr((int(screenW)-w)/2), uintptr((int(screenH)-h)/2), uintptr(w), uintptr(h),
		0, 0,
		trayInstance,
		0,
	)
	if hwnd == 0 {
		return fmt.Errorf("CreateWindowExW: %w", err)
	}
	settingsWindow = hwnd
	addSettingsControls(hwnd)
	procShowWindow.Call(hwnd, swShow)
	procSetForegroundWindow.Call(hwnd)
	return nil
}

func addSettingsControls(hwnd uintptr) {
	const radio = wsChild | wsVisible | bsAutoRadio
	const check = wsChild | wsVisible | wsTabStop | wsGroup | bsAutoCheck | bsMultiline

	addControl(hwnd, "BUTTON", "Hotkey modifier (held with Left / Right Win)",
		wsChild|wsVisible|bsGroupBox, 12, 8, 356, 56, 0)
	addControl(hwnd, "BUTTON", "Ctrl", radio|wsTabStop|wsGroup, 28, 32, 80, 22, idPrefixCtrl)
	addControl(hwnd, "BUTTON", "Shift", radio, 118, 32, 80, 22, idPrefixShift)
	addControl(hwnd, "BUTTON", "Alt", radio, 208, 32, 80, 22, idPrefixAlt)

	addControl(hwnd, "BUTTON", "Turn the IME off when focusing Windows Terminal or Chrome's address bar",
		check, 16, 76, 352, 38, idAutoOff)
	addControl(hwnd, "BUTTON", "Start at Windows login",
		check, 16, 118, 352, 22, idStartup)

	addControl(hwnd, "BUTTON", "OK", wsChild|wsVisible|wsTabStop|wsGroup|bsDefPush, 196, 158, 80, 28, idOK)
	addControl(hwnd, "BUTTON", "Cancel", wsChild|wsVisible|wsTabStop|bsPush, 288, 158, 80, 28, idCancel)

	s := currentSettings()
	prefixID := map[hotkeyPrefix]int{prefixCtrl: idPrefixCtrl, prefixShift: idPrefixShift, prefixAlt: idPrefixAlt}[s.Prefix]
	setChecked(hwnd, prefixID, true)
	setChecked(hwnd, idAutoOff, s.AutoOff)
	setChecked(hwnd, idStartup, isStartupRegistered())
}

// addControl creates a child control at a 96-DPI layout position, scaled
// to the screen's DPI.
func addControl(parent uintptr, class, text string, style uint32, x, y, w, h, id int) {
	classPtr, _ := syscall.UTF16PtrFromString(class)
	textPtr, _ := syscall.UTF16PtrFromString(text)
	ctl, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(classPtr)),
		uintptr(unsafe.Pointer(textPtr)),
		uintptr(style),
		uintptr(dpiScale(x)), uintptr(dpiScale(y)), uintptr(dpiScale(w)), uintptr(dpiScale(h)),
		parent, uintptr(id),
		trayInstance,
		0,
	)
	if ctl != 0 && settingsFont != 0 {
		procSendMessageW.Call(ctl, wmSetFont, settingsFont, 0)
	}
}

func dlgItem(hwnd uintptr, id int) uintptr {
	h, _, _ := procGetDlgItem.Call(hwnd, uintptr(id))
	return h
}

func setChecked(hwnd uintptr, id int, on bool) {
	var state uintptr
	if on {
		state = bstChecked
	}
	procSendMessageW.Call(dlgItem(hwnd, id), bmSetCheck, state, 0)
}

func isChecked(hwnd uintptr, id int) bool {
	ret, _, _ := procSendMessageW.Call(dlgItem(hwnd, id), bmGetCheck, 0, 0)
	return ret == bstChecked
}

func settingsWndProc(hwnd uintptr, message uint32, wParam uintptr, lParam uintptr) uintptr {
	switch message {
	case wmCommand:
		switch wParam & 0xFFFF {
		case idOK:
			if saveSettingsFromWindow(hwnd) {
				procDestroyWindow.Call(hwnd)
			}
		case idCancel:
			procDestroyWindow.Call(hwnd)
		}
		return 0

	case wmDestroy:
		settingsWindow = 0
		return 0
	}

	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(message), wParam, lParam)
	return ret
}

// saveSettingsFromWindow applies, saves and (un)registers what the window
// shows, reporting whether the window can close. On a failure it stays
// open, so the user's choices aren't lost along with the error.
func saveSettingsFromWindow(hwnd uintptr) bool {
	s := settings{
		Prefix:  prefixCtrl,
		AutoOff: isChecked(hwnd, idAutoOff),
	}
	switch {
	case isChecked(hwnd, idPrefixShift):
		s.Prefix = prefixShift
	case isChecked(hwnd, idPrefixAlt):
		s.Prefix = prefixAlt
	}

	applySettings(s)
	updateTrayTooltip()
	if err := saveSettings(s); err != nil {
		showError(hwnd, "failed to save the settings: "+err.Error())
		return false
	}

	// Registering again even when already registered rewrites an entry
	// made by an older win-win-ime with flags on its command line, which
	// would otherwise override these settings at every login.
	var err error
	if isChecked(hwnd, idStartup) {
		err = registerStartup()
	} else {
		err = unregisterStartup()
	}
	if err != nil {
		showError(hwnd, "failed to update Windows login startup: "+err.Error())
		return false
	}
	return true
}

func showError(owner uintptr, msg string) {
	text, _ := syscall.UTF16PtrFromString(msg)
	title, _ := syscall.UTF16PtrFromString("win-win-ime")
	procMessageBoxW.Call(owner, uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(title)), mbIconError)
}
