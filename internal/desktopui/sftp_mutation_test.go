package desktopui

import (
	"os"
	"path/filepath"
	"testing"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

func TestSFTPMutationRejectsCancelledAndStaleConfirmation(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	entry, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	live := new(sshproxy.LiveSession)
	panel := &remoteFilePanel{live: live, list: sshproxy.RemoteDirectory{Path: "/original"}}
	tab := &SessionTab{id: 1, status: "connected", conn: &TabConn{live: live}, remoteFiles: panel}
	app := &App{unlocked: true, tabs: []*SessionTab{tab}}
	app.openRemoteMutation(panel, entry, false)
	confirm := panel.mutation
	if confirm == nil || confirm.path != "/original/file" {
		t.Fatal("dialog did not capture the original selection")
	}
	panel.mutation = nil
	app.confirmRemoteMutation(tab, panel, confirm)
	if panel.busy {
		t.Fatal("cancelled prompt sent a mutation")
	}
	app.openRemoteMutation(panel, entry, true)
	confirm = panel.mutation
	confirm.mode = "4640"
	app.confirmRemoteMutation(tab, panel, confirm)
	if panel.busy || confirm.err == "" {
		t.Fatal("invalid permissions were not rejected")
	}
	panel.listGen++
	app.confirmRemoteMutation(tab, panel, confirm)
	if panel.busy || panel.mutation != nil || !panel.failed {
		t.Fatal("stale remote selection was accepted")
	}
}

func TestSFTPMutationPreviewClearsErrorAndWarnsOnDelete(t *testing.T) {
	file := filepath.Join(t.TempDir(), "app.conf")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	entry, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	live := new(sshproxy.LiveSession)
	panel := &remoteFilePanel{live: live, list: sshproxy.RemoteDirectory{Path: "/etc"}}
	tab := &SessionTab{id: 1, status: "connected", conn: &TabConn{live: live}, host: store.Host{Name: "web"}, remoteFiles: panel}
	app := &App{unlocked: true, tabs: []*SessionTab{tab}}

	// Delete modal shows irreversible warning.
	app.openRemoteMutation(panel, entry, false)
	tester := ui.NewTester(func(c *ui.Context) {
		app.renderRemoteMutation(c, tab, panel)
	}, 700, 500)
	tester.Frame()
	if !tester.HasText("此操作将永久删除远程文件，不可撤销。") || !tester.HasText("web:/etc/app.conf") {
		t.Fatalf("delete modal missing warning or target: %v", tester.Texts())
	}
	panel.mutation = nil

	// Chmod modal shows rwx preview and clears stale error on preset click.
	app.openRemoteMutation(panel, entry, true)
	panel.mutation.err = "无效权限"
	tester.Frame()
	if !tester.HasText("rw-------") {
		t.Fatalf("expected rw------- preview for 600, got %v", tester.Texts())
	}
	if err := tester.Click("755"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if panel.mutation.err != "" || !tester.HasText("rwxr-xr-x") {
		t.Fatalf("preset click did not clear error or update rwx preview: err=%q texts=%v", panel.mutation.err, tester.Texts())
	}
}
