//go:build windows

// The log window the tray menu's "Show pressed keys" opens. It is a plain
// window of sayuw-ime's own rather than a console: closing a console
// kills every process attached to it, i.e. the resident hook, and with
// Windows Terminal as the default console host the console's close button
// may not even be disableable. Closing this window only turns logging off.

package main

import (
	"fmt"
	"syscall"
	"unsafe"
)

const (
	wmCreate  = 0x0001
	wmSize    = 0x0005
	wmSetFont = 0x0030

	wsOverlappedWindow = 0x00CF0000
	wsChild            = 0x40000000
	wsVisible          = 0x10000000
	wsVScroll          = 0x00200000
	wsExClientEdge     = 0x00000200
	esMultiline        = 0x0004
	esAutoVScroll      = 0x0040
	esReadOnly         = 0x0800
	cwUseDefault       = 0x80000000

	emSetSel       = 0x00B1
	emScrollCaret  = 0x00B7
	emGetLineCount = 0x00BA
	emLineIndex    = 0x00BB
	emReplaceSel   = 0x00C2
	emSetLimitText = 0x00C5

	swShow         = 5
	swRestore      = 9
	colorWindow    = 5
	idcArrow       = 32512
	defaultGUIFont = 17

	// maxLogLines bounds the log window's text so a window left open for
	// days doesn't grow without limit; the oldest lines are dropped.
	maxLogLines = 1000
)

var (
	gdi32 = syscall.NewLazyDLL("gdi32.dll")

	procShowWindow           = user32.NewProc("ShowWindow")
	procIsIconic             = user32.NewProc("IsIconic")
	procMoveWindow           = user32.NewProc("MoveWindow")
	procLoadCursorW          = user32.NewProc("LoadCursorW")
	procGetWindowTextLengthW = user32.NewProc("GetWindowTextLengthW")
	procGetStockObject       = gdi32.NewProc("GetStockObject")

	logWindowClassRegistered bool
	// logWindow is the open log window, or 0 when it's closed (which is
	// what turns its share of logging() off), and logEdit its text area.
	logWindow, logEdit uintptr
)

// logging reports whether any log output is wanted: on the -debug
// terminal, in the log window, or both.
func logging() bool {
	return debug || logWindow != 0
}

// syncLogKeys tells the hook thread whether to report pressed keys; call
// it whenever logging() may have changed.
func syncLogKeys() {
	logKeys.Store(logging())
}

// logLine writes one line of log output to wherever logging() is directed.
func logLine(s string) {
	if debug {
		fmt.Println(s)
	}

	if logEdit != 0 {
		appendLogText(s + "\r\n")
	}
}

func toggleLogWindow() {
	if logWindow != 0 {
		procDestroyWindow.Call(logWindow)

		return
	}

	showLogWindow()
}

// showLogWindow opens the log window, or brings it to the front when it's
// already open. The settings window's button uses it rather than
// toggleLogWindow: a user who clicks it again to find the window wants it
// shown, not closed.
func showLogWindow() {
	if logWindow != 0 {
		if iconic, _, _ := procIsIconic.Call(logWindow); iconic != 0 {
			procShowWindow.Call(logWindow, swRestore)
		}

		showWindow(logWindow)

		return
	}

	if err := openLogWindow(); err != nil {
		return
	}

	logLine("sayuw-ime " + version + ": logging pressed keys. " + formatTrayTooltip(*activeBindings.Load(), uiTextEN))
}

