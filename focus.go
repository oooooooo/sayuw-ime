//go:build windows

// Focus-change watching: forces the IME off when focus enters a field
// where Japanese input is almost never wanted (see shouldForceIMEOff),
// warns about apps running as administrator, and while logging (see
// logging) logs every focus change, since what Windows reports for a given
// field can only be observed on a real desktop.

package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"
)

const (
	eventObjectFocus         = 0x8005
	eventSystemDesktopSwitch = 0x0020

	// winEventOutOfContext delivers events through this thread's message
	// loop instead of injecting a DLL into every process; skipOwnProcess
	// keeps the tray menu's own focus changes out of the log.
	winEventOutOfContext   = 0x0000
	winEventSkipOwnProcess = 0x0002

	processQueryLimitedInformation = 0x1000
	tokenQuery                     = 0x0008
	tokenElevation                 = 20 // TOKEN_INFORMATION_CLASS

	coinitApartmentThreaded = 0x2

	gaRoot = 2

	vtI4 = 3

	// Vtable slots of IAccessible, counting IUnknown's 3 and IDispatch's 4.
	iaccRelease = 2
	iaccGetName = 10
	iaccGetRole = 13
)

// variant mirrors the 24-byte x64 VARIANT; only the VT_I4 member is read.
type variant struct {
	Vt        uint16
	reserved1 uint16
	reserved2 uint16
	reserved3 uint16
	Val       uintptr
	val2      uintptr
}

var (
	oleacc   = syscall.NewLazyDLL("oleacc.dll")
	oleaut32 = syscall.NewLazyDLL("oleaut32.dll")
	ole32    = syscall.NewLazyDLL("ole32.dll")

	procSetWinEventHook            = user32.NewProc("SetWinEventHook")
	procGetAncestor                = user32.NewProc("GetAncestor")
	procGetClassNameW              = user32.NewProc("GetClassNameW")
	procGetWindowThreadProcessID   = user32.NewProc("GetWindowThreadProcessId")
	procOpenProcess                = kernel32.NewProc("OpenProcess")
	procQueryFullProcessImageNameW = kernel32.NewProc("QueryFullProcessImageNameW")
	procCloseHandle                = kernel32.NewProc("CloseHandle")
	procAccessibleObjectFromEvent  = oleacc.NewProc("AccessibleObjectFromEvent")
	procGetRoleTextW               = oleacc.NewProc("GetRoleTextW")
	procSysStringLen               = oleaut32.NewProc("SysStringLen")
	procSysFreeString              = oleaut32.NewProc("SysFreeString")
	procVariantClear               = oleaut32.NewProc("VariantClear")
	procCoInitializeEx             = ole32.NewProc("CoInitializeEx")
	procOpenProcessToken           = advapi32.NewProc("OpenProcessToken")
	procGetTokenInformation        = advapi32.NewProc("GetTokenInformation")
	procGetCurrentProcess          = kernel32.NewProc("GetCurrentProcess")

	// lastFocusExe is the exe of the previous focus event, which
	// shouldForceIMEOff needs to tell focus entering an app from focus
	// moving within it.
	lastFocusExe string

	// lastFocusPID is the process of the previous foreground focus event,
	// so the elevation check runs once per switch to another process (exe
	// names can't tell a normal Notepad from an elevated one).
	lastFocusPID uint32

	// focusGen numbers focus events. MSAA calls pump messages, so a newer
	// focus event can be handled in the middle of an older one; the older
	// one then sees focusGen changed and drops its stale decision.
	focusGen uint64

	// selfElevated is whether sayuw-ime itself runs as administrator, in
	// which case elevated apps are within reach; warnedElevated limits the
	// warning about them to once per run.
	selfElevated, warnedElevated bool
)

