//go:build windows

// sayuw-ime turns the focused window's Japanese IME off and on with a pair
// of global hotkeys (Ctrl + Left/Right Win by default), and off on its own
// when focus enters a terminal or a browser's address bar. It runs in the
// background with a notification-area icon as its only UI.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"syscall"
	"time"
	"unsafe"
)

const (
	hkeyCurrentUser   = 0x80000001
	regKeySetValue    = 0x0002
	regSZ             = 1
	errorFileNotFound = 2
	errorAlreadyExist = 183

	// runKeyPath is where Windows looks for per-user auto-start entries;
	// no admin rights required, unlike the HKLM equivalent.
	runKeyPath   = `Software\Microsoft\Windows\CurrentVersion\Run`
	runValueName = "sayuw-ime"

	// detachedProcess/createNewProcessGroup keep the relaunched copy out of
	// the launching terminal's console and process group, so closing that
	// terminal neither delivers CTRL_CLOSE_EVENT nor Ctrl+C/Ctrl+Break to
	// it. See startInBackground.
	detachedProcess       = 0x00000008
	createNewProcessGroup = 0x00000200

	// detachedEnvVar marks the relaunched copy so it runs instead of
	// relaunching itself again, forever; eventsEnvVar is the name prefix of
	// the events it sets to report how its startup went (see
	// startInBackground).
	detachedEnvVar = "SAYUW_IME_DETACHED"
	eventsEnvVar   = "SAYUW_IME_EVENTS"

	// exitHandedOff is the detached copy's exit code when it found another
	// instance already running and handed over to it.
	exitHandedOff = 3

	// instanceMutexName is held by the running instance for its lifetime;
	// "Local\" scopes it to this login session, so other users' sessions
	// run their own instance.
	instanceMutexName = `Local\sayuw-ime`

	attachParentProcess = ^uintptr(0)  // ATTACH_PARENT_PROCESS
	stdOutputHandle     = ^uintptr(10) // STD_OUTPUT_HANDLE (-11)
	synchronize         = 0x00100000
	eventModifyState    = 0x0002
	waitObject0         = 0
	waitTimeout         = 0x102
	mbIconError         = 0x10
)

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

	procSetWindowsHookExW        = user32.NewProc("SetWindowsHookExW")
	procGetMessageW              = user32.NewProc("GetMessageW")
	procTranslateMessage         = user32.NewProc("TranslateMessage")
	procDispatchMessageW         = user32.NewProc("DispatchMessageW")
	procGetKeyNameTextW          = user32.NewProc("GetKeyNameTextW")
	procGetModuleHandleW         = kernel32.NewProc("GetModuleHandleW")
	procGetForegroundWindow      = user32.NewProc("GetForegroundWindow")
	procSendMessageW             = user32.NewProc("SendMessageW")
	procFindWindowW              = user32.NewProc("FindWindowW")
	procAllowSetForegroundWindow = user32.NewProc("AllowSetForegroundWindow")
	procMessageBoxW              = user32.NewProc("MessageBoxW")
	procAttachConsole            = kernel32.NewProc("AttachConsole")
	procGetUserDefaultUILanguage = kernel32.NewProc("GetUserDefaultUILanguage")
	procGetStdHandle             = kernel32.NewProc("GetStdHandle")
	procCreateMutexW             = kernel32.NewProc("CreateMutexW")
	procOpenMutexW               = kernel32.NewProc("OpenMutexW")
	procCreateEventW             = kernel32.NewProc("CreateEventW")
	procOpenEventW               = kernel32.NewProc("OpenEventW")
	procSetEvent                 = kernel32.NewProc("SetEvent")
	procWaitForMultipleObjects   = kernel32.NewProc("WaitForMultipleObjects")
	procRegCreateKeyExW          = advapi32.NewProc("RegCreateKeyExW")
	procRegSetValueExW           = advapi32.NewProc("RegSetValueExW")
	procRegCloseKey              = advapi32.NewProc("RegCloseKey")
	procRegDeleteKeyValueW       = advapi32.NewProc("RegDeleteKeyValueW")

	// debug, when set via -debug, prints pressed keys, IME requests and
	// focus changes to the launching terminal. Without it the process is
	// silent, which is what you want when it's launched at Windows login.
	debug bool

	// foreground, when set via -foreground, keeps this process (and thus
	// its tie to the launching terminal) instead of relaunching detached.
	foreground bool

	// ui is the GUI's text, in Windows' display language (see uiTextFor).
	ui = uiTextJA

	// haveOutput is whether stdout/stderr lead anywhere (a terminal or a
	// launcher's pipes); fatalf falls back to a message box when not.
	haveOutput bool

	// autoOff and rules are the running auto-off settings (see settings
	// and applySettings); the hotkey bindings live in activeBindings, since
	// the hook thread reads them. Main thread only.
	autoOff bool
	rules   autoOffRules
)

