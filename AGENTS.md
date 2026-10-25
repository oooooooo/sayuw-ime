# AGENTS.md

This file provides guidance to AI coding agents when working with code in this repository.
Design details and their reasons are in [docs/architecture.md](docs/architecture.md);
read the section for a file there before changing that file.

## What this is

`sayuw-ime` (左右 "sayu" + W(in); formerly `win-win-ime`) is a resident
Windows tool that turns the focused window's Japanese IME off/on with two
hotkeys — by default, tap Left Win (off) or Right Win (on) while holding
Ctrl — and turns it off by itself when focus enters a terminal or a
browser's address bar ("auto-off"). Its only UI is a tray icon (settings
window, a log window of pressed keys, Exit), in Japanese or English.
Settings live in `HKCU\Software\sayuw-ime`; `-prefix`, `-off-key`,
`-on-key` and `-auto-off` override them for one run. It's built and tested
from WSL, and runs only on Windows (amd64).

## Commands

```sh
task           # fmt -> vet -> test -> build
task test      # go test ./... (the OS-independent logic; runs anywhere)
task vet       # go vet under GOOS=windows, with -unsafeptr=false
task smoke     # Windows-only tests on this PC via WSL interop (see below)
task build     # sayuw-ime.exe (needs go-winres on PATH)
task deploy    # install + start: what to run after changing the code
task install   # build, stop the running copy, copy to %LOCALAPPDATA%\sayuw-ime
task start     # (re)start the installed copy; flags after --
```

`task smoke` opens the settings and log windows off-screen, briefly
installs the hooks, and writes screenshots to `smoke-out/`.

## Rules

- **Verify on Windows.** After changing build-tagged (Windows-only) code,
  run `task smoke`. After changing the GUI, also look at
  `smoke-out/settings-ja.png` and `settings-en.png`; the label-fit check
  must pass in both languages.
- **Bug fixes start with a failing test** that goes through the same path
  the user does (e.g. parse the text the window holds → save → load), not
  a shortcut around it. Confirm it fails before fixing.
- **Ask before changing behavior** the user relies on — hotkey semantics,
  flags, existing settings and their defaults, what's saved where — and
  offer the options first. Something new that's off by default needs no
  asking, but choices the request left open (its default, how existing
  users get it) do.
- **Don't guess values only a real app can tell**, like a browser's
  address-bar accessible name: ask the user to paste the `[focus]` line
  from `Show pressed keys`.
- **User-visible changes update README.md** (settings table, flags,
  uninstall steps) in the same change.
- **One purpose per commit**, with the reason in the body.
- **Reviews state the threat model**: a per-user tool on a personal PC;
  malware running as the same user is out of scope (it could kill or
  replace the tool anyway). Classify each finding as a confirmed bug (with
  a reproduction or code evidence), hardening, or not a problem.
- Keep logs and command-line output in English; every GUI string goes in
  both `uiTextJA` and `uiTextEN` (`ui_text.go`).

## Constraints that are easy to break

- **Never block on the hook thread** (`hook.go`): every keystroke in the
  session waits for it, and Windows silently removes a hook that's too
  slow. Anything that talks to another app goes to the main thread.
- **Windows are thread-affine.** Create and use them on the main thread
  (or, in tests, on one locked OS thread).
- **Raw Win32/COM layouts assume x64** (`unsupported_arch.go` stops other
  builds). Pointers passed to COM as `uintptr` must go through `comCall`
  (`//go:uintptrescapes`).
- **Register login startup only from the installed copy** under
  `%LOCALAPPDATA%\sayuw-ime`, never from the WSL build directory.
- **Saved settings beat defaults.** Once the settings window has been
  saved, the saved rule lists are used as they are, so a new entry in
  `defaultAutoOffRules` only reaches users who never saved — say so, or add
  a migration keyed on `savedSettings.Version`. A field missing from older
  saved JSON decodes as its zero value, so a boolean whose default is true
  must be a pointer in `savedSettings` (as `AutoOff` is).
- **Adding a setting touches all of:** `settings` and `defaultSettings`;
  `savedSettings`, `marshalSettings`, `unmarshalSettings`; `applySettings`
  / `currentSettings` and the running state they set; the settings window
  (`addSettingsControls`, `settingsFromWindow`, and the absolute layout
  below the new control plus `settingsClientH`); both `uiText` catalogs;
  the README settings table; and in `smoke_windows_test.go`, the control
  ID list and both round-trip cases.
- Prefer putting pure logic (parsing, decisions, formatting) in
  `sayuw-ime.go` so `task test` covers it on Linux.

## Files

| File | What |
| --- | --- |
| `main.go` | flags, background relaunch, single instance, Run key |
| `hook.go` | low-level keyboard/mouse hooks on their own thread |
| `ime.go` | opening/closing another app's IME |
| `focus.go` | focus WinEvents: auto-off, elevated-app warning, focus log |
| `settings.go` | registry load/save of settings |
| `settingswindow.go` | the settings window |
| `tray.go` | tray icon, menu, balloons, hidden message window |
| `logwindow.go` | the pressed-keys log window and `logLine` |
| `ui_text.go` | GUI strings in Japanese and English |
| `sayuw-ime.go` | OS-independent logic: hotkey machine, rules, settings |
| `sayuw-ime_test.go` | `task test` |
| `smoke_windows_test.go` | `task smoke` |
| `winres/` | icon and version info, built into the exe by go-winres |
