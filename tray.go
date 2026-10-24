//go:build windows

// Notification-area (system tray) icon and its right-click menu. A
// background win-win-ime has no window and no console, so the tray icon is
// the only way to see that it's running, turn key logging on, or quit it
// without Task Manager.
package main

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

const (
	// wmTrayCallback is the private message (WM_APP + 1) the shell posts to
	// the tray window for every mouse event on the icon.
	wmTrayCallback = 0x8000 + 1

	wmNull        = 0x0000
	wmDestroy     = 0x0002
	wmCommand     = 0x0111
	wmLButtonUp   = 0x0202
	wmRButtonUp   = 0x0205
	wmContextMenu = 0x007B

	nimAdd    = 0x00000000
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	mfString    = 0x00000000
	mfChecked   = 0x00000008
	mfSeparator = 0x00000800
	mfByCommand = 0x00000000

	tpmRightButton = 0x0002

	scClose = 0xF060

	swShow = 5

	imageIcon      = 1
	idiApplication = 32512
	smCXSmIcon     = 49
	smCYSmIcon     = 50

	// trayIconResource is the icon group name winres/winres.json gives the
	// app icon, which go-winres links into the exe as a named resource.
	trayIconResource = "APP"

	menuIDDebug = 1
	menuIDExit  = 2

	menuLabelDebug = "Show pressed keys"
	menuLabelExit  = "Exit"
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
	GuidItem         [16]byte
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
	procGetSystemMenu         = user32.NewProc("GetSystemMenu")
	procDeleteMenu            = user32.NewProc("DeleteMenu")
	procGetConsoleWindow      = kernel32.NewProc("GetConsoleWindow")
	procAllocConsole          = kernel32.NewProc("AllocConsole")
	procFreeConsole           = kernel32.NewProc("FreeConsole")
	procShowWindow            = user32.NewProc("ShowWindow")

	trayWindow uintptr
	trayIcon   uintptr

	// taskbarCreatedMsg is Explorer's "I just restarted" broadcast; see
	// trayWndProc.
	taskbarCreatedMsg uint32

	// debugConsole is the console this process allocated for itself to have
	// somewhere to print pressed keys, and origStdout the (console-less)
	// stdout it replaced. Both are nil/unused when the user launched us
	// with -foreground, since then we print to their terminal instead and
	// must not free it.
	debugConsole *os.File
	origStdout   = os.Stdout
)

// initTray creates the hidden window that receives the tray icon's mouse
// events and menu commands, then adds the icon itself. The window is never
// shown: it exists only because Shell_NotifyIcon and TrackPopupMenu both
// need an HWND to deliver messages to.
func initTray(hInstance uintptr) error {
	className, err := syscall.UTF16PtrFromString("WinWinIMETrayWindow")
	if err != nil {
		return err
	}
	windowName, err := syscall.UTF16PtrFromString("win-win-ime")
	if err != nil {
		return err
	}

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
	trayIcon = loadTrayIcon(hInstance)

	msgName, err := syscall.UTF16PtrFromString("TaskbarCreated")
	if err != nil {
		return err
	}
	ret, _, _ := procRegisterWindowMessage.Call(uintptr(unsafe.Pointer(msgName)))
	taskbarCreatedMsg = uint32(ret)

	return addTrayIcon()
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

func addTrayIcon() error {
	nid := notifyIconDataW{
		HWnd:             trayWindow,
		UFlags:           nifMessage | nifIcon | nifTip,
		UCallbackMessage: wmTrayCallback,
		HIcon:            trayIcon,
	}
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	if tip, err := syscall.UTF16FromString(formatTrayTooltip(prefix)); err == nil {
		copy(nid.SzTip[:len(nid.SzTip)-1], tip)
	}
	if ret, _, err := procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid))); ret == 0 {
		return fmt.Errorf("Shell_NotifyIconW(NIM_ADD): %w", err)
	}
	return nil
}

func removeTrayIcon() {
	nid := notifyIconDataW{HWnd: trayWindow}
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
}

func trayWndProc(hwnd uintptr, message uint32, wParam uintptr, lParam uintptr) uintptr {
	switch {
	case message == wmTrayCallback:
		// The mouse event is in lParam's low word, not wParam.
		switch uint32(lParam) & 0xFFFF {
		case wmRButtonUp, wmLButtonUp, wmContextMenu:
			showTrayMenu(hwnd)
		}
		return 0

	case message == wmCommand:
		switch uint32(wParam) & 0xFFFF {
		case menuIDDebug:
			setDebug(!debug)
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
	// login-resident win-win-ime would silently lose its only UI.
	case taskbarCreatedMsg != 0 && message == taskbarCreatedMsg:
		_ = addTrayIcon()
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
	if debug {
		debugFlags |= mfChecked
	}
	appendMenuItem(menu, debugFlags, menuIDDebug, menuLabelDebug)
	procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	appendMenuItem(menu, mfString, menuIDExit, menuLabelExit)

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

// setDebug turns per-key logging on and off from the tray menu, attaching a
// console first when there's none to print to. Failing to get a console
// leaves logging off rather than enabling a mode whose entire output would
// be discarded; the unchecked menu item is the only feedback available at
// that point.
func setDebug(on bool) {
	if on == debug {
		return
	}
	if !on {
		debug = false
		releaseDebugConsole()
		return
	}
	if err := ensureDebugConsole(); err != nil {
		return
	}
	debug = true
	fmt.Println("win-win-ime: logging pressed keys; hotkey prefix is", hotkeyPrefixName(prefix))
}

func ensureDebugConsole() error {
	// A -foreground process already has the user's terminal; printing there
	// is what they asked for, and it isn't ours to allocate or free.
	if hwnd, _, _ := procGetConsoleWindow.Call(); hwnd != 0 {
		return nil
	}
	if ret, _, err := procAllocConsole.Call(); ret == 0 {
		return fmt.Errorf("AllocConsole: %w", err)
	}
	// The freshly allocated console is reachable only through CONOUT$: the
	// stdout this process inherited was the detached (console-less) one.
	f, err := os.OpenFile("CONOUT$", os.O_RDWR, 0)
	if err != nil {
		procFreeConsole.Call()
		return err
	}
	debugConsole = f
	os.Stdout = f
	// AllocConsole takes the console window's initial visibility from this
	// process's STARTUPINFO, which a launcher may have set to hidden.
	if hwnd, _, _ := procGetConsoleWindow.Call(); hwnd != 0 {
		procShowWindow.Call(hwnd, swShow)
	}
	disableConsoleClose()
	return nil
}

func releaseDebugConsole() {
	if debugConsole == nil {
		return
	}
	os.Stdout = origStdout
	debugConsole.Close()
	debugConsole = nil
	procFreeConsole.Call()
}

// disableConsoleClose greys out the debug console's [X] button. Closing a
// console window terminates every process attached to it, so one stray
// click there would take the hook down with it; unchecking the tray menu
// item is the way back out.
func disableConsoleClose() {
	hwnd, _, _ := procGetConsoleWindow.Call()
	if hwnd == 0 {
		return
	}
	menu, _, _ := procGetSystemMenu.Call(hwnd, 0)
	if menu == 0 {
		return
	}
	procDeleteMenu.Call(menu, scClose, mfByCommand)
}
