package desktopui

import (
	"testing"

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
	if !t2.HasText("Select a host or open a local terminal") || !t2.HasText("+ Host") {
		t.Fatalf("expected English workspace/sidebar, got %v", t2.Texts())
	}
	override.openTerminalPrefsModal()
	t2.Frame()
	if !t2.HasText("Terminal Preferences") || !t2.HasText("Interface Language") {
		t.Fatalf("expected English terminal prefs modal, got %v", t2.Texts())
	}
}
