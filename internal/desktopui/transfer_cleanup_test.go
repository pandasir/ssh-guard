package desktopui

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"ssh-guard/internal/sshproxy"
)

func TestLockCleansPausedLocalAndRemoteParts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test server requires POSIX staging permissions")
	}
	dir := t.TempDir()
	app, pane := newEditorTestApp(t, dir)
	live := pane.conn.liveSession()
	for _, upload := range []bool{true, false} {
		local, remote := filepath.Join(t.TempDir(), "file"), filepath.Join(dir, "remote")
		source := local
		if !upload {
			source = remote
		}
		if err := os.WriteFile(source, bytes.Repeat([]byte("x"), 2<<20), 0o600); err != nil {
			t.Fatal(err)
		}
		ticket, err := live.PrepareSFTPTransfer(t.Context(), upload, local, remote)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancelCause(t.Context())
		err = live.RunSFTPTransfer(ctx, ticket, false, func(_, _ int64) { cancel(sshproxy.ErrTransferPaused) })
		cancel(nil)
		if !errors.Is(err, sshproxy.ErrTransferPaused) {
			t.Fatal(err)
		}
		pane.transfers = append(pane.transfers, &queuedTransfer{ticket: ticket, state: transferPaused})
	}
	jobs := pane.transfers
	app.runUI(func() { app.LockVault("test") })
	if app.transfersOpen || len(pane.transfers) != 0 {
		t.Fatal("queue not cleared")
	}
	for _, job := range jobs {
		if _, err := os.Lstat(job.ticket.PartPath()); !os.IsNotExist(err) {
			t.Fatalf("paused file survived lock: %s / %v", job.ticket.PartPath(), err)
		}
	}
}
