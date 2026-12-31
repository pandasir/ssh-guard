package desktopui

import (
	"testing"

	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

func TestSavedWorkspaceUnlockRestore(t *testing.T) {
	app, first := newEditorTestApp(t, t.TempDir())
	app.runUI(func() {
		app.splitTerminalPane(first, first.host.ID, true)
		first.workspace.root.percent = 36
		app.toggleWorkspaceSyncInput()
		app.focusTerminalPane(first)
		app.toggleRemoteFiles(first)
	})
	waitForDrawer(t, app, "split and directory", func() bool {
		return first.remoteFiles != nil && first.remoteFiles.list.Path != "" && app.tabs[1].status == "connected"
	})
	dir := first.remoteFiles.list.Path
	view := ui.NewTester(app.View, 960, 640)
	app.runUI(app.openWorkspaces)
	view.Frame()
	view.Type("incident review")
	view.Frame()
	saveWorkspaceFrame(t, view, "save-layout.png")
	clickNavigation(t, view, "保存当前布局")
	if len(app.workspaces) != 1 || app.workspaceDialog != nil || app.workspaces[0].Name != "incident review" {
		t.Fatalf("save failed: %v", view.Texts())
	}
	app.runUI(func() { app.LockVault("test") })
	if app.workspaces != nil || app.workspaceDialog != nil || len(app.tabs) != 0 {
		t.Fatal("workspace survived lock in memory")
	}
	app.runUI(func() {
		app.unlockPass = "test-master-password"
		app.submitUnlock()
	})
	view.Frame()
	clickNavigation(t, view, "恢复工作区")
	saveWorkspaceFrame(t, view, "restore-layout.png")
	clickNavigation(t, view, "恢复")
	waitForDrawer(t, app, "restored connections", func() bool {
		return len(app.tabs) == 2 && app.tabs[0].status == "connected" && app.tabs[1].status == "connected" && app.tabs[0].remoteFiles != nil && app.tabs[0].remoteFiles.list.Path == dir
	})
	app.runUI(func() {
		group := app.tabs[0].workspace
		if app.activeSessionTab() != app.tabs[0] || !group.root.vertical || group.root.percent != 36 || group.syncInput.Load() || group.root.second.pane != app.tabs[1] || app.tabs[1].workspace != group {
			t.Error("lost layout or restored broadcast state")
		}
		if err := app.store.DeleteWorkspace(t.Context(), app.vault, app.workspaces[0]); err != nil {
			t.Error(err)
		}
		app.restoreWorkspace(app.workspaces[0])
		if len(app.tabs) != 2 {
			t.Error("stale palette item restored a deleted layout")
		}
	})
}

func TestWorkspaceSkipsTemporaryConnections(t *testing.T) {
	private := &SessionTab{ephemeral: true, host: store.Host{Name: "temporary"}}
	local := &SessionTab{kind: tabKindLocal}
	root := &terminalPaneLayout{first: &terminalPaneLayout{pane: private}, second: &terminalPaneLayout{pane: local}}
	if saved := snapshotPane(root, private); saved == nil || !saved.Local || saved.First != nil || saved.Second != nil {
		t.Fatal("failed to collapse unsaved branch")
	}
}

func TestRestoreWorkspaceChangedHostDoesNotOpenOtherPanes(t *testing.T) {
	app, first := newEditorTestApp(t, t.TempDir())
	valid := snapshotPane(first.workspace.root, first)
	changed := *valid
	changed.Address = "stale.example"
	saved := store.Workspace{Name: "stale", Groups: []store.WorkspacePane{*valid, changed}}
	if err := app.store.SaveWorkspace(t.Context(), app.vault, saved); err != nil {
		t.Fatal(err)
	}
	if err := app.loadWorkspaces(); err != nil {
		t.Fatal(err)
	}
	app.runUI(func() {
		app.restoreWorkspace(app.workspaces[0])
		if len(app.tabs) != 1 || app.activeSessionTab() != first || first.conn.liveSession() == nil {
			t.Error("partial restore changed active workspace")
		}
	})
}
