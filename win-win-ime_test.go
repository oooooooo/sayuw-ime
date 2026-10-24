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
		prefix      hotkeyPrefix
		shift       bool
		ctrl, alt   bool
		want        imeAction
	}{
		{"LWin+Shift fires IME off (shift prefix)", vkLWin, false, prefixShift, true, false, false, imeActionOff},
		{"RWin+Shift fires IME on (shift prefix)", vkRWin, false, prefixShift, true, false, false, imeActionOn},
		{"LWin without shift does nothing (shift prefix)", vkLWin, false, prefixShift, false, false, false, imeActionNone},
		{"LWin+Shift+Ctrl is not the hotkey (shift prefix)", vkLWin, false, prefixShift, true, true, false, imeActionNone},
		{"LWin+Shift+Alt is not the hotkey (shift prefix)", vkLWin, false, prefixShift, true, false, true, imeActionNone},
		{"LWin+Shift+Ctrl+Alt is not the hotkey (shift prefix)", vkLWin, false, prefixShift, true, true, true, imeActionNone},
		{"repeated LWin keydown (already down) does not refire", vkLWin, true, prefixShift, true, false, false, imeActionNone},
		{"repeated RWin keydown (already down) does not refire", vkRWin, true, prefixShift, true, false, false, imeActionNone},
		{"unrelated key with shift held does nothing", 0x41 /* 'A' */, false, prefixShift, true, false, false, imeActionNone},
		{"LWin+Ctrl fires IME off (ctrl prefix)", vkLWin, false, prefixCtrl, false, true, false, imeActionOff},
		{"RWin+Ctrl fires IME on (ctrl prefix)", vkRWin, false, prefixCtrl, false, true, false, imeActionOn},
		{"LWin+Shift does nothing when prefix is ctrl", vkLWin, false, prefixCtrl, true, false, false, imeActionNone},
		{"LWin+Ctrl+Shift is not the hotkey (ctrl prefix)", vkLWin, false, prefixCtrl, true, true, false, imeActionNone},
		{"LWin+Alt fires IME off (alt prefix)", vkLWin, false, prefixAlt, false, false, true, imeActionOff},
		{"RWin+Alt fires IME on (alt prefix)", vkRWin, false, prefixAlt, false, false, true, imeActionOn},
		{"LWin+Ctrl does nothing when prefix is alt", vkLWin, false, prefixAlt, false, true, false, imeActionNone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := imeHotkeyAction(tt.vkCode, tt.alreadyDown, tt.prefix, tt.shift, tt.ctrl, tt.alt)
			if got != tt.want {
				t.Errorf("imeHotkeyAction(%#x, %v, %v, %v,%v,%v) = %v, want %v",
					tt.vkCode, tt.alreadyDown, tt.prefix, tt.shift, tt.ctrl, tt.alt, got, tt.want)
			}
		})
	}
}

