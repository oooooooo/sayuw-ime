package main

import "strings"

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
