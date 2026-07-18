# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

`win-win-ime` is a Windows CLI tool that installs a global low-level keyboard
hook (`WH_KEYBOARD_LL`) to drive a global IME hotkey: `Shift+LeftWin` turns
the focused window's Japanese IME off, `Shift+RightWin` turns it on. Because
the hook operates below per-app input routing, it works regardless of which
window has focus (Chrome, a WSL terminal running vim, etc.). It is built and
tested from Linux/WSL but only runs on Windows.

By default the hook swallows the hotkey's key events (so Windows doesn't
also open the Start menu) and prints nothing — it's meant to run silently,
e.g. launched at login via `-startup` (undo with `-uninstall`). The
`-pass-through` flag lets the hotkey's key events propagate normally
instead of being swallowed, and `-debug` turns on console logging of every
key press (`A`, `Ctrl+C`, `Alt+Shift+F5`, ...) plus each IME hotkey firing —
this per-key logging was the tool's original purpose before it narrowed to
the IME hotkey, and now exists mainly for debugging.

The binary embeds an icon and version-info resource (product name
"Win-Win IME", see `winres/`) so Windows' Settings/Task Manager startup
lists show it as a named app with an icon rather than a raw registry path
when registered via `-startup`.

## Commands

Task runner: [Task](https://taskfile.dev/) (`Taskfile.yml`).

```sh
task           # fmt -> vet -> test -> build, in that order
task build     # cross-compile win-win-ime.exe (GOOS=windows GOARCH=amd64); depends on winres
task winres    # regenerate rsrc_windows_amd64.syso (icon + version info) from winres/, via go-winres
task test      # go test ./... (only exercises the OS-independent logic)
task vet       # go vet ./... under GOOS=windows (the only supported target)
task fmt       # gofmt -w .
task clean     # remove win-win-ime.exe
```

`task build`/`task winres` require the [go-winres](https://github.com/tc-hib/go-winres)
CLI (`go install github.com/tc-hib/go-winres@latest`) on PATH; it's a
build-time-only tool, not a module dependency.

Run a single test: `go test ./... -run TestImeHotkeyAction -v`

There is no `go run` target — `main.go` is Windows-only (see below) and
won't build or vet on a non-Windows GOOS.

## Architecture

The module is deliberately split across a build-tag boundary so most of the
logic can be tested without a Windows host:

- **`main.go`** (`//go:build windows`) — all Win32 interaction. Loads
  `user32.dll` / `kernel32.dll` / `imm32.dll` / `advapi32.dll` via
  `syscall.NewLazyDLL` (no cgo, no external deps), installs the
  `WH_KEYBOARD_LL` hook with `SetWindowsHookExW`, and runs the blocking
  `GetMessageW` loop required by low-level hooks. The hook callback
  (`lowLevelKeyboardProc`) reads the `KBDLLHOOKSTRUCT` from `lParam` via
  `unsafe.Pointer` — this triggers a known `go vet` false positive
  (`possible misuse of unsafe.Pointer`) because the struct is OS-owned,
  non-GC memory delivered synchronously during the callback; it's safe,
  and `task vet` passes `-unsafeptr=false` to suppress it. This file only
  compiles/vets under `GOOS=windows`, so `task vet` and `task build` both
  set that env explicitly. It also holds:
  - `setIMEOpenStatus`, which toggles the focused window's IME via
    `ImmGetDefaultIMEWnd` + `WM_IME_CONTROL` (going through the IME UI
    window is the reliable cross-process approach; calling
    `ImmSetOpenStatus` directly on another process's HIMC is not).
  - `registerStartup` (`-startup`), which points the per-user
    `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` registry value
    at this executable's resolved path via `RegCreateKeyExW` /
    `RegSetValueExW`, so Windows launches it at login without needing
    admin rights; `unregisterStartup` (`-uninstall`) removes that value
    via `RegDeleteKeyValueW` (a no-op, not an error, if it was never set).
  - The `-pass-through` / `-debug` / `-startup` / `-uninstall` flags
    (`debug` gates every `fmt.Println` call — the tool is silent by
    default) and the keydown/keyup swallow-latching state
    (`lwinDown`/`rwinDown`/`lwinSwallowNextUp`/`rwinSwallowNextUp`) used
    to suppress the Start-menu side effect of a lone Win keyup.
- **`win-win-ime.go`** — OS-independent pure functions with no build tag,
  so they compile and test on any platform:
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
- **`win-win-ime_test.go`** — tests for the above; this is what
  `task test` actually runs since `main.go` is excluded on non-Windows
  hosts.
- **`winres/`** — `go-winres` input: `winres.json` (icon group + version
  info, e.g. `ProductName: "Win-Win IME"`) and `icon-*.png` (one PNG per
  target resolution — go-winres decodes each via Go's standard `image`
  package, which is why these are plain PNGs rather than a pre-built
  `.ico`; feeding it a `.ico` directly fails with "image: unknown
  format"). `task winres` runs `go-winres make` to produce
  `rsrc_windows_amd64.syso`, which `go build` links in automatically
  (any `.syso` file present is picked up by the linker, no `cgo` or
  `go:generate` wiring needed). The `.syso` is gitignored like the `.exe`.

When adding new Win32-touching behavior, prefer extracting any pure
computation (formatting, bit-packing, lookups) into `win-win-ime.go` so it
stays testable from Linux/WSL rather than growing `main.go`.
