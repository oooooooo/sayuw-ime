package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

// version is sayuw-ime's version. winres/winres.json carries it too, for
// the exe's version resource; TestVersionMatchesWinres keeps them equal.
const version = "0.9.0"

const (
	vkControl  = 0x11
	vkShift    = 0x10
	vkMenu     = 0x12 // Alt
	vkLWin     = 0x5B
	vkRWin     = 0x5C
	vkLShift   = 0xA0
	vkRShift   = 0xA1
	vkLControl = 0xA2
	vkRControl = 0xA3
	vkLMenu    = 0xA4
	vkRMenu    = 0xA5

	// vkMask is an unassigned virtual-key code. Pressing it between an
	// anchor key's down and up makes Windows see a key combination rather
	// than a lone tap, so a tapped Win doesn't open the Start menu and a
	// tapped Alt doesn't activate the menu bar (AutoHotkey's "menu mask
	// key" uses the same code for the same reason).
	vkMask = 0xE8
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
func formatKeyWithMods(name string, m modState) string {
	var parts []string
	if m.Ctrl && name != "Ctrl" {
		parts = append(parts, "Ctrl")
	}

	if m.Alt && name != "Alt" {
		parts = append(parts, "Alt")
	}

	if m.Shift && name != "Shift" {
		parts = append(parts, "Shift")
	}

	if m.Win && name != "Win" {
		parts = append(parts, "Win")
	}

	parts = append(parts, name)

	return strings.Join(parts, "+")
}

// imeAction is the IME action a hotkey triggers, if any.
type imeAction int

const (
	imeActionNone imeAction = iota
	imeActionOff
	imeActionOn
)

// hotkeyPrefix is the modifier that must be held while tapping the OFF/ON
// key. prefixNone makes a lone tap of the key itself the hotkey, which is
// what keyboards without a Right Win key need (e.g. Left Alt / Right Alt).
type hotkeyPrefix int

const (
	prefixShift hotkeyPrefix = iota
	prefixCtrl
	prefixAlt
	prefixNone
)

var hotkeyPrefixes = []struct {
	prefix    hotkeyPrefix
	name, key string
}{
	{prefixCtrl, "ctrl", "Ctrl"},
	{prefixShift, "shift", "Shift"},
	{prefixAlt, "alt", "Alt"},
	{prefixNone, "none", "None"},
}

var (
	errInvalidPrefix = errors.New("invalid -prefix")
	errInvalidKey    = errors.New("invalid key")
)

// parseHotkeyPrefix parses a -prefix flag or saved setting value
// (case-insensitive).
func parseHotkeyPrefix(s string) (hotkeyPrefix, error) {
	for _, p := range hotkeyPrefixes {
		if strings.EqualFold(s, p.name) {
			return p.prefix, nil
		}
	}

	return 0, fmt.Errorf("%w %q: must be one of ctrl, shift, alt, none", errInvalidPrefix, s)
}

// hotkeyPrefixName renders a hotkeyPrefix as its -prefix flag spelling,
// which is also how it's saved.
func hotkeyPrefixName(p hotkeyPrefix) string {
	for _, e := range hotkeyPrefixes {
		if e.prefix == p {
			return e.name
		}
	}

	return ""
}

// hotkeyPrefixKeyName renders a hotkeyPrefix the way key names are spelled
// in user-facing text, as opposed to the lowercase hotkeyPrefixName.
func hotkeyPrefixKeyName(p hotkeyPrefix) string {
	for _, e := range hotkeyPrefixes {
		if e.prefix == p {
			return e.key
		}
	}

	return ""
}

// hotkeyKeys are the keys the OFF/ON hotkeys can be bound to. Each is a
// key that does nothing when tapped alone, or whose lone-tap effect (Start
// menu, menu bar) the mask key suppresses; keys like Apps were left out
// because their effect fires from the key-up itself.
var hotkeyKeys = []struct {
	VK   uint32
	Name string
}{
	{vkLWin, "lwin"},
	{vkRWin, "rwin"},
	{vkLMenu, "lalt"},
	{vkRMenu, "ralt"},
	{vkRControl, "rctrl"},
}

func parseHotkeyKey(s string) (uint32, error) {
	for _, k := range hotkeyKeys {
		if strings.EqualFold(s, k.Name) {
			return k.VK, nil
		}
	}

	return 0, fmt.Errorf("%w %q: must be one of lwin, rwin, lalt, ralt, rctrl", errInvalidKey, s)
}

func hotkeyKeyName(vk uint32) string {
	for _, k := range hotkeyKeys {
		if k.VK == vk {
			return k.Name
		}
	}

	return ""
}

// bindings are the hotkeys: tap OffKey (or OnKey) while holding exactly
// Prefix.
type bindings struct {
	Prefix        hotkeyPrefix
	OffKey, OnKey uint32
}

func defaultBindings() bindings {
	return bindings{Prefix: prefixCtrl, OffKey: vkLWin, OnKey: vkRWin}
}

// validate rejects bindings the hotkey machine can't tell apart: the same
// key for both actions, or a prefix that is the key's own modifier (with
// prefix Alt, tapping Right Alt can't also require Alt to be held).
func (b bindings) validate() error {
	if b.OffKey == b.OnKey {
		return errSameKey
	}

	for _, vk := range []uint32{b.OffKey, b.OnKey} {
		if b.Prefix != prefixNone && modifierFamily(vk) == b.Prefix {
			return &prefixConflictError{VK: vk, Prefix: b.Prefix}
		}
	}

	return nil
}

// modifierFamily is the prefix a key is itself an instance of, or
// prefixNone for keys that aren't Ctrl/Shift/Alt.
func modifierFamily(vk uint32) hotkeyPrefix {
	switch vk {
	case vkLControl, vkRControl, vkControl:
		return prefixCtrl
	case vkLShift, vkRShift, vkShift:
		return prefixShift
	case vkLMenu, vkRMenu, vkMenu:
		return prefixAlt
	}

	return prefixNone
}

// modState is which modifiers were held before the key event being
// handled (so a modifier's own keydown doesn't count itself).
type modState struct {
	Ctrl, Shift, Alt, Win bool
}

// matches reports whether exactly p (and nothing else) is held. Requiring
// the other modifiers to be up keeps e.g. Ctrl+Shift+Win from firing a
// Ctrl+Win hotkey.
func (m modState) matches(p hotkeyPrefix) bool {
	want := modState{
		Ctrl:  p == prefixCtrl,
		Shift: p == prefixShift,
		Alt:   p == prefixAlt,
	}

	return m == want
}

// hotkeyMachine recognizes hotkeys as taps: the action fires when the key
// is released without any other key or mouse button being pressed since
// it went down. Deciding on release, rather than on keydown, is what lets
// combinations that merely start the same way (Ctrl+Win+Right to switch
// virtual desktops, Shift+Win+S for a screenshot) reach Windows intact.
// Keydowns are never swallowed; only a recognized tap's release may be
// replaced (see keyVerdict.Mask).
type hotkeyMachine struct {
	pending       uint32 // anchor key that is down and still a tap, or 0
	pendingAction imeAction
	// down holds the anchor keys seen going down and not yet up. A keydown
	// of a key already in it is auto-repeat. That is decided from events
	// rather than timing, since repeat delays are user-adjustable (up to
	// 20s with FilterKeys); a key-up lost to another desktop is handled by
	// reset instead.
	down map[uint32]bool
}

// keyVerdict tells the hook what to do with a key-up.
type keyVerdict struct {
	Action imeAction
	// Mask: swallow this key-up and instead inject vkMask down/up followed
	// by the key-up, so Windows sees a combination instead of a lone tap.
	Mask bool
}

// needsMask reports whether a lone tap of vk has an effect of its own that
// a recognized hotkey must suppress: Win opens the Start menu and Alt
// activates the menu bar. Other keys' releases pass through untouched,
// which keeps them visible as physical events to other hooks.
func needsMask(vk uint32) bool {
	switch vk {
	case vkLWin, vkRWin, vkLMenu, vkRMenu:
		return true
	}

	return false
}

func (m *hotkeyMachine) keyDown(vk uint32, mods modState, b bindings) {
	if m.down[vk] {
		return // auto-repeat: neither a new press nor "another key"
	}

	m.pending = 0

	var action imeAction

	switch vk {
	case b.OffKey:
		action = imeActionOff
	case b.OnKey:
		action = imeActionOn
	}

	if action == imeActionNone {
		return
	}

	if m.down == nil {
		m.down = map[uint32]bool{}
	}

	m.down[vk] = true
	if mods.matches(b.Prefix) {
		m.pending, m.pendingAction = vk, action
	}
}

func (m *hotkeyMachine) keyUp(vk uint32) keyVerdict {
	delete(m.down, vk)

	if vk != m.pending || m.pending == 0 {
		return keyVerdict{}
	}

	m.pending = 0

	return keyVerdict{Action: m.pendingAction, Mask: needsMask(vk)}
}

// reset forgets every key: after a switch to another desktop (a UAC
// prompt, the lock screen) the hook never sees the key-ups that happened
// there, and a key wrongly remembered as down would turn its next real
// press into "auto-repeat".
func (m *hotkeyMachine) reset() {
	m.pending = 0
	clear(m.down)
}

// mouseDown cancels a pending tap: Alt+click or Win+drag isn't a tap.
func (m *hotkeyMachine) mouseDown() {
	m.pending = 0
}

// formatHotkey renders one binding for user-facing text, e.g.
// "Ctrl+Left Win" or just "Left Alt".
func formatHotkey(p hotkeyPrefix, vk uint32, t uiText) string {
	if p == prefixNone {
		return t.KeyLabels[vk]
	}

	return hotkeyPrefixKeyName(p) + "+" + t.KeyLabels[vk]
}

// formatTrayTooltip renders the notification-area tooltip. It spells out
// both hotkeys because a background process has no other way to tell the
// user how it's configured.
func formatTrayTooltip(b bindings, t uiText) string {
	return fmt.Sprintf(t.TooltipFormat, formatHotkey(b.Prefix, b.OffKey, t), formatHotkey(b.Prefix, b.OnKey, t))
}

// formatWindowTitle puts the version into a window title, so a user can
// tell which build is running without going to the exe's properties.
func formatWindowTitle(format string) string {
	return fmt.Sprintf(format, version)
}

// imeResult is what became of a request to open or close the IME.
type imeResult int

const (
	imeApplied     imeResult = iota // the IME reports the requested state
	imeUnverified                   // sent, but the IME didn't report its state back
	imeNotApplied                   // sent, but the IME reports the other state
	imeNoWindow                     // nothing has focus
	imeNoIMEWindow                  // the focused window has no IME to control
	imeDenied                       // blocked, e.g. the window belongs to an elevated app
	imeTimedOut                     // the window's app didn't respond in time
	imeFocusMoved                   // focus left the window the hotkey was tapped in first
)

// formatIMEActionLog renders the log line for an IME request, or "" for
// imeActionNone (nothing to print). The outcome is spelled out because a
// request that silently did nothing looks the same as a working one.
func formatIMEActionLog(a imeAction, r imeResult) string {
	var state string

	switch a {
	case imeActionOff:
		state = "IME OFF"
	case imeActionOn:
		state = "IME ON"
	case imeActionNone:
		return ""
	}

	switch r {
	case imeApplied:
		return "[sayuw-ime] " + state
	case imeUnverified:
		return "[sayuw-ime] " + state + " (sent; state not reported)"
	case imeNotApplied:
		return "[sayuw-ime] " + state + " failed: the IME ignored it"
	case imeNoWindow:
		return "[sayuw-ime] " + state + " failed: no window has focus"
	case imeNoIMEWindow:
		return "[sayuw-ime] " + state + " failed: the focused window has no IME"
	case imeDenied:
		return "[sayuw-ime] " + state + " failed: access denied (is the app running as administrator?)"
	case imeTimedOut:
		return "[sayuw-ime] " + state + " failed: the app didn't respond"
	case imeFocusMoved:
		return "[sayuw-ime] " + state + " skipped: focus moved to another window first"
	}

	return ""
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

// chromiumPageClass is the window class Chromium-based browsers render web
// page content into. Address-bar rules never match it, so a page can't get
// the IME turned off by giving a text box the address bar's accessible
// name, and focus moving around in a page isn't queried at all.
const chromiumPageClass = "Chrome_RenderWidgetHostHWND"

// addressBarRule matches a browser's address bar: an editable text field
// in Exe whose accessible name is Name. The name follows the browser's UI
// language, so each language needs its own rule.
type addressBarRule struct {
	Exe  string `json:"exe"`
	Name string `json:"name"`
}

// autoOffRules decide which focus changes turn the IME off.
type autoOffRules struct {
	// Terminals are exes (shells, where Japanese is almost never typed)
	// whose windows turn the IME off when focus arrives from another exe.
	Terminals   []string
	AddressBars []addressBarRule
}

func defaultAutoOffRules() autoOffRules {
	return autoOffRules{
		Terminals: []string{
			"WindowsTerminal.exe",
			"conhost.exe",
			"OpenConsole.exe",
			"mintty.exe",
			"wezterm-gui.exe",
			"alacritty.exe",
			"putty.exe",
		},
		AddressBars: []addressBarRule{
			{"chrome.exe", "アドレス検索バー"},
			{"chrome.exe", "Address and search bar"},
		},
	}
}

func (r autoOffRules) isTerminal(exe string) bool {
	return slices.ContainsFunc(r.Terminals, func(t string) bool { return strings.EqualFold(t, exe) })
}

// focusNeedsAccessible reports whether shouldForceIMEOff needs the focused
// element's MSAA role and name, which the caller should otherwise avoid
// fetching: querying makes Chromium build its accessibility tree.
func (r autoOffRules) focusNeedsAccessible(exe, class string) bool {
	if class == chromiumPageClass {
		return false
	}

	return slices.ContainsFunc(r.AddressBars, func(a addressBarRule) bool { return strings.EqualFold(a.Exe, exe) })
}

// shouldForceIMEOff decides whether focus entering an element should turn
// the IME off.
//
// Terminals only count when focus arrives from another exe (prevExe): a
// terminal reports focus events of its own while Japanese is being typed
// in it, and turning the IME off on those made the text being composed
// vanish. Address bars count on every matching event, because Chrome
// reports focus entering its address bar but nothing when focus leaves it
// for the page.
func (r autoOffRules) shouldForceIMEOff(prevExe, exe, class string, role uint32, name string) bool {
	if r.isTerminal(exe) {
		return !strings.EqualFold(prevExe, exe)
	}

	if role != roleSystemText || class == chromiumPageClass {
		return false
	}

	return slices.ContainsFunc(r.AddressBars, func(a addressBarRule) bool {
		return strings.EqualFold(a.Exe, exe) && a.Name == name
	})
}

// parseTerminals parses one exe name per line, ignoring blank lines.
func parseTerminals(text string) []string {
	lines := splitLines(text)
	for i, l := range lines {
		lines[i] = unquote(l)
	}

	return lines
}

func formatTerminals(ts []string) string {
	return strings.Join(ts, "\r\n")
}

// parseAddressBars parses one "exe: accessible name" rule per line,
// ignoring blank lines. The name is everything after the first ": ", so
// it may itself contain colons.
func parseAddressBars(text string) ([]addressBarRule, error) {
	out := []addressBarRule{} // non-nil; see splitLines

	for _, line := range splitLines(text) {
		exe, name, ok := strings.Cut(line, ":")

		exe, name = unquote(exe), unquote(name)
		if !ok || exe == "" || name == "" {
			return nil, &addressBarRuleError{Line: line}
		}

		out = append(out, addressBarRule{Exe: exe, Name: name})
	}

	return out, nil
}

func formatAddressBars(rs []addressBarRule) string {
	lines := make([]string, len(rs))
	for i, r := range rs {
		lines[i] = r.Exe + ": " + r.Name
	}

	return strings.Join(lines, "\r\n")
}

// splitLines returns a non-nil slice even for empty text: a nil list is
// saved as JSON null, which loading reads as "never set" and replaces with
// the defaults, so a list the user cleared would come back.
// unquote trims spaces and undoes the quoting of a value copied from the
// [focus] log, which writes values with %q (exe="chrome.exe", and \" or
// \\ inside). A rule copied with that quoting would otherwise save fine
// and never match. A value that isn't validly quoted is taken as typed,
// apart from one pair of surrounding quotes.
func unquote(s string) string {
	s = strings.TrimSpace(s)
	if len(s) < 2 || s[0] != '"' || s[len(s)-1] != '"' {
		return s
	}

	if u, err := strconv.Unquote(s); err == nil {
		return strings.TrimSpace(u)
	}

	return strings.TrimSpace(s[1 : len(s)-1])
}

func splitLines(text string) []string {
	out := []string{}

	for line := range strings.SplitSeq(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}

	return out
}

// settings are the user-adjustable options the settings window edits and
// the registry stores. Command-line flags override some of them for one
// run only (see applyFlag).
type settings struct {
	Bindings bindings
	AutoOff  bool
	Rules    autoOffRules
}

func defaultSettings() settings {
	return settings{Bindings: defaultBindings(), AutoOff: true, Rules: defaultAutoOffRules()}
}

// applyFlag overrides the setting a command-line flag names. Flags that
// aren't settings (e.g. -debug) are ignored, so the caller can feed it
// every flag the user passed; the caller validates the result as a whole.
func (s *settings) applyFlag(name, value string) error {
	switch name {
	case "prefix":
		p, err := parseHotkeyPrefix(value)
		if err != nil {
			return err
		}

		s.Bindings.Prefix = p
	case "off-key", "on-key":
		vk, err := parseHotkeyKey(value)
		if err != nil {
			return fmt.Errorf("-%s: %w", name, err)
		}

		if name == "off-key" {
			s.Bindings.OffKey = vk
		} else {
			s.Bindings.OnKey = vk
		}
	case "auto-off":
		b, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("invalid -auto-off %q: %w", value, err)
		}

		s.AutoOff = b
	}

	return nil
}

// savedSettings is how settings are stored: one JSON document in one
// registry value, so a save replaces them all at once and can't leave new
// values mixed with old ones.
type savedSettings struct {
	Version int    `json:"version"`
	Prefix  string `json:"prefix"`
	OffKey  string `json:"offKey"`
	OnKey   string `json:"onKey"`
	// AutoOff is a pointer so a missing value (an older document, or a
	// hand-edited one) can be told apart from false and get the default.
	// Any boolean added later needs the same treatment.
	AutoOff     *bool            `json:"autoOff"`
	Terminals   []string         `json:"terminals"`
	AddressBars []addressBarRule `json:"addressBars"`
}

func marshalSettings(s settings) string {
	//nolint:errchkjson // only strings, bools, a *bool and slices of them: Marshal can't fail
	b, _ := json.Marshal(savedSettings{
		Version:     1,
		Prefix:      hotkeyPrefixName(s.Bindings.Prefix),
		OffKey:      hotkeyKeyName(s.Bindings.OffKey),
		OnKey:       hotkeyKeyName(s.Bindings.OnKey),
		AutoOff:     &s.AutoOff,
		Terminals:   s.Rules.Terminals,
		AddressBars: s.Rules.AddressBars,
	})

	return string(b)
}

// unmarshalSettings decodes what marshalSettings wrote. Anything missing or
// invalid falls back to its default, field by field — except the hotkeys,
// which fall back as a whole when only their combination is invalid,
// since a hotkey that can never fire is worse than the default one.
func unmarshalSettings(text string) (settings, error) {
	s := defaultSettings()

	var v savedSettings
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		return s, fmt.Errorf("saved settings: %w", err)
	}

	b := s.Bindings
	if p, err := parseHotkeyPrefix(v.Prefix); err == nil {
		b.Prefix = p
	}

	if vk, err := parseHotkeyKey(v.OffKey); err == nil {
		b.OffKey = vk
	}

	if vk, err := parseHotkeyKey(v.OnKey); err == nil {
		b.OnKey = vk
	}

	if b.validate() == nil {
		s.Bindings = b
	}

	if v.AutoOff != nil {
		s.AutoOff = *v.AutoOff
	}
	// A saved empty list stays empty (the user cleared it); a missing one
	// (null) gets the defaults.
	if v.Terminals != nil {
		s.Rules.Terminals = v.Terminals
	}

	if v.AddressBars != nil {
		s.Rules.AddressBars = v.AddressBars
	}

	return s, nil
}

