package desktopui

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"
)

func TestWorkspaceTabOwnsIndependentPaneLifecycles(t *testing.T) {
	app := newUnlockedTestApp(t)
	first := &SessionTab{id: 1, conn: newTabConn(nil), dialAttempt: 1}
	second := &SessionTab{id: 2, conn: newTabConn(nil), dialAttempt: 3}
	unrelated := &SessionTab{id: 3}
	app.addWorkspaceTab(first)
	app.addWorkspaceTab(unrelated)

	group := first.workspace
	second.workspace = group
	group.root = &terminalPaneLayout{first: group.root, second: &terminalPaneLayout{pane: second}}
	app.tabs = append(app.tabs, second)
	app.activatePane(second)
	if group.id != first.id || group.active != second || app.findTabByID(first.id) != first || app.findTabByID(second.id) != second {
		t.Fatal("workspace selection changed a pane's identity")
	}

	app.closeTabByID(second.id)
	if app.activeSessionTab() != first || group.root.pane != first || group.active != first {
		t.Fatal("workspace did not retain its remaining pane")
	}
	if !second.conn.closed || first.conn.closed || first.dialAttempt != 1 || app.findTabByID(second.id) != nil {
		t.Fatal("closing a pane affected the wrong connection or left a stale callback target")
	}
	app.closeTabByID(first.id)
	if app.activeSessionTab() != unrelated || group.root != nil || group.active != nil {
		t.Fatal("closing the final pane did not remove its workspace")
	}
}

