//go:build windows

// The settings window's "Uninstall..." button: removes everything
// sayuw-ime put on the PC (the Run entry, the settings key and the
// installed folder) and quits, so uninstalling needs no PowerShell.

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"
)

const (
	mbYesNo        = 0x00000004
	mbIconWarning  = 0x00000030
	mbDefButton2   = 0x00000100
	idYes          = 6
	regRead        = 0x00020019 // KEY_READ
	createNoWindow = 0x08000000
)

var (
	procRegDeleteTreeW = advapi32.NewProc("RegDeleteTreeW")
	procRegOpenKeyExW  = advapi32.NewProc("RegOpenKeyExW")
)

// uninstall asks the user to confirm, then unregisters login startup,
// deletes the settings and quits, leaving the installed folder to a
// PowerShell process that deletes it once this one has exited. If
// unregistering or deleting fails, it shows why and keeps running, so the
// user can retry.
func uninstall(owner uintptr) {
	exePath, err := os.Executable()
	if err != nil {
		showError(owner, fmt.Sprintf(ui.UninstallFailed, err))

		return
	}

	if resolved, err := filepath.EvalSymlinks(exePath); err == nil {
		exePath = resolved
	}

	dir, installed := installedExeDir(exePath, os.Getenv("LOCALAPPDATA"))

	confirm := fmt.Sprintf(ui.UninstallConfirmFormat, dir)
	if !installed {
		confirm = fmt.Sprintf(ui.UninstallKeepExeFormat, exePath)
	}

	if !askYesNo(owner, confirm) {
		return
	}

	if err := unregisterStartup(); err != nil {
		showError(owner, fmt.Sprintf(ui.UninstallFailed, err))

		return
	}

	if err := deleteRegistryTree(settingsKeyPath); err != nil {
		showError(owner, fmt.Sprintf(ui.UninstallFailed, err))

		return
	}

	if logging() {
		logLine(fmt.Sprintf("[sayuw-ime] uninstalled; deleting %q after exit: %v", dir, installed))
	}

	// Quitting even when the cleanup can't start: the settings are already
	// gone, and staying open would let OK save them again.
	if installed {
		if err := startUninstallCleanup(os.Getpid(), dir); err != nil {
			showError(owner, fmt.Sprintf(ui.UninstallDeleteFailed, dir, err))
		}
	}

	procDestroyWindow.Call(trayWindow)
}

func askYesNo(owner uintptr, text string) bool {
	title := utf16Ptr("sayuw-ime")
	ret, _, _ := procMessageBoxW.Call(owner, uintptr(unsafe.Pointer(utf16Ptr(text))), uintptr(unsafe.Pointer(title)),
		mbYesNo|mbIconWarning|mbDefButton2)

	return ret == idYes
}

// deleteRegistryTree deletes the HKCU key subKey with all its values and
// subkeys. It is a no-op (not an error) if the key doesn't exist.
func deleteRegistryTree(subKey string) error {
	ret, _, _ := procRegDeleteTreeW.Call(uintptr(hkeyCurrentUser), uintptr(unsafe.Pointer(utf16Ptr(subKey))))
	if ret != 0 && ret != errorFileNotFound {
		return fmt.Errorf("RegDeleteTreeW: %w", syscall.Errno(ret))
	}

	return nil
}

func registryKeyExists(subKey string) bool {
	var hKey uintptr

	ret, _, _ := procRegOpenKeyExW.Call(uintptr(hkeyCurrentUser), uintptr(unsafe.Pointer(utf16Ptr(subKey))),
		0, regRead, uintptr(unsafe.Pointer(&hKey)))
	if ret != 0 {
		return false
	}

	procRegCloseKey.Call(hKey)

	return true
}

// startUninstallCleanup starts a hidden PowerShell that deletes dir once
// the process pid has exited (see uninstallCleanupScript). PowerShell is
// started by its full path, as it ships with every Windows sayuw-ime runs
// on.
func startUninstallCleanup(pid int, dir string) error {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}

	powershell := filepath.Join(root, `System32\WindowsPowerShell\v1.0\powershell.exe`)

	// The cleanup must outlive this process, so its context is never canceled.
	//nolint:gosec // G204: runs Windows' own PowerShell on a script built by uninstallCleanupScript
	cmd := exec.CommandContext(context.Background(), powershell,
		"-NoProfile", "-NonInteractive", "-Command", uninstallCleanupScript(pid, dir))
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow, HideWindow: true}

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start PowerShell: %w", err)
	}

	if err := cmd.Process.Release(); err != nil {
		return fmt.Errorf("release PowerShell: %w", err)
	}

	return nil
}
