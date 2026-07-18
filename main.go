//go:build windows

// win-win-ime installs a global low-level keyboard hook and logs every key
// press to the console, regardless of which window has focus (Chrome,
// a WSL terminal running vim, etc.) since the hook sits below per-app
// input routing at the Windows message level.
package main

import (
	"flag"
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

const (
	whKeyboardLL = 13
	wmKeyDown    = 0x0100
	wmSysKeyDown = 0x0104
	wmKeyUp      = 0x0101
	wmSysKeyUp   = 0x0105

	llkhfExtended = 0x01

	wmImeControl     = 0x0283
	imcSetOpenStatus = 0x0006
)

type kbdllhookstruct struct {
	VkCode      uint32
	ScanCode    uint32
	Flags       uint32
	Time        uint32
	DwExtraInfo uintptr
}

type msg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      struct{ X, Y int32 }
}

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	imm32    = syscall.NewLazyDLL("imm32.dll")

	procSetWindowsHookExW   = user32.NewProc("SetWindowsHookExW")
	procCallNextHookEx      = user32.NewProc("CallNextHookEx")
	procUnhookWindowsHookEx = user32.NewProc("UnhookWindowsHookEx")
	procGetMessageW         = user32.NewProc("GetMessageW")
	procTranslateMessage    = user32.NewProc("TranslateMessage")
	procDispatchMessageW    = user32.NewProc("DispatchMessageW")
	procGetKeyNameTextW     = user32.NewProc("GetKeyNameTextW")
	procGetAsyncKeyState    = user32.NewProc("GetAsyncKeyState")
	procGetModuleHandleW    = kernel32.NewProc("GetModuleHandleW")
	procGetForegroundWindow = user32.NewProc("GetForegroundWindow")
	procSendMessageW        = user32.NewProc("SendMessageW")
	procImmGetDefaultIMEWnd = imm32.NewProc("ImmGetDefaultIMEWnd")

	hookHandle uintptr

	// passThrough, when set via -pass-through, lets the Shift+LWin /
	// Shift+RWin IME hotkeys propagate to other apps/OS instead of being
	// swallowed by this hook.
	passThrough bool

	// lwinDown/rwinDown latch physical key state so OS auto-repeat on a
	// held Win key doesn't refire the IME hotkey on every repeat.
	lwinDown, rwinDown bool
	// lwinSwallowNextUp/rwinSwallowNextUp ensure a swallowed keydown's
	// matching keyup is swallowed too, so Windows never sees a lone Win
	// keyup without its keydown (which can trigger the Start menu).
	lwinSwallowNextUp, rwinSwallowNextUp bool
)

func isDown(vk int) bool {
	ret, _, _ := procGetAsyncKeyState.Call(uintptr(vk))
	return ret&0x8000 != 0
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

// setIMEOpenStatus toggles the IME open state of whichever window
// currently has focus, via its IME UI window (ImmSetOpenStatus on another
// process's HIMC is unreliable; going through ImmGetDefaultIMEWnd +
// WM_IME_CONTROL is the documented-safe cross-process approach). No-ops
// silently if there's no foreground window or it has no IME window (e.g.
// a non-IME-aware app).
func setIMEOpenStatus(open bool) {
	fgWnd, _, _ := procGetForegroundWindow.Call()
	if fgWnd == 0 {
		return
	}
	imeWnd, _, _ := procImmGetDefaultIMEWnd.Call(fgWnd)
	if imeWnd == 0 {
		return
	}
	var openParam uintptr
	if open {
		openParam = 1
	}
	procSendMessageW.Call(imeWnd, uintptr(wmImeControl), uintptr(imcSetOpenStatus), openParam)
}

func lowLevelKeyboardProc(nCode int32, wParam uintptr, lParam uintptr) uintptr {
	if nCode >= 0 {
		kb := (*kbdllhookstruct)(unsafe.Pointer(lParam))

		switch wParam {
		case wmKeyDown, wmSysKeyDown:
			name := keyName(kb.ScanCode, kb.Flags)
			if name == "" {
				name = fmt.Sprintf("VK_0x%02X", kb.VkCode)
			}
			ctrl := isDown(vkControl)
			alt := isDown(vkMenu)
			shift := isDown(vkShift)
			fmt.Println(formatKeyWithMods(name, ctrl, alt, shift, isDown(vkLWin) || isDown(vkRWin)))

			var alreadyDown bool
			switch kb.VkCode {
			case vkLWin:
				alreadyDown, lwinDown = lwinDown, true
			case vkRWin:
				alreadyDown, rwinDown = rwinDown, true
			}

			if action := imeHotkeyAction(kb.VkCode, alreadyDown, shift, ctrl, alt); action != imeActionNone {
				setIMEOpenStatus(action == imeActionOn)
				fmt.Println(formatIMEActionLog(action))

				if !passThrough {
					switch kb.VkCode {
					case vkLWin:
						lwinSwallowNextUp = true
					case vkRWin:
						rwinSwallowNextUp = true
					}
					return 1
				}
			}

		case wmKeyUp, wmSysKeyUp:
			switch kb.VkCode {
			case vkLWin:
				lwinDown = false
				if lwinSwallowNextUp {
					lwinSwallowNextUp = false
					return 1
				}
			case vkRWin:
				rwinDown = false
				if rwinSwallowNextUp {
					rwinSwallowNextUp = false
					return 1
				}
			}
		}
	}
	ret, _, _ := procCallNextHookEx.Call(hookHandle, uintptr(nCode), wParam, lParam)
	return ret
}

func main() {
	flag.BoolVar(&passThrough, "pass-through", false,
		"let the Shift+LeftWin / Shift+RightWin IME hotkeys propagate to other apps/OS instead of being swallowed")
	flag.Parse()

	hInstance, _, _ := procGetModuleHandleW.Call(0)

	callback := syscall.NewCallback(func(nCode int32, wParam uintptr, lParam uintptr) uintptr {
		return lowLevelKeyboardProc(nCode, wParam, lParam)
	})

	h, _, err := procSetWindowsHookExW.Call(
		uintptr(whKeyboardLL),
		callback,
		hInstance,
		0,
	)
	if h == 0 {
		fmt.Fprintln(os.Stderr, "failed to install keyboard hook:", err)
		os.Exit(1)
	}
	hookHandle = h
	defer procUnhookWindowsHookEx.Call(hookHandle)

	fmt.Println("win-win-ime: monitoring keyboard globally. Press Ctrl+C in this window to stop.")
	if passThrough {
		fmt.Println("win-win-ime: -pass-through set, IME hotkeys will propagate to other apps")
	}

	var m msg
	for {
		ret, _, _ := procGetMessageW.Call(
			uintptr(unsafe.Pointer(&m)),
			0, 0, 0,
		)
		if int32(ret) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}