// initFocusWatch subscribes to focus changes in every process. The hook is
// installed even when the IME auto-off and logging are both off, since
// the settings window or the tray menu can turn them on later.
func initFocusWatch() error {
	// AccessibleObjectFromEvent hands back a COM object, which requires
	// COM on this (the message-loop) thread.
	procCoInitializeEx.Call(0, coinitApartmentThreaded)

	// Without this, the first focus event after startup always looks like
	// focus arriving from another app, even when it is within the app that
	// was already in front (e.g. the terminal sayuw-ime was started from).
	self, _, _ := procGetCurrentProcess.Call()
	selfElevated = processElevated(self)

	if fg, _, _ := procGetForegroundWindow.Call(); fg != 0 {
		lastFocusExe = windowProcessName(fg)
		lastFocusPID = windowPID(fg)
		// Started while an elevated app is in front, the switch to it
		// that would otherwise trigger the warning never comes.
		warnIfElevated(fg, lastFocusExe)
	}

	if h, _, err := procSetWinEventHook.Call(
		eventSystemDesktopSwitch, eventSystemDesktopSwitch,
		0,
		syscall.NewCallback(resetHookOnDesktopSwitch),
		0, 0,
		winEventOutOfContext,
	); h == 0 {
		return fmt.Errorf("SetWinEventHook(EVENT_SYSTEM_DESKTOPSWITCH): %w", err)
	}

	h, _, err := procSetWinEventHook.Call(
		eventObjectFocus, eventObjectFocus,
		0,
		syscall.NewCallback(focusEventProc),
		0, 0,
		winEventOutOfContext|winEventSkipOwnProcess,
	)
	if h == 0 {
		return fmt.Errorf("SetWinEventHook: %w", err)
	}

	return nil
}

func focusEventProc(_, _, hwnd, idObject, idChild, _, _ uintptr) uintptr {
	if hwnd == 0 {
		return 0
	}

	focusGen++
	gen := focusGen
	exe := windowProcessName(hwnd)
	class := windowClassName(hwnd)

	// Querying MSAA makes Chromium build its accessibility tree, which
	// costs it CPU and memory, so outside of logging it is done only where
	// an address-bar rule actually needs the role and name.
	var (
		role uint32
		name string
	)
	if logging() || (autoOff && rules.focusNeedsAccessible(exe, class)) {
		role, name = accessibleRoleAndName(hwnd, idObject, idChild)
	}

	if logging() {
		logLine(formatFocusLog(exe, class, roleText(role), name))
	}

	if gen != focusGen {
		return 0 // a newer focus event was handled during the MSAA calls
	}

	// An IME's candidate window lives in the process it serves and reports
	// focus like any other window, but it is a popup of its own rather than
	// part of the window in front. Treating it as focus moving would turn
	// the IME off the moment it opens, while Japanese is being typed.
	fg, _, _ := procGetForegroundWindow.Call()
	if root, _, _ := procGetAncestor.Call(hwnd, gaRoot); root != fg {
		return 0
	}

	prevExe := lastFocusExe
	// An exe name can't be read from some processes; keeping the previous
	// one is closer to the truth than treating that as a new app.
	if exe != "" {
		lastFocusExe = exe
	}

	if pid := windowPID(hwnd); pid != lastFocusPID {
		lastFocusPID = pid

		warnIfElevated(hwnd, exe)
	}

	if autoOff && rules.shouldForceIMEOff(prevExe, exe, class, role, name) {
		r := setIMEOpenStatus(false)
		if logging() {
			logLine(formatIMEActionLog(imeActionOff, r) + " (auto)")
		}
	}

	return 0
}

// warnIfElevated tells the user, once per run, that the app they just
// switched to is out of reach. Windows doesn't deliver keystrokes typed
// into an administrator's window to a non-administrator's keyboard hook,
// so without this the hotkeys there would just silently do nothing.
func warnIfElevated(hwnd uintptr, exe string) {
	if selfElevated || warnedElevated || !windowElevated(hwnd) {
		return
	}

	warnedElevated = true

	if exe == "" {
		exe = ui.ElevatedSomeApp
	}

	showTrayBalloon(ui.ElevatedTitle, fmt.Sprintf(ui.ElevatedFormat, exe))
}

func windowPID(hwnd uintptr) uint32 {
	var pid uint32
	procGetWindowThreadProcessID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))

	return pid
}

func windowElevated(hwnd uintptr) bool {
	h, _, _ := procOpenProcess.Call(processQueryLimitedInformation, 0, uintptr(windowPID(hwnd)))
	if h == 0 {
		return false
	}
	defer procCloseHandle.Call(h)

	return processElevated(h)
}

// processElevated reports whether a process runs elevated. Being denied
// its token counts as elevated: a standard process can open the token of
// any other standard process of the same user, so a denial means the
// target runs at a higher integrity level.
func processElevated(process uintptr) bool {
	var token uintptr
	if ret, _, err := procOpenProcessToken.Call(process, tokenQuery, uintptr(unsafe.Pointer(&token))); ret == 0 {
		return errors.Is(err, syscall.Errno(errorAccessDenied))
	}
	defer procCloseHandle.Call(token)

	var elevation, size uint32
	if ret, _, _ := procGetTokenInformation.Call(
		token, tokenElevation, uintptr(unsafe.Pointer(&elevation)), 4, uintptr(unsafe.Pointer(&size)),
	); ret == 0 {
		return false
	}

	return elevation != 0
}

