package desktopui

import (
	"io/fs"
	"testing"

	"ssh-guard/internal/sshproxy"

	"github.com/egoist/mygo/ui"
)

func TestEncryptedHistoryCompletionAndPrivacy(t *testing.T) {
	server := newTestSSHServer(t, "fixture")
	server.snippetPrompt = true
	app, pane := connectedFixture(t, server)
	live := pane.conn.liveSession()
	waitForDrawer(t, app, "shell prompt", func() bool { return live.SnippetReady() })
	view := ui.NewTester(app.View, 960, 640)
	view.Frame()
	if got := string(app.history.suggest("journalc", pane, live)); got != "journalctl -u " {
		t.Fatal("common command completion unavailable before first command", got)
	}
	pane.remoteFiles = &remoteFilePanel{live: live, list: sshproxy.RemoteDirectory{Path: "/var/log", Entries: []fs.FileInfo{
		fakeFileInfo{name: "api;edit"}, fakeFileInfo{name: "api-server.log"}, fakeFileInfo{name: "archive", mode: fs.ModeDir},
	}}}
	if got := string(app.history.suggest("cat /var/log/api", pane, live)); got != "cat /var/log/api-server.log" {
		t.Errorf("unsafe file suggestion: %s", got)
	}
	if got := string(app.history.suggest("cd /var/log/ar", pane, live)); got != "cd /var/log/archive/" {
		t.Errorf("missing directory completion: %s", got)
	}
	pane.remoteFiles = nil
	for _, line := range []string{" echo omitted", "echo API_KEY=secret", "docker compose logs"} {
		if _, err := live.Write([]byte(line + "\r")); err != nil {
			t.Fatal(err)
		}
		waitForDrawer(t, app, "return to prompt", func() bool { return live.SnippetReady() })
	}
	waitForDrawer(t, app, "history write", func() bool { return len(app.history.entries) > 0 })
	view.Frame()
	if len(app.history.entries) != 1 || string(app.history.entries[0].Command) != "docker compose logs" {
		t.Fatal("sensitive or missing commands in history")
	}
	view.Type("docker co")
	waitForDrawer(t, app, "typed prefix", func() bool { line, _, ok := live.CommandPrefix(); return ok && line == "docker co" })
	view.Frame()
	if app.history.suggestion == nil || !view.HasText("docker compose logs") {
		t.Fatalf("no suggestion: %v", view.Texts())
	}
	saveWorkspaceFrame(t, view, "completion.png")
	view.Key(0, ui.KeyRight)
	waitForDrawer(t, app, "accepted completion without Enter", func() bool { line, _, ok := live.CommandPrefix(); return ok && line == "docker compose logs" })
	app.runUI(app.openHistory)
	view.Frame()
	if !view.HasText("docker compose logs") {
		t.Fatalf("history dialog: %v", view.Texts())
	}
	saveWorkspaceFrame(t, view, "history.png")
	command := app.history.entries[0].Command
	clickNavigation(t, view, "清空")
	clickNavigation(t, view, "确认清空该主机历史")
	if len(app.history.entries) != 0 {
		t.Fatal("cleared history returned")
	}
	for _, b := range command {
		if b != 0 {
			t.Fatal("plaintext retained after clear")
		}
	}
	app.runUI(func() {
		app.closeHistoryDialog()
		app.openTerminalPrefsModal()
		app.termPrefsModal.disableHistory = true
		app.saveTerminalPrefsModal(app.termPrefsModal)
		app.loadUIPrefs()
	})
	if !app.termPrefs.DisableHistory {
		t.Fatal("disable-history preference not persisted")
	}
	if _, _, ok := live.CommandPrefix(); ok {
		t.Fatal("disabled suggestions still active")
	}
	app.runUI(func() { app.LockVault("test") })
	if app.history.pane != nil || app.history.dialog != nil || app.history.suggestion != nil {
		t.Fatal("history survived lock")
	}
}