func openLogWindow() error {
	className := utf16Ptr("SayuwIMELogWindow")

	if !logWindowClassRegistered {
		cursor, _, _ := procLoadCursorW.Call(0, idcArrow)
		wc := wndClassExW{
			LpfnWndProc:   syscall.NewCallback(logWndProc),
			HInstance:     trayInstance,
			HIcon:         trayIcon,
			HCursor:       cursor,
			HbrBackground: colorWindow + 1,
			LpszClassName: className,
		}

		wc.CbSize = uint32(unsafe.Sizeof(wc))
		if ret, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); ret == 0 {
			return fmt.Errorf("RegisterClassExW: %w", err)
		}

		logWindowClassRegistered = true
	}

	title := utf16Ptr(formatWindowTitle(ui.LogTitleFormat))

	x, y := cwUseDefault, cwUseDefault
	if offscreenWindows {
		x, y = offscreenXY, offscreenXY
	}

	hwnd, _, err := procCreateWindowExW.Call(
		windowExStyle(),
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(title)),
		wsOverlappedWindow,
		uintptr(x), uintptr(y), 640, 420,
		0, 0,
		trayInstance,
		0,
	)
	if hwnd == 0 {
		return fmt.Errorf("CreateWindowExW: %w", err)
	}

	logWindow = hwnd

	syncLogKeys()
	showWindow(hwnd)

	return nil
}

// offscreenWindows makes the settings and log windows open off-screen,
// unactivated and without a taskbar button. Only the smoke tests set it,
// so running them doesn't take over the desktop of whoever runs them.
var offscreenWindows bool

const (
	offscreenXY      = -32000
	wsExToolWindow   = 0x00000080
	swShowNoActivate = 4
)

func windowExStyle() uintptr {
	if offscreenWindows {
		return wsExToolWindow
	}

	return 0
}

func showWindow(hwnd uintptr) {
	if offscreenWindows {
		procShowWindow.Call(hwnd, swShowNoActivate)

		return
	}

	procShowWindow.Call(hwnd, swShow)
	procSetForegroundWindow.Call(hwnd)
}

func logWndProc(hwnd uintptr, message uint32, wParam uintptr, lParam uintptr) uintptr {
	switch message {
	case wmCreate:
		className, _ := syscall.UTF16PtrFromString("EDIT")
		logEdit, _, _ = procCreateWindowExW.Call(
			wsExClientEdge,
			uintptr(unsafe.Pointer(className)),
			0,
			wsChild|wsVisible|wsVScroll|esMultiline|esAutoVScroll|esReadOnly,
			0, 0, 0, 0,
			hwnd, 0,
			trayInstance,
			0,
		)
		font, _, _ := procGetStockObject.Call(defaultGUIFont)
		procSendMessageW.Call(logEdit, wmSetFont, font, 0)
		// 0 lifts the edit control's default ~32K-character cap;
		// maxLogLines bounds it instead.
		procSendMessageW.Call(logEdit, emSetLimitText, 0, 0)

		return 0

	case wmSize:
		if logEdit != 0 {
			procMoveWindow.Call(logEdit, 0, 0, lParam&0xFFFF, (lParam>>16)&0xFFFF, 1)
		}

		return 0

	case wmSetFocus:
		// So the log can be scrolled and copied from the keyboard right
		// away.
		if logEdit != 0 {
			procSetFocus.Call(logEdit)
		}

		return 0

	case wmDestroy:
		logWindow, logEdit = 0, 0

		syncLogKeys()

		return 0
	}

	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(message), wParam, lParam)

	return ret
}

// appendLogText appends text at the end of the log and scrolls to it,
// first dropping the oldest lines beyond maxLogLines.
func appendLogText(text string) {
	if lines, _, _ := procSendMessageW.Call(logEdit, emGetLineCount, 0, 0); lines > maxLogLines {
		cut, _, _ := procSendMessageW.Call(logEdit, emLineIndex, lines-maxLogLines, 0)
		replaceLogSelection(0, cut, "")
	}

	end, _, _ := procGetWindowTextLengthW.Call(logEdit)
	replaceLogSelection(end, end, text)
	procSendMessageW.Call(logEdit, emScrollCaret, 0, 0)
}

func replaceLogSelection(start, end uintptr, text string) {
	p, err := syscall.UTF16PtrFromString(text)
	if err != nil {
		return
	}

	procSendMessageW.Call(logEdit, emSetSel, start, end)
	procSendMessageW.Call(logEdit, emReplaceSel, 0, uintptr(unsafe.Pointer(p)))
}