func main() {
	// The tray window, the log/settings windows, the focus WinEvent hook
	// and the message loop below are all thread-affine: a window's (and an
	// out-of-context WinEvent hook's) messages are dispatched only on its
	// creating thread. The low-level hooks get a thread of their own (see
	// hook.go).
	runtime.LockOSThread()
	attachParentConsole()

	langID, _, _ := procGetUserDefaultUILanguage.Call()
	ui = uiTextFor(uint16(langID))

	flags := defineFlags()

	flag.Parse()

	if *flags.version {
		fmt.Println("sayuw-ime " + version)

		return
	}

	var passed []flagValue

	flag.Visit(func(f *flag.Flag) {
		passed = append(passed, flagValue{f.Name, f.Value.String()})
	})

	s, err := resolveSettings(loadSettings(), passed)
	if err != nil {
		fmt.Fprintln(os.Stderr, "sayuw-ime:", err)
		os.Exit(2)
	}

	applySettings(s)
	syncLogKeys()

	if *flags.uninstall {
		if err := unregisterStartup(); err != nil {
			fatalf("failed to remove the startup entry: %v", err)
		}

		fmt.Println("sayuw-ime: removed from Windows login startup")

		return
	}

	if *flags.startup {
		if err := registerStartup(); err != nil {
			fatalf("failed to register the startup entry: %v", err)
		}

		fmt.Println("sayuw-ime: registered to run automatically at Windows login")

		if len(visitedFlagArgs("startup", "uninstall", "debug", "foreground")) > 0 {
			fmt.Println("sayuw-ime: options given here apply to this run only; " +
				"save them in the tray menu's Settings to keep them at login")
		}
	}

	// -debug forces the foreground: a detached process has no console, so
	// its logs would go nowhere.
	if !foreground && !debug && os.Getenv(detachedEnvVar) == "" {
		if instanceRunning() {
			handOff()

			return
		}

		// Returning an exit code (rather than exiting inside) lets its
		// deferred handle cleanup run.
		os.Exit(startInBackground())
	}

	run()
}

// cliFlags are the command-line flags main acts on directly; -debug and
// -foreground set package variables instead, and the settings flags are
// read through flag.Visit.
type cliFlags struct {
	startup, uninstall, version *bool
}

