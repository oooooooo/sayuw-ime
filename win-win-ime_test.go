package main

import "testing"

func TestBuildKeyLParam(t *testing.T) {
	tests := []struct {
		name       string
		scanCode   uint32
		extended   bool
		wantMask   uintptr
		wantExtBit bool
	}{
		{"plain A", 0x1E, false, 0x1E << 16, false},
		{"extended right-ctrl", 0x1D, true, 0x1D << 16, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := buildKeyLParam(tt.scanCode, tt.extended)
			if got&1 == 0 {
				t.Errorf("repeat count bit not set: %#x", got)
			}
			if got&tt.wantMask == 0 {
				t.Errorf("scan code bits missing: got %#x, want mask %#x", got, tt.wantMask)
			}
			gotExtBit := got&(1<<24) != 0
			if gotExtBit != tt.wantExtBit {
				t.Errorf("extended bit = %v, want %v", gotExtBit, tt.wantExtBit)
			}
		})
	}
}

func TestFormatKeyWithMods(t *testing.T) {
	tests := []struct {
		name                  string
		key                   string
		ctrl, alt, shift, win bool
		want                  string
	}{
		{"plain key, no mods", "A", false, false, false, false, "A"},
		{"single mod", "C", true, false, false, false, "Ctrl+C"},
		{"ordered mods", "C", true, true, true, true, "Ctrl+Alt+Shift+Win+C"},
		{"partial mods keep order", "V", false, true, false, true, "Alt+Win+V"},
		{"pressing ctrl itself dedups", "Ctrl", true, false, false, false, "Ctrl"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := formatKeyWithMods(tt.key, tt.ctrl, tt.alt, tt.shift, tt.win)
			if got != tt.want {
				t.Errorf("formatKeyWithMods(%q, %v,%v,%v,%v) = %q, want %q",
					tt.key, tt.ctrl, tt.alt, tt.shift, tt.win, got, tt.want)
			}
		})
	}
}

func TestImeHotkeyAction(t *testing.T) {
	tests := []struct {
		name        string
		vkCode      uint32
		alreadyDown bool
		shift       bool
		ctrl, alt   bool
		want        imeAction
	}{
		{"LWin+Shift fires IME off", vkLWin, false, true, false, false, imeActionOff},
		{"RWin+Shift fires IME on", vkRWin, false, true, false, false, imeActionOn},
		{"LWin without shift does nothing", vkLWin, false, false, false, false, imeActionNone},
		{"LWin+Shift+Ctrl is not the hotkey", vkLWin, false, true, true, false, imeActionNone},
		{"LWin+Shift+Alt is not the hotkey", vkLWin, false, true, false, true, imeActionNone},
		{"LWin+Shift+Ctrl+Alt is not the hotkey", vkLWin, false, true, true, true, imeActionNone},
		{"repeated LWin keydown (already down) does not refire", vkLWin, true, true, false, false, imeActionNone},
		{"repeated RWin keydown (already down) does not refire", vkRWin, true, true, false, false, imeActionNone},
		{"unrelated key with shift held does nothing", 0x41 /* 'A' */, false, true, false, false, imeActionNone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := imeHotkeyAction(tt.vkCode, tt.alreadyDown, tt.shift, tt.ctrl, tt.alt)
			if got != tt.want {
				t.Errorf("imeHotkeyAction(%#x, %v,%v,%v,%v) = %v, want %v",
					tt.vkCode, tt.alreadyDown, tt.shift, tt.ctrl, tt.alt, got, tt.want)
			}
		})
	}
}

func TestFormatIMEActionLog(t *testing.T) {
	tests := []struct {
		name string
		a    imeAction
		want string
	}{
		{"off", imeActionOff, "[win-win-ime] IME OFF"},
		{"on", imeActionOn, "[win-win-ime] IME ON"},
		{"none", imeActionNone, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := formatIMEActionLog(tt.a); got != tt.want {
				t.Errorf("formatIMEActionLog(%v) = %q, want %q", tt.a, got, tt.want)
			}
		})
	}
}
