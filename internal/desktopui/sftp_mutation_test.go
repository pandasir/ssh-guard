package desktopui

import (
	"os"
	"path/filepath"
	"testing"

	"ssh-guard/internal/sshproxy"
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