func defineFlags() cliFlags {
	flag.BoolVar(&debug, "debug", false,
		"print pressed keys, IME requests and focus changes to this terminal (default: silent)")
	flag.BoolVar(&foreground, "foreground", false,
		"keep running attached to this terminal instead of in the background (implied by -debug)")

	// -prefix / -off-key / -on-key / -auto-off only override the saved
	// settings for this run (see settings.applyFlag); their variables are
	// unused.
	flag.String("prefix", "ctrl",
		"modifier held while tapping the IME OFF/ON key: ctrl, shift, alt, or none")
	flag.String("off-key", "lwin", "key that turns the IME off: lwin, rwin, lalt, ralt, or rctrl")
	flag.String("on-key", "rwin", "key that turns the IME on: lwin, rwin, lalt, ralt, or rctrl")
	flag.Bool("auto-off", true,
		"turn the IME off when focus enters a terminal or a browser's address bar")

	return cliFlags{
		startup: flag.Bool("startup", false,
			"register sayuw-ime to run automatically at Windows login, then start it"),
		uninstall: flag.Bool("uninstall", false,
			"remove sayuw-ime from Windows login startup and exit, without starting it"),
		version: flag.Bool("version", false, "print the version and exit"),
	}
}

// run is the resident part: it holds the single-instance mutex, sets
// everything up, reports readiness, and pumps messages until Exit.
func run() {
	if mutex, _, err := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(utf16Ptr(instanceMutexName)))); mutex == 0 {
		fatalf("failed to create the single-instance mutex: %v", err)
	} else if errors.Is(err, syscall.Errno(errorAlreadyExist)) {
		// Two hooks would each act on every hotkey, so a second launch
		// hands over to the first instead of running alongside it.
		handOff()

		if os.Getenv(detachedEnvVar) != "" {
			os.Exit(exitHandedOff)
		}

		return
	}

	hInstance, _, _ := procGetModuleHandleW.Call(0)
	if err := initTray(hInstance); err != nil {
		fatalf("failed to create the tray window: %v", err)
	}

	if err := initFocusWatch(); err != nil {
		fatalf("failed to watch focus changes: %v", err)
	}

	if err := startHookThread(hInstance); err != nil {
		fatalf("failed to start the keyboard hook: %v", err)
	}

	if exePath, err := executablePath(); err == nil {
		err := registerStartupOnFirstRun(settingsKeyPath, exePath, registerStartup)
		if err != nil && logging() {
			logLine(fmt.Sprintf("[sayuw-ime] registering login startup on the first run: %v", err))
		}
	}

	setStartupEvent("ready")

	if debug {
		fmt.Println("sayuw-ime " + version + ": running. Press Ctrl+C in this window to stop.")
		fmt.Println(formatTrayTooltip(*activeBindings.Load(), uiTextEN))
	}

	pumpMessages(func() uintptr { return settingsWindow })
}

// pumpMessages runs a thread's message loop until WM_QUIT. dialog, when
// non-nil, returns a window to route through IsDialogMessageW (for Tab
// navigation and Enter/Esc), or 0.
func pumpMessages(dialog func() uintptr) {
	var m msg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			return
		}

		if dialog != nil {
			if d := dialog(); d != 0 {
				if ret, _, _ := procIsDialogMessageW.Call(d, uintptr(unsafe.Pointer(&m))); ret != 0 {
					continue
				}
			}
		}

		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// attachParentConsole gives this GUI-subsystem exe somewhere to print. It
// is built as a GUI app so that launching it at login doesn't flash a
// console window; the price is that it doesn't get the launching
// terminal's console automatically. When the launcher passed std handles
// (e.g. WSL interop's pipes) those are used as they are.
func attachParentConsole() {
	if h, _, _ := procGetStdHandle.Call(stdOutputHandle); h != 0 && h != uintptr(syscall.InvalidHandle) {
		haveOutput = true

		return
	}

	if ret, _, _ := procAttachConsole.Call(attachParentProcess); ret != 0 {
		if f, err := os.OpenFile("CONOUT$", os.O_RDWR, 0); err == nil {
			os.Stdout, os.Stderr = f, f
			haveOutput = true

			return
		}
	}

	if f, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0); err == nil {
		os.Stdout, os.Stderr = f, f
	}
}

