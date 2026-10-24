//go:build windows

// The low-level keyboard and mouse hooks, on a thread of their own. Windows
// makes every keystroke in the session wait for a low-level hook to
// return, and silently removes a hook that takes longer than
// LowLevelHooksTimeout (at most 1s). So the hook thread does nothing that
// can block: it decides taps with hotkeyMachine and hands everything else
// (IME requests to other apps, logging) to the main thread through
// latestRequest / hookLogs.
package main

import (
	"fmt"
	"runtime"
	"sync/atomic"
	"syscall"
	"unsafe"
)

const (
	whKeyboardLL = 13
	whMouseLL    = 14

	wmKeyDown    = 0x0100
	wmKeyUp      = 0x0101
	wmSysKeyDown = 0x0104
	wmSysKeyUp   = 0x0105

	wmLButtonDown = 0x0201
	wmRButtonDown = 0x0204
	wmMButtonDown = 0x0207
	wmMouseWheel  = 0x020A
	wmXButtonDown = 0x020B
	wmMouseHWheel = 0x020E

	llkhfExtended = 0x01

	inputKeyboard        = 1
	keyeventfExtendedKey = 0x0001
	keyeventfKeyUp       = 0x0002

	// injectedMarker tags the key events this process injects (see
	// injectMaskedRelease), so the hook passes them through instead of
	// feeding them back into the hotkey machine.
	injectedMarker = 0x53415955 // "SAYU"

	// wmHookEvent is posted to the tray window (WM_APP + 2) whenever the
	// hook thread queues something in latestRequest or hookLogs.
	wmHookEvent = 0x8000 + 2
)

type kbdllhookstruct struct {
	VkCode      uint32
	ScanCode    uint32
	Flags       uint32
	Time        uint32
	DwExtraInfo uintptr
}

// keyboardInput is an INPUT (type INPUT_KEYBOARD) for SendInput, padded to
// the 40-byte x64 size of the union's largest member, MOUSEINPUT.
type keyboardInput struct {
	Type      uint32
	_         uint32
	Vk        uint16
	Scan      uint16
	Flags     uint32
	Time      uint32
	_         uint32
	ExtraInfo uintptr
	_         uint64
}

// imeRequest is a recognized hotkey: the action, and the window that was
// in front when it was tapped.
type imeRequest struct {
	action imeAction
	target uintptr
}

// hookEvent is a pressed key for the main thread to log.
type hookEvent struct {
	vk, scanCode, flags uint32
	mods                modState
}

var (
	procSendInput        = user32.NewProc("SendInput")
	procGetAsyncKeyState = user32.NewProc("GetAsyncKeyState")
	procCallNextHookEx   = user32.NewProc("CallNextHookEx")

	// latestRequest holds the newest hotkey request until the main thread
	// takes it. Only the newest matters — it's the state the user wants
	// now — so a newer tap simply replaces an unhandled older one instead
	// of queueing behind it (or being dropped by a full queue).
	latestRequest atomic.Pointer[imeRequest]
	// hookLogs carries pressed keys to log; when it's full, keys are
	// dropped rather than block the hook.
	hookLogs = make(chan hookEvent, 256)

	// resetHook is set by the main thread on a desktop switch and consumed
	// by the hook thread before its next event (see hotkeyMachine.reset).
	resetHook atomic.Bool

	// activeBindings is written by the main thread (applySettings) and
	// read by the hook thread on every key.
	activeBindings atomic.Pointer[bindings]
	// logKeys mirrors logging() for the hook thread.
	logKeys atomic.Bool

	// Hook-thread only.
	machine                 hotkeyMachine
	keyboardHook, mouseHook uintptr
)

// startHookThread installs the hooks on a new locked OS thread and pumps
// its messages for the rest of the process's life (a low-level hook is
// called on the thread that installed it, and only while that thread
// pumps messages).
func startHookThread(hInstance uintptr) error {
	result := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		var err error
		keyboardHook, _, err = procSetWindowsHookExW.Call(whKeyboardLL, syscall.NewCallback(keyboardHookProc), hInstance, 0)
		if keyboardHook == 0 {
			result <- fmt.Errorf("install keyboard hook: %w", err)
			return
		}
		mouseHook, _, err = procSetWindowsHookExW.Call(whMouseLL, syscall.NewCallback(mouseHookProc), hInstance, 0)
		if mouseHook == 0 {
			result <- fmt.Errorf("install mouse hook: %w", err)
			return
		}
		result <- nil
		pumpMessages(nil)
	}()
	return <-result
}

