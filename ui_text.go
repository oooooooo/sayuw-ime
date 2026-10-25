package main

import (
	"errors"
	"fmt"
)

// uiText is every string the GUI shows (tray menu, settings and log
// windows, balloons, error boxes), in one language. Logs and command-line
// output stay English: they're for diagnosing, and get pasted into bug
// reports.
type uiText struct {
	MenuSettings, MenuShowKeys, MenuExit string

	// TooltipFormat takes the OFF and ON hotkeys (see formatHotkey).
	TooltipFormat string
	// KeyLabels name the selectable hotkey keys (see hotkeyKeys).
	KeyLabels  map[uint32]string
	PrefixNone string
	// LogTitleFormat and SettingsTitleFormat take the version (see
	// formatWindowTitle).
	LogTitleFormat string

	SettingsTitleFormat, HotkeysGroup, Modifier, OffKey, OnKey string
	AutoOff, Terminals, Startup, OK, Cancel                    string
	AddressBars, AddressBarsHint, ShowKeys                     string

	// Uninstall is the settings window's button. UninstallConfirmFormat
	// takes the folder it deletes, UninstallKeepExeFormat the exe it
	// leaves (see installedExeDir), and UninstallDeleteFailed the folder
	// and the error.
	Uninstall, UninstallConfirmFormat, UninstallKeepExeFormat string
	UninstallDeleteFailed                                     string

	// ElevatedTitle / ElevatedFormat (which takes the exe name, or
	// ElevatedSomeApp when it's unknown) warn about apps sayuw-ime can't
	// reach.
	ElevatedTitle, ElevatedFormat, ElevatedSomeApp string

	// The rest take the underlying error, or what the matching error type
	// in localizeError carries.
	OpenSettingsFailed, SaveFailed, StartupUpdateFailed           string
	UninstallFailed                                               string
	SameKey, PrefixConflict, BadAddressBarRule, RunCommandTooLong string
}

var uiTextEN = uiText{
	MenuSettings: "Settings...",
	MenuShowKeys: "Show pressed keys",
	MenuExit:     "Exit",

	TooltipFormat: "sayuw-ime: %s = IME OFF, %s = IME ON",
	KeyLabels: map[uint32]string{
		vkLWin: "Left Win", vkRWin: "Right Win",
		vkLMenu: "Left Alt", vkRMenu: "Right Alt",
		vkRControl: "Right Ctrl",
	},
	PrefixNone:     "None",
	LogTitleFormat: "sayuw-ime %s - pressed keys",

	SettingsTitleFormat: "sayuw-ime %s settings",
	HotkeysGroup:        "Hotkeys",
	Modifier:            "Modifier:",
	OffKey:              "IME OFF key:",
	OnKey:               "IME ON key:",
	AutoOff:             "Turn the IME off in the terminals and address bars below",
	Terminals:           "Terminals:",
	AddressBars:         "Address bars:",
	AddressBarsHint:     "exe: accessible name (find names in the Show pressed keys log)",
	ShowKeys:            "Show pressed keys...",
	Startup:             "Start at Windows login",
	OK:                  "OK",
	Cancel:              "Cancel",

	Uninstall: "Uninstall...",
	UninstallConfirmFormat: "Uninstall sayuw-ime?\n\n" +
		"This removes Windows login startup and the settings (HKCU\\Software\\sayuw-ime), " +
		"quits sayuw-ime, and then deletes %s.",
	UninstallKeepExeFormat: "Uninstall sayuw-ime?\n\n" +
		"This removes Windows login startup and the settings (HKCU\\Software\\sayuw-ime) and quits sayuw-ime. " +
		"The exe (%s) is not in %%LOCALAPPDATA%%\\sayuw-ime, so it isn't deleted.",
	UninstallDeleteFailed: "Failed to start deleting %s; delete it yourself after sayuw-ime quits: %v",

	ElevatedTitle: "sayuw-ime can't control this app",
	ElevatedFormat: "%s runs as administrator, so sayuw-ime's hotkeys don't work in it. " +
		"To use them there, run sayuw-ime as administrator from a folder only administrators can write to " +
		"(see the README).",
	ElevatedSomeApp: "This app",

	OpenSettingsFailed:  "Failed to open the settings window: %v",
	SaveFailed:          "Failed to save the settings: %v",
	StartupUpdateFailed: "The settings were saved, but updating Windows login startup failed: %v",
	UninstallFailed:     "Failed to uninstall: %v",
	SameKey:             "The IME OFF and IME ON keys must be different.",
	PrefixConflict:      "%s can't be combined with the %s modifier.",
	BadAddressBarRule:   `The address bar rule %q must look like "chrome.exe: Address and search bar".`,
	RunCommandTooLong:   "The path to sayuw-ime.exe is too long for Windows to start it at login (%d > %d characters): %s",
}

