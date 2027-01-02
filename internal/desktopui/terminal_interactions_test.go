package desktopui

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

func TestMultilinePastePreview(t *testing.T) {
	app := newUnlockedTestApp(t)
	defer app.Shutdown()

	tc := newTabConn(nil)
	defer tc.Close()
	term, err := terminal.New(terminal.Options{Conn: tc, Scrollback: 64 * 1024, NoBlink: true, NoExitMessage: true})
	if err != nil {
		t.Fatalf("terminal.New: %v", err)
	}
	tab := &SessionTab{id: 1, kind: tabKindSSH, conn: tc, term: term, status: "connected"}
	app.addWorkspaceTab(tab)

	// Single-line paste bypasses preview modal.
	single := transfer.TextData("echo hello")
	if intercepted := app.handleTerminalPaste(tab.id, 0, single); intercepted {
		t.Fatalf("expected single-line paste to pass through")
	}
	if app.pastePreview != nil {
		t.Fatalf("expected nil pastePreview for single-line paste")
	}

	// Multiline paste is intercepted and shows line count + first 3 lines.
	multi := transfer.TextData("line1\nline2\nline3\nline4\n")
	if intercepted := app.handleTerminalPaste(tab.id, 0, multi); !intercepted {
		t.Fatalf("expected multiline paste to be intercepted")
	}
	if app.pastePreview == nil || app.pastePreview.lineCount != 4 {
		t.Fatalf("unexpected pastePreview: %+v", app.pastePreview)
	}
	if !strings.Contains(app.pastePreview.preview, "line1\nline2\nline3") || !strings.Contains(app.pastePreview.preview, "其余 1 行") {
		t.Fatalf("unexpected preview text: %q", app.pastePreview.preview)
	}
	if !app.hasOtherBlockingModal(tab) {
		t.Fatalf("expected pastePreview to be a blocking modal")
	}

	tester := ui.NewTester(app.View, 1180, 760)
	tester.Frame()

	// Cancel clears buffer and restores focus.
	app.cancelPastePreview()
	if app.pastePreview != nil {
		t.Fatalf("expected pastePreview cleared on cancel")
	}
	if app.terminalFocus != tab.term {
		t.Fatalf("expected terminal focus restored after cancel")
	}

	// Confirm clears buffer and restores focus.
	app.handleTerminalPaste(tab.id, 0, multi)
	app.confirmPastePreview()
	if app.pastePreview != nil {
		t.Fatalf("expected pastePreview cleared on confirm")
	}
	if app.terminalFocus != tab.term {
		t.Fatalf("expected terminal focus restored after confirm")
	}

	// Vault lock clears pending multiline paste buffer.
	app.handleTerminalPaste(tab.id, 0, multi)
	app.LockVault("test")
	if app.pastePreview != nil {
		t.Fatalf("expected pastePreview cleared on vault lock")
	}
}

func TestPaneZoom(t *testing.T) {
	app := newUnlockedTestApp(t)
	defer app.Shutdown()

	tc1 := newTabConn(nil)
	defer tc1.Close()
	t1, err := terminal.New(terminal.Options{Conn: tc1, Scrollback: 64 * 1024, NoBlink: true, NoExitMessage: true})
	if err != nil {
		t.Fatalf("terminal.New 1: %v", err)
	}
	tc2 := newTabConn(nil)
	defer tc2.Close()
	t2, err := terminal.New(terminal.Options{Conn: tc2, Scrollback: 64 * 1024, NoBlink: true, NoExitMessage: true})
	if err != nil {
		t.Fatalf("terminal.New 2: %v", err)
	}

	pane1 := &SessionTab{id: 1, kind: tabKindSSH, conn: tc1, term: t1, status: "connected"}
	pane2 := &SessionTab{id: 2, kind: tabKindSSH, conn: tc2, term: t2, status: "connected"}
	app.addWorkspaceTab(pane1)

	// Single pane cannot zoom.
	app.toggleWorkspacePaneZoom()
	if app.isActivePaneZoomed() {
		t.Fatalf("expected single pane not to zoom")
	}

	// Attach pane2 as a split sibling.
	ws := pane1.workspace
	pane2.workspace = ws
	ws.root = &terminalPaneLayout{
		first:   &terminalPaneLayout{pane: pane1},
		second:  &terminalPaneLayout{pane: pane2},
		percent: 50,
	}
	app.tabs = append(app.tabs, pane2)
	app.focusTerminalPane(pane2)

	// Zoom focuses pane2 while keeping pane1 alive.
	app.toggleWorkspacePaneZoom()
	if !app.isActivePaneZoomed() || ws.zoomed != pane2 {
		t.Fatalf("expected pane2 zoomed")
	}
	if len(app.tabs) != 2 || pane1.status != "connected" {
		t.Fatalf("expected sibling pane preserved while zoomed")
	}

	tester := ui.NewTester(app.View, 1180, 760)
	tester.Frame()

	// Toggle off restores split layout.
	app.toggleWorkspacePaneZoom()
	if app.isActivePaneZoomed() || ws.zoomed != nil {
		t.Fatalf("expected zoom cleared on second toggle")
	}

	// Closing the zoomed pane clears zoom automatically and leaves sibling intact.
	app.toggleWorkspacePaneZoom()
	app.closeTabByID(pane2.id)
	if ws.zoomed != nil || len(app.tabs) != 1 || app.tabs[0] != pane1 {
		t.Fatalf("expected zoom cleared and pane1 remaining, zoomed=%v tabs=%d", ws.zoomed, len(app.tabs))
	}
}

