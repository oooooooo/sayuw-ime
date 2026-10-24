# Architecture

Design notes and the reasons behind them, per file. [AGENTS.md](../AGENTS.md)
has the rules; read the section for a file here before changing it.

## Build and tooling

`task build` links with `-H=windowsgui`: a console-subsystem exe launched
at login flashes a console window. The exe attaches to the launching
terminal's console itself when it has something to print
(`attachParentConsole`), or uses std handles a launcher passed (WSL
interop's pipes).

`task install`'s `INSTALL_DIR` asks PowerShell (via WSL interop) for
`$env:LOCALAPPDATA` with UTF-8 output, then converts it with `wslpath -u` —
`$USER`/`$HOME` are the WSL-side identity, not the Windows one, and
`cmd.exe /c echo` answers in the console code page (CP932), which garbles a
non-ASCII user name. Both `task install` and `task start` first run
`taskkill.exe /F` on any running copy: Windows won't let `cp` overwrite a
running exe, and a restart must not leave two instances.

The embedded icon and version info (`winres/`) make Windows' startup lists
show "Sayuw IME" with its icon — but only if the registered exe lives on a
native Windows path. Startup registration writes whatever
`os.Executable()` returns; a WSL-filesystem path counts as a network
location, and Settings then shows "レジストリの場所: ..." instead. Hence
registering only from the copy `task install` puts under
`%LOCALAPPDATA%\sayuw-ime`.

`task build`/`task winres` require the [go-winres](https://github.com/tc-hib/go-winres)
CLI (`go install github.com/tc-hib/go-winres@latest`) on PATH; it's a
build-time-only tool, not a module dependency.

Run a single test: `go test ./... -run TestHotkeyMachine -v`

There is no `go run` target — the build-tagged files are Windows-only and
won't build or vet on a non-Windows GOOS. Only windows/amd64 is supported:
`unsupported_arch.go` deliberately fails the build elsewhere, because the
raw COM calls and struct layouts follow the x64 ABI.

`go vet` reports `possible misuse of unsafe.Pointer` wherever OS-owned,
non-GC memory is read (the hook's `KBDLLHOOKSTRUCT`, COM vtables, BSTRs);
it's a false positive there, and `task vet` passes `-unsafeptr=false`.
golangci-lint's errcheck likewise flags every unchecked `proc.Call`; the
code checks return values only where a failure changes what it does.

## Threads

The module is deliberately split across a build-tag boundary so most of the
logic can be tested without a Windows host. All Win32 access is through
`syscall.NewLazyDLL` (no cgo, no external deps).

Threads: the **hook thread** (`hook.go`) runs only the low-level keyboard
and mouse hooks; everything else — windows, the focus WinEvent hook, COM,
IME requests to other apps — runs on the **main thread** (locked with
`runtime.LockOSThread` at the top of `main`, since windows and
out-of-context WinEvent hooks are dispatched only on their creating
thread). The split exists because Windows makes every keystroke in the
session wait for a low-level hook, and silently removes one that exceeds
`LowLevelHooksTimeout` (at most 1s); the IME request (`SendMessageTimeout`
to another app) and MSAA queries can block on a slow app, so they must not
run on the hook's thread. The hook thread hands the newest IME request to
the main thread through `latestRequest` (an atomic pointer, so a newer tap
replaces an unhandled older one rather than queueing or being dropped)
and key logs through the lossy `hookLogs` channel, and wakes the main
thread with `wmHookEvent` to the tray window. Other shared state:
`activeBindings` (`atomic.Pointer[bindings]`, written by
`applySettings`), `logKeys` (`atomic.Bool`, kept in sync with
`logging()` by `syncLogKeys`) and `resetHook` (set on a desktop switch).

## Files

- **`main.go`** (`//go:build windows`) — flags and process lifecycle.
  - Default launch (`startInBackground`): relaunches `os.Executable()`
    with `DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP` (a process sharing
    the launching terminal's console dies with it), marked by the
    `SAYUW_IME_DETACHED` env var so it doesn't relaunch forever, and waits
    up to 10s for the child to set one of two named events
    (`SAYUW_IME_EVENTS` + `-ready` / `-failed`) or to exit with
    `exitHandedOff` — so a child that fails during startup is reported
    rather than vanishing. Without a usable stdout (`haveOutput`: the
    detached child, or an Explorer/login launch) `fatalf` shows a message
    box instead, setting `-failed` first since the box blocks.
    `visitedFlagArgs` carries the one-run overrides to the child.
  - Single instance: `run` holds the `Local\sayuw-ime` mutex. A second
    launch (`handOff`) finds the first one's tray window by class —
    retrying for up to 3s, since the first takes the mutex before it
    creates that window — and posts `wmOpenSettings` after
    `AllowSetForegroundWindow(its pid)`, so the window can come to the
    front. The tray window lets that message through UIPI
    (`ChangeWindowMessageFilterEx`), so this also works when the resident
    instance runs elevated.
  - `registerStartup` / `unregisterStartup` / `isStartupRegistered`: the
    per-user `HKCU\...\CurrentVersion\Run` value (no admin rights needed).
    It registers the bare exe path, no flags: flags there would override
    what the settings window saves at every login. `runCommand` rejects a
    command line over the documented 260-character limit, which Windows
    would silently skip at login.
- **`hook.go`** (`//go:build windows`) — the hook thread. The keyboard
  hook feeds `hotkeyMachine` (see below) and never swallows a keydown;
  when the machine recognizes a tap of a key whose lone tap has an effect
  (`needsMask`: Win opens the Start menu, Alt the menu bar), the hook
  swallows that key-up and injects `vkMask` down/up plus the same key-up
  via `SendInput` (`injectMaskedRelease`), so Windows sees a combination.
  If `SendInput` doesn't insert the whole batch, the physical key-up is
  passed through instead — swallowing it without a replacement would leave
  the key logically down and turn later typing into shortcuts. Other keys'
  releases are never replaced. Injected events carry `injectedMarker` in
  `dwExtraInfo` so the hook passes them through. The request records the
  foreground window at tap time; `handleHookEvents` (the main-thread side)
  drops it if focus moved on before it got to it. The mouse hook only
  cancels a pending tap (Alt+click and Win+drag aren't taps). An
  `EVENT_SYSTEM_DESKTOPSWITCH` WinEvent (main thread) sets `resetHook`,
  which resets the machine before the hook's next event.
- **`ime.go`** (`//go:build windows`) — `setIMEOpenStatus`: sends
  `WM_IME_CONTROL`/`IMC_SETOPENSTATUS` to the default IME window
  (`ImmGetDefaultIMEWnd`) of the window that has keyboard focus — found
  with `GetGUIThreadInfo`, since default IME windows are per thread and
  the focused control can live on another thread than the foreground
  frame — then reads the state back with `IMC_GETOPENSTATUS` and returns
  an `imeResult` (access denied, timed out, ignored, ...) for the log.
  Going through the IME window is the documented cross-process approach;
  `ImmSetOpenStatus` on another process's HIMC is not reliable.
  `SendMessageTimeoutW` (`SMTO_ABORTIFHUNG`, 200ms) bounds a hung app.
- **`focus.go`** (`//go:build windows`) — an out-of-context
  `SetWinEventHook(EVENT_OBJECT_FOCUS)`. On each focus change it decides
  auto-off with `autoOffRules.shouldForceIMEOff` (see below), logs the
  exe / window class / MSAA role and name while `logging()` (that log is
  how the rules were found, and how users find names for new address-bar
  rules), and warns once per run via a tray balloon when the foreground
  app runs elevated (`processElevated`; being denied the token counts as
  elevated), because Windows doesn't deliver an elevated window's
  keystrokes to a non-elevated hook, so hotkeys silently do nothing there.
  That check runs per process switch (`lastFocusPID`, since a normal and
  an elevated Notepad share an exe name) and once at startup. Details that
  matter:
  - MSAA calls pump messages, so a newer focus event can be handled in the
    middle of an older one; `focusGen` makes the older one drop its stale
    decision.
  - Focus events whose root window isn't the foreground window are
    skipped: an IME's candidate window (e.g. Copilot Keyboard's
    `APNGWndCls`) lives in the host app's process, reports focus when it
    opens, and reacting to it turned the IME off mid-composition.
  - `lastFocusExe` (seeded from the foreground window at startup) lets
    terminal rules fire only when focus arrives from another exe.
  - MSAA (`AccessibleObjectFromEvent` + raw `IAccessible` vtable calls via
    `comCall`, which needs `//go:uintptrescapes` so the pointers it's
    passed stay valid) makes Chromium build its accessibility tree, so
    outside of logging it's queried only where `focusNeedsAccessible` says
    an address-bar rule needs it. The by-value `VARIANT` argument is passed
    as a pointer to a 16-byte-aligned copy (`alignedVariant`), as the x64
    ABI requires.
- **`settings.go`** (`//go:build windows`) — `loadSettings` /
  `saveSettings`: all settings as one JSON document in the `Settings`
  registry value (`marshalSettings` / `unmarshalSettings`, which live in
  `sayuw-ime.go` so they're tested on Linux), so a save is a single atomic write
  and can't leave new values mixed with old; `loadLegacySettings` reads
  the earlier one-value-per-setting layout. Plus `applySettings` /
  `currentSettings`, and the `regGetString` / `regSetString` helpers that
  startup registration also uses.
- **`settingswindow.go`** (`//go:build windows`) — the `Settings...`
  window: plain controls (prefix radios, key combo boxes, auto-off check
  box, multiline edits for the rule lists, login check box) laid out in
  96-DPI pixels and scaled by `dpiScale`, centered on the monitor under
  the cursor. Positions are absolute, so adding a control means moving
  everything below it and raising `settingsClientH`. The message loop runs
  `IsDialogMessageW` for it (Tab, Enter/Esc). OK reads the controls with
  `settingsFromWindow` (from the zero value, so a forgotten control shows
  up in the smoke round-trip test), validates, saves, then applies (so a
  failed save leaves nothing half-applied), then (un)registers startup; on
  any error it shows a message box and stays open.
- **`tray.go`** (`//go:build windows`) — the notification-area icon
  (`Shell_NotifyIconW`), its menu, balloons, and the hidden window that
  receives their messages plus `wmHookEvent` / `wmOpenSettings`.
  `ensureTrayIcon` retries on a timer when the shell refuses the icon (a
  login launch can beat Explorer; `TaskbarCreated` after an Explorer
  restart does the same), since a resident hook without its only UI
  could only be killed from Task Manager. `showTrayBalloon` always uses
  the warning icon. The icon is loaded by the resource name `APP`, the
  group name `winres/winres.json` gives it.
- **`logwindow.go`** (`//go:build windows`) — the `Show pressed keys`
  window: one read-only multiline EDIT, capped at `maxLogLines`. All log
  output goes through `logLine` (stdout under `-debug`, plus the window
  when open); `logging()` is what callers check before doing work only a
  log needs. It's a window of its own rather than an `AllocConsole`
  console because closing a console kills every process attached to it,
  i.e. the hook; closing this window only turns logging off.
- **`sayuw-ime.go`** — OS-independent pure logic with no build tag, so it
  compiles and tests on any platform:
  - `hotkeyMachine`: recognizes hotkeys as *taps* — the action fires on
    the key's release if no other key or mouse button was pressed since it
    went down with exactly the configured modifier held (`modState`, the
    state before the event). Deciding on release is what lets
    combinations that merely start the same way (Ctrl+Win+Arrow for
    virtual desktops, Shift+Win+S for screenshots) reach Windows intact;
    the old keydown-time design swallowed Win and broke them. Auto-repeat
    is a keydown of a key already down — decided from events, not timing,
    since repeat delays are user-adjustable (up to 20s with FilterKeys) —
    and `reset` (on a desktop switch) keeps a key-up lost to the secure
    desktop (UAC, lock screen) from wedging a key as "down".
  - `bindings` (prefix + OFF/ON keys, `validate`), `hotkeyKeys` (the
    selectable keys; ones whose lone-tap effect fires on key-up itself,
    like Apps, are deliberately absent), prefix/key parsing and naming.
  - `autoOffRules`: `Terminals` (exe names; fire only when focus arrives
    from another exe, because a terminal reports focus events of its own
    while Japanese is being typed in it) and `AddressBars` (`exe` +
    localized accessible name, matched only for `ROLE_SYSTEM_TEXT` outside
    `chromiumPageClass`, so a web page can't trigger it and page focus
    isn't queried). Chrome reports focus entering its address bar but
    nothing when focus leaves it for the page, so address-bar rules fire on
    every matching event.
  - `settings` / `defaultSettings` / `applyFlag` / `resolveSettings`
    (this run's flags over the saved settings, validated as a whole),
    `marshalSettings` / `unmarshalSettings`, `unquote` (rules copied from
    the `[focus]` log keep their quotes otherwise), `runCommand`, and the
    formatting helpers (`formatTrayTooltip`, `formatIMEActionLog`,
    `formatFocusLog`, `formatKeyWithMods`, `buildKeyLParam`).
- **`ui_text.go`** — every string the GUI shows (tray menu, settings and
  log windows, balloons, error boxes) as one `uiText` per language,
  `uiTextEN` / `uiTextJA`. `uiTextFor` picks English when Windows' display
  language (`GetUserDefaultUILanguage`, read once in `main` into `ui`) is
  English, and Japanese otherwise — Japanese is the default, since the
  tool is for typing Japanese. Errors the GUI can show are typed
  (`errSameKey`, `prefixConflictError`, ...) so `localizeError` can render
  them in either language; their `Error()` is the English text. Logs and
  command-line output stay English (they're for diagnosing). When adding
  a GUI string, add it to both catalogs (`TestUITextComplete` checks) and
  size its control for the longer of the two.
- **`sayuw-ime_test.go`** — tests for the above; this is what
  `task test` actually runs.
- **`smoke_windows_test.go`** — `task smoke`'s tests, which need a real
  Windows desktop: settings load, the settings window in both languages
  (the listed control IDs present, every label and combo box item fits its
  control, screenshots to `smoke-out/`), setting the window's controls to
  three non-default cases and reading them back plus through a JSON
  save/load (each field differs from its zero value and its default in
  some case, and the window starts on other settings, so neither a
  forgotten control nor ignoring the controls altogether can pass),
  GDI/USER objects not growing over open/close cycles, the
  hook callback's per-key cost, the log window, and hook installation.
  Windows are opened off-screen without activation (`offscreenWindows`)
  and captured with `PrintWindow(…, 0)`, since DWM never draws an
  off-screen window. Each test calls `runtime.LockOSThread` and avoids
  `t.Run`: windows belong to their creating thread, and a goroutine that
  moves to another thread deadlocks sending messages to its own windows.
- **`winres/`** — `go-winres` input: `winres.json` (icon group + version
  info, e.g. `ProductName: "Sayuw IME"`) and `icon-*.png` (one PNG per
  target resolution — go-winres decodes each via Go's standard `image`
  package, which is why these are plain PNGs rather than a pre-built
  `.ico`; feeding it a `.ico` directly fails with "image: unknown
  format"). `task winres` runs `go-winres make` to produce
  `rsrc_windows_amd64.syso`, which `go build` links in automatically. The
  `.syso` is gitignored like the `.exe`.
