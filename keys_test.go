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
