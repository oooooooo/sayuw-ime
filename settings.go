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
	settingsKeyPath = `Software\sayuw-ime`

	rrfRtRegSZ    = 0x00000002
	rrfRtRegDWORD = 0x00000010
	regRead       = 0x00020019 // KEY_READ
)

var (
	procRegGetValueW  = advapi32.NewProc("RegGetValueW")
	procRegOpenKeyExW = advapi32.NewProc("RegOpenKeyExW")
)

// settingsValueName holds all settings as one JSON document (see
// marshalSettings), so saving is a single atomic registry write.
const settingsValueName = "Settings"

// loadSettings reads the saved settings, falling back to the default for
// anything missing or unreadable — which is everything until the settings
// window is first saved.
func loadSettings() settings {
	if v, ok := regGetString(settingsKeyPath, settingsValueName); ok {
		if s, err := unmarshalSettings(v); err == nil {
			return s
		}

		return defaultSettings()
	}

	return loadLegacySettings()
}

// loadLegacySettings reads the one-value-per-setting layout that versions
// before the JSON document used, so upgrading keeps the user's hotkeys.
func loadLegacySettings() settings {
	s := defaultSettings()
	b := s.Bindings

	if v, ok := regGetString(settingsKeyPath, "Prefix"); ok {
		if p, err := parseHotkeyPrefix(v); err == nil {
			b.Prefix = p
		}
	}

	if b.validate() == nil {
		s.Bindings = b
	}

	if v, ok := regGetDWORD(settingsKeyPath, "AutoOff"); ok {
		s.AutoOff = v != 0
	}

	return s
}

func saveSettings(s settings) error {
	return regSetString(settingsKeyPath, settingsValueName, marshalSettings(s))
}

// applySettings makes s the running configuration. The bindings go through
// an atomic pointer because the hook thread reads them; everything else is
// read on the main thread, which is also where this runs.
func applySettings(s settings) {
	b := s.Bindings
	activeBindings.Store(&b)

	autoOff = s.AutoOff
	rules = s.Rules
}

func currentSettings() settings {
	return settings{Bindings: *activeBindings.Load(), AutoOff: autoOff, Rules: rules}
}

func regSetString(subKey, name, value string) error {
	data, err := syscall.UTF16FromString(value)
	if err != nil {
		return fmt.Errorf("registry value %s: %w", name, err)
	}

	return regSetValue(subKey, name, regSZ, unsafe.Pointer(&data[0]), uint32(len(data)*2))
}

func regSetValue(subKey, name string, typ uint32, data unsafe.Pointer, size uint32) error {
	subKeyPtr, err := syscall.UTF16PtrFromString(subKey)
	if err != nil {
		return fmt.Errorf("registry key %s: %w", subKey, err)
	}

	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return fmt.Errorf("registry value %s: %w", name, err)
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
		return fmt.Errorf("RegCreateKeyExW: %w", syscall.Errno(ret))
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
		return fmt.Errorf("RegSetValueExW: %w", syscall.Errno(ret))
	}

	return nil
}

func regGetString(subKey, name string) (string, bool) {
	// Ask for the size first: the auto-off rule lists have no fixed limit.
	var size uint32
	if !regGetValue(subKey, name, rrfRtRegSZ, nil, &size) {
		return "", false
	}

	buf := make([]uint16, size/2+1)

	size = uint32(len(buf) * 2)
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

// registryKeyMissing reports whether the HKCU key subKey doesn't exist.
// Failing to open it for any other reason, such as access denied, is an
// error rather than "missing": callers act on a missing key.
func registryKeyMissing(subKey string) (bool, error) {
	var hKey uintptr

	ret, _, _ := procRegOpenKeyExW.Call(uintptr(hkeyCurrentUser), uintptr(unsafe.Pointer(utf16Ptr(subKey))),
		0, regRead, uintptr(unsafe.Pointer(&hKey)))
	switch ret {
	case 0:
		procRegCloseKey.Call(hKey)

		return false, nil
	case errorFileNotFound:
		return true, nil
	}

	return false, fmt.Errorf("RegOpenKeyExW: %w", syscall.Errno(ret))
}
