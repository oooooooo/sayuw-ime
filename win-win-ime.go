package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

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

// hotkeyPrefix is the modifier key that must be held alongside Left/Right
// Win to trigger the IME hotkey, configurable via -prefix.
type hotkeyPrefix int

const (
	prefixShift hotkeyPrefix = iota
	prefixCtrl
	prefixAlt
)

// parseHotkeyPrefix parses the -prefix flag value ("shift", "ctrl", "alt",
// case-insensitive). It's the only supported vocabulary because those are
// the three modifier keys distinct from Win itself, which is already the
// hotkey's anchor key (Left = off, Right = on).
func parseHotkeyPrefix(s string) (hotkeyPrefix, error) {
	switch strings.ToLower(s) {
	case "shift":
		return prefixShift, nil
	case "ctrl":
		return prefixCtrl, nil
	case "alt":
		return prefixAlt, nil
	default:
		return 0, fmt.Errorf("invalid -prefix %q: must be one of shift, ctrl, alt", s)
	}
}

// imeHotkeyAction decides whether a keydown event completes the
// prefix+LeftWin (IME off) or prefix+RightWin (IME on) chord. It only
// fires on the leading edge of the Win key going down (alreadyDown must be
// false — the caller latches physical key state so OS auto-repeat on a
// held Win key doesn't refire the action) while exactly the configured
// prefix modifier is held, so combos like Ctrl+Shift+Win don't misfire it
// regardless of which modifier is configured as the prefix.
func imeHotkeyAction(vkCode uint32, alreadyDown bool, prefix hotkeyPrefix, shiftDown, ctrlDown, altDown bool) imeAction {
	if alreadyDown {
		return imeActionNone
	}

	var prefixDown, other1Down, other2Down bool
	switch prefix {
	case prefixShift:
		prefixDown, other1Down, other2Down = shiftDown, ctrlDown, altDown
	case prefixCtrl:
		prefixDown, other1Down, other2Down = ctrlDown, shiftDown, altDown
	case prefixAlt:
		prefixDown, other1Down, other2Down = altDown, shiftDown, ctrlDown
	}
	if !prefixDown || other1Down || other2Down {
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

// hotkeyPrefixName renders a hotkeyPrefix back to its canonical -prefix
// flag spelling, e.g. for logging which modifier is active.
func hotkeyPrefixName(p hotkeyPrefix) string {
	switch p {
	case prefixCtrl:
		return "ctrl"
	case prefixAlt:
		return "alt"
	default:
		return "shift"
	}
}

// hotkeyPrefixKeyName renders a hotkeyPrefix the way key names are spelled
// in user-facing text (see formatKeyWithMods), as opposed to the lowercase
// flag spelling hotkeyPrefixName returns.
func hotkeyPrefixKeyName(p hotkeyPrefix) string {
	switch p {
	case prefixCtrl:
		return "Ctrl"
	case prefixAlt:
		return "Alt"
	default:
		return "Shift"
	}
}

// formatTrayTooltip renders the notification-area tooltip. It spells out
// the whole hotkey because a background process has no other way to tell
// the user which prefix it was started with.
func formatTrayTooltip(p hotkeyPrefix) string {
	key := hotkeyPrefixKeyName(p)
	return fmt.Sprintf("win-win-ime: %s+LeftWin = IME OFF, %s+RightWin = IME ON", key, key)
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

// formatFocusLog renders the console line for a focus change. Every field
// is quoted because any of them can be empty (an elevated process hides
// its exe name, many elements have no accessible name), and a bare empty
// field would shift the rest out of place.
func formatFocusLog(exe, class, role, name string) string {
	return fmt.Sprintf("[focus] exe=%q class=%q role=%q name=%q", exe, class, role, name)
}

// roleSystemText is MSAA's ROLE_SYSTEM_TEXT, the role of an editable text
// field. The role is matched by number because its display text is
// localized.
const roleSystemText = 42

// chromeAddressBarNames are the accessible names Chrome gives its address
// bar. The name follows Chrome's UI language, so a language missing here
// silently disables the Chrome rule in shouldForceIMEOff.
var chromeAddressBarNames = []string{
	"アドレス検索バー",
	"Address and search bar",
}

// focusNeedsAccessible reports whether shouldForceIMEOff needs the focused
// element's MSAA role and name for this exe, which the caller should
// otherwise avoid fetching (see focusEventProc).
func focusNeedsAccessible(exe string) bool {
	return strings.EqualFold(exe, "chrome.exe")
}

// shouldForceIMEOff decides whether focus entering an element should turn
// the IME off: Windows Terminal (shells, where Japanese is almost never
// typed) and Chrome's address bar. Chrome is narrowed to the address bar
// because its window class is the same for every field of its own UI,
// including the find bar, where Japanese does get typed.
//
// Windows Terminal only counts when focus arrives from another exe
// (prevExe): it reports focus events of its own while Japanese is being
// typed in it, and turning the IME off on those made the text being
// composed vanish.
func shouldForceIMEOff(prevExe, exe string, role uint32, name string) bool {
	switch {
	case strings.EqualFold(exe, "WindowsTerminal.exe"):
		return !strings.EqualFold(prevExe, exe)
	case strings.EqualFold(exe, "chrome.exe"):
		return role == roleSystemText && slices.Contains(chromeAddressBarNames, name)
	default:
		return false
	}
}

// settings are the user-adjustable options the settings window edits and
// the registry stores. Command-line flags of the same names override them
// for one run only (see applyFlag).
type settings struct {
	Prefix  hotkeyPrefix
	AutoOff bool
}

func defaultSettings() settings {
	return settings{Prefix: prefixCtrl, AutoOff: true}
}

// applyFlag overrides the setting a command-line flag names. Flags that
// aren't settings (e.g. -debug) are ignored, so the caller can feed it
// every flag the user passed.
func (s *settings) applyFlag(name, value string) error {
	switch name {
	case "prefix":
		p, err := parseHotkeyPrefix(value)
		if err != nil {
			return err
		}
		s.Prefix = p
	case "auto-off":
		b, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("invalid -auto-off %q: %w", value, err)
		}
		s.AutoOff = b
	}
	return nil
}
