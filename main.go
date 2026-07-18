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
	"path/filepath"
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

	hkeyCurrentUser   = 0x80000001
	regKeySetValue    = 0x0002
	regSZ             = 1
	errorFileNotFound = 2

	// runKeyPath is where Windows looks for per-user auto-start entries;
	// no admin rights required, unlike the HKLM equivalent.
	runKeyPath   = `Software\Microsoft\Windows\CurrentVersion\Run`
	runValueName = "win-win-ime"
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
	advapi32 = syscall.NewLazyDLL("advapi32.dll")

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
	procRegCreateKeyExW     = advapi32.NewProc("RegCreateKeyExW")
	procRegSetValueExW      = advapi32.NewProc("RegSetValueExW")
	procRegCloseKey         = advapi32.NewProc("RegCloseKey")
	procRegDeleteKeyValueW  = advapi32.NewProc("RegDeleteKeyValueW")

	hookHandle uintptr

	// passThrough, when set via -pass-through, lets the Shift+LWin /
	// Shift+RWin IME hotkeys propagate to other apps/OS instead of being
	// swallowed by this hook.
	passThrough bool

	// debug, when set via -debug, prints per-key and IME hotkey activity
	// to the console. Without it the process is silent, which is what you
	// want when it's launched automatically at Windows login.
	debug bool

	// prefix is the modifier key (Shift/Ctrl/Alt) that must be held
	// alongside Left/Right Win to trigger the IME hotkey, set via -prefix.
	prefix = prefixCtrl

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

// registerStartup points the per-user "Run" registry key at this
// executable's absolute path plus args (the flags the user explicitly
// passed alongside -startup, e.g. "-prefix=shift" — see flag.Visit in
// main), so Windows launches it automatically at login with the same
// configuration. HKCU (not HKLM) is used deliberately so no admin rights
// are required.
func registerStartup(args []string) error {
	exePath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve executable path: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(exePath); err == nil {
		exePath = resolved
	}

	cmd := `"` + exePath + `"`
	for _, a := range args {
		cmd += " " + a
	}

	subKey, err := syscall.UTF16PtrFromString(runKeyPath)
	if err != nil {
		return err
	}
	var hKey uintptr
	ret, _, _ := procRegCreateKeyExW.Call(
		uintptr(hkeyCurrentUser),
		uintptr(unsafe.Pointer(subKey)),
		0, 0, 0,
		uintptr(regKeySetValue),
		0,
		uintptr(unsafe.Pointer(&hKey)),
		0,
	)
	if ret != 0 {
		return fmt.Errorf("RegCreateKeyExW failed: error %d", ret)
	}
	defer procRegCloseKey.Call(hKey)

	valueName, err := syscall.UTF16PtrFromString(runValueName)
	if err != nil {
		return err
	}
	data, err := syscall.UTF16FromString(cmd)
	if err != nil {
		return err
	}
	ret, _, _ = procRegSetValueExW.Call(
		hKey,
		uintptr(unsafe.Pointer(valueName)),
		0,
		uintptr(regSZ),
		uintptr(unsafe.Pointer(&data[0])),
		uintptr(len(data)*2),
	)
	if ret != 0 {
		return fmt.Errorf("RegSetValueExW failed: error %d", ret)
	}
	return nil
}

// unregisterStartup removes the Run value registerStartup created. It is a
// no-op (not an error) if the value was never registered.
func unregisterStartup() error {
	subKey, err := syscall.UTF16PtrFromString(runKeyPath)
	if err != nil {
		return err
	}
	valueName, err := syscall.UTF16PtrFromString(runValueName)
	if err != nil {
		return err
	}
	ret, _, _ := procRegDeleteKeyValueW.Call(
		uintptr(hkeyCurrentUser),
		uintptr(unsafe.Pointer(subKey)),
		uintptr(unsafe.Pointer(valueName)),
	)
	if ret != 0 && ret != errorFileNotFound {
		return fmt.Errorf("RegDeleteKeyValueW failed: error %d", ret)
	}
	return nil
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
			if debug {
				fmt.Println(formatKeyWithMods(name, ctrl, alt, shift, isDown(vkLWin) || isDown(vkRWin)))
			}

			var alreadyDown bool
			switch kb.VkCode {
			case vkLWin:
				alreadyDown, lwinDown = lwinDown, true
			case vkRWin:
				alreadyDown, rwinDown = rwinDown, true
			}

			if action := imeHotkeyAction(kb.VkCode, alreadyDown, prefix, shift, ctrl, alt); action != imeActionNone {
				setIMEOpenStatus(action == imeActionOn)
				if debug {
					fmt.Println(formatIMEActionLog(action))
				}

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
		"let the IME hotkey's key events (<prefix>+LeftWin / <prefix>+RightWin) propagate to other apps/OS instead of being swallowed")
	flag.BoolVar(&debug, "debug", false,
		"print per-key and IME hotkey activity to the console (default: silent)")
	startup := flag.Bool("startup", false,
		"register win-win-ime to run automatically at Windows login, then start monitoring")
	uninstall := flag.Bool("uninstall", false,
		"remove win-win-ime from Windows login startup and exit, without starting monitoring")
	prefixFlag := flag.String("prefix", "ctrl",
		"modifier held with Left/Right Win to trigger the IME hotkey: shift, ctrl, or alt")
	flag.Parse()

	parsedPrefix, err := parseHotkeyPrefix(*prefixFlag)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	prefix = parsedPrefix

	if *uninstall {
		if err := unregisterStartup(); err != nil {
			fmt.Fprintln(os.Stderr, "failed to remove startup entry:", err)
			os.Exit(1)
		}
		fmt.Println("win-win-ime: removed from Windows login startup")
		return
	}

	if *startup {
		var startupArgs []string
		flag.Visit(func(f *flag.Flag) {
			if f.Name == "startup" || f.Name == "uninstall" {
				return
			}
			startupArgs = append(startupArgs, fmt.Sprintf("-%s=%s", f.Name, f.Value.String()))
		})
		if err := registerStartup(startupArgs); err != nil {
			fmt.Fprintln(os.Stderr, "failed to register startup entry:", err)
			os.Exit(1)
		}
		fmt.Println("win-win-ime: registered to run automatically at Windows login")
	}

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

	if debug {
		fmt.Println("win-win-ime: monitoring keyboard globally. Press Ctrl+C in this window to stop.")
		fmt.Println("win-win-ime: hotkey prefix is", hotkeyPrefixName(prefix))
		if passThrough {
			fmt.Println("win-win-ime: -pass-through set, IME hotkeys will propagate to other apps")
		}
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
