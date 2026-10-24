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
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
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

	// detachedProcess/createNewProcessGroup make the relaunched copy own no
	// console and no longer belong to the launching terminal's process
	// group, so closing that terminal neither delivers CTRL_CLOSE_EVENT nor
	// Ctrl+C/Ctrl+Break to it. See relaunchDetached.
	detachedProcess       = 0x00000008
	createNewProcessGroup = 0x00000200

	// detachedEnvVar marks the relaunched copy so it installs the hook
	// instead of relaunching itself again, forever.
	detachedEnvVar = "WIN_WIN_IME_DETACHED"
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

	// passThrough, when set via -pass-through, lets the <prefix>+LWin /
	// <prefix>+RWin IME hotkeys propagate to other apps/OS instead of being
	// swallowed by this hook. It's deliberately not a saved setting: it is
	// only useful alongside another tool hooking the same keys, so it isn't
	// worth a place in the settings window.
	passThrough bool

	// debug, when set via -debug, prints per-key and IME hotkey activity
	// to the console. Without it the process is silent, which is what you
	// want when it's launched automatically at Windows login.
	debug bool

	// prefix and autoOff are the running settings (see settings and
	// applySettings): saved ones, overridden for this run by -prefix /
	// -auto-off given on the command line.
	//
	// prefix is the modifier key (Shift/Ctrl/Alt) that must be held
	// alongside Left/Right Win to trigger the IME hotkey.
	prefix = prefixCtrl

	// autoOff forces the IME off when focus enters a field matched by
	// shouldForceIMEOff.
	autoOff bool

	// foreground, when set via -foreground, keeps the hook in this process
	// (and thus tied to the launching terminal) instead of relaunching it
	// detached in the background.
	foreground bool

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

// visitedFlagArgs renders the flags the user explicitly passed as
// "-name=value" pairs, skipping the named ones. Both the startup
// registration and the background relaunch have to reproduce the current
// configuration on another command line, and neither may carry the
// one-shot flag that triggered it.
func visitedFlagArgs(skip ...string) []string {
	var args []string
	flag.Visit(func(f *flag.Flag) {
		if slices.Contains(skip, f.Name) {
			return
		}
		args = append(args, fmt.Sprintf("-%s=%s", f.Name, f.Value.String()))
	})
	return args
}

// relaunchDetached starts a second copy of this executable in its own
// console-less process group and returns its pid; the caller is expected to
// exit right after. A process started from a terminal shares that
// terminal's console and dies with it, so surviving the terminal requires
// handing the hook over to a detached child rather than any flag on this
// process.
func relaunchDetached(args []string) (int, error) {
	exePath, err := os.Executable()
	if err != nil {
		return 0, fmt.Errorf("resolve executable path: %w", err)
	}

	cmd := exec.Command(exePath, args...)
	cmd.Env = append(os.Environ(), detachedEnvVar+"=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: detachedProcess | createNewProcessGroup,
	}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	pid := cmd.Process.Pid
	// Nothing ever calls Wait on this child, so release the handle rather
	// than leaking it for the (brief) rest of this process's life.
	return pid, cmd.Process.Release()
}

// registerStartup points the per-user "Run" registry key at this
// executable's absolute path, so Windows launches it automatically at
// login. HKCU (not HKLM) is used deliberately so no admin rights are
// required. No flags are registered: settings come from the registry (see
// loadSettings), and flags on the Run entry would override whatever the
// settings window saves at every login.
func registerStartup() error {
	exePath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve executable path: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(exePath); err == nil {
		exePath = resolved
	}
	return regSetString(runKeyPath, runValueName, `"`+exePath+`"`)
}

