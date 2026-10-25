package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode/utf16"
)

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
		name string
		key  string
		mods modState
		want string
	}{
		{"plain key, no mods", "A", modState{}, "A"},
		{"single mod", "C", modState{Ctrl: true}, "Ctrl+C"},
		{"ordered mods", "C", modState{Ctrl: true, Alt: true, Shift: true, Win: true}, "Ctrl+Alt+Shift+Win+C"},
		{"partial mods keep order", "V", modState{Alt: true, Win: true}, "Alt+Win+V"},
		{"pressing ctrl itself dedups", "Ctrl", modState{Ctrl: true}, "Ctrl"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := formatKeyWithMods(tt.key, tt.mods); got != tt.want {
				t.Errorf("formatKeyWithMods(%q, %+v) = %q, want %q", tt.key, tt.mods, got, tt.want)
			}
		})
	}
}

// keyStep is one input event fed to a hotkeyMachine in TestHotkeyMachine.
type keyStep struct {
	up, mouse, reset bool
	vk               uint32
	mods             modState
}

func down(vk uint32, mods modState) keyStep { return keyStep{vk: vk, mods: mods} }
func up(vk uint32) keyStep                  { return keyStep{up: true, vk: vk} }
func click() keyStep                        { return keyStep{mouse: true} }
func desktopSwitch() keyStep                { return keyStep{reset: true} }

