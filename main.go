//go:build windows

// keywatch installs a global low-level keyboard hook and logs every key
// press to the console, regardless of which window has focus (Chrome,
// a WSL terminal running vim, etc.) since the hook sits below per-app
// input routing at the Windows message level.
package main

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

const (
	whKeyboardLL = 13
	wmKeyDown    = 0x0100
	wmSysKeyDown = 0x0104

	llkhfExtended = 0x01

	vkControl = 0x11
	vkShift   = 0x10
	vkMenu    = 0x12 // Alt
	vkLWin    = 0x5B
	vkRWin    = 0x5C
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

	procSetWindowsHookExW   = user32.NewProc("SetWindowsHookExW")
	procCallNextHookEx      = user32.NewProc("CallNextHookEx")
	procUnhookWindowsHookEx = user32.NewProc("UnhookWindowsHookEx")
	procGetMessageW         = user32.NewProc("GetMessageW")
	procTranslateMessage    = user32.NewProc("TranslateMessage")
	procDispatchMessageW    = user32.NewProc("DispatchMessageW")
	procGetKeyNameTextW     = user32.NewProc("GetKeyNameTextW")
	procGetAsyncKeyState    = user32.NewProc("GetAsyncKeyState")
	procGetModuleHandleW    = kernel32.NewProc("GetModuleHandleW")

	hookHandle uintptr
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

func lowLevelKeyboardProc(nCode int32, wParam uintptr, lParam uintptr) uintptr {
	if nCode >= 0 && (wParam == wmKeyDown || wParam == wmSysKeyDown) {
		kb := (*kbdllhookstruct)(unsafe.Pointer(lParam))
		name := keyName(kb.ScanCode, kb.Flags)
		if name == "" {
			name = fmt.Sprintf("VK_0x%02X", kb.VkCode)
		}

		out := formatKeyWithMods(name,
			isDown(vkControl),
			isDown(vkMenu),
			isDown(vkShift),
			isDown(vkLWin) || isDown(vkRWin),
		)
		fmt.Println(out)
	}
	ret, _, _ := procCallNextHookEx.Call(hookHandle, uintptr(nCode), wParam, lParam)
	return ret
}

func main() {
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

	fmt.Println("keywatch: monitoring keyboard globally. Press Ctrl+C in this window to stop.")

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
