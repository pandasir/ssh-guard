package desktopui

import (
	"testing"

	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

func TestCommandPaletteSearchExecuteAndGuards(t *testing.T) {
	app := newUnlockedTestApp(t)

	// Add a host to test fuzzy host matching.
	app.openAddHostModal()
	app.hostModal.name = "prod-api-01"
	app.hostModal.address = "10.20.30.40"
	app.hostModal.port = "22"
	app.hostModal.username = "deploy"
	app.hostModal.authType = store.AuthPassword
	app.hostModal.password = "secret-pass"
	app.saveHostForm()
	if app.hostOpen {
		t.Fatalf("saveHostForm failed: %s", app.hostModal.errMsg)
	}

	// Security prompt blocks opening palette.
	app.tofuOpen = true
	app.openCommandPalette()
	if app.commandPalette != nil {
		t.Fatal("expected palette blocked while TOFU prompt is open")
	}
	app.tofuOpen = false

	// Toggle open.
	app.toggleCommandPalette()
	if app.commandPalette == nil || !app.commandPalette.open {
		t.Fatal("expected command palette open")
	}
	tester := ui.NewTester(app.View, 1280, 820)
	tester.Frame()
	if !tester.HasText("prod-api-01") {
		t.Fatalf("expected host in palette, got %v", tester.Texts())
	}

	// Bilingual fuzzy search matches both Chinese & English keywords.
	items := app.collectPaletteItems()
	zhMatches := filterPaletteItems(items, "侧边栏")
	if len(zhMatches) == 0 || zhMatches[0].id != "action:toggle_sidebar" {
		t.Fatalf("expected Chinese query '侧边栏' to match toggle_sidebar, got %+v", zhMatches)
	}
	enMatches := filterPaletteItems(items, "sidebar")
	if len(enMatches) == 0 || enMatches[0].id != "action:toggle_sidebar" {
		t.Fatalf("expected English query 'sidebar' to match toggle_sidebar, got %+v", enMatches)
	}
	ipMatches := filterPaletteItems(items, "10.20.30.40")
	if len(ipMatches) == 0 || ipMatches[0].title != "prod-api-01" {
		t.Fatalf("expected IP query to match prod-api-01, got %+v", ipMatches)
	}

	// Execute toggle_sidebar action.
	if app.sidebarHidden {
		t.Fatal("expected sidebar initially visible")
	}
	app.executePaletteItem(enMatches[0])
	if !app.sidebarHidden {
		t.Fatal("expected sidebar toggled hidden")
	}
	if app.commandPalette != nil {
		t.Fatal("expected palette closed after executing item")
	}

	// Execute switch_lang action.
	app.openCommandPalette()
	langMatches := filterPaletteItems(app.collectPaletteItems(), "english")
	if len(langMatches) == 0 {
		t.Fatal("expected switch_lang match")
	}
	app.executePaletteItem(langMatches[0])
	if app.language() != LangEn {
		t.Fatalf("expected language switched to English, got %q", app.language())
	}

	// LockVault clears open palette.
	app.openCommandPalette()
	if app.commandPalette == nil {
		t.Fatal("expected palette open")
	}
	app.LockVault("test")
	if app.commandPalette != nil {
		t.Fatal("expected palette cleared on LockVault")
	}
}
