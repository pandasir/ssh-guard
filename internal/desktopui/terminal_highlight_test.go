package desktopui

import (
	"testing"

	"ssh-guard/internal/store"
	"ssh-guard/internal/termhighlight"

	"github.com/egoist/mygo/plugins/terminal"
)

func TestTerminalHighlightPrecedenceAndToggle(t *testing.T) {
	app := newUnlockedTestApp(t)
	defer app.Shutdown()

	if err := app.store.SaveHostLabel(store.TagLabel, 0, "logs-tag"); err != nil {
		t.Fatalf("SaveHostLabel: %v", err)
	}
	tags, err := app.store.ListHostLabels(store.TagLabel)
	if err != nil || len(tags) != 1 {
		t.Fatalf("ListHostLabels: %+v (err=%v)", tags, err)
	}
	if err := app.store.SetTagHighlightScheme(tags[0].ID, termhighlight.SchemeLogs); err != nil {
		t.Fatalf("SetTagHighlightScheme: %v", err)
	}
	if err := app.loadHosts(); err != nil {
		t.Fatalf("loadHosts: %v", err)
	}

	// Global default is linux
	if got := app.termPrefs.HighlightScheme; got != termhighlight.SchemeLinux {
		t.Fatalf("default HighlightScheme = %q, want linux", got)
	}

	tc := newTabConn(nil)
	defer tc.Close()
	term, err := terminal.New(terminal.Options{Conn: tc, Scrollback: 64 * 1024, NoBlink: true, NoExitMessage: true})
	if err != nil {
		t.Fatalf("terminal.New: %v", err)
	}
	defer term.Close()

	// 1. Tag binding overrides global default when host inherits
	tab := &SessionTab{
		id:     1,
		kind:   tabKindSSH,
		host:   store.Host{ID: 10, Name: "app-1", TagIDs: []int64{tags[0].ID}},
		conn:   tc,
		term:   term,
		status: "connected",
	}
	app.addWorkspaceTab(tab)
	app.attachTabHighlighter(tab)

	if got := app.resolveTabHighlightScheme(tab); got != termhighlight.SchemeLogs {
		t.Fatalf("tag precedence: got %q, want logs", got)
	}
	if tab.highlighter == nil || tab.highlighter.snap.Load().engine.Scheme() != termhighlight.SchemeLogs {
		t.Fatalf("highlighter not bound with logs scheme")
	}

	// 2. Host binding overrides tag binding
	tab.host.HighlightScheme = termhighlight.SchemeNetwork
	app.refreshTabHighlighter(tab)
	if got := app.resolveTabHighlightScheme(tab); got != termhighlight.SchemeNetwork {
		t.Fatalf("host precedence: got %q, want network", got)
	}

	// 3. Toggle active tab switches to off without losing terminal focus
	verBefore := tab.highlighter.snap.Load().version
	app.toggleActiveTabHighlight()
	if got := app.resolveTabHighlightScheme(tab); got != termhighlight.SchemeOff {
		t.Fatalf("after first toggle: got %q, want off", got)
	}
	if app.terminalFocus != tab.term {
		t.Fatalf("toggle did not retain terminal focus")
	}
	if tab.highlighter.snap.Load().version <= verBefore {
		t.Fatalf("toggle did not bump highlighter version for repaint")
	}

	// 4. Second toggle restores inherited scheme (network)
	app.toggleActiveTabHighlight()
	if got := app.resolveTabHighlightScheme(tab); got != termhighlight.SchemeNetwork {
		t.Fatalf("after second toggle: got %q, want network", got)
	}

	// 5. Local shell tab ignores host/tag bindings and uses global default
	localTab := &SessionTab{id: 2, kind: tabKindLocal, term: term, status: "connected"}
	if got := app.resolveTabHighlightScheme(localTab); got != termhighlight.SchemeLinux {
		t.Fatalf("local tab scheme = %q, want global linux", got)
	}
}

