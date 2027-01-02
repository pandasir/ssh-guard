package desktopui

import (
	"os"
	"path/filepath"
	"testing"

	"ssh-guard/internal/store"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
)

func TestTerminalPreferences(t *testing.T) {
	dir := t.TempDir()
	// Legacy JSON with only v1.3.2 fields should load cleanly with new defaults.
	legacy := `{"term_font_size":16,"sidebar_hidden":true}`
	if err := os.WriteFile(filepath.Join(dir, "ui_prefs.json"), []byte(legacy), 0o600); err != nil {
		t.Fatalf("write legacy prefs: %v", err)
	}
	app, err := NewApp(Options{DataDir: dir, SkipLoadVT: true})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	defer app.Shutdown()
	app.loadUIPrefs()

	if app.terminalFontSize() != 16 || !app.sidebarHidden {
		t.Fatalf("legacy fields not restored: font=%v sidebarHidden=%v", app.terminalFontSize(), app.sidebarHidden)
	}
	if app.termPrefs.CopyOnSelect || app.termPrefs.RightClick != "menu" || app.termPrefs.ColorScheme != "default" ||
		app.termPrefs.CursorStyle != "block" || app.termPrefs.ScrollbackKB != 256 || !app.termPrefs.NotifyLongCmd ||
		app.termPrefs.LineHeight != 1.0 || app.termPrefs.MinimumContrast != 1.0 || app.termPrefs.FontThicken || !app.termPrefs.FontLigatures {
		t.Fatalf("unexpected defaults from legacy JSON: %+v", app.termPrefs)
	}
	if app.terminalMinimumContrast() != 0 {
		t.Fatalf("expected 0 minimum contrast when off, got %v", app.terminalMinimumContrast())
	}

	// Out-of-range values clamp safely and persist round-trip.
	app.termPrefs = normalizeTerminalPreferences(terminalPreferences{
		CopyOnSelect:    true,
		RightClick:      "copy_or_paste",
		ColorScheme:     "catppuccin-mocha",
		FontFamily:      "JetBrains Mono",
		LineHeight:      1.9, // clamps to 1.5
		MinimumContrast: 4.5,
		FontThicken:     true,
		FontLigatures:   false,
		CursorStyle:     "bar",
		ScrollbackKB:    1024,
		NotifyLongCmd:   false,
	})
	if app.termPrefs.LineHeight != 1.5 {
		t.Fatalf("expected clamped line height 1.5, got %v", app.termPrefs.LineHeight)
	}
	if bad := normalizeTerminalPreferences(terminalPreferences{MinimumContrast: 9.9}); bad.MinimumContrast != 1.0 {
		t.Fatalf("expected invalid minimum contrast to normalize to 1.0, got %v", bad.MinimumContrast)
	}
	app.saveUIPrefs()

	app2, err := NewApp(Options{DataDir: dir, SkipLoadVT: true})
	if err != nil {
		t.Fatalf("NewApp 2: %v", err)
	}
	defer app2.Shutdown()
	app2.loadUIPrefs()

	if !app2.termPrefs.CopyOnSelect || app2.termPrefs.RightClick != "copy_or_paste" ||
		app2.termPrefs.ColorScheme != "catppuccin-mocha" || app2.termPrefs.FontFamily != "JetBrains Mono" ||
		app2.termPrefs.LineHeight != 1.5 || app2.termPrefs.MinimumContrast != 4.5 || !app2.termPrefs.FontThicken ||
		app2.termPrefs.FontLigatures || app2.termPrefs.CursorStyle != "bar" ||
		app2.termPrefs.ScrollbackKB != 1024 || app2.termPrefs.NotifyLongCmd {
		t.Fatalf("round-trip mismatch: %+v", app2.termPrefs)
	}
	if app2.terminalMinimumContrast() != 4.5 {
		t.Fatalf("expected terminalMinimumContrast 4.5, got %v", app2.terminalMinimumContrast())
	}
	if got := app2.effectiveScrollbackBytes(); got != 1024*1024 {
		t.Fatalf("expected effectiveScrollbackBytes 1MiB, got %d", got)
	}
	if app2.terminalCopyOnSelect() != terminal.CopyOnSelectClipboard {
		t.Fatalf("expected CopyOnSelectClipboard")
	}
	if app2.terminalRightClickAction() != terminal.RightClickCopyOrPaste {
		t.Fatalf("expected RightClickCopyOrPaste")
	}
	if app2.terminalCursorStyle() != terminal.CursorBar {
		t.Fatalf("expected CursorBar")
	}
	font := app2.terminalFont()
	if font.Family != "JetBrains Mono" || font.Size != 16 || font.LineHeight != 1.5 || !font.Thicken ||
		len(font.Features) != 2 || font.Features[0] != "-calt" || font.Features[1] != "-liga" {
		t.Fatalf("unexpected terminalFont: %+v", font)
	}
}

