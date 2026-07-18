# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

`win-win-ime` is a Windows CLI tool that installs a global low-level keyboard
hook (`WH_KEYBOARD_LL`) and logs every key press to the console — e.g. `A`,
`Ctrl+C`, `Alt+Shift+F5`. Because the hook operates below per-app input
routing, it captures keys regardless of which window has focus (Chrome, a
WSL terminal running vim, etc.). It is built and tested from Linux/WSL but
only runs on Windows.

It also drives a global IME hotkey: `Shift+LeftWin` turns the focused
window's Japanese IME off, `Shift+RightWin` turns it on. By default the
hook swallows those key events (so Windows doesn't also open the Start
menu); the `-pass-through` flag lets them propagate normally instead.

## Commands

Task runner: [Task](https://taskfile.dev/) (`Taskfile.yml`).

```sh
task           # fmt -> vet -> test -> build, in that order
task build     # cross-compile win-win-ime.exe (GOOS=windows GOARCH=amd64)
task test      # go test ./... (only exercises the OS-independent logic)
task vet       # go vet ./... under GOOS=windows (the only supported target)
task fmt       # gofmt -w .
task clean     # remove win-win-ime.exe
```

Run a single test: `go test ./... -run TestFormatKeyWithMods -v`

There is no `go run` target — `main.go` is Windows-only (see below) and
won't build or vet on a non-Windows GOOS.

## Architecture

The module is deliberately split across a build-tag boundary so most of the
logic can be tested without a Windows host:

- **`main.go`** (`//go:build windows`) — all Win32 interaction. Loads
  `user32.dll` / `kernel32.dll` / `imm32.dll` via `syscall.NewLazyDLL` (no
  cgo, no external deps), installs the `WH_KEYBOARD_LL` hook with
  `SetWindowsHookExW`, and runs the blocking `GetMessageW` loop required by
  low-level hooks. The hook callback (`lowLevelKeyboardProc`) reads the
  `KBDLLHOOKSTRUCT` from `lParam` via `unsafe.Pointer` — this triggers a
  known `go vet` false positive (`possible misuse of unsafe.Pointer`)
  because the struct is OS-owned, non-GC memory delivered synchronously
  during the callback; it's safe, and `task vet` passes `-unsafeptr=false`
  to suppress it. This file only compiles/vets under `GOOS=windows`, so
  `task vet` and `task build` both set that env explicitly. It also holds
  `setIMEOpenStatus`, which toggles the focused window's IME via
  `ImmGetDefaultIMEWnd` + `WM_IME_CONTROL` (going through the IME UI
  window is the reliable cross-process approach; calling
  `ImmSetOpenStatus` directly on another process's HIMC is not), and the
  `-pass-through` flag plus the keydown/keyup swallow-latching state
  (`lwinDown`/`rwinDown`/`lwinSwallowNextUp`/`rwinSwallowNextUp`) used to
  suppress the Start-menu side effect of a lone Win keyup.
- **`keys.go`** — OS-independent pure functions with no build tag, so they
  compile and test on any platform:
  - `buildKeyLParam` packs a scan code into the legacy `WM_KEYDOWN`-style
    `lParam` format `GetKeyNameTextW` expects.
  - `formatKeyWithMods` renders a key name with held modifiers prefixed in
    a fixed `Ctrl+Alt+Shift+Win` order, deduping when the pressed key is
    itself a modifier (so bare Ctrl prints as `Ctrl`, not `Ctrl+Ctrl`).
  - `imeHotkeyAction` decides whether a keydown event completes the
    Shift+LeftWin (IME off) or Shift+RightWin (IME on) chord, given the
    VK code, whether the Win key was already down (auto-repeat guard),
    and Shift/Ctrl/Alt state. `formatIMEActionLog` renders the resulting
    console line. The VK code constants (`vkControl`, `vkShift`,
    `vkMenu`, `vkLWin`, `vkRWin`) live here too since they're plain
    numeric constants, not Win32 calls.
- **`keys_test.go`** — tests for the above; this is what `task test`
  actually runs since `main.go` is excluded on non-Windows hosts.

When adding new Win32-touching behavior, prefer extracting any pure
computation (formatting, bit-packing, lookups) into `keys.go` so it stays
testable from Linux/WSL rather than growing `main.go`.