func TestHighlightPreferencesRulesModalAndVaultLockCleanup(t *testing.T) {
	app := newUnlockedTestApp(t)
	defer app.Shutdown()

	// Save highlight preferences via modal and verify persistence
	app.openTerminalPrefsModal()
	if app.termPrefsModal == nil {
		t.Fatal("expected termPrefsModal open")
	}
	app.termPrefsModal.highlightScheme = termhighlight.SchemeNetwork
	app.termPrefsModal.highlightAltScreen = true
	app.saveTerminalPrefsModal(app.termPrefsModal)
	if app.termPrefs.HighlightScheme != termhighlight.SchemeNetwork || !app.termPrefs.HighlightAltScreen {
		t.Fatalf("saved prefs mismatch: %+v", app.termPrefs)
	}

	// Reload preferences into a fresh App sharing the same dataDir
	app2 := newUnlockedTestAppAtDir(t, app.dataDir)
	defer app2.Shutdown()
	if app2.termPrefs.HighlightScheme != termhighlight.SchemeNetwork || !app2.termPrefs.HighlightAltScreen {
		t.Fatalf("reloaded prefs mismatch: %+v", app2.termPrefs)
	}

	// Open highlight rules modal, reject invalid regex, then save valid rule
	app.openHighlightRulesModal()
	if app.highlightModal == nil || !app.hasOtherBlockingModal(nil) {
		t.Fatal("expected highlightModal open and blocking")
	}
	app.highlightModal.name = "Bad"
	app.highlightModal.pattern = "[unclosed"
	app.highlightModal.matchMode = termhighlight.MatchModeRegex
	app.saveHighlightRuleModal(app.highlightModal)
	if app.highlightModal.err == "" {
		t.Fatal("expected validation error for invalid regex")
	}

	app.highlightModal.name = "Alert"
	app.highlightModal.pattern = "ALERT-[0-9]+"
	app.highlightModal.matchMode = termhighlight.MatchModeRegex
	app.highlightModal.colorSlot = termhighlight.SlotDanger
	app.highlightModal.dim = true
	app.highlightModal.overrideFG = true
	app.saveHighlightRuleModal(app.highlightModal)
	if app.highlightModal.err != "" || len(app.highlightRules) != 1 || !app.highlightRules[0].Dim {
		t.Fatalf("expected 1 saved dimmed rule, err=%q rules=%+v", app.highlightModal.err, app.highlightRules)
	}
	app.highlightModal.loadRule(app.highlightRules[0])
	if !app.highlightModal.dim {
		t.Fatal("expected loadRule to restore dim flag")
	}

	// Vault lock must close highlight modal and clear in-memory rules
	app.LockVault("test lock")
	if app.highlightModal != nil || len(app.highlightRules) != 0 || len(app.tagHighlightMap) != 0 {
		t.Fatalf("lockVault did not clean up highlight state: modal=%v rules=%d tags=%d",
			app.highlightModal, len(app.highlightRules), len(app.tagHighlightMap))
	}
}

func TestHostModalHighlightSchemeAndMenuSync(t *testing.T) {
	app := newUnlockedTestApp(t)
	defer app.Shutdown()

	app.openAddHostModal()
	app.hostModal.name = "db-01"
	app.hostModal.username = "ops"
	app.hostModal.address = "10.0.0.2"
	app.hostModal.port = "22"
	app.hostModal.authType = store.AuthPassword
	app.hostModal.password = "secret"
	app.hostModal.highlightScheme = termhighlight.SchemeLogs
	app.saveHostForm()
	if app.hostOpen || app.hostModal.errMsg != "" {
		t.Fatalf("saveHostForm failed: open=%v err=%q", app.hostOpen, app.hostModal.errMsg)
	}
	if len(app.hosts) != 1 || app.hosts[0].HighlightScheme != termhighlight.SchemeLogs {
		t.Fatalf("host HighlightScheme not persisted: %+v", app.hosts)
	}

	app.openEditHostModal(app.hosts[0])
	if app.hostModal.highlightScheme != termhighlight.SchemeLogs {
		t.Fatalf("openEditHostModal did not load highlightScheme: %q", app.hostModal.highlightScheme)
	}
	app.closeHostModal()

	// Menu state reflects active tab highlight scheme
	app.appMenu = app.buildAppMenu("darwin")
	tc := newTabConn(nil)
	defer tc.Close()
	term, err := terminal.New(terminal.Options{Conn: tc, Scrollback: 64 * 1024, NoBlink: true, NoExitMessage: true})
	if err != nil {
		t.Fatalf("terminal.New: %v", err)
	}
	defer term.Close()
	tab := &SessionTab{id: 1, kind: tabKindSSH, host: app.hosts[0], conn: tc, term: term, status: "connected"}
	app.addWorkspaceTab(tab)
	app.attachTabHighlighter(tab)
	app.syncAppMenu()

	st := app.computeMenuState()
	if !st.canHighlight || st.highlightScheme != termhighlight.SchemeLogs {
		t.Fatalf("unexpected menuState: canHighlight=%v scheme=%q", st.canHighlight, st.highlightScheme)
	}
}

func newUnlockedTestAppAtDir(t *testing.T, dir string) *App {
	t.Helper()
	app, err := NewApp(Options{DataDir: dir, SkipLoadVT: true})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	app.unlocked = true
	return app
}
