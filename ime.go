//go:build windows

// Opening and closing another app's IME.

package main

import (
	"errors"
	"fmt"
	"syscall"
	"unsafe"
)

const (
	wmImeControl     = 0x0283
	imcGetOpenStatus = 0x0005
	imcSetOpenStatus = 0x0006

	smtoAbortIfHung = 0x0002
	smtoErrorOnExit = 0x0020
	// imeTimeoutMs bounds each message to the target app. This runs on the
	// main thread, so a hung app only delays sayuw-ime's own UI.
	imeTimeoutMs = 200

	errorAccessDenied = 5
)

// guiThreadInfo is GUITHREADINFO.
type guiThreadInfo struct {
	CbSize        uint32
	Flags         uint32
	HwndActive    uintptr
	HwndFocus     uintptr
	HwndCapture   uintptr
	HwndMenuOwner uintptr
	HwndMoveSize  uintptr
	HwndCaret     uintptr
	RcCaret       rect
}

var (
	procImmGetDefaultIMEWnd = imm32.NewProc("ImmGetDefaultIMEWnd")
	procSendMessageTimeoutW = user32.NewProc("SendMessageTimeoutW")
	procGetGUIThreadInfo    = user32.NewProc("GetGUIThreadInfo")
)

// setIMEOpenStatus opens or closes the IME of whichever window has the
// keyboard focus, via its IME UI window (ImmSetOpenStatus on another
// process's HIMC is unreliable; ImmGetDefaultIMEWnd + WM_IME_CONTROL is the
// documented cross-process approach), and reports what became of it.
func setIMEOpenStatus(open bool) imeResult {
	fg, _, _ := procGetForegroundWindow.Call()
	if fg == 0 {
		return imeNoWindow
	}
	// Default IME windows are per thread, and the focused control can
	// belong to another thread than the frame in front, so the target is
	// the focused window rather than the foreground one.
	target := fg
	threadID, _, _ := procGetWindowThreadProcessID.Call(fg, 0)
	info := guiThreadInfo{}

	info.CbSize = uint32(unsafe.Sizeof(info))
	if ret, _, _ := procGetGUIThreadInfo.Call(threadID, uintptr(unsafe.Pointer(&info))); ret != 0 && info.HwndFocus != 0 {
		target = info.HwndFocus
	}

	imeWnd, _, _ := procImmGetDefaultIMEWnd.Call(target)
	if imeWnd == 0 {
		return imeNoIMEWindow
	}

	var openParam uintptr
	if open {
		openParam = 1
	}

	if _, err := sendIMEControl(imeWnd, imcSetOpenStatus, openParam); err != nil {
		if errors.Is(err, syscall.Errno(errorAccessDenied)) {
			return imeDenied
		}

		return imeTimedOut
	}

	state, err := sendIMEControl(imeWnd, imcGetOpenStatus, 0)
	if err != nil {
		return imeUnverified
	}

	if (state != 0) != open {
		return imeNotApplied
	}

	return imeApplied
}

func sendIMEControl(imeWnd, command, param uintptr) (uintptr, error) {
	var result uintptr

	ret, _, err := procSendMessageTimeoutW.Call(
		imeWnd, wmImeControl, command, param,
		smtoAbortIfHung|smtoErrorOnExit, imeTimeoutMs,
		uintptr(unsafe.Pointer(&result)),
	)
	if ret == 0 {
		return 0, fmt.Errorf("SendMessageTimeoutW: %w", err)
	}

	return result, nil
}
