//go:build windows

// The settings window the tray menu's "Settings..." opens (and a second
// launch of sayuw-ime opens in the running one): the GUI for the options,
// so a login-resident sayuw-ime can be reconfigured without editing its
// registered command line.

package main

import (
	"fmt"
	"syscall"
	"unsafe"
)

const (
	wsCaption       = 0x00C00000
	wsSysMenu       = 0x00080000
	wsTabStop       = 0x00010000
	wsGroup         = 0x00020000
	wsBorder        = 0x00800000
	wsHScroll       = 0x00100000
	bsGroupBox      = 0x00000007
	bsAutoRadio     = 0x00000009
	bsAutoCheck     = 0x00000003
	bsPush          = 0x00000000
	bsDefPush       = 0x00000001
	bsMultiline     = 0x00002000
	cbsDropDownList = 0x00000003
	esAutoHScroll   = 0x00000080
	esWantReturn    = 0x00001000
	monitorNearest  = 2
	cbAddString     = 0x0143
	cbGetCurSel     = 0x0147
	cbSetCurSel     = 0x014E
	wmActivate      = 0x0006
	wmSetFocus      = 0x0007
	waInactive      = 0

	bmGetCheck = 0x00F0
	bmSetCheck = 0x00F1
	bstChecked = 1

	idOK     = 1
	idCancel = 2

	idPrefixCtrl  = 101
	idPrefixShift = 102
	idPrefixAlt   = 103
	idPrefixNone  = 104
	idOffKey      = 105
	idOnKey       = 106
	idAutoOff     = 110
	idTerminals   = 111
	idAddressBars = 112
	idStartup     = 113
	idShowKeys    = 114
	idUninstall   = 115

	colorBtnFace = 15
	logPixelsY   = 90
	fwNormal     = 400

	// Client-area size and layout, in 96-DPI pixels (see dpiScale).
	settingsClientW = 440
	settingsClientH = 410
)

// prefixRadios maps each prefix to its radio button.
var prefixRadios = []struct {
	prefix hotkeyPrefix
	id     int
}{
	{prefixCtrl, idPrefixCtrl},
	{prefixShift, idPrefixShift},
	{prefixAlt, idPrefixAlt},
	{prefixNone, idPrefixNone},
}

type monitorInfo struct {
	CbSize    uint32
	RcMonitor rect
	RcWork    rect
	DwFlags   uint32
}

var (
	procIsDialogMessageW   = user32.NewProc("IsDialogMessageW")
	procAdjustWindowRectEx = user32.NewProc("AdjustWindowRectEx")
	procGetDC              = user32.NewProc("GetDC")
	procReleaseDC          = user32.NewProc("ReleaseDC")
	procGetDlgItem         = user32.NewProc("GetDlgItem")
	procGetWindowTextW     = user32.NewProc("GetWindowTextW")
	procSetWindowTextW     = user32.NewProc("SetWindowTextW")
	procGetFocus           = user32.NewProc("GetFocus")
	procSetFocus           = user32.NewProc("SetFocus")
	procIsChild            = user32.NewProc("IsChild")
	procMonitorFromPoint   = user32.NewProc("MonitorFromPoint")
	procGetMonitorInfoW    = user32.NewProc("GetMonitorInfoW")
	procGetDeviceCaps      = gdi32.NewProc("GetDeviceCaps")
	procCreateFontW        = gdi32.NewProc("CreateFontW")

	settingsWindowClassRegistered bool
	// settingsWindow is the open settings window, or 0 when it's closed.
	// The message loop passes it to IsDialogMessageW, which is what gives
	// it Tab navigation, Enter for OK and Esc for Cancel.
	settingsWindow uintptr
	// settingsFocus is the control to give the keyboard focus whenever the
	// window gets it: the selected modifier at first, then whichever
	// control had it when the window was last deactivated — what a dialog
	// box does, and what a plain window has to do by hand.
	settingsFocus uintptr
	settingsFont  uintptr
	settingsDPI   = 96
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
		showError(0, fmt.Sprintf(ui.OpenSettingsFailed, err))
	}
}

