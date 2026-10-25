//go:build windows

// Notification-area (system tray) icon, which opens the settings window on
// a left click and its menu on a right click. A background sayuw-ime has
// no window and no console, so the tray icon is the only way to see that
// it's running, change its settings, turn key logging on, or quit it
// without Task Manager. Its hidden window also receives the hook thread's
// wake-ups (wmHookEvent).

package main

import (
	"fmt"
	"syscall"
	"unsafe"
)

const (
	// wmTrayCallback is the private message (WM_APP + 1) the shell posts to
	// the tray window for every mouse event on the icon.
	wmTrayCallback = 0x8000 + 1
	// wmOpenSettings (WM_APP + 3) is posted by a second launch of
	// sayuw-ime, which hands over to this one (see
	// openRunningInstanceSettings).
	wmOpenSettings = 0x8000 + 3

	// trayWindowClass is also how a second launch finds this instance.
	trayWindowClass = "SayuwIMETrayWindow"

	wmNull        = 0x0000
	wmDestroy     = 0x0002
	wmCommand     = 0x0111
	wmLButtonUp   = 0x0202
	wmRButtonUp   = 0x0205
	wmContextMenu = 0x007B
	wmTimer       = 0x0113
	msgfltAllow   = 1

	// trayRetryTimer re-adds the icon every trayRetryMs after the shell
	// refused it, e.g. at login before Explorer's notification area is up.
	trayRetryTimer = 1
	trayRetryMs    = 3000

	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004
	nifInfo    = 0x00000010

	niifWarning = 0x00000002

	mfString    = 0x00000000
	mfChecked   = 0x00000008
	mfSeparator = 0x00000800
	mfByCommand = 0x00000000

	tpmRightButton = 0x0002

	imageIcon      = 1
	idiApplication = 32512
	smCXSmIcon     = 49
	smCYSmIcon     = 50

	// trayIconResource is the icon group name winres/winres.json gives the
	// app icon, which go-winres links into the exe as a named resource.
	trayIconResource = "APP"

	menuIDDebug    = 1
	menuIDExit     = 2
	menuIDSettings = 3
)

