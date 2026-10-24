# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

`win-win-ime` is a Windows CLI tool that installs a global low-level keyboard
hook (`WH_KEYBOARD_LL`) to drive a global IME hotkey: `<prefix>+LeftWin` turns
the focused window's Japanese IME off, `<prefix>+RightWin` turns it on, where
`<prefix>` is Ctrl by default — chosen to match Ctrl+Space, the common IME
toggle on macOS — and configurable to Shift or Alt via `-prefix`.
Because the hook operates below per-app input routing, it works regardless
of which window has focus (Chrome, a WSL terminal running vim, etc.). It is
built and tested from Linux/WSL but only runs on Windows.

By default the hook swallows the hotkey's key events (so Windows doesn't
also open the Start menu), prints nothing, and detaches into the
background — it's meant to run silently, e.g. launched at login via
`-startup` (undo with `-uninstall`). The
`-pass-through` flag lets the hotkey's key events propagate normally
instead of being swallowed, and `-debug` turns on console logging of every
key press (`A`, `Ctrl+C`, `Alt+Shift+F5`, ...) plus each IME hotkey firing —
this per-key logging was the tool's original purpose before it narrowed to
the IME hotkey, and now exists mainly for debugging. `-foreground` (implied
by `-debug`, which needs a console to log to) keeps the hook in the
launching terminal instead of detaching.

A notification-area (tray) icon is the running process's only UI: its
right-click menu toggles that same key logging (`Show pressed keys`,
which opens a log window of the process's own) and quits the process
(`Exit`). Without it a detached, silent, window-less process could
only be killed from Task Manager.

The binary embeds an icon and version-info resource (product name
"Win-Win IME", see `winres/`) so Windows' Settings/Task Manager startup
lists show it as a named app with an icon rather than a raw registry path
when registered via `-startup` — but only if the registered exe lives on a
native Windows path (e.g. under `/mnt/c/...`). `registerStartup` writes
whatever path `os.Executable()` returns, and if that's a WSL-filesystem
path, Windows treats it as a network location and Settings falls back to
showing "レジストリの場所: ..." regardless of the embedded resources. Always
run `-startup` from an exe copied to `/mnt/c/...`, not the WSL build
directory — `task install` does this copy for you.

## Commands

Task runner: [Task](https://taskfile.dev/) (`Taskfile.yml`).

```sh
task           # fmt -> vet -> test -> build, in that order
task build     # cross-compile win-win-ime.exe (GOOS=windows GOARCH=amd64); depends on winres
task winres    # regenerate rsrc_windows_amd64.syso (icon + version info) from winres/, via go-winres
task install   # build, then copy the exe to %LOCALAPPDATA%\win-win-ime (see below)
task start     # (re)start that installed exe; flags after --, e.g. task start -- -debug
task test      # go test ./... (only exercises the OS-independent logic)
task vet       # go vet ./... under GOOS=windows (the only supported target)
task fmt       # gofmt -w .
task clean     # remove win-win-ime.exe
```

`task install`'s `INSTALL_DIR` var shells out to `cmd.exe /c echo
%USERPROFILE%` (WSL interop) and `wslpath -u` to resolve the current
Windows user's profile dir rather than hardcoding a username — `$USER`/
`$HOME` are the WSL-side identity, not the Windows one, and can differ.
It also runs `taskkill.exe /F` on any running copy first, since Windows
won't let `cp` overwrite a running exe; it doesn't restart it, because the
flags the stopped copy was running with aren't known to the task.

`task build`/`task winres` require the [go-winres](https://github.com/tc-hib/go-winres)
CLI (`go install github.com/tc-hib/go-winres@latest`) on PATH; it's a
build-time-only tool, not a module dependency.

Run a single test: `go test ./... -run TestImeHotkeyAction -v`

There is no `go run` target — `main.go` is Windows-only (see below) and
won't build or vet on a non-Windows GOOS.

## Architecture

The module is deliberately split across a build-tag boundary so most of the
logic can be tested without a Windows host:

- **`main.go`** (`//go:build windows`) — the hook and the process
  lifecycle; `tray.go` holds the rest of the Win32 surface. Loads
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
    admin rights. It also appends whatever flags the user explicitly
    passed alongside `-startup` (collected via `flag.Visit`, excluding
    `startup`/`uninstall` themselves, as `-name=value` pairs) to the
    registered command line — otherwise the auto-started process would
    run with no args at all and silently fall back to every flag's
    default (this was a real bug: `-prefix` looked like it was being
    ignored at login because the registered command was just the bare
    exe path). Re-running `-startup` overwrites the previous registration
    entirely, so it must be re-run with the full desired flag set each
    time, not just the ones that changed. `unregisterStartup`
    (`-uninstall`) removes the value via `RegDeleteKeyValueW` (a no-op,
    not an error, if it was never set).
  - `relaunchDetached`, the default background behavior: it re-executes
    `os.Executable()` with `DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP`
    and the parent exits immediately, printing the child's pid. A process
    that shares the launching terminal's console dies with that console
    (`CTRL_CLOSE_EVENT`), so outliving the terminal requires an actual
    detached child, not a flag on this process. The child is told apart by
    the `WIN_WIN_IME_DETACHED` env var (rather than a hidden flag, to keep
    it off the CLI surface) — without that check it would relaunch itself
    forever. `visitedFlagArgs` renders the explicitly-passed flags for the
    child's command line, and is shared with `registerStartup`, which
    needs the same rendering for the same reason. Note the child has no
    console, so `taskkill` needs `/F` to stop it.
  - The `-pass-through` / `-debug` / `-prefix` / `-auto-off` / `-foreground` /
    `-startup` / `-uninstall`
    flags (`debug` gates every `fmt.Println` call — the tool is silent by
    default, and also forces the foreground since a detached process has
    nowhere to print; `-prefix` is parsed via `parseHotkeyPrefix` into the
    package var `prefix`) and the keydown/keyup swallow-latching state
    (`lwinDown`/`rwinDown`/`lwinSwallowNextUp`/`rwinSwallowNextUp`) used
    to suppress the Start-menu side effect of a lone Win keyup.
  - `runtime.LockOSThread` at the top of `main`: the hook, the tray
    window, and the `GetMessageW` loop are all thread-affine and must all
    stay on the goroutine's original OS thread.
- **`tray.go`** (`//go:build windows`) — the notification-area icon
  (`Shell_NotifyIconW` from `shell32.dll`) and its right-click menu
  (`TrackPopupMenu`), plus the hidden window (`trayWndProc`) both of those
  need in order to receive messages; its messages arrive through the same
  `GetMessageW` loop in `main.go`. Menu commands come back as `WM_COMMAND`
  with `menuIDDebug`/`menuIDExit`. Points worth knowing:
  - `menuIDDebug` calls `toggleLogWindow` (see `logwindow.go`); the
    menu item's check mark reflects whether the log window is open.
  - `TaskbarCreated` (a registered broadcast message) is handled because
    an Explorer restart silently drops every tray icon, which would leave
    a login-resident process with no UI at all.
  - The icon is loaded by the resource name `APP`, which is the group name
    `winres/winres.json` gives it.
- **`logwindow.go`** (`//go:build windows`) — the log window `Show pressed
  keys` opens: a top-level window holding one read-only multiline EDIT
  control, capped at `maxLogLines`. All log output goes through `logLine`,
  which prints to stdout under `-debug` and appends to the log window when
  it's open; `logging()` (`debug || logWindow != 0`) is what callers check
  before doing work only a log needs. It replaced an `AllocConsole`
  console because closing a console kills every process attached to it,
  i.e. the hook — and with Windows Terminal as the default console host,
  stripping `SC_CLOSE` from it didn't reliably prevent that (the allocated
  console also came up hidden after a `HideWindow` launch). Closing the log
  window (`WM_DESTROY` zeroes `logWindow`) just turns logging off. Like
  everything else it runs on the message-loop thread, so no locking.
- **`focus.go`** (`//go:build windows`) — a `SetWinEventHook`
  (`EVENT_OBJECT_FOCUS`, out-of-context, so it is delivered through the
  same `GetMessageW` loop) that turns the IME off (via `setIMEOpenStatus`)
  whenever focus enters a field `shouldForceIMEOff` matches, unless
  `-auto-off=false`. For Chrome's address bar it does this on every
  matching focus event rather than only on a change, because in the
  -debug log Chrome reported focus entering its address bar but nothing
  when focus left it for page content. For Windows Terminal it only fires
  when focus arrives from another exe (`lastFocusExe`): firing on every
  Windows Terminal focus event turned the IME off in the middle of typing
  Japanese, making the text being composed vanish. Focus events whose
  root window isn't the foreground window are skipped for the auto-off
  entirely: the IME's candidate window (e.g. Copilot Keyboard's
  `APNGWndCls`) is such a popup, lives in the host app's process, and
  reports focus when it opens. `lastFocusExe` is seeded from the
  foreground window at startup so the first event isn't mistaken for
  focus arriving from another app. While `logging()` it
  also logs each focus change's exe name, window class, and MSAA role/name
  (`AccessibleObjectFromEvent` + raw `IAccessible` vtable calls via
  `comCall`) — that log is how the matching rules were found. Querying
  MSAA makes Chrome build its accessibility tree, so outside of logging it
  is only done for exes `focusNeedsAccessible` names.