// flagValue is one command-line flag the user explicitly passed.
type flagValue struct{ Name, Value string }

// resolveSettings applies this run's explicitly passed flags on top of the
// saved settings and validates the result as a whole: each flag can be
// valid alone and still clash with a saved value (e.g. -prefix alt with a
// saved Right Alt key).
func resolveSettings(saved settings, flags []flagValue) (settings, error) {
	s := saved
	for _, f := range flags {
		if err := s.applyFlag(f.Name, f.Value); err != nil {
			return saved, err
		}
	}

	if err := s.Bindings.validate(); err != nil {
		return saved, err
	}

	return s, nil
}

// maxRunCommandLen is the documented limit on a Run registry value's
// command line; Windows silently skips longer ones at login.
const maxRunCommandLen = 260

// runCommand renders the Run registry value for exePath, or an error if
// Windows would ignore it.
func runCommand(exePath string) (string, error) {
	cmd := `"` + exePath + `"`
	// The limit is in Windows (UTF-16) characters, not UTF-8 bytes, which
	// would wrongly reject e.g. a Japanese user name.
	if n := len(utf16.Encode([]rune(cmd))); n > maxRunCommandLen {
		return "", &runCommandTooLongError{Len: n, Path: exePath}
	}

	return cmd, nil
}

// installDirName is the folder under %LOCALAPPDATA% that task install
// copies the exe to.
const installDirName = "sayuw-ime"