func TestTerminalThemePresets(t *testing.T) {
	for _, opt := range terminalColorSchemes {
		th := resolveTerminalTheme(opt.id)
		if th == nil {
			t.Fatalf("preset %q resolved to nil theme", opt.id)
		}
		if opt.ghosttyName != "" {
			if preset, err := terminal.GhosttyTheme(opt.ghosttyName); err != nil {
				t.Fatalf("GhosttyTheme(%q) failed: %v", opt.ghosttyName, err)
			} else if *th != *preset {
				t.Fatalf("modified named theme %q", opt.id)
			}
		}
	}
	if *resolveTerminalTheme("light") != *terminal.LightTheme() {
		t.Fatal("light theme was altered")
	}
	want := *terminal.DarkTheme()
	want.Background = ui.Hex("#101319")
	for _, preset := range []string{"default", "", "nonexistent-scheme"} {
		if *resolveTerminalTheme(preset) != want {
			t.Fatalf("expected graphite background and original ANSI palette for %q", preset)
		}
	}
}

func TestTerminalAppearancePreferences(t *testing.T) {
	app := newWorkspaceTestApp(t)
	if err := terminal.Load(); err != nil {
		t.Fatal(err)
	}
	pane, err := app.newSSHPane(store.Host{Name: "prod-api-01"})
	if err != nil {
		t.Fatal(err)
	}
	app.addWorkspaceTab(pane)
	view := ui.NewTester(app.View, 1280, 820)
	pane.term.Feed([]byte("deploy $ pwd\r\n/srv/api\r\ndeploy $ "))
	for _, change := range []struct {
		from, to string
		light    bool
		scheme   string
	}{
		{"深色", "浅色", true, "default"},
		{"跟随界面（默认）", "Tokyo Night", true, "tokyo-night"},
		{"浅色", "深色", false, "tokyo-night"},
		{"Tokyo Night", "跟随界面（默认）", false, "default"},
	} {
		clickNavigation(t, view, "更多")
		if err := view.ChooseMenuItem("终端偏好设置…"); err != nil {
			t.Fatal(err)
		}
		if app.lightAppearance() && app.termPrefs.ColorScheme == "default" {
			saveWorkspaceFrame(t, view, "preferences-light.png")
		}
		clickNavigation(t, view, change.from)
		clickNavigation(t, view, change.to)
		clickNavigation(t, view, "保存")
		view.Frame()
		reloaded := &App{dataDir: app.dataDir}
		reloaded.loadUIPrefs()
		want := resolveTerminalTheme(change.scheme)
		if change.light && change.scheme == "default" {
			want = terminal.LightTheme()
		}
		for _, state := range []*App{app, reloaded} {
			if state.lightAppearance() != change.light || state.termPrefs.ColorScheme != change.scheme || *state.terminalTheme() != *want {
				t.Fatalf("after saving %q: light=%v, scheme=%q", change.to, state.lightAppearance(), state.termPrefs.ColorScheme)
			}
		}
		bounds, ok := view.Find("Terminal")
		if !ok || app.termPrefsModal != nil {
			t.Fatal("saving preferences did not return to the active terminal")
		}
		pixel := view.Image().RGBAAt(int(bounds.X+bounds.W/2), int(bounds.Y+bounds.H/2))
		if got := ui.RGB(pixel.R, pixel.G, pixel.B); got != want.Background {
			t.Fatalf("active terminal after %q: background %v, want %v", change.to, got, want.Background)
		}
	}
}