func windowClassName(hwnd uintptr) string {
	buf := make([]uint16, 256)
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))

	return syscall.UTF16ToString(buf[:n])
}

func windowProcessName(hwnd uintptr) string {
	var pid uint32
	procGetWindowThreadProcessID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))

	h, _, _ := procOpenProcess.Call(processQueryLimitedInformation, 0, uintptr(pid))
	if h == 0 {
		return ""
	}
	defer procCloseHandle.Call(h)

	buf := make([]uint16, 1024)

	size := uint32(len(buf))
	if ret, _, _ := procQueryFullProcessImageNameW.Call(
		h, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)),
	); ret == 0 {
		return ""
	}

	return filepath.Base(syscall.UTF16ToString(buf[:size]))
}

// accessibleRoleAndName asks the focused element for its MSAA role and
// name. The window class alone can't tell Chrome's address bar from the
// rest of Chrome's own UI, but the accessible name can.
func accessibleRoleAndName(hwnd, idObject, idChild uintptr) (uint32, string) {
	var (
		role uint32
		name string
	)

	var (
		acc   uintptr
		child variant
	)
	if hr, _, _ := procAccessibleObjectFromEvent.Call(
		hwnd, idObject, idChild,
		uintptr(unsafe.Pointer(&acc)),
		uintptr(unsafe.Pointer(&child)),
	); hr != 0 || acc == 0 {
		return 0, ""
	}
	defer comCall(acc, iaccRelease)

	// VARIANT is larger than 8 bytes, so the x64 ABI passes the by-value
	// varChild argument as a pointer to a caller-owned copy, which must be
	// 16-byte aligned (Go only guarantees 8). Each call gets its own copy
	// because the callee may modify it.
	roleChild, keepRole := alignedVariant(child)

	var roleVar variant
	if hr := comCall(acc, iaccGetRole, uintptr(roleChild), uintptr(unsafe.Pointer(&roleVar))); hr == 0 {
		if roleVar.Vt == vtI4 {
			role = uint32(roleVar.Val)
		}

		procVariantClear.Call(uintptr(unsafe.Pointer(&roleVar)))
	}

	nameChild, keepName := alignedVariant(child)

	var bstr uintptr
	if hr := comCall(acc, iaccGetName, uintptr(nameChild), uintptr(unsafe.Pointer(&bstr))); hr == 0 && bstr != 0 {
		n, _, _ := procSysStringLen.Call(bstr)
		name = syscall.UTF16ToString(unsafe.Slice((*uint16)(unsafe.Pointer(bstr)), n))
		procSysFreeString.Call(bstr)
	}

	runtime.KeepAlive(keepRole)
	runtime.KeepAlive(keepName)

	return role, name
}

// alignedVariant copies v to a 16-byte-aligned address inside a new heap
// buffer (which doesn't move), returning the address and the buffer the
// caller must keep alive while the address is in use.
func alignedVariant(v variant) (unsafe.Pointer, []byte) {
	buf := make([]byte, unsafe.Sizeof(v)+15)
	p := unsafe.Pointer(&buf[0])
	p = unsafe.Add(p, (16-uintptr(p)%16)%16)
	*(*variant)(p) = v

	return p, buf
}

func roleText(role uint32) string {
	if role == 0 {
		return ""
	}

	buf := make([]uint16, 128)
	n, _, _ := procGetRoleTextW.Call(uintptr(role), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))

	return syscall.UTF16ToString(buf[:n])
}

// comCall invokes the COM method in the given vtable slot of obj. The
// directive keeps pointers passed as uintptr arguments (e.g. &bstr) alive
// and on the heap; without it they can stay on the stack, which may move
// before the COM method writes through them.
//
//go:uintptrescapes
func comCall(obj uintptr, slot int, args ...uintptr) uintptr {
	vtbl := *(*uintptr)(unsafe.Pointer(obj))
	fn := *(*uintptr)(unsafe.Pointer(vtbl + uintptr(slot)*unsafe.Sizeof(uintptr(0))))
	ret, _, _ := syscall.SyscallN(fn, append([]uintptr{obj}, args...)...)

	return ret
}