// installedExeDir returns exePath's folder when it is the installed copy's
// folder, %LOCALAPPDATA%\sayuw-ime, the only folder uninstalling deletes:
// a build run from anywhere else, such as the WSL checkout, sits among
// files sayuw-ime didn't put there. Paths are Windows paths, compared the
// way Windows does (case-insensitively), whatever OS the tests run on.
func installedExeDir(exePath, localAppData string) (string, bool) {
	local := strings.TrimRight(localAppData, `\`)
	if local == "" {
		return "", false
	}

	i := strings.LastIndexByte(exePath, '\\')
	if i < 0 {
		return "", false
	}

	dir := exePath[:i]
	if !strings.EqualFold(dir, local+`\`+installDirName) {
		return "", false
	}

	return dir, true
}

// uninstallCleanupScript is the PowerShell script that deletes the
// installed folder once the process pid, which is still running from it,
// has exited: Windows doesn't let a running exe delete itself.
func uninstallCleanupScript(pid int, dir string) string {
	quoted := "'" + strings.ReplaceAll(dir, "'", "''") + "'"

	return fmt.Sprintf("Wait-Process -Id %d -Timeout 60 -ErrorAction SilentlyContinue; "+
		"Remove-Item -LiteralPath %s -Recurse -Force", pid, quoted)
}