type wndClassExW struct {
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

type notifyIconDataW struct {
	CbSize           uint32
	HWnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            uintptr
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GUIDItem         [16]byte
	HBalloonIcon     uintptr
}

type point struct{ X, Y int32 }

var (
	shell32 = syscall.NewLazyDLL("shell32.dll")

	procShellNotifyIconW      = shell32.NewProc("Shell_NotifyIconW")
	procRegisterClassExW      = user32.NewProc("RegisterClassExW")
	procCreateWindowExW       = user32.NewProc("CreateWindowExW")
	procDefWindowProcW        = user32.NewProc("DefWindowProcW")
	procDestroyWindow         = user32.NewProc("DestroyWindow")
	procPostQuitMessage       = user32.NewProc("PostQuitMessage")
	procPostMessageW          = user32.NewProc("PostMessageW")
	procRegisterWindowMessage = user32.NewProc("RegisterWindowMessageW")
	procCreatePopupMenu       = user32.NewProc("CreatePopupMenu")
	procAppendMenuW           = user32.NewProc("AppendMenuW")
	procTrackPopupMenu        = user32.NewProc("TrackPopupMenu")
	procDestroyMenu           = user32.NewProc("DestroyMenu")
	procGetCursorPos          = user32.NewProc("GetCursorPos")
	procSetForegroundWindow   = user32.NewProc("SetForegroundWindow")
	procLoadImageW            = user32.NewProc("LoadImageW")
	procLoadIconW             = user32.NewProc("LoadIconW")
	procGetSystemMetrics      = user32.NewProc("GetSystemMetrics")
	procSetTimer              = user32.NewProc("SetTimer")
	procKillTimer             = user32.NewProc("KillTimer")

	procChangeWindowMessageFilterEx = user32.NewProc("ChangeWindowMessageFilterEx")

	trayWindow   uintptr
	trayIcon     uintptr
	trayInstance uintptr

	// taskbarCreatedMsg is Explorer's "I just restarted" broadcast; see
	// trayWndProc.
	taskbarCreatedMsg uint32
)

// initTray creates the hidden window that receives the tray icon's mouse
// events and menu commands (and the hook thread's wake-ups), then adds the
// icon itself. The window is never shown: it exists only because
// Shell_NotifyIcon and TrackPopupMenu both need an HWND to deliver
// messages to. Failing to add the icon isn't fatal; see ensureTrayIcon.
func initTray(hInstance uintptr) error {
	className := utf16Ptr(trayWindowClass)
	windowName := utf16Ptr("sayuw-ime")

	wc := wndClassExW{
		LpfnWndProc:   syscall.NewCallback(trayWndProc),
		HInstance:     hInstance,
		LpszClassName: className,
	}

	wc.CbSize = uint32(unsafe.Sizeof(wc))
	if ret, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); ret == 0 {
		return fmt.Errorf("RegisterClassExW: %w", err)
	}

	hwnd, _, err := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(windowName)),
		0,
		0, 0, 0, 0,
		0, 0,
		hInstance,
		0,
	)
	if hwnd == 0 {
		return fmt.Errorf("CreateWindowExW: %w", err)
	}

	trayWindow = hwnd
	trayInstance = hInstance
	// When sayuw-ime runs as administrator (to reach elevated apps), Windows
	// blocks messages from the non-elevated launch that hands over to it;
	// this one harmless message is let through so that still works.
	procChangeWindowMessageFilterEx.Call(hwnd, wmOpenSettings, msgfltAllow, 0)

	trayIcon = loadTrayIcon(hInstance)

	ret, _, _ := procRegisterWindowMessage.Call(uintptr(unsafe.Pointer(utf16Ptr("TaskbarCreated"))))
	taskbarCreatedMsg = uint32(ret)
	// An elevated instance would otherwise never hear from the
	// (non-elevated) shell: neither that Explorer restarted, which leaves
	// it without its icon, nor that its icon was clicked.
	for _, m := range []uintptr{uintptr(taskbarCreatedMsg), wmTrayCallback} {
		procChangeWindowMessageFilterEx.Call(hwnd, m, msgfltAllow, 0)
	}

	ensureTrayIcon()

	return nil
}

// loadTrayIcon loads the exe's embedded icon at the notification area's
// icon size, falling back to the generic application icon so a missing or
// unreadable resource still leaves a clickable tray entry.
func loadTrayIcon(hInstance uintptr) uintptr {
	name, err := syscall.UTF16PtrFromString(trayIconResource)
	if err == nil {
		cx, _, _ := procGetSystemMetrics.Call(smCXSmIcon)

		cy, _, _ := procGetSystemMetrics.Call(smCYSmIcon)
		if h, _, _ := procLoadImageW.Call(
			hInstance,
			uintptr(unsafe.Pointer(name)),
			imageIcon,
			cx, cy,
			0,
		); h != 0 {
			return h
		}
	}

	h, _, _ := procLoadIconW.Call(0, idiApplication)

	return h
}

// ensureTrayIcon adds the icon, or keeps retrying on a timer until the
// shell accepts it. The shell can refuse while it's still starting (a
// login launch can beat Explorer) or restarting, and giving up would leave
// a resident hook with no UI at all.
func ensureTrayIcon() {
	nid := trayIconData()

	ok, _, _ := procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
	if ok == 0 {
		// NIM_ADD also fails when the icon is already there.
		ok, _, _ = procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
	}

	if ok != 0 {
		procKillTimer.Call(trayWindow, trayRetryTimer)

		return
	}

	procSetTimer.Call(trayWindow, trayRetryTimer, trayRetryMs, 0)
}

