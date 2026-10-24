//go:build windows

// Focus-change watching: forces the IME off when focus enters a field
// where Japanese input is almost never wanted (see shouldForceIMEOff), and
// while logging (see logging) logs every focus change, since what Windows
// reports for a given field can only be observed on a real desktop.
package main

import (
	"fmt"
	"path/filepath"
	"syscall"
	"unsafe"
)

const (
	eventObjectFocus = 0x8005

	// winEventOutOfContext delivers events through this thread's message
	// loop instead of injecting a DLL into every process; skipOwnProcess
	// keeps the tray menu's own focus changes out of the log.
	winEventOutOfContext   = 0x0000
	winEventSkipOwnProcess = 0x0002

	processQueryLimitedInformation = 0x1000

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
	procGetWindowThreadProcessId   = user32.NewProc("GetWindowThreadProcessId")
	procOpenProcess                = kernel32.NewProc("OpenProcess")
	procQueryFullProcessImageNameW = kernel32.NewProc("QueryFullProcessImageNameW")
	procCloseHandle                = kernel32.NewProc("CloseHandle")
	procAccessibleObjectFromEvent  = oleacc.NewProc("AccessibleObjectFromEvent")
	procGetRoleTextW               = oleacc.NewProc("GetRoleTextW")
	procSysStringLen               = oleaut32.NewProc("SysStringLen")
	procSysFreeString              = oleaut32.NewProc("SysFreeString")
	procVariantClear               = oleaut32.NewProc("VariantClear")
	procCoInitializeEx             = ole32.NewProc("CoInitializeEx")

	// lastFocusExe is the exe of the previous focus event, which
	// shouldForceIMEOff needs to tell focus entering an app from focus
	// moving within it.
	lastFocusExe string
)

// initFocusWatch subscribes to focus changes in every process. The hook is
// installed even when both the IME auto-off and logging are off so the
// tray menu can turn logging on later; the callback returns immediately in
// that case.
func initFocusWatch() error {
	// AccessibleObjectFromEvent hands back a COM object, which requires
	// COM on this (the message-loop) thread.
	procCoInitializeEx.Call(0, coinitApartmentThreaded)

	// Without this, the first focus event after startup always looks like
	// focus arriving from another app, even when it is within the app that
	// was already in front (e.g. the terminal win-win-ime was started from).
	if fg, _, _ := procGetForegroundWindow.Call(); fg != 0 {
		lastFocusExe = windowProcessName(fg)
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

func focusEventProc(hook, event, hwnd, idObject, idChild, idEventThread, eventTime uintptr) uintptr {
	if hwnd == 0 || (!logging() && !autoOff) {
		return 0
	}
	exe := windowProcessName(hwnd)

	// Querying MSAA makes Chrome build its whole accessibility tree, which
	// costs it CPU and memory, so outside of logging it is done only for
	// the apps whose rule actually needs the role and name.
	var role uint32
	var name string
	if logging() || focusNeedsAccessible(exe) {
		role, name = accessibleRoleAndName(hwnd, idObject, idChild)
	}
	if logging() {
		logLine(formatFocusLog(exe, windowClassName(hwnd), roleText(role), name))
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
	// An exe name can't be read from an elevated process; keeping the
	// previous one is closer to the truth than treating that as a new app.
	if exe != "" {
		lastFocusExe = exe
	}

	if autoOff && shouldForceIMEOff(prevExe, exe, role, name) {
		setIMEOpenStatus(false)
		if logging() {
			logLine(formatIMEActionLog(imeActionOff) + " (auto)")
		}
	}
	return 0
}

func windowClassName(hwnd uintptr) string {
	buf := make([]uint16, 256)
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return syscall.UTF16ToString(buf[:n])
}

func windowProcessName(hwnd uintptr) string {
	var pid uint32
	procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	h, _, _ := procOpenProcess.Call(processQueryLimitedInformation, 0, uintptr(pid))
	if h == 0 {
		return ""
	}
	defer procCloseHandle.Call(h)

	buf := make([]uint16, 1024)
	size := uint32(len(buf))
	if ret, _, _ := procQueryFullProcessImageNameW.Call(h, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size))); ret == 0 {
		return ""
	}
	return filepath.Base(syscall.UTF16ToString(buf[:size]))
}

// accessibleRoleAndName asks the focused element for its MSAA role and
// name. The window class alone can't tell Chrome's address bar from the
// rest of Chrome's own UI, but the accessible name can.
func accessibleRoleAndName(hwnd, idObject, idChild uintptr) (role uint32, name string) {
	var acc uintptr
	var child variant
	if hr, _, _ := procAccessibleObjectFromEvent.Call(
		hwnd, idObject, idChild,
		uintptr(unsafe.Pointer(&acc)),
		uintptr(unsafe.Pointer(&child)),
	); hr != 0 || acc == 0 {
		return 0, ""
	}
	defer comCall(acc, iaccRelease)

	// VARIANT is larger than 8 bytes, so the x64 ABI passes the by-value
	// varChild argument as a pointer to a copy.
	var roleVar variant
	if hr := comCall(acc, iaccGetRole, uintptr(unsafe.Pointer(&child)), uintptr(unsafe.Pointer(&roleVar))); hr == 0 {
		if roleVar.Vt == vtI4 {
			role = uint32(roleVar.Val)
		}
		procVariantClear.Call(uintptr(unsafe.Pointer(&roleVar)))
	}

	var bstr uintptr
	if hr := comCall(acc, iaccGetName, uintptr(unsafe.Pointer(&child)), uintptr(unsafe.Pointer(&bstr))); hr == 0 && bstr != 0 {
		n, _, _ := procSysStringLen.Call(bstr)
		name = syscall.UTF16ToString(unsafe.Slice((*uint16)(unsafe.Pointer(bstr)), n))
		procSysFreeString.Call(bstr)
	}
	return role, name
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
