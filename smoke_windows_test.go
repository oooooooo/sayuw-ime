//go:build windows

// Smoke tests that need a real Windows desktop: `task smoke` builds this
// package's tests for Windows and runs them from WSL. They only read the
// user's registry, open the settings and log windows off-screen (see
// offscreenWindows), install the hooks for a moment, and save screenshots
// to $SMOKE_OUT.
//
// Every test locks its goroutine to one OS thread first: windows belong to
// the thread that created them, and a goroutine that migrates to another
// thread would deadlock sending messages to its own windows.

package main

import (
	"context"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

const (
	gwChild       = 5
	gwHwndNext    = 2
	smCXMenuCheck = 71
	pmRemove      = 1
	smCXVScroll   = 2
	cbGetCount    = 0x0146
	cbGetLBText   = 0x0148
	cbGetLBTextLn = 0x0149
	grGDIObjects  = 0
	grUserObjects = 1
)

var (
	procGetWindow              = user32.NewProc("GetWindow")
	procGetClientRect          = user32.NewProc("GetClientRect")
	procGetWindowRect          = user32.NewProc("GetWindowRect")
	procPeekMessageW           = user32.NewProc("PeekMessageW")
	procPrintWindow            = user32.NewProc("PrintWindow")
	procGetWindowLongPtrW      = user32.NewProc("GetWindowLongPtrW")
	procGetTextExtentPoint32W  = gdi32.NewProc("GetTextExtentPoint32W")
	procSelectObject           = gdi32.NewProc("SelectObject")
	procCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	procGetDIBits              = gdi32.NewProc("GetDIBits")
	procDeleteObject           = gdi32.NewProc("DeleteObject")
	procDeleteDC               = gdi32.NewProc("DeleteDC")
	procGetGuiResources        = user32.NewProc("GetGuiResources")
)

func TestSmokeSettingsLoad(t *testing.T) {
	s := loadSettings()
	if err := s.Bindings.validate(); err != nil {
		t.Errorf("loaded bindings are invalid: %v", err)
	}

	t.Logf("settings: %s", marshalSettings(s))
	t.Logf("login startup registered: %v", isStartupRegistered())
}

// TestSmokeSettingsWindow opens the settings window in each language,
// checks that every label fits its control, and saves a screenshot.
func TestSmokeSettingsWindow(t *testing.T) {
	smokeSetup(t)
	// Not subtests: t.Run starts a new goroutine, which smokeSetup's
	// thread lock wouldn't cover.
	for _, lang := range []struct {
		name string
		text uiText
	}{{"ja", uiTextJA}, {"en", uiTextEN}} {
		ui = lang.text

		if err := createSettingsWindow(); err != nil {
			t.Fatal(err)
		}

		pumpPending()

		ids := []int{
			idPrefixCtrl, idPrefixNone, idOffKey, idOnKey, idAutoOff,
			idTerminals, idShowKeys, idAddressBars, idStartup, idOK, idCancel, idUninstall,
		}
		for _, id := range ids {
			if dlgItem(settingsWindow, id) == 0 {
				t.Errorf("%s: control %d is missing", lang.name, id)
			}
		}

		checkLabelsFit(t, lang.name, settingsWindow)
		saveScreenshot(t, settingsWindow, "settings-"+lang.name+".png")
		procDestroyWindow.Call(settingsWindow)
		pumpPending()
	}
}

// TestSmokeSettingsWindowRoundTrip opens the window on the default
// settings, then sets its controls to other settings the way a user would
// and reads them back the way OK does, in both languages, and through a
// save/load of the JSON. Setting the controls (rather than starting the
// window on the expected settings) means a settingsFromWindow that didn't
// read the controls at all couldn't pass. It saves nothing to the registry.
func TestSmokeSettingsWindowRoundTrip(t *testing.T) {
	smokeSetup(t)
	// Each field differs from its zero value in some case and from its
	// default in another, and every modifier radio is used.
	cases := []settings{{
		Bindings: bindings{Prefix: prefixNone, OffKey: vkLMenu, OnKey: vkRControl},
		AutoOff:  false,
		Rules: autoOffRules{
			Terminals:   []string{},
			AddressBars: []addressBarRule{{"msedge.exe", "アドレスと検索バー"}, {"x.exe", `a: b "c" \ d`}},
		},
	}, {
		Bindings: bindings{Prefix: prefixShift, OffKey: vkRWin, OnKey: vkLWin},
		AutoOff:  true,
		Rules: autoOffRules{
			Terminals:   []string{"mintty.exe", "WindowsTerminal.exe"},
			AddressBars: []addressBarRule{},
		},
	}, {
		Bindings: bindings{Prefix: prefixAlt, OffKey: vkRControl, OnKey: vkLWin},
		AutoOff:  true,
		Rules:    defaultAutoOffRules(),
	}}

	for _, text := range []uiText{uiTextJA, uiTextEN} {
		ui = text

		applySettings(defaultSettings())

		if err := createSettingsWindow(); err != nil {
			t.Fatal(err)
		}

		pumpPending()

		for i, want := range cases {
			setControls(settingsWindow, want)

			got, err := settingsFromWindow(settingsWindow)
			if err != nil {
				t.Errorf("case %d (%s): settingsFromWindow: %v", i, text.MenuExit, err)

				continue
			}

			if !reflect.DeepEqual(got, want) {
				t.Errorf("case %d (%s): read back %+v, want %+v", i, text.MenuExit, got, want)
			}

			if loaded, err := unmarshalSettings(marshalSettings(got)); err != nil || !reflect.DeepEqual(loaded, want) {
				t.Errorf("case %d (%s): after save/load %+v (%v), want %+v", i, text.MenuExit, loaded, err, want)
			}
		}

		procDestroyWindow.Call(settingsWindow)
		pumpPending()
	}
}

// setControls puts s into the settings window's controls the way a user
// would leave them, independently of addSettingsControls.
func setControls(hwnd uintptr, s settings) {
	for _, r := range prefixRadios {
		setChecked(hwnd, r.id, r.prefix == s.Bindings.Prefix)
	}

	for id, vk := range map[int]uint32{idOffKey: s.Bindings.OffKey, idOnKey: s.Bindings.OnKey} {
		for i, k := range hotkeyKeys {
			if k.VK == vk {
				procSendMessageW.Call(dlgItem(hwnd, id), cbSetCurSel, uintptr(i), 0)
			}
		}
	}

	setChecked(hwnd, idAutoOff, s.AutoOff)
	setText(hwnd, idTerminals, strings.Join(s.Rules.Terminals, "\r\n"))

	lines := make([]string, len(s.Rules.AddressBars))
	for i, r := range s.Rules.AddressBars {
		lines[i] = r.Exe + ": " + r.Name
	}

	setText(hwnd, idAddressBars, strings.Join(lines, "\r\n"))
}

// TestSmokeNoGUILeaks opens and closes the settings and log windows many
// times; the process's GDI/USER object counts must not keep growing.
func TestSmokeNoGUILeaks(t *testing.T) {
	smokeSetup(t)

	cycle := func() {
		if err := createSettingsWindow(); err != nil {
			t.Fatal(err)
		}

		procDestroyWindow.Call(settingsWindow)

		if err := openLogWindow(); err != nil {
			t.Fatal(err)
		}

		procDestroyWindow.Call(logWindow)
		pumpPending()
	}
	cycle() // first use allocates the cached font, classes, etc.

	gdi0, user0 := guiResources()

	for range 30 {
		cycle()
	}

	gdi, user := guiResources()
	t.Logf("GDI objects %d -> %d, USER objects %d -> %d over 30 open/close cycles", gdi0, gdi, user0, user)

	if gdi > gdi0+5 || user > user0+5 {
		t.Errorf("GUI objects grew: GDI %d -> %d, USER %d -> %d", gdi0, gdi, user0, user)
	}
}

// TestSmokeHookLatency measures the keyboard hook's own work per keystroke,
// which every keystroke in the session waits for.
func TestSmokeHookLatency(t *testing.T) {
	smokeSetup(t)

	kb := kbdllhookstruct{VkCode: 0x41, ScanCode: 0x1E}

	const n = 20000

	start := time.Now()

	for range n {
		keyboardHookProc(0, wmKeyDown, uintptr(unsafe.Pointer(&kb)))
		keyboardHookProc(0, wmKeyUp, uintptr(unsafe.Pointer(&kb)))
	}

	perKey := time.Since(start) / (2 * n)
	t.Logf("hook callback: %v per key event", perKey)
	// Windows' LowLevelHooksTimeout is up to 1s; anything near a
	// millisecond would already be a noticeable regression.
	if perKey > time.Millisecond {
		t.Errorf("hook callback takes %v per key event", perKey)
	}
}

func guiResources() (uintptr, uintptr) {
	self, _, _ := procGetCurrentProcess.Call()
	gdi, _, _ := procGetGuiResources.Call(self, grGDIObjects)
	user, _, _ := procGetGuiResources.Call(self, grUserObjects)

	return gdi, user
}

func TestSmokeLogWindow(t *testing.T) {
	smokeSetup(t)

	ui = uiTextJA

	if err := openLogWindow(); err != nil {
		t.Fatal(err)
	}

	defer func() {
		if logWindow != 0 {
			procDestroyWindow.Call(logWindow)
		}
	}()

	logLine("smoke test line")
	pumpPending()

	if got := windowText(logEdit); !strings.Contains(got, "smoke test line") {
		t.Errorf("log window text = %q, want it to contain the logged line", got)
	}

	saveScreenshot(t, logWindow, "log.png")
}

// TestSmokeSettingsShowKeys clicks the settings window's "Show pressed
// keys..." button twice: the first click opens the log window, and the
// second leaves it open instead of toggling it closed like the tray menu.
func TestSmokeSettingsShowKeys(t *testing.T) {
	smokeSetup(t)

	ui = uiTextJA

	if err := createSettingsWindow(); err != nil {
		t.Fatal(err)
	}

	defer func() {
		procDestroyWindow.Call(settingsWindow)

		if logWindow != 0 {
			procDestroyWindow.Call(logWindow)
		}

		pumpPending()
	}()

	pumpPending()

	button := dlgItem(settingsWindow, idShowKeys)
	if button == 0 {
		t.Fatal("the show keys button is missing")
	}

	for i := range 2 {
		procSendMessageW.Call(settingsWindow, wmCommand, idShowKeys, button)
		pumpPending()

		if logWindow == 0 || !logging() {
			t.Fatalf("click %d: log window open %v, logging %v; want both", i+1, logWindow != 0, logging())
		}
	}

	if got := windowText(logEdit); !strings.Contains(got, "logging pressed keys") {
		t.Errorf("log window text = %q, want the opening line", got)
	}
}

// TestSmokeDeleteRegistryTree deletes a throwaway key with a value and a
// subkey the way uninstalling deletes HKCU\Software\sayuw-ime, and checks
// that the key itself is gone, not just its contents.
func TestSmokeDeleteRegistryTree(t *testing.T) {
	const key = `Software\sayuw-ime-smoke-test`

	if err := regSetString(key+`\sub`, "v", "x"); err != nil {
		t.Fatal(err)
	}

	if err := regSetString(key, "v", "x"); err != nil {
		t.Fatal(err)
	}

	if err := deleteRegistryTree(key); err != nil {
		t.Fatal(err)
	}

	if _, ok := regGetString(key, "v"); ok {
		t.Errorf("%s still has its value", key)
	}

	if missing, err := registryKeyMissing(key); err != nil || !missing {
		t.Errorf("%s still exists (%v)", key, err)
	}

	if err := deleteRegistryTree(key); err != nil {
		t.Errorf("deleting the missing key again: %v", err)
	}
}

// TestSmokeUninstallCleanup runs the cleanup uninstalling starts, on a
// throwaway folder and a process that has already exited, and waits for
// the folder to go.
func TestSmokeUninstallCleanup(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sayuw-ime 'x'")
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "sub", "f.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	exited := exec.CommandContext(context.Background(), "cmd.exe", "/c", "exit")
	if err := exited.Run(); err != nil {
		t.Fatal(err)
	}

	if err := startUninstallCleanup(exited.Process.Pid, dir); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(dir); os.IsNotExist(err) {
			return
		}

		time.Sleep(200 * time.Millisecond)
	}

	t.Errorf("%s still exists 30s after the cleanup started", dir)
}