// showTrayBalloon shows a notification from the tray icon.
func showTrayBalloon(title, text string) {
	nid := trayIconData()
	nid.UFlags = nifInfo

	nid.DwInfoFlags = niifWarning
	if t, err := syscall.UTF16FromString(title); err == nil {
		copy(nid.SzInfoTitle[:len(nid.SzInfoTitle)-1], t)
	}

	if t, err := syscall.UTF16FromString(text); err == nil {
		copy(nid.SzInfo[:len(nid.SzInfo)-1], t)
	}

	procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

// updateTrayTooltip refreshes the tooltip after the settings window changes
// the hotkeys it spells out.
func updateTrayTooltip() {
	nid := trayIconData()
	procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

func trayIconData() notifyIconDataW {
	nid := notifyIconDataW{
		HWnd:             trayWindow,
		UFlags:           nifMessage | nifIcon | nifTip,
		UCallbackMessage: wmTrayCallback,
		HIcon:            trayIcon,
	}

	nid.CbSize = uint32(unsafe.Sizeof(nid))
	if tip, err := syscall.UTF16FromString(formatTrayTooltip(*activeBindings.Load(), ui)); err == nil {
		copy(nid.SzTip[:len(nid.SzTip)-1], tip)
	}

	return nid
}

func removeTrayIcon() {
	nid := notifyIconDataW{HWnd: trayWindow}
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
}

func trayWndProc(hwnd uintptr, message uint32, wParam uintptr, lParam uintptr) uintptr {
	switch {
	case message == wmTrayCallback:
		// The mouse event is in lParam's low word, not wParam. A left click
		// opens the settings, the usual thing to want from the icon; a
		// double-click is two left clicks, the second of which brings the
		// already open window to the front.
		switch uint32(lParam) & 0xFFFF {
		case wmLButtonUp:
			openSettingsWindow()
		case wmRButtonUp, wmContextMenu:
			showTrayMenu(hwnd)
		}

		return 0

	case message == wmHookEvent:
		handleHookEvents()

		return 0

	case message == wmOpenSettings:
		openSettingsWindow()

		return 0

	case message == wmTimer && wParam == trayRetryTimer:
		ensureTrayIcon()

		return 0

	case message == wmCommand:
		switch uint32(wParam) & 0xFFFF {
		case menuIDDebug:
			toggleLogWindow()
		case menuIDSettings:
			openSettingsWindow()
		case menuIDExit:
			procDestroyWindow.Call(hwnd)
		}

		return 0

	case message == wmDestroy:
		removeTrayIcon()
		procPostQuitMessage.Call(0)

		return 0

	// Explorer restarting wipes every notification-area icon, and it
	// broadcasts this so long-lived apps can put theirs back — without it a
	// login-resident sayuw-ime would silently lose its only UI.
	case taskbarCreatedMsg != 0 && message == taskbarCreatedMsg:
		ensureTrayIcon()

		return 0
	}

	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(message), wParam, lParam)

	return ret
}

func showTrayMenu(hwnd uintptr) {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)

	debugFlags := uintptr(mfString)
	if logWindow != 0 {
		debugFlags |= mfChecked
	}

	appendMenuItem(menu, mfString, menuIDSettings, ui.MenuSettings)
	appendMenuItem(menu, debugFlags, menuIDDebug, ui.MenuShowKeys)
	procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	appendMenuItem(menu, mfString, menuIDExit, ui.MenuExit)

	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	// Both calls around TrackPopupMenu are the documented workaround for
	// tray menus (MSDN Q135788): without the foreground switch the menu
	// never gets keyboard focus, and without the trailing post it stays on
	// screen after clicking elsewhere.
	procSetForegroundWindow.Call(hwnd)
	procTrackPopupMenu.Call(menu, tpmRightButton, uintptr(pt.X), uintptr(pt.Y), 0, hwnd, 0)
	procPostMessageW.Call(hwnd, wmNull, 0, 0)
}

func appendMenuItem(menu, flags uintptr, id uint32, text string) {
	label, err := syscall.UTF16PtrFromString(text)
	if err != nil {
		return
	}

	procAppendMenuW.Call(menu, flags, uintptr(id), uintptr(unsafe.Pointer(label)))
}