// fatalf reports a startup failure and exits. Without a terminal (the
// detached copy, or a launch from Explorer or at login) it shows a message
// box instead, or the failure would leave no trace at all. The detached
// copy first tells its launcher it failed, since the box blocks until the
// user closes it.
func fatalf(format string, args ...any) {
	text := "sayuw-ime: " + fmt.Sprintf(format, args...)
	if os.Getenv(detachedEnvVar) == "" && haveOutput {
		fmt.Fprintln(os.Stderr, text)
		os.Exit(1)
	}

	setStartupEvent("failed")
	showError(0, text)
	os.Exit(1)
}

func utf16Ptr(s string) *uint16 {
	p, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		p, _ = syscall.UTF16PtrFromString("")
	}

	return p
}

func instanceRunning() bool {
	h, _, _ := procOpenMutexW.Call(synchronize, 0, uintptr(unsafe.Pointer(utf16Ptr(instanceMutexName))))
	if h == 0 {
		return false
	}

	syscall.CloseHandle(syscall.Handle(h))

	return true
}

// handOff asks the running instance to open its settings window, so
// launching sayuw-ime again (e.g. by double-clicking the exe) is a way back
// to its settings rather than a silent no-op, and reports the outcome.
func handOff() {
	if openRunningInstanceSettings() {
		fmt.Println("sayuw-ime: already running; opened its settings")
	} else {
		fmt.Println("sayuw-ime: already running, but it couldn't be asked to open its settings")
	}
}

func openRunningInstanceSettings() bool {
	// The running instance may still be starting up: it takes the mutex
	// before it creates its tray window.
	var hwnd uintptr
	for range 30 {
		if hwnd, _, _ = procFindWindowW.Call(uintptr(unsafe.Pointer(utf16Ptr(trayWindowClass))), 0); hwnd != 0 {
			break
		}

		time.Sleep(100 * time.Millisecond)
	}

	if hwnd == 0 {
		return false
	}
	// Only the process the user just launched may hand out the right to
	// come to the foreground; without this the settings window would open
	// behind whatever is in front.
	procAllowSetForegroundWindow.Call(uintptr(windowPID(hwnd)))
	ret, _, _ := procPostMessageW.Call(hwnd, wmOpenSettings, 0, 0)

	return ret != 0
}

// visitedFlagArgs renders the flags the user explicitly passed as
// "-name=value" pairs, skipping the named ones, so the background relaunch
// keeps this run's overrides.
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

// startInBackground relaunches this executable detached and waits for it
// to report how its startup went, so a copy that fails to start is
// reported here rather than vanishing. A process started from a terminal
// shares that terminal's console and dies with it, so surviving the
// terminal requires handing over to a detached child rather than any flag
// on this process.
func startInBackground() int {
	exePath, err := os.Executable()
	if err != nil {
		fatalf("failed to resolve the executable path: %v", err)
	}

	prefix := `Local\sayuw-ime-` + strconv.Itoa(os.Getpid())

	var events [2]uintptr // ready, failed

	for i, kind := range []string{"ready", "failed"} {
		h, _, err := procCreateEventW.Call(0, 1, 0, uintptr(unsafe.Pointer(utf16Ptr(prefix+"-"+kind))))
		if h == 0 {
			fatalf("failed to create the startup event: %v", err)
		}
		defer syscall.CloseHandle(syscall.Handle(h))

		events[i] = h
	}

	// The child must outlive this process, so its context is never canceled.
	//nolint:gosec // G204: relaunches this same executable, with this run's own flags
	cmd := exec.CommandContext(context.Background(), exePath, visitedFlagArgs("startup", "uninstall")...)

	cmd.Env = append(os.Environ(), detachedEnvVar+"=1", eventsEnvVar+"="+prefix)

	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: detachedProcess | createNewProcessGroup}
	if err := cmd.Start(); err != nil {
		fatalf("failed to start in the background: %v", err)
	}

	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	pid := cmd.Process.Pid

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		ret, _, _ := procWaitForMultipleObjects.Call(2, uintptr(unsafe.Pointer(&events[0])), 0, 100)
		switch ret {
		case waitObject0:
			fmt.Printf("sayuw-ime: running in the background (pid %d); quit it from the tray icon's menu\n", pid)

			return 0
		case waitObject0 + 1:
			fmt.Fprintln(os.Stderr, "sayuw-ime: the background copy failed to start; it shows the reason in a message box")

			return 1
		case waitTimeout:
		default:
			fatalf("failed to wait for the background copy")
		}

		select {
		case err := <-exited:
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) && exitErr.ExitCode() == exitHandedOff {
				// Another launch got there first; this copy handed over.
				fmt.Println("sayuw-ime: already running; opened its settings")

				return 0
			}

			fatalf("the background copy exited during startup (%v)", err)
		default:
		}
	}

	fmt.Fprintf(os.Stderr, "sayuw-ime: started in the background (pid %d), but it hasn't reported being ready\n", pid)

	return 1
}