// TestSmokeRegisterStartupOnFirstRun runs the first-run check against a
// throwaway key in place of HKCU\Software\sayuw-ime, with a stand-in for
// registerStartup so the real Run entry is left alone.
func TestSmokeRegisterStartupOnFirstRun(t *testing.T) {
	const key = `Software\sayuw-ime-smoke-first-run`

	if err := deleteRegistryTree(key); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = deleteRegistryTree(key) })

	installed := filepath.Join(os.Getenv("LOCALAPPDATA"), "sayuw-ime", "sayuw-ime.exe")
	elsewhere := filepath.Join(t.TempDir(), "sayuw-ime.exe")

	calls := 0
	register := func() error {
		calls++

		return nil
	}

	for _, step := range []struct {
		name, exePath string
		wantCalls     int
	}{
		// A build run from elsewhere neither registers nor uses up the
		// first run.
		{"elsewhere", elsewhere, 0},
		{"first run", installed, 1},
		{"second run", installed, 1},
	} {
		if err := registerStartupOnFirstRun(key, step.exePath, register); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}

		if calls != step.wantCalls {
			t.Errorf("%s: registered %d times in all, want %d", step.name, calls, step.wantCalls)
		}
	}

	if v, ok := regGetString(key, firstRunValueName); !ok || v != version {
		t.Errorf("%s = %q, %v; want %q", firstRunValueName, v, ok, version)
	}
}

