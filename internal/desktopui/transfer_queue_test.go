package desktopui

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ssh-guard/internal/sshproxy"

	"github.com/egoist/mygo/ui"
	"github.com/pkg/sftp"
	sshfx "github.com/pkg/sftp/v2/encoding/ssh/filexfer"
	"golang.org/x/crypto/ssh"
)

// Keep the second block in flight until the user pauses or loses the link.
type holdDataReply struct {
	ssh.Channel
	blocks  *atomic.Int32
	release <-chan struct{}
	kind    sshfx.PacketType
}

func (h *holdDataReply) Write(packet []byte) (int, error) {
	if len(packet) <= 12 || packet[4] != byte(h.kind) {
		return h.Channel.Write(packet)
	}
	if h.kind == sshfx.PacketTypeStatus && binary.BigEndian.Uint32(packet[9:13]) != 0 {
		return h.Channel.Write(packet)
	}
	if h.blocks.Add(1) == 2 {
		select {
		case <-h.release:
		case <-time.After(10 * time.Second):
		}
	}
	return h.Channel.Write(packet)
}

func TestQueuedTransferPauseReconnectAndResume(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture server requires POSIX paths")
	}
	for _, mode := range []string{"pause", "disconnect"} {
		t.Run(mode, func(t *testing.T) {
			remote, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			local := t.TempDir()
			data := bytes.Repeat([]byte("resume fixture"), 100000)
			for _, name := range []string{"large.log", "small.log"} {
				if err := os.WriteFile(filepath.Join(remote, name), data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			server := newTestSSHServer(t, "fixture")
			var blocks atomic.Int32
			release := make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			server.sftpHandler = func(ch ssh.Channel) {
				s, err := sftp.NewServer(&holdDataReply{ch, &blocks, release, sshfx.PacketTypeData}, sftp.WithServerWorkingDirectory(remote))
				if err == nil {
					_ = s.Serve()
				}
			}
			app, pane := connectedFixture(t, server)
			defer unblock()
			live := pane.conn.liveSession()
			p := &remoteFilePanel{live: live, list: sshproxy.RemoteDirectory{Path: remote}}
			app.runUI(func() {
				app.termPrefs.AutoReconnect = false
				pane.remoteFiles = p
				for _, name := range []string{"large.log", "small.log"} {
					app.preflightRemoteTransfer(pane, p, fileTransfer{remote: filepath.Join(remote, name), local: filepath.Join(local, name)})
				}
			})
			first, second := pane.transfers[0], pane.transfers[1]
			waitForDrawer(t, app, "first file progress", func() bool { return first.copied > 0 && second.state == transferWaiting })
			view := ui.NewTester(app.View, 960, 640)
			view.Frame()
			if mode == "pause" {
				clickNavigation(t, view, "传输队列")
				saveWorkspaceFrame(t, view, "queue.png")
				clickNavigation(t, view, "暂停")
				unblock()
				waitForDrawer(t, app, "next job after pause", func() bool { return first.state == transferPaused && second.state == transferDone })
				view.Key(0, ui.KeyEscape)
			} else {
				go live.Close()
				waitForDrawer(t, app, "disconnect", func() bool {
					return pane.status == "idle" && first.state != transferActive
				})
				if first.state != transferPaused || second.state != transferPaused {
					t.Fatalf("interrupted jobs: %v (%s) / %v (%s)", first.state, first.detail, second.state, second.detail)
				}
				unblock()
			}
			if _, err := os.Stat(first.file.local); !os.IsNotExist(err) {
				t.Fatal("published incomplete destination")
			}
			app.runUI(func() { app.reconnectTab(pane) })
			waitForDrawer(t, app, "new SSH connection", func() bool { return pane.status == "connected" && pane.conn.liveSession() != live })
			app.runUI(app.openTransferQueue)
			view.Frame()
			if !first.ticket.HasPartial() || !view.HasText("已暂停") {
				t.Fatalf("lost partial file or pending jobs: %v", view.Texts())
			}
			clickNavigation(t, view, "继续")
			waitForDrawer(t, app, "resume after reconnect", func() bool { return first.state == transferDone })
			if got, err := os.ReadFile(first.file.local); err != nil || !bytes.Equal(got, data) {
				t.Fatal("invalid resumed data", err)
			}
			if _, err := os.Stat(first.ticket.PartPath()); !os.IsNotExist(err) {
				t.Fatal("partial remained")
			}
			if mode == "disconnect" && second.state != transferPaused {
				t.Fatal("unapproved queued file started on reconnect")
			}
		})
	}
}

func TestQueuedUploadsRespectOverwriteAndAdvance(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture server requires POSIX permissions")
	}
	remote := t.TempDir()
	app, pane := newEditorTestApp(t, remote)
	p := &remoteFilePanel{live: pane.conn.liveSession(), list: sshproxy.RemoteDirectory{Path: remote}}
	local := t.TempDir()
	files := []string{filepath.Join(local, "existing"), filepath.Join(local, "next")}
	for _, file := range files {
		if err := os.WriteFile(file, []byte("new"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(remote, "existing"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	app.runUI(func() { pane.remoteFiles = p; app.queueUploads(pane, p, remote, files, nil) })
	waitForDrawer(t, app, "overwrite", func() bool { return p.pending != nil && pane.transfers[1].state == transferWaiting })
	view := ui.NewTester(app.View, 960, 640)
	view.Frame()
	clickNavigation(t, view, "取消")
	waitForDrawer(t, app, "queued upload", func() bool { return pane.transfers[1].state == transferDone && !p.busy })
	if pane.transfers[0].state != transferCancelled {
		t.Fatal("declined overwrite not cancelled")
	}
	for name, want := range map[string]string{"existing": "old", "next": "new"} {
		got, err := os.ReadFile(filepath.Join(remote, name))
		if err != nil || string(got) != want {
			t.Fatalf("%s: %q %v", name, got, err)
		}
	}
}

func TestQueuedUploadAfterInterruptedWrite(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture server requires POSIX staging permissions")
	}
	remote := t.TempDir()
	local := filepath.Join(t.TempDir(), "upload.bin")
	data := bytes.Repeat([]byte("upload fixture"), 140000)
	if err := os.WriteFile(local, data, 0o600); err != nil {
		t.Fatal(err)
	}
	server := newTestSSHServer(t, "fixture")
	var replies atomic.Int32
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	server.sftpHandler = func(ch ssh.Channel) {
		instance, err := sftp.NewServer(&holdDataReply{ch, &replies, release, sshfx.PacketTypeStatus}, sftp.WithServerWorkingDirectory(remote))
		if err == nil {
			_ = instance.Serve()
		}
	}
	app, pane := connectedFixture(t, server)
	defer unblock()
	live := pane.conn.liveSession()
	p := &remoteFilePanel{live: live, list: sshproxy.RemoteDirectory{Path: remote}}
	app.runUI(func() {
		app.termPrefs.AutoReconnect = false
		pane.remoteFiles = p
		app.queueUploads(pane, p, remote, []string{local}, nil)
	})
	job := pane.transfers[0]
	waitForDrawer(t, app, "upload in progress", func() bool { return replies.Load() >= 2 && job.state == transferActive && job.ticket.HasPartial() })
	go live.Close()
	waitForDrawer(t, app, "disconnected upload", func() bool { return pane.status == "idle" && job.state != transferActive })
	unblock()
	if job.state != transferPaused || !job.ticket.HasPartial() {
		t.Fatalf("lost checkpoint: %v, %s", job.state, job.detail)
	}
	if _, err := os.Stat(job.file.remote); !os.IsNotExist(err) {
		t.Fatal("partial upload replaced target")
	}
	app.runUI(func() { app.reconnectTab(pane) })
	waitForDrawer(t, app, "new SSH transport", func() bool { return pane.status == "connected" })
	app.runUI(func() { app.resumeTransfer(pane, job) })
	waitForDrawer(t, app, "resumed upload", func() bool {
		return job.state != transferActive && job.state != transferWaiting && job.state != transferChecking
	})
	if job.state != transferDone {
		t.Fatalf("did not resume: %v, %s", job.state, job.detail)
	}
	if got, err := os.ReadFile(job.file.remote); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("resumed upload corrupted: %v", err)
	}
	logs, err := app.store.ListAuditLogs(1)
	if err != nil || len(logs) != 1 || logs[0].EventType != "SFTP_UPLOAD" || logs[0].BytesTransferred >= int64(len(data)) {
		t.Fatalf("resumed offset lost: %v, %v", logs, err)
	}
}