// setStartupEvent tells the launching copy (see startInBackground) how
// this one's startup went; a no-op when not launched that way.
func setStartupEvent(kind string) {
	prefix := os.Getenv(eventsEnvVar)
	if prefix == "" {
		return
	}

	if h, _, _ := procOpenEventW.Call(eventModifyState, 0, uintptr(unsafe.Pointer(utf16Ptr(prefix+"-"+kind)))); h != 0 {
		procSetEvent.Call(h)
		syscall.CloseHandle(syscall.Handle(h))
	}
}

// registerStartup points the per-user "Run" registry key at this
// executable's absolute path, so Windows launches it automatically at
// login. HKCU (not HKLM) is used deliberately so no admin rights are
// required. No flags are registered: settings come from the registry (see
// loadSettings), and flags on the Run entry would override whatever the
// settings window saves at every login.
func registerStartup() error {
	exePath, err := executablePath()
	if err != nil {
		return err
	}

	cmd, err := runCommand(exePath)
	if err != nil {
		return err
	}

	return regSetString(runKeyPath, runValueName, cmd)
}

// executablePath is this executable's absolute path with symlinks
// resolved: the path Windows should start at login, and the one
// installedExeDir checks.
func executablePath() (string, error) {
	exePath, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("resolve executable path: %w", err)
	}

	if resolved, err := filepath.EvalSymlinks(exePath); err == nil {
		exePath = resolved
	}

	return exePath, nil
}

// firstRunValueName, under the settings key, records the version that
// first ran from the installed folder, so registerStartupOnFirstRun does
// its job only once.
const firstRunValueName = "FirstRunVersion"

// registerStartupOnFirstRun registers login startup, which is on by
// default, the first time the installed copy runs: when keyPath (the
// settings key) doesn't exist yet. Anyone who has used sayuw-ime before
// has that key, so a user who turned startup off keeps it off; a key that
// can't be read may well exist, so it doesn't count as missing. After
// Uninstall deletes the key, installing again counts as a first run.
// Copies run from elsewhere are skipped, as only the installed copy may
// register (see installedExeDir).
func registerStartupOnFirstRun(keyPath, exePath string, register func() error) error {
	if _, ok := installedExeDir(exePath, os.Getenv("LOCALAPPDATA")); !ok {
		return nil
	}

	if missing, err := registryKeyMissing(keyPath); err != nil || !missing {
		return err
	}

	if err := register(); err != nil {
		return err
	}

	return regSetString(keyPath, firstRunValueName, version)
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
	ret, _, _ := procRegDeleteKeyValueW.Call(
		uintptr(hkeyCurrentUser),
		uintptr(unsafe.Pointer(utf16Ptr(runKeyPath))),
		uintptr(unsafe.Pointer(utf16Ptr(runValueName))),
	)
	if ret != 0 && ret != errorFileNotFound {
		return fmt.Errorf("RegDeleteKeyValueW: %w", syscall.Errno(ret))
	}

	return nil
}