func createSettingsWindow() error {
	className := utf16Ptr("SayuwIMESettingsWindow")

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
		height := -(9 * settingsDPI / 72)
		settingsFont, _, _ = procCreateFontW.Call(
			uintptr(height), 0, 0, 0, fwNormal,
			0, 0, 0, 1, // DEFAULT_CHARSET
			0, 0, 0, 0,
			uintptr(unsafe.Pointer(utf16Ptr("Yu Gothic UI"))),
		)
	}

	const style = wsCaption | wsSysMenu

	r := rect{Right: int32(dpiScale(settingsClientW)), Bottom: int32(dpiScale(settingsClientH))}
	procAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(&r)), style, 0, 0)
	w, h := int(r.Right-r.Left), int(r.Bottom-r.Top)

	x, y := centerOnCursorMonitor(w, h)
	if offscreenWindows {
		x, y = offscreenXY, offscreenXY
	}

	hwnd, _, err := procCreateWindowExW.Call(
		windowExStyle(),
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(utf16Ptr(formatWindowTitle(ui.SettingsTitleFormat)))),
		style,
		uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		0, 0,
		trayInstance,
		0,
	)
	if hwnd == 0 {
		return fmt.Errorf("CreateWindowExW: %w", err)
	}

	settingsWindow = hwnd
	addSettingsControls(hwnd)
	showWindow(hwnd)

	return nil
}

// centerOnCursorMonitor positions a w×h window in the middle of the work
// area of the monitor the mouse is on — the one with the tray icon that
// was just clicked — rather than always on the primary monitor.
func centerOnCursorMonitor(w, h int) (int, int) {
	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	// POINT is passed by value, packed into one register on x64.
	packed := uintptr(uint32(pt.X)) | uintptr(uint32(pt.Y))<<32
	mon, _, _ := procMonitorFromPoint.Call(packed, monitorNearest)
	mi := monitorInfo{}

	mi.CbSize = uint32(unsafe.Sizeof(mi))
	if ret, _, _ := procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi))); ret == 0 {
		return 0, 0
	}

	work := mi.RcWork

	return int(work.Left) + (int(work.Right-work.Left)-w)/2, int(work.Top) + (int(work.Bottom-work.Top)-h)/2
}