func keyboardHookProc(nCode int32, wParam, lParam uintptr) uintptr {
	if nCode >= 0 {
		kb := (*kbdllhookstruct)(unsafe.Pointer(lParam))
		if kb.DwExtraInfo != injectedMarker {
			if resetHook.Swap(false) {
				machine.reset()
			}
			switch wParam {
			case wmKeyDown, wmSysKeyDown:
				mods := currentMods()
				machine.keyDown(kb.VkCode, mods, *activeBindings.Load())
				if logKeys.Load() {
					select {
					case hookLogs <- hookEvent{vk: kb.VkCode, scanCode: kb.ScanCode, flags: kb.Flags, mods: mods}:
						wakeMainThread()
					default:
					}
				}
			case wmKeyUp, wmSysKeyUp:
				if v := machine.keyUp(kb.VkCode); v.Action != imeActionNone {
					// GetForegroundWindow doesn't block, unlike anything
					// that asks the target app itself.
					target, _, _ := procGetForegroundWindow.Call()
					latestRequest.Store(&imeRequest{action: v.Action, target: target})
					wakeMainThread()
					if v.Mask && injectMaskedRelease(kb) {
						return 1
					}
				}
			}
		}
	}
	ret, _, _ := procCallNextHookEx.Call(keyboardHook, uintptr(nCode), wParam, lParam)
	return ret
}

func mouseHookProc(nCode int32, wParam, lParam uintptr) uintptr {
	if nCode >= 0 {
		switch wParam {
		case wmLButtonDown, wmRButtonDown, wmMButtonDown, wmXButtonDown, wmMouseWheel, wmMouseHWheel:
			machine.mouseDown()
		}
	}
	ret, _, _ := procCallNextHookEx.Call(mouseHook, uintptr(nCode), wParam, lParam)
	return ret
}

// resetHookOnDesktopSwitch is the main thread's WinEvent callback for
// EVENT_SYSTEM_DESKTOPSWITCH.
func resetHookOnDesktopSwitch(hook, event, hwnd, idObject, idChild, idEventThread, eventTime uintptr) uintptr {
	resetHook.Store(true)
	return 0
}

// injectMaskedRelease injects vkMask down/up followed by kb's release, to
// replace kb's (swallowed) physical release, so Windows sees a key
// combination: a tapped Win then doesn't open the Start menu, and a tapped
// Alt doesn't activate the menu bar. It reports whether the caller may
// swallow the physical release, i.e. whether the replacement release went
// in; otherwise the physical one must pass, or Windows would keep the key
// down and turn later typing into shortcuts.
func injectMaskedRelease(kb *kbdllhookstruct) bool {
	release := keyboardInput{Type: inputKeyboard, Vk: uint16(kb.VkCode), Scan: uint16(kb.ScanCode), Flags: keyeventfKeyUp, ExtraInfo: injectedMarker}
	if kb.Flags&llkhfExtended != 0 {
		release.Flags |= keyeventfExtendedKey
	}
	inputs := []keyboardInput{
		{Type: inputKeyboard, Vk: vkMask, ExtraInfo: injectedMarker},
		{Type: inputKeyboard, Vk: vkMask, Flags: keyeventfKeyUp, ExtraInfo: injectedMarker},
		release,
	}
	n, _, _ := procSendInput.Call(uintptr(len(inputs)), uintptr(unsafe.Pointer(&inputs[0])), unsafe.Sizeof(inputs[0]))
	if n == 1 {
		// Only the mask's keydown went in; release it too, or Windows
		// would hold vkMask down.
		procSendInput.Call(1, uintptr(unsafe.Pointer(&inputs[1])), unsafe.Sizeof(inputs[1]))
	}
	return n == uintptr(len(inputs))
}

func currentMods() modState {
	return modState{
		Ctrl:  isDown(vkControl),
		Shift: isDown(vkShift),
		Alt:   isDown(vkMenu),
		Win:   isDown(vkLWin) || isDown(vkRWin),
	}
}

func isDown(vk int) bool {
	ret, _, _ := procGetAsyncKeyState.Call(uintptr(vk))
	return ret&0x8000 != 0
}

func wakeMainThread() {
	procPostMessageW.Call(trayWindow, wmHookEvent, 0, 0)
}

// maxLogsPerWake bounds how many queued key logs one wake-up handles, so a
// backlog can't keep the main thread from its other messages.
const maxLogsPerWake = 64

// handleHookEvents runs on the main thread, where blocking on another app
// (setIMEOpenStatus) no longer holds up the whole session's keyboard. The
// IME request goes first; it's what the user is waiting for.
func handleHookEvents() {
	if req := latestRequest.Swap(nil); req != nil {
		// The main thread may have been busy (a slow app, an MSAA query);
		// if focus moved on meanwhile, the request was meant for a window
		// that's no longer in front and mustn't be applied to the new one.
		r := imeFocusMoved
		if fg, _, _ := procGetForegroundWindow.Call(); fg == req.target {
			r = setIMEOpenStatus(req.action == imeActionOn)
		}
		if logging() {
			logLine(formatIMEActionLog(req.action, r))
		}
	}
	for range maxLogsPerWake {
		select {
		case e := <-hookLogs:
			name := keyName(e.scanCode, e.flags)
			if name == "" {
				name = fmt.Sprintf("VK_0x%02X", e.vk)
			}
			logLine(formatKeyWithMods(name, e.mods))
		default:
			return
		}
	}
	wakeMainThread()
}

func keyName(scanCode, flags uint32) string {
	lParam := buildKeyLParam(scanCode, flags&llkhfExtended != 0)
	buf := make([]uint16, 64)
	n, _, _ := procGetKeyNameTextW.Call(
		lParam,
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
	)
	if n == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}
