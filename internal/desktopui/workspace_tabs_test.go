package desktopui

import (
	"context"
	"database/sql"
	"encoding/base64"
	"net"
	"path/filepath"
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
	header, ok := tester.Find("切换窗格 1 pane-a")
	if !ok || header.Y+header.H > leftTerminal.Y {
		t.Fatal("missing pane header or header overlaps terminal input")
	}
	if err := tester.Click("放大窗格"); err != nil || root.first.pane != app.activeSessionTab() || !app.isActivePaneZoomed() {
		t.Fatalf("pane zoom failed: %v, %v", err, tester.Texts())
	}
	if err := tester.Click("还原分屏"); err != nil || app.isActivePaneZoomed() {
		t.Fatalf("restore split: %v", err)
	}
	for range 2 {
		tester.ClickAt(header.X+12, header.Y+header.H/2)
	}
	if !app.isActivePaneZoomed() || app.activeSessionTab() != first {
		t.Fatal("double-clicking a pane title did not zoom its terminal")
	}
	clickNavigation(t, tester, "还原分屏")
	tester.Move(12, 12)
	if err := tester.Click("切换窗格 2 pane-a"); err != nil {
		t.Fatal(err)
	}
	// The 1 pt border and 3 pt gutter separate the terminal from the divider.
	x := leftTerminal.X + leftTerminal.W + 4.5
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
	case <-time.After(2 * time.Second):
		t.Fatal("closed pane did not release its SSH session")
	}
	if err := tester.Click("关闭会话 1"); err != nil {
		t.Fatal(err)
	}
	if len(app.tabs) != 0 {
		t.Fatal("closing the workspace tab left open panes")
	}
	app.awaitTeardowns(2 * time.Second)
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