func addSettingsControls(hwnd uintptr) {
	const (
		child = wsChild | wsVisible
		radio = child | bsAutoRadio
		check = child | wsTabStop | wsGroup | bsAutoCheck | bsMultiline
		combo = child | wsTabStop | wsGroup | wsVScroll | cbsDropDownList
		edit  = child | wsTabStop | wsGroup | wsBorder | wsVScroll | wsHScroll |
			esMultiline | esAutoVScroll | esAutoHScroll | esWantReturn
		label = child
	)

	// Labels are sized for the longer of the English and Japanese texts.
	addControl(hwnd, "BUTTON", ui.HotkeysGroup, child|bsGroupBox, 12, 8, 416, 84, 0)
	addControl(hwnd, "STATIC", ui.Modifier, label, 24, 34, 84, 20, 0)

	for i, r := range prefixRadios {
		style := uint32(radio)
		if i == 0 {
			style |= wsTabStop | wsGroup
		}

		text := hotkeyPrefixKeyName(r.prefix)
		if r.prefix == prefixNone {
			text = ui.PrefixNone
		}

		addControl(hwnd, "BUTTON", text, style, 112+i*76, 30, 70, 24, r.id)
	}

	addControl(hwnd, "STATIC", ui.OffKey, label, 24, 66, 96, 20, 0)
	addControl(hwnd, "COMBOBOX", "", combo, 120, 62, 96, 200, idOffKey)
	addControl(hwnd, "STATIC", ui.OnKey, label, 228, 66, 96, 20, 0)
	addControl(hwnd, "COMBOBOX", "", combo, 324, 62, 96, 200, idOnKey)

	addControl(hwnd, "BUTTON", ui.AutoOff, check, 16, 100, 412, 22, idAutoOff)
	addControl(hwnd, "STATIC", ui.Terminals, label, 16, 126, 412, 18, 0)
	addControl(hwnd, "EDIT", "", edit, 16, 146, 412, 64, idTerminals)
	addControl(hwnd, "STATIC", ui.AddressBars, label, 16, 222, 240, 18, 0)
	// Next to the rules it helps write: the log's [focus] lines name the
	// address bars, and the log window opens beside this one so a line
	// can be copied over.
	addControl(hwnd, "BUTTON", ui.ShowKeys, child|wsTabStop|wsGroup|bsPush, 268, 216, 160, 26, idShowKeys)
	addControl(hwnd, "STATIC", ui.AddressBarsHint, label, 16, 245, 412, 18, 0)
	addControl(hwnd, "EDIT", "", edit, 16, 266, 412, 64, idAddressBars)

	addControl(hwnd, "BUTTON", ui.Startup, check, 16, 338, 412, 22, idStartup)

	addControl(hwnd, "BUTTON", ui.OK, child|wsTabStop|wsGroup|bsDefPush, 256, 370, 80, 28, idOK)
	addControl(hwnd, "BUTTON", ui.Cancel, child|wsTabStop|bsPush, 348, 370, 80, 28, idCancel)
	// Bottom left, away from OK, and it asks before doing anything.
	addControl(hwnd, "BUTTON", ui.Uninstall, child|wsTabStop|wsGroup|bsPush, 16, 370, 128, 28, idUninstall)

	fillSettingsControls(hwnd)
}

// fillSettingsControls puts the running settings into the controls
// addSettingsControls created.
func fillSettingsControls(hwnd uintptr) {
	s := currentSettings()
	for _, r := range prefixRadios {
		setChecked(hwnd, r.id, r.prefix == s.Bindings.Prefix)

		if r.prefix == s.Bindings.Prefix {
			settingsFocus = dlgItem(hwnd, r.id)
		}
	}

	for _, id := range []int{idOffKey, idOnKey} {
		for _, k := range hotkeyKeys {
			procSendMessageW.Call(dlgItem(hwnd, id), cbAddString, 0, uintptr(unsafe.Pointer(utf16Ptr(ui.KeyLabels[k.VK]))))
		}
	}

	for i, k := range hotkeyKeys {
		if k.VK == s.Bindings.OffKey {
			procSendMessageW.Call(dlgItem(hwnd, idOffKey), cbSetCurSel, uintptr(i), 0)
		}

		if k.VK == s.Bindings.OnKey {
			procSendMessageW.Call(dlgItem(hwnd, idOnKey), cbSetCurSel, uintptr(i), 0)
		}
	}

	setChecked(hwnd, idAutoOff, s.AutoOff)
	setText(hwnd, idTerminals, formatTerminals(s.Rules.Terminals))
	setText(hwnd, idAddressBars, formatAddressBars(s.Rules.AddressBars))

	registered := isStartupRegistered()
	setChecked(hwnd, idStartup, registered)

	if logging() {
		logLine(fmt.Sprintf("[sayuw-ime] settings opened; login startup registered: %v", registered))
	}
}

// addControl creates a child control at a 96-DPI layout position, scaled
// to the screen's DPI.
func addControl(parent uintptr, class, text string, style uint32, x, y, w, h, id int) {
	ctl, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(utf16Ptr(class))),
		uintptr(unsafe.Pointer(utf16Ptr(text))),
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

func setText(hwnd uintptr, id int, text string) {
	procSetWindowTextW.Call(dlgItem(hwnd, id), uintptr(unsafe.Pointer(utf16Ptr(text))))
}