var uiTextJA = uiText{
	MenuSettings: "設定...",
	MenuShowKeys: "押したキーを表示",
	MenuExit:     "終了",

	TooltipFormat: "sayuw-ime: %s で IME オフ、%s で IME オン",
	KeyLabels: map[uint32]string{
		vkLWin: "左 Win", vkRWin: "右 Win",
		vkLMenu: "左 Alt", vkRMenu: "右 Alt",
		vkRControl: "右 Ctrl",
	},
	PrefixNone:     "なし",
	LogTitleFormat: "sayuw-ime %s - 押したキー",

	SettingsTitleFormat: "sayuw-ime %s の設定",
	HotkeysGroup:        "ホットキー",
	Modifier:            "修飾キー:",
	OffKey:              "IME オフのキー:",
	OnKey:               "IME オンのキー:",
	AutoOff:             "下のターミナルやアドレスバーでは IME を自動でオフにする",
	Terminals:           "ターミナル:",
	AddressBars:         "アドレスバー:",
	AddressBarsHint:     "exe 名: アクセシビリティ名(「押したキーを表示」で確認できます)",
	ShowKeys:            "押したキーを表示...",
	Startup:             "Windows へのログイン時に起動する",
	OK:                  "OK",
	Cancel:              "キャンセル",

	Uninstall: "アンインストール...",
	UninstallConfirmFormat: "sayuw-ime をアンインストールしますか?\n\n" +
		"Windows へのログイン時の起動の登録と、設定(HKCU\\Software\\sayuw-ime)を削除して、sayuw-ime を終了します。" +
		"終了したあと、%s を削除します。",
	UninstallKeepExeFormat: "sayuw-ime をアンインストールしますか?\n\n" +
		"Windows へのログイン時の起動の登録と、設定(HKCU\\Software\\sayuw-ime)を削除して、sayuw-ime を終了します。" +
		"exe(%s)は %%LOCALAPPDATA%%\\sayuw-ime の外にあるので、削除しません。",
	UninstallDeleteFailed: "%s の削除を始められませんでした。sayuw-ime が終了したあとで、手で削除してください: %v",

	ElevatedTitle: "sayuw-ime はこのアプリを操作できません",
	ElevatedFormat: "%s は管理者権限で動いているため、sayuw-ime のホットキーが効きません。" +
		"使うには、管理者だけが書き込めるフォルダーに置いた sayuw-ime を管理者権限で起動してください(README 参照)。",
	ElevatedSomeApp: "このアプリ",

	OpenSettingsFailed:  "設定画面を開けませんでした: %v",
	SaveFailed:          "設定を保存できませんでした: %v",
	StartupUpdateFailed: "設定は保存しましたが、Windows へのログイン時の起動の設定を変更できませんでした: %v",
	UninstallFailed:     "アンインストールできませんでした: %v",
	SameKey:             "IME オフと IME オンには、別のキーを選んでください。",
	PrefixConflict:      "%s は修飾キー %s と組み合わせられません。",
	BadAddressBarRule:   "アドレスバーの行 %q は「chrome.exe: アドレス検索バー」の形式で書いてください。",
	RunCommandTooLong:   "sayuw-ime.exe のパスが長すぎて、Windows がログイン時に起動できません(%d > %d 文字): %s",
}

const (
	langIDPrimaryMask = 0x03FF
	langEnglish       = 0x09
)

// uiTextFor picks the GUI language from Windows' display language (a
// LANGID): English for English, Japanese for everything else, since the
// tool is for typing Japanese and Japanese is its default.
func uiTextFor(langID uint16) uiText {
	if langID&langIDPrimaryMask == langEnglish {
		return uiTextEN
	}

	return uiTextJA
}

// localizeError renders an error from bindings.validate, parseAddressBars
// or runCommand in the GUI's language, and any other error as is.
func localizeError(err error, t uiText) string {
	var (
		conflict *prefixConflictError
		badRule  *addressBarRuleError
		tooLong  *runCommandTooLongError
	)
	switch {
	case errors.Is(err, errSameKey):
		return t.SameKey
	case errors.As(err, &conflict):
		return fmt.Sprintf(t.PrefixConflict, t.KeyLabels[conflict.VK], hotkeyPrefixKeyName(conflict.Prefix))
	case errors.As(err, &badRule):
		return fmt.Sprintf(t.BadAddressBarRule, badRule.Line)
	case errors.As(err, &tooLong):
		return fmt.Sprintf(t.RunCommandTooLong, tooLong.Len, maxRunCommandLen, tooLong.Path)
	}

	return err.Error()
}

var errSameKey = errors.New("the IME OFF and IME ON keys must be different")

type prefixConflictError struct {
	VK     uint32
	Prefix hotkeyPrefix
}

func (e *prefixConflictError) Error() string {
	return localizeError(e, uiTextEN)
}

type addressBarRuleError struct{ Line string }

func (e *addressBarRuleError) Error() string {
	return localizeError(e, uiTextEN)
}

type runCommandTooLongError struct {
	Len  int
	Path string
}

func (e *runCommandTooLongError) Error() string {
	return localizeError(e, uiTextEN)
}
