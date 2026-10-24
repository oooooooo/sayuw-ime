# AGENTS.md

This file provides guidance to AI coding agents when working with code in this repository.

## What this is

`sayuw-ime` (named for the left/right — 左右, "sayu" — W(in) keys; formerly
`win-win-ime`) is a Windows CLI tool that installs a global low-level keyboard
hook (`WH_KEYBOARD_LL`) to drive a global IME hotkey: `<prefix>+LeftWin` turns
the focused window's Japanese IME off, `<prefix>+RightWin` turns it on, where
`<prefix>` is Ctrl by default — chosen to match Ctrl+Space, the common IME
toggle on macOS — and configurable to Shift or Alt in the settings window
(or for one run via `-prefix`).
Because the hook operates below per-app input routing, it works regardless
of which window has focus (Chrome, a WSL terminal running vim, etc.). It is
built and tested from Linux/WSL but only runs on Windows.

By default the hook swallows the hotkey's key events (so Windows doesn't
also open the Start menu), prints nothing, and detaches into the
background — it's meant to run silently, e.g. launched at login (the
settings window's login checkbox, or `-startup`; undo with the checkbox or
`-uninstall`). The `-pass-through` flag lets the hotkey's key events
propagate normally instead of being swallowed, and `-debug` logs every key
press (`A`, `Ctrl+C`, `Alt+Shift+F5`, ...), each IME hotkey firing, and
each focus change to the launching terminal — this per-key logging was the
tool's original purpose before it narrowed to the IME hotkey, and now
exists mainly for debugging. `-foreground` (implied
by `-debug`, which needs a console to log to) keeps the hook in the
launching terminal instead of detaching.