func getText(hwnd uintptr, id int) string {
	ctl := dlgItem(hwnd, id)
	n, _, _ := procGetWindowTextLengthW.Call(ctl)
	buf := make([]uint16, n+1)
	procGetWindowTextW.Call(ctl, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))

	return syscall.UTF16ToString(buf)
}

func selectedKey(hwnd uintptr, id int) uint32 {
	i, _, _ := procSendMessageW.Call(dlgItem(hwnd, id), cbGetCurSel, 0, 0)
	if int(i) < 0 || int(i) >= len(hotkeyKeys) {
		return 0
	}

	return hotkeyKeys[i].VK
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
		case idShowKeys:
			showLogWindow()
		case idUninstall:
			uninstall(hwnd)
		}

		return 0

	case wmActivate:
		if wParam&0xFFFF == waInactive {
			if f, _, _ := procGetFocus.Call(); f != 0 {
				if child, _, _ := procIsChild.Call(hwnd, f); child != 0 {
					settingsFocus = f
				}
			}
		}

	case wmSetFocus:
		if settingsFocus != 0 {
			procSetFocus.Call(settingsFocus)
		}

		return 0

	case wmDestroy:
		settingsWindow, settingsFocus = 0, 0

		return 0
	}

	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(message), wParam, lParam)

	return ret
}

// saveSettingsFromWindow validates, saves, applies and (un)registers what
// the window shows, reporting whether the window can close. Settings are
// saved before they're applied, so a failure leaves the running and saved
// configurations alike; on any failure the window stays open, so the
// user's input isn't lost along with the error.
func saveSettingsFromWindow(hwnd uintptr) bool {
	s, err := settingsFromWindow(hwnd)
	if err != nil {
		showError(hwnd, localizeError(err, ui))

		return false
	}

	if err := saveSettings(s); err != nil {
		showError(hwnd, fmt.Sprintf(ui.SaveFailed, err))

		return false
	}

	applySettings(s)
	updateTrayTooltip()

	// Registering again even when already registered rewrites an entry
	// made by an older version with flags on its command line, which would
	// otherwise override these settings at every login.
	startup := isChecked(hwnd, idStartup)
	if startup {
		err = registerStartup()
	} else {
		err = unregisterStartup()
	}

	if logging() {
		logLine(fmt.Sprintf("[sayuw-ime] settings saved; login startup %v, error: %v, now registered: %v",
			startup, err, isStartupRegistered()))
	}

	if err != nil {
		showError(hwnd, fmt.Sprintf(ui.StartupUpdateFailed, localizeError(err, ui)))

		return false
	}

	return true
}

// settingsFromWindow reads every setting the window shows, validated. It
// starts from the zero value rather than the running settings, so a
// control it forgot to read shows up as a wrong value in the smoke test
// instead of silently keeping the old one.
func settingsFromWindow(hwnd uintptr) (settings, error) {
	var s settings

	for _, r := range prefixRadios {
		if isChecked(hwnd, r.id) {
			s.Bindings.Prefix = r.prefix
		}
	}

	s.Bindings.OffKey = selectedKey(hwnd, idOffKey)
	s.Bindings.OnKey = selectedKey(hwnd, idOnKey)
	s.AutoOff = isChecked(hwnd, idAutoOff)
	s.Rules.Terminals = parseTerminals(getText(hwnd, idTerminals))

	bars, err := parseAddressBars(getText(hwnd, idAddressBars))
	if err != nil {
		return s, err
	}

	s.Rules.AddressBars = bars

	return s, s.Bindings.validate()
}

// showError shows msg in an error message box titled "sayuw-ime".
func showError(owner uintptr, msg string) {
	title := utf16Ptr("sayuw-ime")
	procMessageBoxW.Call(owner, uintptr(unsafe.Pointer(utf16Ptr(msg))), uintptr(unsafe.Pointer(title)), mbIconError)
}