// TestSmokeTrayLeftClickOpensSettings clicks the tray icon with the left
// button, the way the shell reports it, and expects the settings window.
// A second click (as in a double-click) must leave it open.
// TestSmokeRegisterStartupOnFirstRunUnreadableKey checks that a settings
// key whose state can't be read counts as unknown, not as missing:
// registering then could undo a user's choice to turn startup off. A key
// name longer than the registry allows stands in for one that can't be
// opened, e.g. for lack of access.
func TestSmokeRegisterStartupOnFirstRunUnreadableKey(t *testing.T) {
	key := `Software\` + strings.Repeat("x", 300)
	installed := filepath.Join(os.Getenv("LOCALAPPDATA"), "sayuw-ime", "sayuw-ime.exe")

	registered := false

	err := registerStartupOnFirstRun(key, installed, func() error {
		registered = true

		return nil
	})

	if registered {
		t.Error("registered login startup although the settings key couldn't be read")
	}

	if err == nil {
		t.Error("registerStartupOnFirstRun returned no error for an unreadable key")
	}
}

func TestSmokeTrayLeftClickOpensSettings(t *testing.T) {
	smokeSetup(t)

	defer func() {
		if settingsWindow != 0 {
			procDestroyWindow.Call(settingsWindow)
		}

		pumpPending()
	}()

	for i := range 2 {
		trayWndProc(0, wmTrayCallback, 0, wmLButtonUp)
		pumpPending()

		if settingsWindow == 0 {
			t.Fatalf("click %d: the settings window isn't open", i+1)
		}
	}
}

func TestSmokeHooksInstall(t *testing.T) {
	smokeSetup(t)

	if err := startHookThread(trayInstance); err != nil {
		t.Fatal(err)
	}
}

func smokeSetup(t *testing.T) {
	t.Helper()
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)

	offscreenWindows = true

	if trayInstance == 0 {
		trayInstance, _, _ = procGetModuleHandleW.Call(0)
	}

	applySettings(defaultSettings())
}

// pumpPending dispatches queued messages so freshly created controls
// paint before they're measured or captured.
func pumpPending() {
	var m msg
	for range 200 {
		if ret, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, pmRemove); ret == 0 {
			return
		}

		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// checkLabelsFit fails for any static text, button, check box, radio
// button or combo box item whose text is wider than its control, i.e.
// would be clipped — the layout bug that showed up whenever a label
// changed in either language.
func checkLabelsFit(t *testing.T, lang string, parent uintptr) {
	t.Helper()

	check, _, _ := procGetSystemMetrics.Call(smCXMenuCheck)
	for ctl, _, _ := procGetWindow.Call(parent, gwChild); ctl != 0; ctl, _, _ = procGetWindow.Call(ctl, gwHwndNext) {
		class := windowClassName(ctl)
		if class == "ComboBox" {
			checkComboItemsFit(t, lang, ctl)

			continue
		}

		text := windowText(ctl)
		if text == "" || (class != "Static" && class != "Button") {
			continue
		}

		var r rect
		procGetClientRect.Call(ctl, uintptr(unsafe.Pointer(&r)))
		available := int(r.Right - r.Left)

		style, _, _ := procGetWindowLongPtrW.Call(ctl, ^uintptr(15)) // GWL_STYLE (-16)
		switch style & 0x0F {
		case bsAutoCheck, bsAutoRadio:
			available -= int(check) + dpiScale(6)
		case bsGroupBox:
			available -= dpiScale(16)
		}

		for line := range strings.SplitSeq(text, "\n") {
			if w := textWidth(ctl, line); w > available {
				t.Errorf("%s: %s %q is %dpx wide but only %dpx fit", lang, class, line, w, available)
			}
		}
	}
}

func checkComboItemsFit(t *testing.T, lang string, combo uintptr) {
	t.Helper()

	var r rect
	procGetClientRect.Call(combo, uintptr(unsafe.Pointer(&r)))
	arrow, _, _ := procGetSystemMetrics.Call(smCXVScroll)
	available := int(r.Right-r.Left) - int(arrow) - dpiScale(6)

	n, _, _ := procSendMessageW.Call(combo, cbGetCount, 0, 0)
	for i := range n {
		size, _, _ := procSendMessageW.Call(combo, cbGetLBTextLn, i, 0)
		buf := make([]uint16, size+1)
		procSendMessageW.Call(combo, cbGetLBText, i, uintptr(unsafe.Pointer(&buf[0])))

		item := syscall.UTF16ToString(buf)
		if w := textWidth(combo, item); w > available {
			t.Errorf("%s: combo item %q is %dpx wide but only %dpx fit", lang, item, w, available)
		}
	}
}

func textWidth(ctl uintptr, s string) int {
	dc, _, _ := procGetDC.Call(ctl)
	defer procReleaseDC.Call(ctl, dc)

	old, _, _ := procSelectObject.Call(dc, settingsFont)
	defer procSelectObject.Call(dc, old)

	u, _ := syscall.UTF16FromString(s)

	var size struct{ CX, CY int32 }
	procGetTextExtentPoint32W.Call(dc, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&size)))

	return int(size.CX)
}

func windowText(hwnd uintptr) string {
	n, _, _ := procGetWindowTextLengthW.Call(hwnd)
	buf := make([]uint16, n+1)
	procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))

	return syscall.UTF16ToString(buf)
}

// saveScreenshot writes hwnd's rendering as a PNG to $SMOKE_OUT, for a
// person (or an AI) to look at; it's skipped when SMOKE_OUT is unset.
func saveScreenshot(t *testing.T, hwnd uintptr, name string) {
	t.Helper()

	dir := os.Getenv("SMOKE_OUT")
	if dir == "" {
		return
	}

	var r rect
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	w, h := int(r.Right-r.Left), int(r.Bottom-r.Top)

	screen, _, _ := procGetDC.Call(0)
	defer procReleaseDC.Call(0, screen)

	mem, _, _ := procCreateCompatibleDC.Call(screen)
	defer procDeleteDC.Call(mem)

	bmp, _, _ := procCreateCompatibleBitmap.Call(screen, uintptr(w), uintptr(h))
	defer procDeleteObject.Call(bmp)

	old, _, _ := procSelectObject.Call(mem, bmp)
	// Flag 0 makes the window paint itself into mem (WM_PRINT). The DWM
	// copy PW_RENDERFULLCONTENT would read is never drawn for an
	// off-screen window, so it comes out black.
	procPrintWindow.Call(hwnd, mem, 0)
	procSelectObject.Call(mem, old)

	// BITMAPINFOHEADER; a negative height asks for top-down rows.
	hdr := struct {
		Size                   uint32
		Width, Height          int32
		Planes, BitCount       uint16
		Compression, SizeImage uint32
		XPels, YPels           int32
		ClrUsed, ClrImportant  uint32
	}{Size: 40, Width: int32(w), Height: -int32(h), Planes: 1, BitCount: 32}
	pix := make([]byte, w*h*4)
	procGetDIBits.Call(mem, bmp, 0, uintptr(h), uintptr(unsafe.Pointer(&pix[0])), uintptr(unsafe.Pointer(&hdr)), 0)

	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = pix[i+2], pix[i+1], pix[i], 0xFF // BGRA -> RGBA
	}

	f, err := os.Create(filepath.Join(dir, name)) //nolint:gosec // G304: SMOKE_OUT is set by task smoke
	if err != nil {
		t.Errorf("save screenshot: %v", err)

		return
	}

	if err := png.Encode(f, img); err != nil {
		t.Errorf("save screenshot: %v", err)
	}

	if err := f.Close(); err != nil {
		t.Errorf("save screenshot: %v", err)
	}
}