A notification-area (tray) icon is the running process's only UI: its
right-click menu opens the settings window (`Settings...`), toggles that
same key logging (`Show pressed keys`, which opens a log window of the
process's own) and quits the process (`Exit`). Without it a detached,
silent, window-less process could only be killed from Task Manager.

Settings (`-prefix`, `-auto-off`) are stored in
`HKCU\Software\sayuw-ime` and edited in the settings window. The flags
of the same names override the stored values for that one run and are
never saved (`settings.applyFlag`, applied via `flag.Visit` so only
explicitly-passed flags count).

The binary embeds an icon and version-info resource (product name
"Sayuw IME", see `winres/`) so Windows' Settings/Task Manager startup
lists show it as a named app with an icon rather than a raw registry path
when registered via `-startup` — but only if the registered exe lives on a
native Windows path (e.g. under `/mnt/c/...`). `registerStartup` writes
whatever path `os.Executable()` returns, and if that's a WSL-filesystem
path, Windows treats it as a network location and Settings falls back to
showing "レジストリの場所: ..." regardless of the embedded resources. The
settings window's login checkbox registers the running exe the same way,
so always register from an exe copied to `/mnt/c/...`, not the WSL build
directory — `task install` does this copy, and `task start` runs it.

## Commands

Task runner: [Task](https://taskfile.dev/) (`Taskfile.yml`).

```sh
task           # fmt -> vet -> test -> build, in that order
task build     # cross-compile sayuw-ime.exe for windows/amd64 (after winres)
task winres    # winres/ -> rsrc_windows_amd64.syso (icon, version info)
task install   # build, copy the exe to %LOCALAPPDATA%\sayuw-ime (see below)
task start     # (re)start the installed exe; flags after --: task start -- -debug
task test      # go test ./... (only exercises the OS-independent logic)
task vet       # go vet ./... under GOOS=windows (the only supported target)
task fmt       # gofmt -w .
task clean     # remove sayuw-ime.exe
```

`task install`'s `INSTALL_DIR` var shells out to `cmd.exe /c echo
%USERPROFILE%` (WSL interop) and `wslpath -u` to resolve the current
Windows user's profile dir rather than hardcoding a username — `$USER`/
`$HOME` are the WSL-side identity, not the Windows one, and can differ.
It also runs `taskkill.exe /F` on any running copy first, since Windows
won't let `cp` overwrite a running exe; it doesn't restart it — that's
`task start` (which also stops any running copy first, so a restart never
leaves two hooks acting on every hotkey).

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
  lifecycle; the other build-tagged files below hold the rest of the
  Win32 surface (tray, windows, focus watching, settings). Loads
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
    admin rights. It registers the bare exe path, no flags: settings come
    from the registry, and flags on the Run entry would override what the
    settings window saves at every login. (Before the settings window
    existed, flags passed alongside `-startup` were appended there; the
    settings window's OK re-registers to clear such old entries.)
    `isStartupRegistered` backs the window's login checkbox. `unregisterStartup`
    (`-uninstall`) removes the value via `RegDeleteKeyValueW` (a no-op,
    not an error, if it was never set).
  - `relaunchDetached`, the default background behavior: it re-executes
    `os.Executable()` with `DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP`
    and the parent exits immediately, printing the child's pid. A process
    that shares the launching terminal's console dies with that console
    (`CTRL_CLOSE_EVENT`), so outliving the terminal requires an actual
    detached child, not a flag on this process. The child is told apart by
    the `SAYUW_IME_DETACHED` env var (rather than a hidden flag, to keep
    it off the CLI surface) — without that check it would relaunch itself
    forever. `visitedFlagArgs` renders the explicitly-passed flags for the
    child's command line, so one-run overrides survive the relaunch.
    Note the child has no
    console, so `taskkill` needs `/F` to stop it.
  - The `-pass-through` / `-debug` / `-prefix` / `-auto-off` / `-foreground` /
    `-startup` / `-uninstall`
    flags (`debug` sends `logLine` output to stdout — the tool is silent
    by default — and also forces the foreground since a detached process
    has nowhere to print; `-prefix` / `-auto-off` only override the saved
    settings, see above; `-pass-through` is deliberately not a setting —
    it only matters alongside another tool hooking the same keys, so it
    stays a flag) and the keydown/keyup
    swallow-latching state (`lwinDown`/`rwinDown`/`lwinSwallowNextUp`/
    `rwinSwallowNextUp`) used to suppress the Start-menu side effect of a
    lone Win keyup.
  - `runtime.LockOSThread` at the top of `main`: the hook, the tray
    window, and the `GetMessageW` loop are all thread-affine and must all
    stay on the goroutine's original OS thread.
- **`tray.go`** (`//go:build windows`) — the notification-area icon
  (`Shell_NotifyIconW` from `shell32.dll`) and its right-click menu
  (`TrackPopupMenu`), plus the hidden window (`trayWndProc`) both of those
  need in order to receive messages; its messages arrive through the same
  `GetMessageW` loop in `main.go`. Menu commands come back as `WM_COMMAND`
  with `menuIDSettings`/`menuIDDebug`/`menuIDExit`. Points worth knowing:
  - `menuIDDebug` calls `toggleLogWindow` (see `logwindow.go`); the
    menu item's check mark reflects whether the log window is open.
  - `TaskbarCreated` (a registered broadcast message) is handled because
    an Explorer restart silently drops every tray icon, which would leave
    a login-resident process with no UI at all.
  - The icon is loaded by the resource name `APP`, which is the group name
    `winres/winres.json` gives it.
- **`settings.go`** (`//go:build windows`) — `loadSettings` /
  `saveSettings` (registry, via the `regGetString` / `regSetDWORD` / ...
  helpers that `registerStartup` also uses) and `applySettings` /
  `currentSettings`, which move a `settings` into and out of the package
  vars `prefix` / `autoOff` the hook reads. Every reader
  and writer runs on the message-loop thread, so no locking.
- **`settingswindow.go`** (`//go:build windows`) — the `Settings...`
  window: plain `BUTTON` controls (radio group for the prefix, check
  boxes for auto-off / login startup) laid out in 96-DPI
  pixels and scaled by `dpiScale`. The message loop in `main.go` runs
  `IsDialogMessageW` for it, which provides Tab navigation and Enter/Esc
  as OK/Cancel. OK applies the settings to the running process, updates
  the tray tooltip, saves them, and (un)registers startup; on an error it
  shows a message box and stays open.
- **`logwindow.go`** (`//go:build windows`) — the log window `Show pressed
  keys` opens: a top-level window holding one read-only multiline EDIT
  control, capped at `maxLogLines`. All log output goes through `logLine`,
  which prints to stdout under `-debug` and appends to the log window when
  it's open; `logging()` (`debug || logWindow != 0`) is what callers check
  before doing work only a log needs. It replaced an `AllocConsole`
  console because closing a console kills every process attached to it,
  i.e. the hook. Stripping `SC_CLOSE` was the old guard, but a code review
  pointed out it may not reach the real close button when Windows Terminal
  is the default console host, and in practice the console never showed
  up at all (a `HideWindow` launch was the suspected cause). Closing the log
  window (`WM_DESTROY` zeroes `logWindow`) just turns logging off. Like
  everything else it runs on the message-loop thread, so no locking.
- **`focus.go`** (`//go:build windows`) — a `SetWinEventHook`
  (`EVENT_OBJECT_FOCUS`, out-of-context, so it is delivered through the
  same `GetMessageW` loop) that turns the IME off (via `setIMEOpenStatus`)
  whenever focus enters a field `shouldForceIMEOff` matches, unless
  auto-off is turned off (settings window, or `-auto-off=false`). For
  Chrome's address bar it does this on every matching focus event rather
  than only on a change, because in the -debug log Chrome reported focus
  entering its address bar but nothing when focus left it for page
  content. For Windows Terminal it only fires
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
- **`sayuw-ime.go`** — OS-independent pure functions with no build tag,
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
    rules (Windows Terminal when focus arrives from another exe; Chrome
    only when the focused element is `ROLE_SYSTEM_TEXT` named one of
    `chromeAddressBarNames`, which is localized and so lists one name per
    Chrome UI language), and `formatFocusLog` renders the `[focus]` log
    line.
  - `settings` / `defaultSettings` / `settings.applyFlag`: the saved
    options and the one-run flag overrides applied on top of them.
- **`sayuw-ime_test.go`** — tests for the above; this is what
  `task test` actually runs since `main.go` is excluded on non-Windows
  hosts.
- **`winres/`** — `go-winres` input: `winres.json` (icon group + version
  info, e.g. `ProductName: "Sayuw IME"`) and `icon-*.png` (one PNG per
  target resolution — go-winres decodes each via Go's standard `image`
  package, which is why these are plain PNGs rather than a pre-built
  `.ico`; feeding it a `.ico` directly fails with "image: unknown
  format"). `task winres` runs `go-winres make` to produce
  `rsrc_windows_amd64.syso`, which `go build` links in automatically
  (any `.syso` file present is picked up by the linker, no `cgo` or
  `go:generate` wiring needed). The `.syso` is gitignored like the `.exe`.

When adding new Win32-touching behavior, prefer extracting any pure
computation (formatting, bit-packing, lookups) into `sayuw-ime.go` so it
stays testable from Linux/WSL rather than growing the build-tagged files.
