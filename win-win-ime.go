package main

import "strings"

const (
	vkControl = 0x11
	vkShift   = 0x10
	vkMenu    = 0x12 // Alt
	vkLWin    = 0x5B
	vkRWin    = 0x5C
)

// buildKeyLParam packs a legacy WM_KEYDOWN-style lParam from a scan code,
// which is the format GetKeyNameTextW expects (bits 16-23: scan code,
// bit 24: extended-key flag, repeat count in bits 0-15 left at 1).
func buildKeyLParam(scanCode uint32, extended bool) uintptr {
	lParam := uintptr(1) | uintptr(scanCode)<<16
	if extended {
		lParam |= 1 << 24
	}
	return lParam
}

// formatKeyWithMods renders a key name with any held modifiers prefixed in
// Ctrl+Alt+Shift+Win order, skipping a modifier that matches the key itself
// so pressing bare Ctrl doesn't print as "Ctrl+Ctrl".
func formatKeyWithMods(name string, ctrl, alt, shift, win bool) string {
	var parts []string
	if ctrl && name != "Ctrl" {
		parts = append(parts, "Ctrl")
	}
	if alt && name != "Alt" {
		parts = append(parts, "Alt")
	}
	if shift && name != "Shift" {
		parts = append(parts, "Shift")
	}
	if win && name != "Win" {
		parts = append(parts, "Win")
	}
	parts = append(parts, name)
	return strings.Join(parts, "+")
}

// imeAction is the IME toggle action a keydown event should trigger, if any.
type imeAction int

const (
	imeActionNone imeAction = iota
	imeActionOff
	imeActionOn
)

// imeHotkeyAction decides whether a keydown event completes the
// Shift+LeftWin (IME off) or Shift+RightWin (IME on) chord. It only fires
// on the leading edge of the Win key going down (alreadyDown must be false
// — the caller latches physical key state so OS auto-repeat on a held Win
// key doesn't refire the action) while Shift is held and Ctrl/Alt are not,
// so combos like Ctrl+Shift+Win or Alt+Shift+Win don't misfire this hotkey.
func imeHotkeyAction(vkCode uint32, alreadyDown, shiftDown, ctrlDown, altDown bool) imeAction {
	if alreadyDown || !shiftDown || ctrlDown || altDown {
		return imeActionNone
	}
	switch vkCode {
	case vkLWin:
		return imeActionOff
	case vkRWin:
		return imeActionOn
	default:
		return imeActionNone
	}
}

// formatIMEActionLog renders the console line for an IME hotkey firing, or
// "" for imeActionNone (nothing to print).
func formatIMEActionLog(a imeAction) string {
	switch a {
	case imeActionOff:
		return "[win-win-ime] IME OFF"
	case imeActionOn:
		return "[win-win-ime] IME ON"
	default:
		return ""
	}
}