func TestHotkeyMachine(t *testing.T) {
	ctrl := modState{Ctrl: true}
	ctrlWin := modState{Ctrl: true, Win: true}

	const vkA, vkRight, vkS = 0x41, 0x27, 0x53

	alt := bindings{Prefix: prefixNone, OffKey: vkLMenu, OnKey: vkRMenu}

	tests := []struct {
		name  string
		b     bindings
		steps []keyStep
		want  []keyVerdict // verdict of each key-up, in order
	}{
		{
			"Ctrl+Left Win tap turns the IME off",
			defaultBindings(),
			[]keyStep{down(vkLWin, ctrl), up(vkLWin)},
			[]keyVerdict{{Action: imeActionOff, Mask: true}},
		},
		{
			"Ctrl+Right Win tap turns the IME on",
			defaultBindings(),
			[]keyStep{down(vkRWin, ctrl), up(vkRWin)},
			[]keyVerdict{{Action: imeActionOn, Mask: true}},
		},
		{
			"Ctrl+Win+Right (switch virtual desktop) is left alone",
			defaultBindings(),
			[]keyStep{down(vkLWin, ctrl), down(vkRight, modState{Ctrl: true, Win: true}), up(vkRight), up(vkLWin)},
			[]keyVerdict{{}, {}},
		},
		{
			"a lone Win tap without the prefix is left alone (Start menu)",
			defaultBindings(),
			[]keyStep{down(vkLWin, modState{}), up(vkLWin)},
			[]keyVerdict{{}},
		},
		{
			"an extra modifier means it isn't the hotkey",
			defaultBindings(),
			[]keyStep{down(vkLWin, modState{Ctrl: true, Shift: true}), up(vkLWin)},
			[]keyVerdict{{}},
		},
		{
			// Repeats see the anchor itself as held (Win), which must not
			// make the tap stop matching, however long the repeat delay.
			"auto-repeat of the held key is still a tap",
			defaultBindings(),
			[]keyStep{down(vkLWin, ctrl), down(vkLWin, ctrlWin), down(vkLWin, ctrlWin), up(vkLWin)},
			[]keyVerdict{{Action: imeActionOff, Mask: true}},
		},
		{
			"a repeat of a cancelled key doesn't revive the tap",
			defaultBindings(),
			[]keyStep{down(vkLWin, ctrl), down(vkA, ctrlWin), down(vkLWin, ctrlWin), up(vkLWin)},
			[]keyVerdict{{}},
		},
		{
			"a press after a desktop switch is new, not a repeat",
			defaultBindings(),
			[]keyStep{down(vkLWin, ctrl), desktopSwitch(), down(vkLWin, ctrl), up(vkLWin)},
			[]keyVerdict{{Action: imeActionOff, Mask: true}},
		},
		{
			"a desktop switch drops a pending tap",
			defaultBindings(),
			[]keyStep{down(vkLWin, ctrl), desktopSwitch(), up(vkLWin)},
			[]keyVerdict{{}},
		},
		{
			"Right Ctrl needs no mask",
			bindings{Prefix: prefixNone, OffKey: vkRControl, OnKey: vkRMenu},
			[]keyStep{down(vkRControl, modState{}), up(vkRControl)},
			[]keyVerdict{{Action: imeActionOff}},
		},
		{
			"Left Alt alone turns the IME off with no prefix",
			alt,
			[]keyStep{down(vkLMenu, modState{}), up(vkLMenu)},
			[]keyVerdict{{Action: imeActionOff, Mask: true}},
		},
		{
			"Alt+Tab is left alone",
			alt,
			[]keyStep{down(vkLMenu, modState{}), down(0x09, modState{Alt: true}), up(0x09), up(vkLMenu)},
			[]keyVerdict{{}, {}},
		},
		{
			"Alt+click is left alone",
			alt,
			[]keyStep{down(vkLMenu, modState{}), click(), up(vkLMenu)},
			[]keyVerdict{{}},
		},
		{
			"Shift+Win+S (screenshot) is left alone with the Shift prefix",
			bindings{Prefix: prefixShift, OffKey: vkLWin, OnKey: vkRWin},
			[]keyStep{down(vkLWin, modState{Shift: true}), down(vkS, modState{Shift: true, Win: true}), up(vkS), up(vkLWin)},
			[]keyVerdict{{}, {}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var (
				m   hotkeyMachine
				got []keyVerdict
			)

			for _, s := range tt.steps {
				switch {
				case s.reset:
					m.reset()
				case s.mouse:
					m.mouseDown()
				case s.up:
					got = append(got, m.keyUp(s.vk))
				default:
					m.keyDown(s.vk, s.mods, tt.b)
				}
			}

			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("key-up verdicts = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestBindingsValidate(t *testing.T) {
	tests := []struct {
		name    string
		b       bindings
		wantErr bool
	}{
		{"default", defaultBindings(), false},
		{"lone alts", bindings{Prefix: prefixNone, OffKey: vkLMenu, OnKey: vkRMenu}, false},
		{"lone wins", bindings{Prefix: prefixNone, OffKey: vkLWin, OnKey: vkRWin}, false},
		{"same key twice", bindings{Prefix: prefixCtrl, OffKey: vkLWin, OnKey: vkLWin}, true},
		{"alt prefix with an alt key", bindings{Prefix: prefixAlt, OffKey: vkLWin, OnKey: vkRMenu}, true},
		{"ctrl prefix with right ctrl", bindings{Prefix: prefixCtrl, OffKey: vkRControl, OnKey: vkRWin}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.b.validate(); (err != nil) != tt.wantErr {
				t.Errorf("validate() = %v, wantErr %v", err, tt.wantErr)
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
		{"SHIFT", prefixShift, false},
		{"ctrl", prefixCtrl, false},
		{"alt", prefixAlt, false},
		{"none", prefixNone, false},
		{"win", 0, true},
		{"", 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := parseHotkeyPrefix(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseHotkeyPrefix(%q) error = %v, wantErr %v", tt.in, err, tt.wantErr)
			}

			if !tt.wantErr && got != tt.want {
				t.Errorf("parseHotkeyPrefix(%q) = %v, want %v", tt.in, got, tt.want)
			}

			if !tt.wantErr && !strings.EqualFold(hotkeyPrefixName(got), tt.in) {
				t.Errorf("hotkeyPrefixName(%v) = %q, want it to round-trip %q", got, hotkeyPrefixName(got), tt.in)
			}
		})
	}
}

func TestParseHotkeyKey(t *testing.T) {
	for _, k := range hotkeyKeys {
		got, err := parseHotkeyKey(strings.ToUpper(k.Name))
		if err != nil || got != k.VK {
			t.Errorf("parseHotkeyKey(%q) = %#x, %v; want %#x", k.Name, got, err, k.VK)
		}

		if hotkeyKeyName(k.VK) != k.Name {
			t.Errorf("hotkeyKeyName(%#x) = %q, want %q", k.VK, hotkeyKeyName(k.VK), k.Name)
		}
	}

	if _, err := parseHotkeyKey("apps"); err == nil {
		t.Error("parseHotkeyKey(\"apps\") succeeded, want error")
	}
}

func TestFormatTrayTooltip(t *testing.T) {
	alts := bindings{Prefix: prefixNone, OffKey: vkLMenu, OnKey: vkRMenu}

	tests := []struct {
		b    bindings
		t    uiText
		want string
	}{
		{defaultBindings(), uiTextEN, "sayuw-ime: Ctrl+Left Win = IME OFF, Ctrl+Right Win = IME ON"},
		{alts, uiTextEN, "sayuw-ime: Left Alt = IME OFF, Right Alt = IME ON"},
		{defaultBindings(), uiTextJA, "sayuw-ime: Ctrl+左 Win で IME オフ、Ctrl+右 Win で IME オン"},
	}
	for _, tt := range tests {
		got := formatTrayTooltip(tt.b, tt.t)
		if got != tt.want {
			t.Errorf("formatTrayTooltip(%+v) = %q, want %q", tt.b, got, tt.want)
		}
		// NOTIFYICONDATAW.szTip holds 128 UTF-16 units including the NUL.
		if n := len(utf16.Encode([]rune(got))); n > 127 {
			t.Errorf("formatTrayTooltip(%+v) is %d UTF-16 units, too long for szTip", tt.b, n)
		}
	}
}

func TestFormatWindowTitle(t *testing.T) {
	tests := []struct {
		format, want string
	}{
		{uiTextEN.SettingsTitleFormat, "sayuw-ime " + version + " settings"},
		{uiTextJA.SettingsTitleFormat, "sayuw-ime " + version + " の設定"},
		{uiTextEN.LogTitleFormat, "sayuw-ime " + version + " - pressed keys"},
		{uiTextJA.LogTitleFormat, "sayuw-ime " + version + " - 押したキー"},
	}
	for _, tt := range tests {
		if got := formatWindowTitle(tt.format); got != tt.want {
			t.Errorf("formatWindowTitle(%q) = %q, want %q", tt.format, got, tt.want)
		}
	}
}

func TestUITextComplete(t *testing.T) {
	for name, ui := range map[string]uiText{"en": uiTextEN, "ja": uiTextJA} {
		v := reflect.ValueOf(ui)
		for i := range v.NumField() {
			if f := v.Field(i); f.Kind() == reflect.String && f.String() == "" {
				t.Errorf("%s: %s is empty", name, v.Type().Field(i).Name)
			}
		}

		for _, k := range hotkeyKeys {
			if ui.KeyLabels[k.VK] == "" {
				t.Errorf("%s: no label for key %s", name, k.Name)
			}
		}
	}
}

func TestUITextFor(t *testing.T) {
	tests := []struct {
		langID uint16
		want   string
	}{
		{0x0411, uiTextJA.MenuExit}, // ja-JP
		{0x0409, uiTextEN.MenuExit}, // en-US
		{0x0809, uiTextEN.MenuExit}, // en-GB
		{0x0407, uiTextJA.MenuExit}, // de-DE: neither, so the Japanese default
	}
	for _, tt := range tests {
		if got := uiTextFor(tt.langID).MenuExit; got != tt.want {
			t.Errorf("uiTextFor(%#04x).MenuExit = %q, want %q", tt.langID, got, tt.want)
		}
	}
}

func TestLocalizeError(t *testing.T) {
	conflict := bindings{Prefix: prefixAlt, OffKey: vkLWin, OnKey: vkRMenu}.validate()
	if got, want := localizeError(conflict, uiTextJA), "右 Alt は修飾キー Alt と組み合わせられません。"; got != want {
		t.Errorf("localizeError(conflict, ja) = %q, want %q", got, want)
	}

	if got, want := conflict.Error(), "Right Alt can't be combined with the Alt modifier."; got != want {
		t.Errorf("conflict.Error() = %q, want %q", got, want)
	}

	_, badRule := parseAddressBars("chrome.exe")
	if got := localizeError(badRule, uiTextJA); !strings.Contains(got, `"chrome.exe"`) || !strings.Contains(got, "形式") {
		t.Errorf("localizeError(badRule, ja) = %q", got)
	}

	if got := localizeError(errSameKey, uiTextJA); got != uiTextJA.SameKey {
		t.Errorf("localizeError(errSameKey, ja) = %q", got)
	}
}

func TestFormatIMEActionLog(t *testing.T) {
	tests := []struct {
		name string
		a    imeAction
		r    imeResult
		want string
	}{
		{"off applied", imeActionOff, imeApplied, "[sayuw-ime] IME OFF"},
		{"on applied", imeActionOn, imeApplied, "[sayuw-ime] IME ON"},
		{"denied", imeActionOn, imeDenied, "[sayuw-ime] IME ON failed: access denied (is the app running as administrator?)"},
		{"focus moved", imeActionOff, imeFocusMoved, "[sayuw-ime] IME OFF skipped: focus moved to another window first"},
		{"none", imeActionNone, imeApplied, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := formatIMEActionLog(tt.a, tt.r); got != tt.want {
				t.Errorf("formatIMEActionLog(%v, %v) = %q, want %q", tt.a, tt.r, got, tt.want)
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
	const chromeUI = "Chrome_WidgetWin_1"

	r := defaultAutoOffRules()

	tests := []struct {
		name    string
		prevExe string
		exe     string
		class   string
		role    uint32
		accName string
		want    bool
	}{
		{"entering windows terminal", "chrome.exe", "WindowsTerminal.exe", "", 0, "", true},
		{"entering windows terminal at startup", "", "WindowsTerminal.exe", "", 0, "", true},
		{"within windows terminal", "WindowsTerminal.exe", "WindowsTerminal.exe", "", 0, "", false},
		{"within windows terminal, exe case differs", "windowsterminal.exe", "WindowsTerminal.exe", "", 0, "", false},
		{"entering a classic console", "chrome.exe", "conhost.exe", "", 0, "", true},
		{"chrome address bar, ja", "WindowsTerminal.exe", "chrome.exe", chromeUI, roleSystemText, "アドレス検索バー", true},
		{"chrome address bar, en", "chrome.exe", "chrome.exe", chromeUI, roleSystemText, "Address and search bar", true},
		{"chrome address bar again", "chrome.exe", "chrome.exe", chromeUI, roleSystemText, "アドレス検索バー", true},
		{"chrome find bar", "chrome.exe", "chrome.exe", chromeUI, roleSystemText, "検索", false},
		{
			"web page text box named like the address bar",
			"chrome.exe", "chrome.exe", chromiumPageClass, roleSystemText, "アドレス検索バー", false,
		},
		{
			"chrome window",
			"WindowsTerminal.exe", "chrome.exe", chromeUI, 9, "Top Comments | Hacker News - Google Chrome", false,
		},
		{"address bar name in another app", "chrome.exe", "msedge.exe", chromeUI, roleSystemText, "アドレス検索バー", false},
		{"unrelated app", "chrome.exe", "notepad.exe", "Edit", roleSystemText, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := r.shouldForceIMEOff(tt.prevExe, tt.exe, tt.class, tt.role, tt.accName); got != tt.want {
				t.Errorf("shouldForceIMEOff(%q, %q, %q, %d, %q) = %v, want %v",
					tt.prevExe, tt.exe, tt.class, tt.role, tt.accName, got, tt.want)
			}
		})
	}
}

func TestFocusNeedsAccessible(t *testing.T) {
	r := defaultAutoOffRules()

	tests := []struct {
		exe, class string
		want       bool
	}{
		{"chrome.exe", "Chrome_WidgetWin_1", true},
		{"Chrome.exe", "Chrome_WidgetWin_1", true},
		{"chrome.exe", chromiumPageClass, false},
		{"WindowsTerminal.exe", "CASCADIA_HOSTING_WINDOW_CLASS", false},
		{"", "", false},
	}
	for _, tt := range tests {
		if got := r.focusNeedsAccessible(tt.exe, tt.class); got != tt.want {
			t.Errorf("focusNeedsAccessible(%q, %q) = %v, want %v", tt.exe, tt.class, got, tt.want)
		}
	}
}

func TestParseAddressBars(t *testing.T) {
	got, err := parseAddressBars("chrome.exe: アドレス検索バー\r\n\r\n  msedge.exe :  Address and search bar \nfoo.exe: a: b")
	if err != nil {
		t.Fatal(err)
	}

	want := []addressBarRule{
		{"chrome.exe", "アドレス検索バー"},
		{"msedge.exe", "Address and search bar"},
		{"foo.exe", "a: b"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseAddressBars() = %+v, want %+v", got, want)
	}

	if again, _ := parseAddressBars(formatAddressBars(got)); !reflect.DeepEqual(again, got) {
		t.Errorf("formatAddressBars doesn't round-trip: %+v", again)
	}

	for _, bad := range []string{"chrome.exe", "chrome.exe:", ": name"} {
		if _, err := parseAddressBars(bad); err == nil {
			t.Errorf("parseAddressBars(%q) succeeded, want error", bad)
		}
	}
}

func TestParseTerminals(t *testing.T) {
	got := parseTerminals(" WindowsTerminal.exe \r\n\r\nmintty.exe\n")

	want := []string{"WindowsTerminal.exe", "mintty.exe"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseTerminals() = %q, want %q", got, want)
	}

	if again := parseTerminals(formatTerminals(got)); !reflect.DeepEqual(again, got) {
		t.Errorf("formatTerminals doesn't round-trip: %q", again)
	}
}

func TestSettingsApplyFlag(t *testing.T) {
	with := func(f func(*settings)) settings {
		s := defaultSettings()
		f(&s)

		return s
	}

	tests := []struct {
		name, flag, value string
		want              settings
		wantErr           bool
	}{
		{"prefix", "prefix", "shift", with(func(s *settings) { s.Bindings.Prefix = prefixShift }), false},
		{"no prefix", "prefix", "none", with(func(s *settings) { s.Bindings.Prefix = prefixNone }), false},
		{"off key", "off-key", "lalt", with(func(s *settings) { s.Bindings.OffKey = vkLMenu }), false},
		{"on key", "on-key", "ralt", with(func(s *settings) { s.Bindings.OnKey = vkRMenu }), false},
		{"auto-off off", "auto-off", "false", with(func(s *settings) { s.AutoOff = false }), false},
		{"non-setting flag is ignored", "debug", "true", defaultSettings(), false},
		{"bad prefix", "prefix", "win", defaultSettings(), true},
		{"bad key", "on-key", "apps", defaultSettings(), true},
		{"bad bool", "auto-off", "maybe", defaultSettings(), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := defaultSettings()

			err := s.applyFlag(tt.flag, tt.value)
			if (err != nil) != tt.wantErr {
				t.Fatalf("applyFlag(%q, %q) error = %v, wantErr %v", tt.flag, tt.value, err, tt.wantErr)
			}

			if !reflect.DeepEqual(s, tt.want) {
				t.Errorf("applyFlag(%q, %q) = %+v, want %+v", tt.flag, tt.value, s, tt.want)
			}
		})
	}
}

func TestRunCommand(t *testing.T) {
	got, err := runCommand(`C:\Users\あ\AppData\Local\sayuw-ime\sayuw-ime.exe`)
	if err != nil || got != `"C:\Users\あ\AppData\Local\sayuw-ime\sayuw-ime.exe"` {
		t.Errorf("runCommand() = %q, %v", got, err)
	}
	// 90 Japanese characters are 270 UTF-8 bytes but only 90 Windows characters.
	if _, err := runCommand(`C:\` + strings.Repeat("あ", 90) + `\sayuw-ime.exe`); err != nil {
		t.Errorf("runCommand() with a 90-character Japanese path: %v", err)
	}

	if _, err := runCommand(`C:\` + strings.Repeat("x", 300) + `.exe`); err == nil {
		t.Error("runCommand() with a 300+ character path succeeded, want error")
	}
}

func TestInstalledExeDir(t *testing.T) {
	const local = `C:\Users\あ\AppData\Local`

	tests := []struct {
		exePath, localAppData string
		wantDir               string
		wantOK                bool
	}{
		{local + `\sayuw-ime\sayuw-ime.exe`, local, local + `\sayuw-ime`, true},
		// Windows paths are case-insensitive, and %LOCALAPPDATA% may end in
		// a separator.
		{`c:\users\あ\appdata\local\SAYUW-IME\sayuw-ime.exe`, local + `\`, `c:\users\あ\appdata\local\SAYUW-IME`, true},
		// A build run from anywhere else (e.g. the WSL checkout) must not
		// get its folder deleted.
		{`\\wsl.localhost\Ubuntu\home\u\sayuw-ime\sayuw-ime.exe`, local, "", false},
		{local + `\sayuw-ime\sub\sayuw-ime.exe`, local, "", false},
		{local + `\sayuw-ime.exe`, local, "", false},
		{local + `\sayuw-ime\sayuw-ime.exe`, "", "", false},
	}
	for _, tt := range tests {
		dir, ok := installedExeDir(tt.exePath, tt.localAppData)
		if dir != tt.wantDir || ok != tt.wantOK {
			t.Errorf("installedExeDir(%q, %q) = %q, %v, want %q, %v",
				tt.exePath, tt.localAppData, dir, ok, tt.wantDir, tt.wantOK)
		}
	}
}

func TestUninstallCleanupScript(t *testing.T) {
	got := uninstallCleanupScript(1234, `C:\Users\O'Brien\AppData\Local\sayuw-ime`)
	want := `Wait-Process -Id 1234 -Timeout 60 -ErrorAction SilentlyContinue; ` +
		`Remove-Item -LiteralPath 'C:\Users\O''Brien\AppData\Local\sayuw-ime' -Recurse -Force`

	if got != want {
		t.Errorf("uninstallCleanupScript() =\n%s\nwant\n%s", got, want)
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	s := defaultSettings()
	s.Bindings = bindings{Prefix: prefixNone, OffKey: vkLMenu, OnKey: vkRMenu}
	s.AutoOff = false
	s.Rules.Terminals = []string{}
	s.Rules.AddressBars = append(s.Rules.AddressBars, addressBarRule{"msedge.exe", "アドレスと検索バー"})

	got, err := unmarshalSettings(marshalSettings(s))
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(got, s) {
		t.Errorf("round trip = %+v, want %+v", got, s)
	}
}

func TestClearedRuleListsStayCleared(t *testing.T) {
	s := defaultSettings()
	s.Rules.Terminals = parseTerminals("")

	bars, err := parseAddressBars(" \r\n")
	if err != nil {
		t.Fatal(err)
	}

	s.Rules.AddressBars = bars

	got, err := unmarshalSettings(marshalSettings(s))
	if err != nil {
		t.Fatal(err)
	}

	if len(got.Rules.Terminals) != 0 || len(got.Rules.AddressBars) != 0 {
		t.Errorf("after save and load: %d terminals, %d address bars; want both cleared",
			len(got.Rules.Terminals), len(got.Rules.AddressBars))
	}
}

func TestUnmarshalSettingsAutoOffDefault(t *testing.T) {
	tests := []struct {
		json string
		want bool
	}{
		{`{}`, true},
		{`{"version":1}`, true},
		{`{"autoOff":null}`, true},
		{`{"autoOff":false}`, false},
		{`{"autoOff":true}`, true},
	}
	for _, tt := range tests {
		got, err := unmarshalSettings(tt.json)
		if err != nil {
			t.Fatalf("unmarshalSettings(%s): %v", tt.json, err)
		}

		if got.AutoOff != tt.want {
			t.Errorf("unmarshalSettings(%s).AutoOff = %v, want %v", tt.json, got.AutoOff, tt.want)
		}
	}
}

func TestUnmarshalSettingsFallsBack(t *testing.T) {
	got, err := unmarshalSettings(`{"version":1,"prefix":"alt","offKey":"lalt","onKey":"bogus","autoOff":true}`)
	if err != nil {
		t.Fatal(err)
	}
	// alt + Left Alt is invalid as a whole, so the hotkeys fall back; the
	// missing rule lists get their defaults.
	if want := defaultSettings(); !reflect.DeepEqual(got, want) {
		t.Errorf("unmarshalSettings() = %+v, want %+v", got, want)
	}

	if _, err := unmarshalSettings("not json"); err == nil {
		t.Error("unmarshalSettings(\"not json\") succeeded, want error")
	}
}

func TestResolveSettings(t *testing.T) {
	saved := defaultSettings()
	saved.Bindings = bindings{Prefix: prefixNone, OffKey: vkLMenu, OnKey: vkRMenu}
	saved.AutoOff = true
	saved.Rules.Terminals = []string{"mintty.exe"}

	t.Run("no flags keep the saved settings", func(t *testing.T) {
		got, err := resolveSettings(saved, nil)
		if err != nil || !reflect.DeepEqual(got, saved) {
			t.Errorf("resolveSettings(saved, nil) = %+v, %v; want saved", got, err)
		}
	})
	t.Run("a flag overrides only its own setting", func(t *testing.T) {
		got, err := resolveSettings(saved, []flagValue{{"auto-off", "false"}, {"debug", "true"}})
		want := saved

		want.AutoOff = false
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("resolveSettings() = %+v, %v; want %+v", got, err, want)
		}

		if !saved.AutoOff {
			t.Error("resolveSettings modified the saved settings it was given")
		}
	})
	t.Run("a flag valid alone can clash with a saved value", func(t *testing.T) {
		// -prefix alt with the saved Left/Right Alt keys.
		if _, err := resolveSettings(saved, []flagValue{{"prefix", "alt"}}); err == nil {
			t.Error("resolveSettings(-prefix alt over Alt keys) succeeded, want error")
		}
	})
	t.Run("flags fixing each other's clash are fine together", func(t *testing.T) {
		got, err := resolveSettings(saved, []flagValue{{"prefix", "alt"}, {"off-key", "lwin"}, {"on-key", "rwin"}})
		want := saved

		want.Bindings = bindings{Prefix: prefixAlt, OffKey: vkLWin, OnKey: vkRWin}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("resolveSettings() = %+v, %v; want %+v", got, err, want)
		}
	})
}

// TestRulesCopiedFromLogLoseQuotes: the [focus] log quotes its values
// (exe="chrome.exe" ... name="..."), and a rule typed with those quotes
// would be saved but never match.
func TestRulesCopiedFromLogLoseQuotes(t *testing.T) {
	bars, err := parseAddressBars(`"msedge.exe": "アドレスと検索バー"` + "\n" + `chrome.exe: "Address and search bar"`)
	if err != nil {
		t.Fatal(err)
	}

	want := []addressBarRule{{"msedge.exe", "アドレスと検索バー"}, {"chrome.exe", "Address and search bar"}}
	if !reflect.DeepEqual(bars, want) {
		t.Errorf("parseAddressBars() = %+v, want %+v", bars, want)
	}

	if got := parseTerminals(`"mintty.exe"`); !reflect.DeepEqual(got, []string{"mintty.exe"}) {
		t.Errorf("parseTerminals() = %q, want [mintty.exe]", got)
	}
	// A quote that isn't a matching pair around the value stays: it might
	// be part of a name.
	if got := parseTerminals(`"odd.exe`); !reflect.DeepEqual(got, []string{`"odd.exe`}) {
		t.Errorf("parseTerminals() = %q, want the unpaired quote kept", got)
	}
}

// TestRuleCopiedFromLogWithEscapes: formatFocusLog writes values with %q,
// so a name containing quotes or backslashes appears escaped in the log,
// and copying it must give back the real name.
func TestRuleCopiedFromLogWithEscapes(t *testing.T) {
	name := `Search "web" \ more`
	logged := formatFocusLog("browser.exe", "C", "R", name)
	_, quoted, _ := strings.Cut(logged, "name=")

	bars, err := parseAddressBars("browser.exe: " + quoted)
	if err != nil {
		t.Fatal(err)
	}

	if want := []addressBarRule{{"browser.exe", name}}; !reflect.DeepEqual(bars, want) {
		t.Errorf("parseAddressBars(%q) = %+v, want %+v", quoted, bars, want)
	}
	// A name with quotes inside but not around it is taken as typed.
	if bars, _ := parseAddressBars(`browser.exe: ` + name); bars[0].Name != name {
		t.Errorf("unquoted name %q came back as %q", name, bars[0].Name)
	}
}

// TestVersionMatchesWinres keeps the two places the version is written in
// step: the version constant (-version, logs) and the version resource
// Windows shows in the exe's properties and Task Manager.
func TestVersionMatchesWinres(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("winres", "winres.json"))
	if err != nil {
		t.Fatal(err)
	}

	//nolint:tagliatelle // the key names are go-winres's file format
	var res struct {
		RTVersion map[string]map[string]struct {
			Fixed struct {
				FileVersion    string `json:"file_version"`
				ProductVersion string `json:"product_version"`
			} `json:"fixed"`
			Info map[string]map[string]string `json:"info"`
		} `json:"RT_VERSION"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		t.Fatal(err)
	}

	v := res.RTVersion["#1"]["0000"]
	for name, got := range map[string]string{
		"fixed.file_version":    v.Fixed.FileVersion,
		"fixed.product_version": v.Fixed.ProductVersion,
	} {
		if got != version+".0" {
			t.Errorf("winres.json %s = %q, want %q", name, got, version+".0")
		}
	}

	for name, got := range map[string]string{
		"FileVersion":    v.Info["0409"]["FileVersion"],
		"ProductVersion": v.Info["0409"]["ProductVersion"],
	} {
		if got != version {
			t.Errorf("winres.json info %s = %q, want %q", name, got, version)
		}
	}
}
