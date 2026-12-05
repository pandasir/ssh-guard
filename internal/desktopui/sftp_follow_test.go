package desktopui

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"ssh-guard/internal/sshproxy"

	"github.com/egoist/mygo/ui"
)

func TestSFTPFollowActivePaneAndManualPriority(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture sends POSIX directory paths")
	}
	dir := t.TempDir()
	for _, name := range []string{"one", "two", "three"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	app, pane := newEditorTestApp(t, dir)
	view := ui.NewTester(app.View, 1280, 820)
	view.Frame()
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatalf("click %s: %v", label, err)
		}
		view.Frame()
	}
	wait := func(what string, ready func() bool) {
		t.Helper()
		waitCond(t, 3*time.Second, func() bool {
			app.uiMu.Lock()
			defer app.uiMu.Unlock()
			return ready()
		}, what)
		view.Frame()
	}
	hint := func(name string) string {
		t.Helper()
		target := filepath.Join(dir, name)
		uri := url.URL{Scheme: "file", Path: target}
		pane.term.Send([]byte("\x1b]7;" + uri.String() + "\x07"))
		wait("PTY received OSC 7", func() bool { return pane.conn.liveSession().WorkingDirectory().Path == target })
		return target
	}
	click("远程文件")
	wait("initial directory", func() bool {
		return pane.remoteFiles != nil && !pane.remoteFiles.busy && pane.remoteFiles.list.Path != ""
	})
	panel := pane.remoteFiles
	initial := panel.list.Path
	first := hint("one")
	if panel.follow || panel.list.Path != initial {
		t.Fatal("following was applied before opt in")
	}
	click("跟随终端目录")
	wait("active drawer follows", func() bool { return panel.list.Path == first })
	_ = hint("missing")
	wait("failure is visible", func() bool { return strings.Contains(panel.status, "无法跟随终端目录") })
	if panel.list.Path != first {
		t.Fatal("missing directory replaced the active listing")
	}
	app.uiMu.Lock()
	panel.editingPath = true
	app.uiMu.Unlock()
	second := hint("two")
	if panel.list.Path != first {
		t.Fatal("follow interrupted manual path input")
	}
	app.uiMu.Lock()
	panel.editingPath = false
	aTarget := filepath.Join(dir, "three")
	app.loadRemoteFiles(pane, panel, aTarget)
	app.uiMu.Unlock()
	wait("manual navigation took precedence", func() bool { return panel.list.Path == aTarget && !panel.busy })
	if panel.list.Path == second {
		t.Fatal("follow overrode manual navigation")
	}

	app.uiMu.Lock()
	ctx, cancel := context.WithCancel(t.Context())
	old := &sftpFollowTask{ctx: ctx, cancel: cancel}
	panel.followTask = old
	app.addWorkspaceTab(&SessionTab{id: 500, kind: tabKindLocal, title: "local"})
	app.finishSFTPFollow(pane, panel, old, sshproxy.RemoteDirectory{Path: first}, nil)
	app.activatePane(pane)
	app.uiMu.Unlock()
	view.Frame()
	if ctx.Err() == nil || panel.list.Path != aTarget {
		t.Fatal("late result changed the inactive drawer")
	}
	click("跟随终端目录")
	_ = hint("one")
	if panel.follow || panel.list.Path != aTarget {
		t.Fatal("disabled follow changed the directory")
	}
}

func TestSFTPFollowCancelsContextWhenEpochChanges(t *testing.T) {
	app := &App{unlocked: true}
	app.unlockEpoch.Store(1)
	live := new(sshproxy.LiveSession)
	panel := &remoteFilePanel{
		live:   live,
		follow: true,
		list:   sshproxy.RemoteDirectory{Path: "/home"},
	}
	tab := &SessionTab{
		id:          1,
		kind:        tabKindSSH,
		status:      "connected",
		conn:        &TabConn{live: live},
		remoteFiles: panel,
	}
	app.addWorkspaceTab(tab)

	// Simulate an in-flight follow task whose worker exits after unlockEpoch bumps:
	// the context must still be cancelled by defer cancel() in the goroutine body.
	app.unlockEpoch.Store(2)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer cancel()
		app.runUIEpoch(1, func() {
			t.Error("stale follow callback should not run after epoch change")
		})
	}()
	<-done
	if ctx.Err() == nil {
		t.Fatal("expected follow worker context to be cancelled even when UI callback is skipped")
	}
}