func TestHostEnvSafeguard(t *testing.T) {
	if classifyEnvTag("prod") != envProd || classifyEnvTag("Production") != envProd || classifyEnvTag("us-prod") != envProd {
		t.Fatalf("expected prod tags classified as envProd")
	}
	if classifyEnvTag("staging") != envStaging || classifyEnvTag("pre") != envStaging || classifyEnvTag("stage-eu") != envStaging {
		t.Fatalf("expected staging tags classified as envStaging")
	}
	if classifyEnvTag("dev") != envNone || classifyEnvTag("web") != envNone {
		t.Fatalf("expected non-env tags classified as envNone")
	}

	app := newUnlockedTestApp(t)
	defer app.Shutdown()
	app.hostTags = []store.HostLabel{
		{ID: 10, Name: "staging"},
		{ID: 20, Name: "prod"},
		{ID: 30, Name: "dev"},
	}

	tc := newTabConn(nil)
	defer tc.Close()
	term, err := terminal.New(terminal.Options{Conn: tc, Scrollback: 64 * 1024, NoBlink: true, NoExitMessage: true})
	if err != nil {
		t.Fatalf("terminal.New: %v", err)
	}
	prodTab := &SessionTab{
		id: 1, kind: tabKindSSH, conn: tc, term: term, status: "connected",
		host: store.Host{ID: 1, Name: "api-1", TagIDs: []int64{10, 20}},
	}
	if app.hostEnvSeverity(prodTab) != envProd {
		t.Fatalf("expected prod to take precedence over staging")
	}
	stagingTab := &SessionTab{
		id: 2, kind: tabKindSSH,
		host: store.Host{ID: 2, Name: "stg-1", TagIDs: []int64{10, 30}},
	}
	if app.hostEnvSeverity(stagingTab) != envStaging {
		t.Fatalf("expected envStaging")
	}
	localTab := &SessionTab{id: 3, kind: tabKindLocal}
	if app.hostEnvSeverity(localTab) != envNone {
		t.Fatalf("expected local tab envNone")
	}

	app.addWorkspaceTab(prodTab)
	tester := ui.NewTester(app.View, 1180, 760)
	tester.Frame()
}

