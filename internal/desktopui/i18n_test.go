package desktopui

import (
	"testing"
	"time"

	"ssh-guard/internal/store"
	"ssh-guard/internal/termhighlight"

	"github.com/egoist/mygo/ui"
)

func TestI18nDefaultAndRuntimeSwitch(t *testing.T) {
	dataDir := t.TempDir()
	app, err := NewApp(Options{DataDir: dataDir, SkipLoadVT: true})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	defer app.Shutdown()

	if app.language() != LangZhCN {
		t.Fatalf("expected default language %q, got %q", LangZhCN, app.language())
	}

	tester := ui.NewTester(app.View, 1280, 820)
	tester.Frame()
	if !tester.HasText("初始化主密钥 (首次启动)") {
		t.Fatalf("expected Chinese setup title, got %v", tester.Texts())
	}

	// Build menu and switch to English at runtime.
	app.appMenu = app.buildAppMenu("darwin/arm64")
	app.syncAppMenu()
	app.setLanguage(LangEn)
	if app.language() != LangEn {
		t.Fatalf("expected %q after setLanguage, got %q", LangEn, app.language())
	}

	if item := app.appMenu.ItemByID(menuIDLangEn); item == nil {
		t.Fatal("missing English menu item")
	}
	if item := app.appMenu.ItemByID(menuIDCommandPalette); item == nil {
		t.Fatal("missing command palette menu item")
	}
	if item := app.appMenu.ItemByID(menuIDClearScreen); item == nil {
		t.Fatal("missing clear screen menu item")
	}

	tester.Frame()
	if !tester.HasText("Create Master Password") {
		t.Fatalf("expected English setup title after switch, got %v", tester.Texts())
	}

	// Verify persistence to ui_prefs.json.
	reloaded, err := NewApp(Options{DataDir: dataDir, SkipLoadVT: true})
	if err != nil {
		t.Fatalf("reload NewApp: %v", err)
	}
	defer reloaded.Shutdown()
	if reloaded.language() != LangEn {
		t.Fatalf("expected persisted language %q, got %q", LangEn, reloaded.language())
	}

	// Verify Options.Language override works.
	override, err := NewApp(Options{DataDir: dataDir, Language: LangZhCN, SkipLoadVT: true})
	if err != nil {
		t.Fatalf("override NewApp: %v", err)
	}
	defer override.Shutdown()
	if override.language() != LangZhCN {
		t.Fatalf("expected Options.Language override %q, got %q", LangZhCN, override.language())
	}

	// Verify English workspace, sidebar, and terminal preferences modal.
	override.setLanguage(LangEn)
	override.unlockPass = "master-pass-123"
	override.unlockConfirm = "master-pass-123"
	override.submitUnlock()
	if !override.unlocked {
		t.Fatalf("expected unlock success, err=%s", override.unlockErr)
	}
	t2 := ui.NewTester(override.View, 1280, 820)
	t2.Frame()
	if !t2.HasText("Add Host") || !t2.HasText("Import OpenSSH Config") || !t2.HasText("Hosts") || !t2.HasText("Sessions") {
		t.Fatalf("expected English workspace/sidebar, got %v", t2.Texts())
	}
	override.openTerminalPrefsModal()
	t2.Frame()
	if !t2.HasText("Terminal Preferences") || !t2.HasText("Interface Language") {
		t.Fatalf("expected English terminal prefs modal, got %v", t2.Texts())
	}
}

func TestLocalizedDesktopControls(t *testing.T) {
	for _, tc := range []struct{ lang, platform, label, shortcut string }{
		{LangZhCN, "darwin/arm64", "锁定", "⌘⇧L"},
		{LangEn, "windows/amd64", "Lock", "Ctrl+Shift+L"},
		{LangEn, "linux/arm64", "Lock", "Ctrl+Shift+L"},
	} {
		t.Run(tc.platform, func(t *testing.T) {
			app := &App{lang: tc.lang, platform: tc.platform}
			view := ui.NewTester(func(c *ui.Context) {
				c.SetTheme(newDesktopTheme(false))
				ui.Column(c).Fill().Center().Children(func() {
					label := app.tr("锁定", "Lock")
					tip := label + " (" + app.paletteShortcut("⌘⇧L", "Ctrl+Shift+L") + ")"
					iconToolButtonWithTip(c, iconLockSVG, label, tip, true)
				})
			}, 360, 180)
			view.Frame()
			button, ok := view.Find(tc.label)
			if !ok || button.W < 16 || button.H < 16 || view.HasText(tc.shortcut) {
				t.Fatalf("unexpected icon or visible shortcut: %+v %v", button, view.Texts())
			}
			view.Move(button.X+button.W/2, button.Y+button.H/2)
			view.Advance(700 * time.Millisecond)
			view.Frame()
			if !view.HasText(tc.label + " (" + tc.shortcut + ")") {
				t.Fatalf("missing localized tooltip: %v", view.Texts())
			}
		})
	}
}

func TestEnglishHostAndPreferencesAtMinimumWindow(t *testing.T) {
	app := newUnlockedTestApp(t)
	app.setLanguage(LangEn)
	view := ui.NewTester(app.View, 960, 640)
	app.openAddHostModal()
	app.saveHostForm()
	view.Frame()
	for _, name := range []string{"New SSH Host", "Name, host and username are required", "Connection & Auth", "Routing & Network", "Group & Notes", "Close"} {
		if !view.HasText(name) {
			t.Fatalf("missing %q in host editor: %v", name, view.Texts())
		}
	}
	app.hosts = []store.Host{{ID: 7, Name: "bastion"}}
	app.hostModal.activeTab = 1
	app.hostModal.jumpIDs = []int64{7}
	app.hostModal.forwardAgent = true
	view.Frame()
	for _, name := range []string{"Test Route", "Jump Hosts in Connection Order", "Warning: Agent Forwarding"} {
		if !view.HasText(name) {
			t.Fatalf("missing %q in route settings: %v", name, view.Texts())
		}
	}
	app.hostModal.activeTab = 2
	view.Frame()
	if !view.HasText("Use Global or Tag Setting") {
		t.Fatalf("missing localized inheritance option: %v", view.Texts())
	}
	app.closeHostModal()
	app.openTerminalPrefsModal()
	view.Frame()
	if save, ok := view.Find("Save"); !ok || save.Y+save.H > 640 {
		t.Fatalf("preferences save hidden in minimum window: %+v", save)
	}
	app.termPrefsModal.lineHeight = "bad"
	app.saveTerminalPrefsModal(app.termPrefsModal)
	view.Frame()
	if !view.HasText("Line height must be between 1.0 and 1.5.") {
		t.Fatalf("missing localized validation: %v", view.Texts())
	}
	for _, lang := range []string{LangZhCN, LangEn} {
		app.setLanguage(lang)
		for _, opt := range app.highlightOptions(true) {
			id := app.hostHighlightIDByLabel(opt)
			if got := app.hostHighlightLabel(id); got != opt {
				t.Fatalf("highlight option %q mapped to %q", opt, got)
			}
		}
	}
	if app.highlightSchemeIDByLabel("Network") != termhighlight.SchemeNetwork {
		t.Fatal("Network selection did not preserve its scheme identifier")
	}
}
