package desktopui

import (
	"context"
	"fmt"
	"io/fs"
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

func TestTerminalOpenLinkSFTPLocatesAndReleasesFocus(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses POSIX paths")
	}
	dir := t.TempDir()
	for i := range 60 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("test%02d.log", i)), []byte("log"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	app, pane := newEditorTestApp(t, dir)
	view := ui.NewTester(app.View, 1280, 820)
	view.Frame()
	wait := func() {
		t.Helper()
		waitCond(t, 3*time.Second, func() bool {
			app.uiMu.Lock()
			defer app.uiMu.Unlock()
			return pane.remoteFiles != nil && !pane.remoteFiles.busy
		}, "terminal path listing")
		view.Frame()
	}
	app.runUI(func() {
		app.handleTerminalOpenLink(pane.id, filepath.Join(dir, "test59.log:4:2"))
	})
	wait()
	panel := pane.remoteFiles
	if panel.selectedName != "test59.log" || !view.Focused("文件列表") || !view.HasText("test59.log") {
		t.Fatalf("selection %q, focus %v, rows %v", panel.selectedName, panel.keyboardFocused(), view.Texts())
	}
	app.runUI(func() {
		panel.sortDesc = true
		app.handleTerminalOpenLink(pane.id, "./test00.log:19")
		panel.releaseKeyboardFocus()
		app.terminalFocus = pane.term
	})
	wait()
	if panel.selectedName != "test00.log" || panel.keyboardFocused() || !view.HasText("test00.log") {
		t.Fatalf("late navigation changed focus or selected wrong row: %q, %v", panel.selectedName, view.Texts())
	}
	missing := filepath.Join(dir, "missing", "file.log")
	app.runUI(func() { app.handleTerminalOpenLink(pane.id, missing) })
	wait()
	if !panel.failed || panel.retryTarget != missing || panel.list.Path != dir {
		t.Fatalf("missing target lost previous directory or retry: %q / %q", panel.list.Path, panel.retryTarget)
	}
	if err := os.Mkdir(filepath.Dir(missing), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(missing, []byte("log"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := view.Click("重试"); err != nil {
		t.Fatal(err)
	}
	wait()
	if panel.list.Path != filepath.Dir(missing) || panel.selectedName != "file.log" {
		t.Fatalf("retry missed original target: %q, %q", panel.list.Path, panel.selectedName)
	}
}

func TestSFTPPathSelectionRespectsFilters(t *testing.T) {
	app := &App{}
	panel := &remoteFilePanel{list: sshproxy.RemoteDirectory{
		Path: "/srv", Entries: []fs.FileInfo{fakeFileInfo{name: ".env"}, fakeFileInfo{name: "app.log"}},
	}}
	for _, tc := range []struct {
		name, filter, want string
		truncated          bool
	}{
		{".env", "", "隐藏", false},
		{"app.log", "api", "筛选", false},
		{"next.log", "", "上限", true},
		{"other.log", "", "未找到", false},
	} {
		panel.selectedName, panel.filterQuery, panel.list.Truncated = "stale", tc.filter, tc.truncated
		app.locateRemoteEntry(panel, tc.name)
		if panel.selectedName != "" || panel.filterQuery != tc.filter || panel.showHidden || !strings.Contains(panel.status, tc.want) {
			t.Errorf("locating %q selected %q, status %q", tc.name, panel.selectedName, panel.status)
		}
	}
}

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
	if err := os.WriteFile(filepath.Join(dir, "three", "sample.log"), []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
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
	app.runUI(func() {
		app.toggleFilePreview(pane, panel, panel.list.Entries[0])
		panel.releaseKeyboardFocus()
		app.terminalFocus = pane.term
	})
	wait("preview loaded", func() bool { return panel.preview != nil && panel.preview.content != nil })
	hint("one")
	if panel.list.Path != aTarget || panel.followTask != nil {
		t.Fatal("new hint interrupted preview")
	}
	app.runUI(func() {
		panel.closePreview()
		app.followSFTPDirectory(pane, panel)
	})
	wait("deferred follow", func() bool { return panel.list.Path == first })
	app.runUI(func() { app.loadRemoteFiles(pane, panel, aTarget) })
	wait("back to three", func() bool { return panel.list.Path == aTarget && !panel.busy })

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

func TestSFTPFollowQueuedResult(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture sends POSIX directory paths")
	}
	dir := t.TempDir()
	app, pane := newEditorTestApp(t, dir)
	live := pane.conn.liveSession()
	uri := url.URL{Scheme: "file", Path: dir}
	pane.term.Send([]byte("\x1b]7;" + uri.String() + "\x07"))
	waitCond(t, 3*time.Second, func() bool { return live.WorkingDirectory().Path == dir }, "PTY received OSC 7")

	for _, action := range []string{"apply", "cancel", "preview", "lock"} {
		t.Run(action, func(t *testing.T) {
			panel := &remoteFilePanel{live: live, follow: true, list: sshproxy.RemoteDirectory{Path: "/"}}
			// Keep the UI busy until the network context has been released, just
			// as when Window.Update queues the result for a later frame.
			app.runUI(func() {
				pane.remoteFiles = panel
				app.followSFTPDirectory(pane, panel)
				if panel.followTask == nil {
					t.Fatal("directory follow did not start")
				}
				if action == "lock" {
					app.unlockEpoch.Add(1)
				}
				select {
				case <-panel.followTask.ctx.Done():
				case <-time.After(3 * time.Second):
					t.Fatal("worker kept its context alive while waiting for UI dispatch")
				}
				if action == "cancel" {
					panel.cancel()
				}
				if action == "preview" {
					ctx, cancel := context.WithCancel(t.Context())
					panel.preview = &remoteTextEditor{ctx: ctx, cancel: cancel}
					t.Cleanup(cancel)
				}
			})
			if action == "lock" {
				return
			}
			waitCond(t, time.Second, func() bool {
				app.uiMu.Lock()
				defer app.uiMu.Unlock()
				return !panel.busy
			}, "follow result dispatched")
			want := dir
			if action == "cancel" || action == "preview" {
				want = "/"
			}
			if panel.list.Path != want || panel.followTask != nil || panel.cancel != nil {
				t.Fatalf("directory after %s: %q, want %q (%s)", action, panel.list.Path, want, panel.status)
			}
		})
	}
}