func TestTerminalOpenLinkURL(t *testing.T) {
	app := newUnlockedTestApp(t)
	defer app.Shutdown()

	var opened []string
	app.openURLFn = func(raw string) error {
		opened = append(opened, raw)
		return nil
	}

	tc := newTabConn(nil)
	defer tc.Close()
	term, err := terminal.New(terminal.Options{Conn: tc, Scrollback: 64 * 1024, NoBlink: true, NoExitMessage: true})
	if err != nil {
		t.Fatalf("terminal.New: %v", err)
	}
	tab := &SessionTab{id: 1, kind: tabKindSSH, conn: tc, term: term, status: "connected"}
	app.addWorkspaceTab(tab)

	// Safe https URL opens confirmation modal instead of launching immediately.
	if handled := app.handleTerminalOpenLink(tab.id, "https://example.com/docs"); !handled {
		t.Fatalf("expected https URL handled")
	}
	if app.openURLModal == nil || app.openURLModal.url != "https://example.com/docs" || len(opened) != 0 {
		t.Fatalf("expected confirmation modal without immediate open, modal=%+v opened=%v", app.openURLModal, opened)
	}

	tester := ui.NewTester(app.View, 1180, 760)
	tester.Frame()

	// Confirm launches OS browser and restores focus.
	app.confirmOpenURLModal()
	if app.openURLModal != nil || len(opened) != 1 || opened[0] != "https://example.com/docs" {
		t.Fatalf("expected URL opened on confirm, modal=%+v opened=%v", app.openURLModal, opened)
	}
	if app.terminalFocus != tab.term {
		t.Fatalf("expected terminal focus restored after confirm")
	}

	// Unsafe schemes are consumed without opening modal or browser.
	if handled := app.handleTerminalOpenLink(tab.id, "javascript:alert(1)"); !handled {
		t.Fatalf("expected javascript: scheme consumed safely")
	}
	if app.openURLModal != nil || len(opened) != 1 {
		t.Fatalf("expected unsafe scheme blocked")
	}
	if handled := app.handleTerminalOpenLink(tab.id, "file:///etc/passwd"); !handled {
		t.Fatalf("expected file:// scheme consumed safely")
	}
	if app.openURLModal != nil || len(opened) != 1 {
		t.Fatalf("expected file:// scheme blocked")
	}

	// Vault lock clears pending URL confirmation.
	app.handleTerminalOpenLink(tab.id, "http://127.0.0.1:8080")
	app.LockVault("test")
	if app.openURLModal != nil {
		t.Fatalf("expected openURLModal cleared on vault lock")
	}
}