func TestSplitPaneWorkspace(t *testing.T) {
	app := newUnlockedTestApp(t)
	if err := terminal.Load(); err != nil {
		t.Fatal(err)
	}
	server := newTestSSHServer(t, "test-password")
	app.dialConnFn = server.dial
	addHost := func(name string) int64 {
		t.Helper()
		app.openAddHostModal()
		app.hostModal.name = name
		app.hostModal.address = "127.0.0.1"
		app.hostModal.port = "22"
		app.hostModal.username = "ops"
		app.hostModal.authType = store.AuthPassword
		app.hostModal.password = "test-password"
		app.saveHostForm()
		if app.hostOpen {
			t.Fatal(app.hostModal.errMsg)
		}
		for _, host := range app.hosts {
			if host.Name == name {
				if err := app.store.UpsertKnownHost(&store.KnownHost{
					HostID: host.ID, KeyType: server.pubKey.Type(), Fingerprint: ssh.FingerprintSHA256(server.pubKey),
					PublicKeyBase64: base64.StdEncoding.EncodeToString(server.pubKey.Marshal()),
				}); err != nil {
					t.Fatal(err)
				}
				return host.ID
			}
		}
		t.Fatalf("host %q not found", name)
		return 0
	}
	firstID := addHost("pane-a")
	secondID := addHost("pane-b")
	app.connectHost(firstID)
	tester := ui.NewTester(app.View, 1280, 820)
	waitConnected := func(count int) {
		t.Helper()
		waitCond(t, 3*time.Second, func() bool {
			app.uiMu.Lock()
			defer app.uiMu.Unlock()
			if len(app.tabs) != count {
				return false
			}
			for _, pane := range app.tabs {
				if pane.status != "connected" {
					return false
				}
			}
			return true
		}, "panes connected")
		tester.Frame()
	}
	waitConnected(1)
	if err := tester.Click("左右分屏"); err != nil {
		t.Fatal(err)
	}
	waitConnected(2)
	first, second := app.tabs[0], app.tabs[1]
	root := first.workspace.root
	if root.vertical || first.host.ID != second.host.ID {
		t.Fatal("left-right split did not connect the original host")
	}

	leftTerminal, ok := tester.Find("Terminal")
	if !ok {
		t.Fatal("left terminal not visible")
	}
	x := leftTerminal.X + leftTerminal.W + 8
	y := leftTerminal.Y + leftTerminal.H/2
	tester.Move(x, y)
	tester.Press(x, y)
	tester.Move(x+45, y)
	tester.Release(x+45, y)
	if root.percent <= 50 {
		t.Errorf("drag did not resize the left pane: %v", root.percent)
	}

	if err := tester.Click("选择主机分屏"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("上下分屏"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("pane-b"); err != nil {
		t.Fatal(err)
	}
	waitConnected(3)
	third := app.tabs[2]
	if !root.second.vertical || third.host.ID != secondID {
		t.Fatal("top-bottom split did not connect the chosen host")
	}
	if err := tester.Click("左右分屏"); err != nil {
		t.Fatal(err)
	}
	waitConnected(4)
	sessions := make([]*sshproxy.LiveSession, 0, 4)
	sessionIDs := make(map[string]bool)
	for _, pane := range app.tabs {
		live := pane.conn.liveSession()
		if id := live.SessionID(); id == "" || sessionIDs[id] {
			t.Fatalf("non-unique SSH session ID %q", id)
		} else {
			sessionIDs[id] = true
		}
		sessions = append(sessions, live)
	}
	app.uiMu.Lock()
	app.splitTerminalPane(app.activeSessionTab(), secondID, false)
	app.uiMu.Unlock()
	if len(app.tabs) != maxWorkspacePanes || root.count() != maxWorkspacePanes || tester.Menu() != nil {
		t.Fatalf("pane limit not enforced: %d panes", len(app.tabs))
	}

	first.remoteFiles = &remoteFilePanel{
		live: first.conn.liveSession(), list: sshproxy.RemoteDirectory{Path: "/first"},
	}
	second.remoteFiles = &remoteFilePanel{
		live: second.conn.liveSession(), list: sshproxy.RemoteDirectory{Path: "/second"},
	}
	if err := tester.Click("切换窗格 1 pane-a"); err != nil {
		t.Fatal(err)
	}
	if !tester.HasText("first") || tester.HasText("second") {
		t.Fatalf("incorrect first pane SFTP scope: %v", tester.Texts())
	}
	if a := app.activeSessionTab(); a != first {
		t.Fatal("pane was not selected")
	}
	if app.canFindTerminal(first) {
		app.openTerminalFind()
	}
	if err := tester.Click("切换窗格 2 pane-a"); err != nil {
		t.Fatal(err)
	}
	if app.terminalFind != nil || !tester.HasText("second") || tester.HasText("first") {
		t.Fatalf("incorrect second pane SFTP or search scope: %v", tester.Texts())
	}
	tester.Type("echo pane-routing-check")
	tester.Key(0, ui.KeyEnter)
	waitCond(t, 3*time.Second, func() bool {
		return strings.Contains(second.term.Text(), "pane-routing-check")
	}, "input reached active pane")
	if strings.Contains(first.term.Text(), "pane-routing-check") {
		t.Fatal("input also reached an inactive pane")
	}

	if err := tester.Click("关闭窗格 2"); err != nil {
		t.Fatal(err)
	}
	if len(app.tabs) != 3 || first.conn.liveSession() == nil {
		t.Fatal("closing a pane closed unrelated sessions")
	}
	select {
	case <-sessions[1].Done():
	default:
		t.Fatal("closed pane did not release its SSH session")
	}
	if err := tester.Click("关闭会话 1"); err != nil {
		t.Fatal(err)
	}
	if len(app.tabs) != 0 {
		t.Fatal("closing the workspace tab left open panes")
	}
	for _, session := range sessions {
		select {
		case <-session.Done():
		default:
			t.Fatalf("closing workspace retained SSH session %q", session.SessionID())
		}
	}
	recordings, err := app.store.ListRecordings(10)
	if err != nil || len(recordings) != 4 {
		t.Fatalf("expected four independently finalized recordings, got %d: %v", len(recordings), err)
	}
	for _, recording := range recordings {
		if !sessionIDs[recording.ID] {
			t.Errorf("recording did not identify a pane session: %q", recording.ID)
		}
	}
}
