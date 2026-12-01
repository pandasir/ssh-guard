package desktopui

import (
	"context"
	"testing"

	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

func TestGuardRulesDialogValidatesAndClearsPatterns(t *testing.T) {
	app, err := NewApp(Options{DataDir: t.TempDir(), SkipLoadVT: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Shutdown()
	app.unlockPass, app.unlockConfirm = "guard-test-password", "guard-test-password"
	app.submitUnlock()
	app.openGuardRules()
	d := app.guardRules
	if d == nil {
		t.Fatal("rules dialog did not open")
	}
	screen := ui.NewTester(app.View, 1000, 700)
	screen.Frame()
	if !screen.HasText("命令守卫规则") {
		t.Fatal("rules dialog missing")
	}
	d.name, d.pattern = "test", "["
	app.saveGuardRule(d)
	if d.err == "" || len(d.rules) != 0 {
		t.Fatal("invalid rule was accepted")
	}
	d.pattern = "^danger"
	app.saveGuardRule(d)
	if len(d.rules) != 1 || d.pattern != "" {
		t.Fatal("valid rule was not saved or editor was not cleared")
	}
	if err := app.store.SetGuardBuiltinAction(context.Background(), app.vault, "power", "confirm"); err != nil {
		t.Fatal(err)
	}
	rules, err := app.store.ListGuardRules(context.Background(), app.vault)
	if err != nil || len(rules) != 1 || rules[0].Action != "block" {
		t.Fatalf("stored rules: %+v %v", rules, err)
	}
	d.pattern = "sensitive"
	app.LockVault("test")
	if app.guardRules != nil || d.pattern != "" {
		t.Fatal("lock retained rule editor state")
	}
}

func TestGuardRulesLimitAndActionValidation(t *testing.T) {
	app, err := NewApp(Options{DataDir: t.TempDir(), SkipLoadVT: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Shutdown()
	app.unlockPass, app.unlockConfirm = "guard-test-password", "guard-test-password"
	app.submitUnlock()
	if err := app.store.SaveGuardRule(context.Background(), app.vault, store.GuardRule{Name: "bad", Action: "unknown", Pattern: "x"}); err == nil {
		t.Fatal("invalid action accepted")
	}
}
