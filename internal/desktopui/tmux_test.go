package desktopui

import (
	"strings"
	"testing"
	"time"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

func TestTmuxListAndAttachFromWorkspace(t *testing.T) {
	for _, name := range []string{"", "-h", "bad name", "a'b", "$(date)", "x\ny"} {
		if sshproxy.ValidTmuxName(name) {
			t.Fatalf("accepted ambiguous name %q", name)
		}
	}
	server := newTestSSHServer(t, "fixture")
	attached := make(chan string, 1)
	server.execOutput = func(command string) string {
		if strings.Contains(command, "list-sessions") {
			return "build 2 0\nbad;name 1 0\n"
		}
		attached <- command
		return "build attached"
	}
	app, _ := connectedFixture(t, server)
	app.runUI(app.openTmuxDialog)
	waitForDrawer(t, app, "tmux sessions", func() bool { return app.tmux != nil && !app.tmux.loading })
	view := ui.NewTester(app.View, 960, 640)
	view.Frame()
	saveWorkspaceFrame(t, view, "tmux.png")
	if len(app.tmux.sessions) != 1 || !view.HasText("build") {
		t.Fatalf("unexpected sessions: %v", view.Texts())
	}
	clickNavigation(t, view, "接入")
	waitForAttach := func() {
		t.Helper()
		select {
		case cmd := <-attached:
			if cmd != "tmux new-session -A -s 'build'" {
				t.Fatalf("unexpected attach command %q", cmd)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("no tmux exec request")
		}
	}
	waitForAttach()
	app.runUI(func() {
		pane := app.activeSessionTab()
		if pane == nil || len(app.tabs) != 2 || snapshotPane(pane.workspace.root, pane).Tmux != "build" {
			t.Error("tmux session identity was not preserved")
			return
		}
		saved := store.Workspace{Name: "jobs", Groups: []store.WorkspacePane{*snapshotPane(pane.workspace.root, pane)}}
		if err := app.store.SaveWorkspace(t.Context(), app.vault, saved); err != nil {
			t.Error(err)
			return
		}
		app.closeAllTabs()
		if err := app.loadWorkspaces(); err != nil {
			t.Error(err)
			return
		}
		app.restoreWorkspace(app.workspaces[0])
	})
	waitForAttach()
}
