//go:build windows

// Persistence for settings: one registry key under HKCU, so saving needs no
// admin rights and no file location to agree on.
package main

import (
	"fmt"
	"syscall"
	"unsafe"
)

const (
	settingsKeyPath = `Software\win-win-ime`

	regDWORD = 4

	rrfRtRegSZ    = 0x00000002
	rrfRtRegDWORD = 0x00000010
)

var procRegGetValueW = advapi32.NewProc("RegGetValueW")

// loadSettings reads the saved settings, falling back to the default for
// any value that's missing or unreadable — which is every value until the
// settings window is first saved.
func loadSettings() settings {
	s := defaultSettings()
	if v, ok := regGetString(settingsKeyPath, "Prefix"); ok {
		if p, err := parseHotkeyPrefix(v); err == nil {
			s.Prefix = p
		}
	}
	if v, ok := regGetDWORD(settingsKeyPath, "AutoOff"); ok {
		s.AutoOff = v != 0
	}
	return s
}

func saveSettings(s settings) error {
	if err := regSetString(settingsKeyPath, "Prefix", hotkeyPrefixName(s.Prefix)); err != nil {
		return err
	}
	return regSetDWORD(settingsKeyPath, "AutoOff", boolToDWORD(s.AutoOff))
}

// applySettings makes s the running configuration. Everything that reads
// these vars runs on the message-loop thread, as does every caller of
// this, so no locking is needed.
func applySettings(s settings) {
	prefix = s.Prefix
	autoOff = s.AutoOff
}

func currentSettings() settings {
	return settings{Prefix: prefix, AutoOff: autoOff}
}

func boolToDWORD(b bool) uint32 {
	if b {
		return 1
	}
	return 0
}

func regSetString(subKey, name, value string) error {
	data, err := syscall.UTF16FromString(value)
	if err != nil {
		return err
	}
	return regSetValue(subKey, name, regSZ, unsafe.Pointer(&data[0]), uint32(len(data)*2))
}

func regSetDWORD(subKey, name string, value uint32) error {
	return regSetValue(subKey, name, regDWORD, unsafe.Pointer(&value), 4)
}

func regSetValue(subKey, name string, typ uint32, data unsafe.Pointer, size uint32) error {
	subKeyPtr, err := syscall.UTF16PtrFromString(subKey)
	if err != nil {
		return err
	}
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	var hKey uintptr
	if ret, _, _ := procRegCreateKeyExW.Call(
		uintptr(hkeyCurrentUser),
		uintptr(unsafe.Pointer(subKeyPtr)),
		0, 0, 0,
		uintptr(regKeySetValue),
		0,
		uintptr(unsafe.Pointer(&hKey)),
		0,
	); ret != 0 {
		return fmt.Errorf("RegCreateKeyExW failed: error %d", ret)
	}
	defer procRegCloseKey.Call(hKey)

	if ret, _, _ := procRegSetValueExW.Call(
		hKey,
		uintptr(unsafe.Pointer(namePtr)),
		0,
		uintptr(typ),
		uintptr(data),
		uintptr(size),
	); ret != 0 {
		return fmt.Errorf("RegSetValueExW failed: error %d", ret)
	}
	return nil
}

func regGetString(subKey, name string) (string, bool) {
	buf := make([]uint16, 1024)
	size := uint32(len(buf) * 2)
	if !regGetValue(subKey, name, rrfRtRegSZ, unsafe.Pointer(&buf[0]), &size) {
		return "", false
	}
	return syscall.UTF16ToString(buf), true
}

func regGetDWORD(subKey, name string) (uint32, bool) {
	var v uint32
	size := uint32(4)
	if !regGetValue(subKey, name, rrfRtRegDWORD, unsafe.Pointer(&v), &size) {
		return 0, false
	}
	return v, true
}

func regGetValue(subKey, name string, flags uint32, data unsafe.Pointer, size *uint32) bool {
	subKeyPtr, err := syscall.UTF16PtrFromString(subKey)
	if err != nil {
		return false
	}
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return false
	}
	ret, _, _ := procRegGetValueW.Call(
		uintptr(hkeyCurrentUser),
		uintptr(unsafe.Pointer(subKeyPtr)),
		uintptr(unsafe.Pointer(namePtr)),
		uintptr(flags),
		0,
		uintptr(data),
		uintptr(unsafe.Pointer(size)),
	)
	return ret == 0
}