func TestTerminalOpenLinkSFTP(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses POSIX paths")
	}
	// Unit-check remote path parsing first.
	if p, ok := parseTerminalRemotePath("/var/log/nginx/error.log:42:10", ""); !ok || p != "/var/log/nginx/error.log" {
		t.Fatalf("unexpected parsed absolute path: %q %v", p, ok)
	}
	if p, ok := parseTerminalRemotePath("./sub/app.go:12", "/srv/project"); !ok || p != "/srv/project/sub/app.go" {
		t.Fatalf("unexpected parsed relative path: %q %v", p, ok)
	}
	if _, ok := parseTerminalRemotePath("relative.txt", ""); ok {
		t.Fatalf("expected relative path without cwd rejected")
	}

	dir := t.TempDir()
	sub := filepath.Join(dir, "logs")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	logFile := filepath.Join(sub, "error.log")
	if err := os.WriteFile(logFile, []byte("err\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	app, pane := newEditorTestApp(t, dir)
	if pane.remoteFiles != nil {
		t.Fatalf("expected SFTP drawer initially closed")
	}

	// Clicking a file path with :line suffix opens the drawer and navigates to its parent directory.
	app.uiMu.Lock()
	handled := app.handleTerminalOpenLink(pane.id, logFile+":42")
	app.uiMu.Unlock()
	if !handled {
		t.Fatalf("expected remote path click handled")
	}
	waitCond(t, 3*time.Second, func() bool {
		app.uiMu.Lock()
		defer app.uiMu.Unlock()
		return pane.remoteFiles != nil && !pane.remoteFiles.busy && pane.remoteFiles.list.Path == sub
	}, "SFTP drawer navigated to parent directory of clicked file")

	// Ineligible local tab ignores file paths safely.
	app.uiMu.Lock()
	localTab := &SessionTab{id: 999, kind: tabKindLocal}
	app.tabs = append(app.tabs, localTab)
	localHandled := app.handleTerminalOpenLink(localTab.id, sub)
	app.uiMu.Unlock()
	if localHandled {
		t.Fatalf("expected local tab path click not handled as SFTP")
	}
}

func TestBackgroundCommandNotify(t *testing.T) {
	app := newUnlockedTestApp(t)
	defer app.Shutdown()

	tc1 := newTabConn(nil)
	defer tc1.Close()
	t1, err := terminal.New(terminal.Options{Conn: tc1, Scrollback: 64 * 1024, NoBlink: true, NoExitMessage: true})
	if err != nil {
		t.Fatalf("terminal.New 1: %v", err)
	}
	tc2 := newTabConn(nil)
	defer tc2.Close()
	t2, err := terminal.New(terminal.Options{Conn: tc2, Scrollback: 64 * 1024, NoBlink: true, NoExitMessage: true})
	if err != nil {
		t.Fatalf("terminal.New 2: %v", err)
	}

	tab1 := &SessionTab{id: 1, kind: tabKindSSH, conn: tc1, term: t1, status: "connected", host: store.Host{Name: "build-1"}}
	tab2 := &SessionTab{id: 2, kind: tabKindSSH, conn: tc2, term: t2, status: "connected", host: store.Host{Name: "db-1"}}
	app.addWorkspaceTab(tab1)
	app.addWorkspaceTab(tab2) // tab2 is now active; tab1 is inactive

	// Short command (<10s) does not trigger indicator.
	app.handleCommandCompletion(tab1, sshproxy.CommandCompletion{Duration: 4 * time.Second, ExitCode: 0, HasCode: true})
	if tab1.notifyState != "" {
		t.Fatalf("expected no notifyState for short command, got %q", tab1.notifyState)
	}
	app.pendingToasts = nil
	app.handleCommandCompletion(tab1, sshproxy.CommandCompletion{Duration: 2 * time.Second, HasCode: true, ExitCode: 2})
	if tab1.notifyState != "" || len(app.pendingToasts) != 0 {
		t.Fatal("short failures must not trigger long-command notifications")
	}

	// Long command (>=10s) on inactive tab sets "ok" dot and emits toast.
	app.pendingToasts = nil
	app.handleCommandCompletion(tab1, sshproxy.CommandCompletion{Duration: 15 * time.Second, ExitCode: 0, HasCode: true})
	if tab1.notifyState != "ok" || len(app.pendingToasts) != 1 {
		t.Fatalf("expected ok notifyState + 1 toast, got state=%q toasts=%d", tab1.notifyState, len(app.pendingToasts))
	}

	// Non-zero exit overrides to "err".
	app.handleCommandCompletion(tab1, sshproxy.CommandCompletion{Duration: 12 * time.Second, ExitCode: 2, HasCode: true})
	if tab1.notifyState != "err" {
		t.Fatalf("expected err notifyState, got %q", tab1.notifyState)
	}
	app.termPrefs.NotifyLongCmd = false
	app.pendingToasts = nil
	app.handleCommandCompletion(tab1, sshproxy.CommandCompletion{Duration: 20 * time.Second, HasCode: true, ExitCode: 2})
	if len(app.pendingToasts) != 0 {
		t.Fatal("notification preference ignored")
	}
	app.termPrefs.NotifyLongCmd = true

	// Active tab completion does not set dot.
	app.handleCommandCompletion(tab2, sshproxy.CommandCompletion{Duration: 20 * time.Second, ExitCode: 1, HasCode: true})
	if tab2.notifyState != "" {
		t.Fatalf("expected active tab not to set notifyState, got %q", tab2.notifyState)
	}

	tester := ui.NewTester(app.View, 1180, 760)
	tester.Frame()

	// Switching focus to tab1 clears its indicator dot.
	app.focusTerminalPane(tab1)
	if tab1.notifyState != "" {
		t.Fatalf("expected notifyState cleared on tab focus, got %q", tab1.notifyState)
	}

	// Bell on now-inactive tab2 sets "info" dot.
	app.handleTerminalBellOrNotify(tab2.id, "", "")
	if tab2.notifyState != "info" {
		t.Fatalf("expected info notifyState on bell, got %q", tab2.notifyState)
	}
	// A zoomed sibling is a background target even within the active group.
	tab2.workspace = tab1.workspace
	tab1.workspace.root = &terminalPaneLayout{first: tab1.workspace.root, second: &terminalPaneLayout{pane: tab2}}
	app.toggleWorkspacePaneZoom()
	app.handleCommandCompletion(tab2, sshproxy.CommandCompletion{Duration: 15 * time.Second})
	if tab2.notifyState != "ok" || tab1.notifyState != "" {
		t.Fatal("completion should belong to the hidden sibling")
	}
	app.focusTerminalPane(tab2)
	if tab2.notifyState != "" || tab1.workspace.zoomed != tab2 {
		t.Fatal("zoom did not follow completion focus")
	}
}
