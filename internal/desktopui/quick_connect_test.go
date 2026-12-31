package desktopui

import (
	"testing"

	"ssh-guard/internal/store"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
)

func TestQuickConnectFromPaletteWithoutBastion(t *testing.T) {
	app := newUnlockedTestApp(t)
	if err := terminal.Load(); err != nil {
		t.Fatal(err)
	}
	server := newTestSSHServer(t, "temporary")
	app.dialConnFn = server.dial
	view := ui.NewTester(app.View, 960, 640)
	app.openCommandPalette()
	view.Frame()
	view.Type("ops@[::1]:2022")
	view.Frame()
	view.Key(0, ui.KeyEnter)
	view.Frame()
	saveWorkspaceFrame(t, view, "quick-connect.png")
	if !app.quickJump.direct || app.quickJump.targetInput != "ops@[::1]:2022" || !app.quickJump.open {
		t.Fatal("quick connect did not accept pasted IPv6 address")
	}
	app.quickJump.authType = store.AuthPassword
	app.quickJump.tempPassword = "temporary"
	app.submitQuickJump()
	if app.quickJump.open || app.quickJump.tempPassword != "" || app.quickJump.targetInput != "" {
		t.Fatal("quick connect retained submitted input")
	}
	waitForDrawer(t, app, "temporary fingerprint", func() bool { return app.tofuPending != nil })
	app.runUI(app.confirmActiveTofu)
	waitForDrawer(t, app, "temporary session", func() bool { return app.activeSessionTab().status == "connected" })
	app.runUI(func() {
		pane := app.activeSessionTab()
		if !pane.ephemeral || pane.ephemeralTrust == nil || !pane.host.GuardEnabled || len(pane.host.JumpIDs) != 0 || pane.host.Address != "::1" || pane.host.Port != 2022 {
			t.Error("temporary host lost its endpoint, protection or trust scope")
		}
		if err := app.loadHosts(); err != nil || len(app.hosts) != 0 {
			t.Error("temporary session added inventory entries")
		}
		app.openSaveEphemeralHostModal(pane)
		if app.hostModal.address != "::1" || app.hostModal.password != "" || len(app.hostModal.jumpIDs) != 0 {
			t.Error("save-as-host did not isolate temporary credentials")
		}
		app.hostModal.authType = store.AuthAgent
		app.saveHostForm()
		snapshot := snapshotPane(pane.workspace.root, pane)
		if len(app.hosts) != 1 || snapshot == nil || snapshot.HostID != app.hosts[0].ID || !pane.ephemeral || pane.host.ID != 0 {
			t.Error("explicitly saved connection did not resolve to a workspace host")
		}
	})
}

func TestQuickConnectRejectsAmbiguousAddresses(t *testing.T) {
	for _, target := range []string{"user@host:bad", "user@host:0", "user@host:99999", "user@[::1", "user@abc:12:3", "user@host/path", "user:pass@host", "user@host\x00"} {
		if _, _, _, err := parseQuickJumpTarget(target); err == nil {
			t.Errorf("accepted %q", target)
		}
	}
}