func TestDarwinArm64WorkspaceShortcutsAndTooltips(t *testing.T) {
	app := newUnlockedTestApp(t)
	app.platform = "darwin/arm64"
	if err := terminal.Load(); err != nil {
		t.Fatal(err)
	}
	server := newTestSSHServer(t, "test-password")
	app.dialConnFn = server.dial
	app.openAddHostModal()
	app.hostModal.name = "mac-host"
	app.hostModal.address = "127.0.0.1"
	app.hostModal.port = "22"
	app.hostModal.username = "ops"
	app.hostModal.authType = store.AuthPassword
	app.hostModal.password = "test-password"
	app.saveHostForm()
	if app.hostOpen {
		t.Fatal(app.hostModal.errMsg)
	}
	host := app.hosts[0]
	if err := app.store.UpsertKnownHost(&store.KnownHost{
		HostID: host.ID, KeyType: server.pubKey.Type(), Fingerprint: ssh.FingerprintSHA256(server.pubKey),
		PublicKeyBase64: base64.StdEncoding.EncodeToString(server.pubKey.Marshal()),
	}); err != nil {
		t.Fatal(err)
	}
	app.connectHost(host.ID)
	tester := ui.NewTester(app.View, 1280, 820)
	waitCond(t, 3*time.Second, func() bool {
		app.uiMu.Lock()
		defer app.uiMu.Unlock()
		return len(app.tabs) == 1 && app.tabs[0].status == "connected"
	}, "initial pane connected")
	tester.Frame()

	// Verify macOS tooltip on split button.
	box, ok := tester.Find("左右分屏")
	if !ok {
		t.Fatal("missing 左右分屏 button")
	}
	tester.Move(box.X+box.W/2, box.Y+box.H/2)
	tester.Advance(700 * time.Millisecond)
	tester.Frame()
	if !tester.HasText("左右分屏 (⌘D)") {
		t.Fatalf("expected macOS tooltip 左右分屏 (⌘D), got %v", tester.Texts())
	}

	// Cmd+D splits right
	tester.Key(ui.Super, ui.KeyD)
	tester.Frame()
	if len(app.tabs) != 2 || app.tabs[0].workspace.root.vertical {
		t.Fatalf("Cmd+D failed to split right on darwin/arm64: tabs=%d", len(app.tabs))
	}
	// Cycling a zoomed workspace must move the visible terminal with the selection.
	tester.Key(ui.Super|ui.Shift, ui.KeyEnter)
	tester.Key(ui.Super|ui.Alt, ui.KeyLeft)
	tester.Frame()
	if pane := app.activeSessionTab(); pane != app.tabs[0] || pane.workspace.zoomed != pane {
		t.Fatal("zoomed pane and active pane diverged after cycling")
	}
	// Cmd+Shift+D splits down
	tester.Key(ui.Super|ui.Shift, ui.KeyD)
	tester.Frame()
	if len(app.tabs) != 3 || app.isActivePaneZoomed() {
		t.Fatalf("Cmd+Shift+D failed to split down on darwin/arm64: tabs=%d", len(app.tabs))
	}
	// Cmd+Alt+Left cycles pane focus
	prev := app.activeSessionTab()
	tester.Key(ui.Super|ui.Alt, ui.KeyLeft)
	tester.Frame()
	if app.activeSessionTab() == prev {
		t.Fatal("Cmd+Alt+Left did not cycle active pane on darwin/arm64")
	}
	// Cmd+Alt+Right cycles back
	tester.Key(ui.Super|ui.Alt, ui.KeyRight)
	tester.Frame()
	if app.activeSessionTab() != prev {
		t.Fatal("Cmd+Alt+Right did not cycle active pane back on darwin/arm64")
	}
	// Cmd+F opens terminal find
	tester.Key(ui.Super, ui.KeyF)
	tester.Frame()
	if app.terminalFind == nil {
		t.Fatal("Cmd+F did not open terminal find on darwin/arm64")
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	// Cmd+Shift+P opens snippets panel
	tester.Key(ui.Super|ui.Shift, ui.KeyP)
	tester.Frame()
	if app.snippets == nil {
		t.Fatal("Cmd+Shift+P did not open snippets panel on darwin/arm64")
	}
	app.closeSnippetPanel()
}

func TestModalFocusIsolationSiblingExclusivityAndLockClearsToasts(t *testing.T) {
	app := newUnlockedTestApp(t)
	tab := &SessionTab{id: 1, kind: tabKindSSH, status: "connected"}
	app.addWorkspaceTab(tab)

	// 1. splitPicker blocks terminal auto-focus
	app.splitPicker = splitPickerState{open: true}
	if !app.hasOtherBlockingModal(tab) || app.terminalShouldAutoFocus(tab) {
		t.Fatal("splitPicker.open should block terminal auto-focus")
	}

	// 2. Opening snippets closes sibling modals (hostOpen, splitPicker, terminalFind)
	app.openAddHostModal()
	if !app.hostOpen {
		t.Fatal("expected hostOpen")
	}
	app.openSnippetPanel()
	if app.snippets == nil || app.hostOpen || app.splitPicker.open {
		t.Fatalf("openSnippetPanel should close sibling modals: snippets=%v hostOpen=%v splitPicker=%v",
			app.snippets != nil, app.hostOpen, app.splitPicker.open)
	}

	// 3. Opening audit modal closes snippets
	app.openAuditModal()
	if !app.auditOpen || app.snippets != nil {
		t.Fatalf("openAuditModal should close snippets: audit=%v snippets=%v", app.auditOpen, app.snippets != nil)
	}

	// 4. LockVault clears pendingToasts
	app.pushToast("session alert", "host secret", "info")
	if len(app.pendingToasts) != 1 {
		t.Fatalf("expected 1 pending toast, got %d", len(app.pendingToasts))
	}
	app.LockVault("")
	if len(app.pendingToasts) != 0 {
		t.Fatalf("expected LockVault to clear pendingToasts, got %d", len(app.pendingToasts))
	}
}

func TestConnectedPaneCloseWhileRecordingUpdateBlocked(t *testing.T) {
	app, pane := newEditorTestApp(t, t.TempDir())
	live := pane.conn.liveSession()
	other, err := sql.Open("sqlite", filepath.Join(app.dataDir, "ssh_guard.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	tx, err := other.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec("UPDATE recordings SET size_bytes=size_bytes WHERE id=?", live.SessionID()); err != nil {
		t.Fatal(err)
	}

	// Hold the SQLite writer until the UI has returned from closing a live pane.
	closed := make(chan struct{})
	go func() {
		app.runUI(app.closeActivePane)
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("closing the pane blocked the UI on the recording update")
	}
	if len(app.tabs) != 0 || pane.conn.liveSession() != nil || chanReady(live.Done()) {
		t.Fatal("expected an immediately detached pane with its recording still pending")
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	app.awaitTeardowns(3 * time.Second)
	if !chanReady(live.Done()) {
		t.Fatal("teardown finished before SSH cleanup")
	}
	recording, err := app.store.GetRecording(live.SessionID())
	if err != nil || recording.State != "complete" {
		t.Fatalf("expected finalized recording, got %+v (%v)", recording, err)
	}
}

func TestNonBlockingCloseAndReconnectWithFocusRestore(t *testing.T) {
	app := newUnlockedTestApp(t)
	if err := terminal.Load(); err != nil {
		t.Fatal(err)
	}
	host := store.Host{Name: "stalled-host", Address: "127.0.0.1", Port: 22, Username: "ops", AuthType: store.AuthPassword}
	var err error
	host.ID, err = testCredentialWriter(t, app).CreateHost(&host)
	if err != nil {
		t.Fatal(err)
	}
	env, err := app.vault.EncryptSecret([]byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	host.EncSecretDEK, host.EncSecretData = env.EncDEK, env.EncSecret
	if err := testCredentialWriter(t, app).UpdateHost(&host); err != nil {
		t.Fatal(err)
	}

	// 1. Closing a tab with a stalled dialDone must not block the UI thread.
	stalledDone := make(chan struct{})
	pane1, err := app.newSSHPane(host)
	if err != nil {
		t.Fatal(err)
	}
	pane1.dialDone = stalledDone
	app.addWorkspaceTab(pane1)

	start := time.Now()
	app.closeTabByID(pane1.id)
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("closeTabByID blocked on stalled dial for %v", elapsed)
	}
	if len(app.tabs) != 0 {
		t.Fatalf("expected pane removed immediately, got %d tabs", len(app.tabs))
	}
	close(stalledDone)
	app.awaitTeardowns(2 * time.Second)

	// 2. Reconnecting a tab with a stalled dialDone must not block and must restore terminalFocus.
	stalledReconnect := make(chan struct{})
	pane2, err := app.newSSHPane(host)
	if err != nil {
		t.Fatal(err)
	}
	pane2.dialDone = stalledReconnect
	pane2.status = "idle"
	app.addWorkspaceTab(pane2)
	app.terminalFocus = nil
	app.dialConnFn = func(ctx context.Context, _ string) (net.Conn, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}

	start = time.Now()
	app.reconnectTab(pane2)
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("reconnectTab blocked on stalled dial for %v", elapsed)
	}
	if app.terminalFocus != pane2.term {
		t.Fatal("reconnectTab did not restore terminalFocus")
	}
	close(stalledReconnect)

	// 3. Restarting a local terminal restores terminalFocus to the new terminal.
	app.openLocalTerminal()
	local := app.activeSessionTab()
	local.status = "idle"
	app.terminalFocus = nil
	app.restartLocalTerminal(local)
	if app.terminalFocus != local.term || local.term == nil {
		t.Fatal("restartLocalTerminal did not restore terminalFocus")
	}
}

func TestWorkspaceTabShortcutsAndClosePaneVsTab(t *testing.T) {
	app := newUnlockedTestApp(t)
	app.platform = "darwin/arm64"
	if err := terminal.Load(); err != nil {
		t.Fatal(err)
	}
	newTerm := func() *terminal.Terminal {
		t.Helper()
		tm, err := terminal.New(terminal.Options{})
		if err != nil {
			t.Fatal(err)
		}
		return tm
	}
	pane1 := &SessionTab{id: 1, kind: tabKindSSH, host: store.Host{ID: 1, Name: "h1"}, term: newTerm(), status: "connected"}
	pane2 := &SessionTab{id: 2, kind: tabKindSSH, host: store.Host{ID: 2, Name: "h2"}, term: newTerm(), status: "connected"}
	tab2 := &SessionTab{id: 3, kind: tabKindSSH, host: store.Host{ID: 3, Name: "h3"}, term: newTerm(), status: "connected"}
	tab3 := &SessionTab{id: 4, kind: tabKindSSH, host: store.Host{ID: 4, Name: "h4"}, term: newTerm(), status: "connected"}
	app.addWorkspaceTab(pane1)
	grp := pane1.workspace
	pane2.workspace = grp
	grp.root = &terminalPaneLayout{first: grp.root, second: &terminalPaneLayout{pane: pane2}}
	app.tabs = append(app.tabs, pane2)
	app.addWorkspaceTab(tab2)
	app.addWorkspaceTab(tab3)
	app.activatePane(pane2)

	tester := ui.NewTester(app.View, 1280, 820)
	tester.Frame()

	// Cmd+2 switches to second workspace tab (tab2).
	tester.Key(ui.Super, ui.Key2)
	if app.activeSessionTab() != tab2 {
		t.Fatalf("expected Cmd+2 to switch to tab2, got %v", app.activeSessionTab())
	}
	// Cmd+Shift+] cycles to tab3.
	tester.Key(ui.Super|ui.Shift, ui.KeyBracketRight)
	if app.activeSessionTab() != tab3 {
		t.Fatalf("expected Cmd+Shift+] to cycle to tab3, got %v", app.activeSessionTab())
	}
	// Cmd+Shift+[ cycles back to tab2.
	tester.Key(ui.Super|ui.Shift, ui.KeyBracketLeft)
	if app.activeSessionTab() != tab2 {
		t.Fatalf("expected Cmd+Shift+[ to cycle back to tab2, got %v", app.activeSessionTab())
	}
	// Cmd+1 returns to split workspace tab (pane2 was active inside grp).
	tester.Key(ui.Super, ui.Key1)
	if app.activeSessionTab() != pane2 {
		t.Fatalf("expected Cmd+1 to switch back to grp/pane2, got %v", app.activeSessionTab())
	}
	// Cmd+W closes only the focused pane (pane2), keeping pane1 open.
	tester.Key(ui.Super, ui.KeyW)
	if app.findTabByID(pane2.id) != nil || app.findTabByID(pane1.id) == nil || app.activeSessionTab() != pane1 {
		t.Fatalf("expected Cmd+W to close only pane2 and focus pane1")
	}
	// Re-split grp and press Cmd+Shift+W to close the whole workspace tab at once.
	pane4 := &SessionTab{id: 5, kind: tabKindSSH, host: store.Host{ID: 5, Name: "h5"}, term: newTerm(), status: "connected", workspace: grp}
	grp.root = &terminalPaneLayout{first: grp.root, second: &terminalPaneLayout{pane: pane4}}
	app.tabs = append(app.tabs, pane4)
	app.activatePane(pane4)
	tester.Frame()
	tester.Key(ui.Super|ui.Shift, ui.KeyW)
	if app.findTabByID(pane1.id) != nil || app.findTabByID(pane4.id) != nil {
		t.Fatal("expected Cmd+Shift+W to close all panes in the active workspace tab")
	}
	if app.activeSessionTab() != tab2 && app.activeSessionTab() != tab3 {
		t.Fatalf("expected remaining workspace tab to become active, got %v", app.activeSessionTab())
	}
	if len(app.workspaceTabs()) != 2 {
		t.Fatalf("expected 2 remaining workspace tabs, got %d", len(app.workspaceTabs()))
	}
}

func TestClosePanePreservesSurvivingTabZeroState(t *testing.T) {
	app := newUnlockedTestApp(t)

	followCtx, followCancel := context.WithCancel(context.Background())
	defer followCancel()
	tab0Editor := &remoteTextEditor{cancel: func() {}}
	tab0Follow := &sftpFollowTask{ctx: followCtx, cancel: followCancel}
	tab0 := &SessionTab{id: 10, kind: tabKindSSH, status: "connected", host: store.Host{ID: 10, Name: "tab0"}}
	tab1 := &SessionTab{id: 11, kind: tabKindSSH, status: "connected", host: store.Host{ID: 11, Name: "tab1"}}
	tab2 := &SessionTab{id: 12, kind: tabKindSSH, status: "connected", host: store.Host{ID: 12, Name: "tab2"}}

	app.addWorkspaceTab(tab0)
	app.addWorkspaceTab(tab1)
	app.addWorkspaceTab(tab2)
	// Focus tab2 so tab0 is a non-active surviving background tab, then attach tab0's state.
	app.activatePane(tab2)
	tab0.remoteFiles = &remoteFilePanel{followTask: tab0Follow, editor: tab0Editor}
	if app.activeSessionTab() != tab2 {
		t.Fatalf("expected tab2 active, got %v", app.activeSessionTab())
	}

	// Close tab2; focus should move to tab1 without falsely treating tab0 as the departing tab.
	app.closePanes([]*SessionTab{tab2})
	if app.activeSessionTab() != tab1 {
		t.Fatalf("expected tab1 active after closing tab2, got %v", app.activeSessionTab())
	}
	if tab0.remoteFiles.editor != tab0Editor {
		t.Fatal("closing tab2 unexpectedly closed surviving tab0's remote text editor")
	}
	if tab0.remoteFiles.followTask != tab0Follow || followCtx.Err() != nil {
		t.Fatal("closing tab2 unexpectedly cancelled surviving tab0's SFTP follow task")
	}
}

func TestSplitInactivePaneDimming(t *testing.T) {
	app := newUnlockedTestApp(t)
	defer app.Shutdown()

	p1 := &SessionTab{id: 1, kind: tabKindSSH, status: "connected", host: store.Host{ID: 1, Name: "pane-1"}}
	p2 := &SessionTab{id: 2, kind: tabKindSSH, status: "connected", host: store.Host{ID: 2, Name: "pane-2"}}
	app.addWorkspaceTab(p1)

	// Single-pane tab is never dimmed.
	if app.isInactiveSplitPane(p1) {
		t.Fatal("single-pane tab should not be dimmed")
	}

	// Split layout dims only non-focused panes.
	group := p1.workspace
	group.root = &terminalPaneLayout{
		first:   &terminalPaneLayout{pane: p1},
		second:  &terminalPaneLayout{pane: p2},
		percent: 50,
	}
	p2.workspace = group
	app.tabs = append(app.tabs, p2)
	app.activatePane(p2)

	if !app.isInactiveSplitPane(p1) {
		t.Fatal("expected non-focused split pane p1 to be dimmed")
	}
	if app.isInactiveSplitPane(p2) {
		t.Fatal("expected focused split pane p2 not to be dimmed")
	}

	// Switching focus reverses dimming immediately.
	app.activatePane(p1)
	if app.isInactiveSplitPane(p1) || !app.isInactiveSplitPane(p2) {
		t.Fatal("expected dimming to follow active pane focus")
	}

	// Zooming disables inactive dimming.
	group.zoomed = p1
	if app.isInactiveSplitPane(p1) || app.isInactiveSplitPane(p2) {
		t.Fatal("expected zoomed workspace not to dim panes")
	}
}