- **`win-win-ime.go`** — OS-independent pure functions with no build tag,
  so they compile and test on any platform:
  - `buildKeyLParam` packs a scan code into the legacy `WM_KEYDOWN`-style
    `lParam` format `GetKeyNameTextW` expects.
  - `formatKeyWithMods` renders a key name with held modifiers prefixed in
    a fixed `Ctrl+Alt+Shift+Win` order, deduping when the pressed key is
    itself a modifier (so bare Ctrl prints as `Ctrl`, not `Ctrl+Ctrl`).
  - `hotkeyPrefix` (`prefixShift`/`prefixCtrl`/`prefixAlt`) plus
    `parseHotkeyPrefix` (parses the `-prefix` flag string) and
    `hotkeyPrefixName` (renders it back for logging) select which
    modifier the IME hotkey requires. `imeHotkeyAction` decides whether a
    keydown event completes the `<prefix>+LeftWin` (IME off) or
    `<prefix>+RightWin` (IME on) chord, given the VK code, whether the
    Win key was already down (auto-repeat guard), the configured prefix,
    and Shift/Ctrl/Alt state — requiring exactly the configured modifier
    and none of the other two, so e.g. Ctrl+Shift+Win never misfires
    regardless of which one is configured as the prefix. `formatIMEActionLog`
    renders the resulting console line, and `formatTrayTooltip` (via
    `hotkeyPrefixKeyName`) the tray icon's tooltip. The VK code constants
    (`vkControl`, `vkShift`, `vkMenu`, `vkLWin`, `vkRWin`) live here too
    since they're plain numeric constants, not Win32 calls.
  - `shouldForceIMEOff` / `focusNeedsAccessible` hold the IME auto-off
    rules (all of Windows Terminal; Chrome only when the focused element
    is `ROLE_SYSTEM_TEXT` named one of `chromeAddressBarNames`, which is
    localized and so lists one name per Chrome UI language).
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
stays testable from Linux/WSL rather than growing `main.go`/`tray.go`.