// isStartupRegistered reports whether the Run value registerStartup writes
// exists, i.e. whether the settings window's login checkbox starts checked.
func isStartupRegistered() bool {
	_, ok := regGetString(runKeyPath, runValueName)
	return ok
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
			if logging() {
				logLine(formatKeyWithMods(name, ctrl, alt, shift, isDown(vkLWin) || isDown(vkRWin)))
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
				if logging() {
					logLine(formatIMEActionLog(action))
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
	// The hook, the tray window, and the message loop below are all
	// thread-affine: SetWindowsHookEx delivers callbacks on the thread that
	// installed it and only if that same thread pumps messages, and a
	// window's messages can only be dispatched by its creating thread.
	runtime.LockOSThread()

	flag.BoolVar(&passThrough, "pass-through", false,
		"let the IME hotkey's key events (<prefix>+LeftWin / <prefix>+RightWin) propagate to other apps/OS instead of being swallowed")
	flag.BoolVar(&debug, "debug", false,
		"print per-key and IME hotkey activity to the console (default: silent)")
	startup := flag.Bool("startup", false,
		"register win-win-ime to run automatically at Windows login, then start monitoring")
	uninstall := flag.Bool("uninstall", false,
		"remove win-win-ime from Windows login startup and exit, without starting monitoring")
	// -prefix / -auto-off only override the saved settings for this run
	// (see settings.applyFlag); their variables are unused.
	flag.String("prefix", "ctrl",
		"modifier held with Left/Right Win to trigger the IME hotkey: shift, ctrl, or alt")
	flag.Bool("auto-off", true,
		"turn the IME off when focus enters Windows Terminal or Chrome's address bar")
	flag.BoolVar(&foreground, "foreground", false,
		"keep running in this terminal instead of detaching into the background (implied by -debug)")
	flag.Parse()

	s := loadSettings()
	var flagErr error
	flag.Visit(func(f *flag.Flag) {
		if err := s.applyFlag(f.Name, f.Value.String()); err != nil && flagErr == nil {
			flagErr = err
		}
	})
	if flagErr != nil {
		fmt.Fprintln(os.Stderr, flagErr)
		os.Exit(2)
	}
	applySettings(s)

	if *uninstall {
		if err := unregisterStartup(); err != nil {
			fmt.Fprintln(os.Stderr, "failed to remove startup entry:", err)
			os.Exit(1)
		}
		fmt.Println("win-win-ime: removed from Windows login startup")
		return
	}

	if *startup {
		if err := registerStartup(); err != nil {
			fmt.Fprintln(os.Stderr, "failed to register startup entry:", err)
			os.Exit(1)
		}
		fmt.Println("win-win-ime: registered to run automatically at Windows login")
		if len(visitedFlagArgs("startup", "uninstall", "debug", "foreground")) > 0 {
			fmt.Println("win-win-ime: options given here apply to this run only; save them from the tray menu's Settings to keep them at login")
		}
	}

	// -debug forces the foreground: a detached process has no console, so
	// its per-key logs would go nowhere.
	if !foreground && !debug && os.Getenv(detachedEnvVar) == "" {
		pid, err := relaunchDetached(visitedFlagArgs("startup", "uninstall"))
		if err != nil {
			fmt.Fprintln(os.Stderr, "failed to start in the background:", err)
			os.Exit(1)
		}
		// /F is not optional: the detached copy owns no window or console
		// for taskkill's graceful path to close.
		fmt.Printf("win-win-ime: running in the background (pid %d); stop it with: taskkill /F /PID %d\n", pid, pid)
		return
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

	if err := initTray(hInstance); err != nil {
		fmt.Fprintln(os.Stderr, "failed to create the tray icon:", err)
		os.Exit(1)
	}

	if err := initFocusWatch(); err != nil {
		fmt.Fprintln(os.Stderr, "failed to watch focus changes:", err)
		os.Exit(1)
	}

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
		if settingsWindow != 0 {
			if ret, _, _ := procIsDialogMessageW.Call(settingsWindow, uintptr(unsafe.Pointer(&m))); ret != 0 {
				continue
			}
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}