func TestParseHotkeyPrefix(t *testing.T) {
	tests := []struct {
		in      string
		want    hotkeyPrefix
		wantErr bool
	}{
		{"shift", prefixShift, false},
		{"Shift", prefixShift, false},
		{"SHIFT", prefixShift, false},
		{"ctrl", prefixCtrl, false},
		{"alt", prefixAlt, false},
		{"win", 0, true},
		{"", 0, true},
		{"shifty", 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := parseHotkeyPrefix(tt.in)
			if tt.wantErr {
				if err == nil {
					t.Errorf("parseHotkeyPrefix(%q) = %v, nil; want error", tt.in, got)
				}
				return
			}
			if err != nil {
				t.Errorf("parseHotkeyPrefix(%q) unexpected error: %v", tt.in, err)
			}
			if got != tt.want {
				t.Errorf("parseHotkeyPrefix(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func TestHotkeyPrefixName(t *testing.T) {
	tests := []struct {
		p    hotkeyPrefix
		want string
	}{
		{prefixShift, "shift"},
		{prefixCtrl, "ctrl"},
		{prefixAlt, "alt"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			if got := hotkeyPrefixName(tt.p); got != tt.want {
				t.Errorf("hotkeyPrefixName(%v) = %q, want %q", tt.p, got, tt.want)
			}
		})
	}
}

func TestHotkeyPrefixKeyName(t *testing.T) {
	tests := []struct {
		p    hotkeyPrefix
		want string
	}{
		{prefixShift, "Shift"},
		{prefixCtrl, "Ctrl"},
		{prefixAlt, "Alt"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			if got := hotkeyPrefixKeyName(tt.p); got != tt.want {
				t.Errorf("hotkeyPrefixKeyName(%v) = %q, want %q", tt.p, got, tt.want)
			}
		})
	}
}

func TestFormatTrayTooltip(t *testing.T) {
	tests := []struct {
		name string
		p    hotkeyPrefix
		want string
	}{
		{"ctrl", prefixCtrl, "win-win-ime: Ctrl+LeftWin = IME OFF, Ctrl+RightWin = IME ON"},
		{"shift", prefixShift, "win-win-ime: Shift+LeftWin = IME OFF, Shift+RightWin = IME ON"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := formatTrayTooltip(tt.p)
			if got != tt.want {
				t.Errorf("formatTrayTooltip(%v) = %q, want %q", tt.p, got, tt.want)
			}
			// NOTIFYICONDATA.szTip holds 128 UTF-16 code units including
			// the terminator, and Shell_NotifyIcon silently truncates.
			if len(got) > 127 {
				t.Errorf("formatTrayTooltip(%v) is %d chars, too long for szTip", tt.p, len(got))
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

func TestFormatFocusLog(t *testing.T) {
	tests := []struct {
		name                      string
		exe, class, role, accName string
		want                      string
	}{
		{"all fields", "chrome.exe", "Chrome_WidgetWin_1", "editable text", "Address and search bar",
			`[focus] exe="chrome.exe" class="Chrome_WidgetWin_1" role="editable text" name="Address and search bar"`},
		{"empty fields stay in place", "", "ConsoleWindowClass", "", "",
			`[focus] exe="" class="ConsoleWindowClass" role="" name=""`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := formatFocusLog(tt.exe, tt.class, tt.role, tt.accName); got != tt.want {
				t.Errorf("formatFocusLog() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestShouldForceIMEOff(t *testing.T) {
	tests := []struct {
		name    string
		prevExe string
		exe     string
		role    uint32
		accName string
		want    bool
	}{
		{"entering windows terminal", "chrome.exe", "WindowsTerminal.exe", 0, "", true},
		{"entering windows terminal at startup", "", "WindowsTerminal.exe", 0, "", true},
		{"within windows terminal", "WindowsTerminal.exe", "WindowsTerminal.exe", 0, "", false},
		{"within windows terminal, exe case differs", "windowsterminal.exe", "WindowsTerminal.exe", 0, "", false},
		{"chrome address bar, ja", "WindowsTerminal.exe", "chrome.exe", roleSystemText, "アドレス検索バー", true},
		{"chrome address bar, en", "chrome.exe", "chrome.exe", roleSystemText, "Address and search bar", true},
		{"chrome address bar again", "chrome.exe", "chrome.exe", roleSystemText, "アドレス検索バー", true},
		{"chrome find bar", "chrome.exe", "chrome.exe", roleSystemText, "検索", false},
		{"chrome window", "WindowsTerminal.exe", "chrome.exe", 9, "Top Comments | Hacker News - Google Chrome", false},
		{"address bar name with another role", "chrome.exe", "chrome.exe", 9, "アドレス検索バー", false},
		{"address bar name in another app", "chrome.exe", "msedge.exe", roleSystemText, "アドレス検索バー", false},
		{"unrelated app", "chrome.exe", "notepad.exe", roleSystemText, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := shouldForceIMEOff(tt.prevExe, tt.exe, tt.role, tt.accName); got != tt.want {
				t.Errorf("shouldForceIMEOff(%q, %q, %d, %q) = %v, want %v", tt.prevExe, tt.exe, tt.role, tt.accName, got, tt.want)
			}
		})
	}
}

func TestFocusNeedsAccessible(t *testing.T) {
	for exe, want := range map[string]bool{
		"chrome.exe":          true,
		"Chrome.exe":          true,
		"WindowsTerminal.exe": false,
		"":                    false,
	} {
		if got := focusNeedsAccessible(exe); got != want {
			t.Errorf("focusNeedsAccessible(%q) = %v, want %v", exe, got, want)
		}
	}
}

func TestSettingsApplyFlag(t *testing.T) {
	tests := []struct {
		name, flag, value string
		want              settings
		wantErr           bool
	}{
		{"prefix", "prefix", "shift", settings{Prefix: prefixShift, AutoOff: true}, false},
		{"auto-off off", "auto-off", "false", settings{Prefix: prefixCtrl}, false},
		{"pass-through is not a setting", "pass-through", "true", defaultSettings(), false},
		{"non-setting flag is ignored", "debug", "true", defaultSettings(), false},
		{"bad prefix", "prefix", "win", defaultSettings(), true},
		{"bad bool", "auto-off", "maybe", defaultSettings(), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := defaultSettings()
			err := s.applyFlag(tt.flag, tt.value)
			if (err != nil) != tt.wantErr {
				t.Fatalf("applyFlag(%q, %q) error = %v, wantErr %v", tt.flag, tt.value, err, tt.wantErr)
			}
			if s != tt.want {
				t.Errorf("applyFlag(%q, %q) = %+v, want %+v", tt.flag, tt.value, s, tt.want)
			}
		})
	}
}