func TestTerminalPrefsModal(t *testing.T) {
	app := newUnlockedTestApp(t)
	defer app.Shutdown()

	app.openTerminalPrefsModal()
	if app.termPrefsModal == nil || !app.hasOtherBlockingModal(nil) {
		t.Fatalf("expected terminal prefs modal open and blocking")
	}

	tester := ui.NewTester(app.View, 1180, 760)
	tester.Frame()

	// Invalid line height should surface error and keep modal open.
	app.termPrefsModal.lineHeight = "2.5"
	app.saveTerminalPrefsModal(app.termPrefsModal)
	if app.termPrefsModal == nil || app.termPrefsModal.err == "" {
		t.Fatalf("expected validation error for out-of-range line height")
	}

	// Valid save updates preferences, persists, and closes modal.
	app.termPrefsModal.lineHeight = "1.2"
	app.termPrefsModal.colorScheme = "solarized-dark"
	app.termPrefsModal.minimumContrast = 3.0
	app.termPrefsModal.fontThicken = true
	app.termPrefsModal.fontLigatures = false
	app.termPrefsModal.scrollbackKB = 2048
	app.termPrefsModal.copyOnSelect = true
	app.saveTerminalPrefsModal(app.termPrefsModal)
	if app.termPrefsModal != nil {
		t.Fatalf("expected modal closed after valid save")
	}
	if app.termPrefs.ColorScheme != "solarized-dark" || app.termPrefs.ScrollbackKB != 2048 || !app.termPrefs.CopyOnSelect ||
		app.termPrefs.MinimumContrast != 3.0 || !app.termPrefs.FontThicken || app.termPrefs.FontLigatures {
		t.Fatalf("expected saved prefs, got %+v", app.termPrefs)
	}

	// Vault lock dismisses modal if reopened.
	app.openTerminalPrefsModal()
	app.LockVault("test")
	if app.termPrefsModal != nil {
		t.Fatalf("expected terminal prefs modal cleared on vault lock")
	}
}

func TestTabConnResizePixels(t *testing.T) {
	tc := newTabConn(nil)
	defer tc.Close()

	if err := tc.ResizePixels(132, 43, 18, 36); err != nil {
		t.Fatalf("ResizePixels: %v", err)
	}
	cols, rows, cellW, cellH := tc.PixelSize()
	if cols != 132 || rows != 43 || cellW != 18 || cellH != 36 {
		t.Fatalf("unexpected PixelSize: %d %d %d %d", cols, rows, cellW, cellH)
	}
	// Plain Resize preserves previously recorded cell pixel dimensions.
	if err := tc.Resize(100, 30); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	cols, rows, cellW, cellH = tc.PixelSize()
	if cols != 100 || rows != 30 || cellW != 18 || cellH != 36 {
		t.Fatalf("expected preserved cell pixels after Resize, got %d %d %d %d", cols, rows, cellW, cellH)
	}
	// Verify TabConn satisfies mygo's optional pixel-resize interface.
	type pixelResizer interface {
		ResizePixels(cols, rows, cellWidth, cellHeight int) error
	}
	var _ pixelResizer = tc
}

func TestTerminalSchemeAndFullScreenPadding(t *testing.T) {
	if err := terminal.Load(); err != nil {
		t.Fatal(err)
	}
	for _, scheme := range []string{"default", "light", "high-contrast"} {
		t.Run(scheme, func(t *testing.T) {
			th := resolveTerminalTheme(scheme)
			term, err := terminal.New(terminal.Options{
				Conn: newBlockedReplayConn(), Theme: th, DarkTheme: th, NoBlink: true,
				PaddingColor: terminal.PaddingExtend, Padding: terminal.Padding{X: 8, Y: 8},
			})
			if err != nil {
				t.Fatal(err)
			}
			defer term.Close()
			view := ui.NewTester(func(c *ui.Context) { terminal.View(c, term).Fill() }, 400, 240)
			checkEdge := func(want ui.Color) {
				t.Helper()
				view.Frame()
				c := view.Image().RGBAAt(2, 40)
				if got := ui.RGB(c.R, c.G, c.B); got != want {
					t.Fatalf("edge background %v, want %v", got, want)
				}
			}
			checkEdge(th.Background)
			term.Feed([]byte("\x1b[?1049h\x1b[48;2;25;45;65m\x1b[2J"))
			checkEdge(ui.RGB(25, 45, 65))
			term.Feed([]byte("\x1b[0m\x1b[?1049l"))
			checkEdge(th.Background)
		})
	}
}
