package desktopui

import (
	"testing"
	"time"

	"ssh-guard/internal/sshproxy"

	"github.com/egoist/mygo/ui"
)

func TestGuardConfirmationFocusSwitchExpiryAndLock(t *testing.T) {
	app := newUnlockedTestApp(t)
	connection := newTabConn(nil)
	connection.live = &sshproxy.LiveSession{}
	tab := &SessionTab{id: 1, dialAttempt: 1, conn: connection}
	other := &SessionTab{id: 2}
	app.tabs = []*SessionTab{tab, other}
	request := sshproxy.GuardConfirmation{ID: "request", Deadline: time.Now().Add(120 * time.Millisecond), Command: "danger", RuleName: "test"}
	app.presentGuardConfirmation(tab.id, 1, connection, request)
	if tab.guardPrompt == nil || app.terminalShouldAutoFocus(tab) {
		t.Fatal("prompt did not take focus")
	}
	dialog := tab.guardPrompt
	app.activeTab = 1
	if !app.terminalShouldAutoFocus(other) {
		t.Fatal("prompt blocked another tab")
	}
	app.resolveGuardPrompt(tab, dialog, true)
	if dialog.busy {
		t.Fatal("inactive tab submitted confirmation")
	}
	waitCond(t, 2*time.Second, func() bool { app.uiMu.Lock(); defer app.uiMu.Unlock(); return tab.guardPrompt == nil }, "guard timeout")
	app.activeTab = 0
	request.Deadline = time.Now().Add(time.Minute)
	app.presentGuardConfirmation(tab.id, 1, connection, request)
	if tab.guardPrompt == nil {
		t.Fatal("second prompt missing")
	}
	connection.mu.Lock()
	connection.live = nil
	connection.mu.Unlock()
	app.LockVault("test")
	if tab.guardPrompt != nil {
		t.Fatal("lock retained guard prompt")
	}
}

func TestGuardConfirmationRejectsStaleAttempt(t *testing.T) {
	app := newUnlockedTestApp(t)
	connection := newTabConn(nil)
	connection.live = &sshproxy.LiveSession{}
	tab := &SessionTab{id: 1, dialAttempt: 2, conn: connection}
	app.tabs = []*SessionTab{tab}
	app.presentGuardConfirmation(1, 1, connection, sshproxy.GuardConfirmation{ID: "stale", Deadline: time.Now().Add(time.Minute)})
	if tab.guardPrompt != nil {
		t.Fatal("old attempt displayed prompt")
	}
	connection.mu.Lock()
	connection.live = nil
	connection.mu.Unlock()
}

func TestGuardConfirmationRendersCountdownAndCommandBox(t *testing.T) {
	app := newUnlockedTestApp(t)
	connection := newTabConn(nil)
	connection.live = &sshproxy.LiveSession{}
	defer func() {
		connection.mu.Lock()
		connection.live = nil
		connection.mu.Unlock()
	}()
	tab := &SessionTab{id: 1, dialAttempt: 1, conn: connection}
	tab.host.Name = "prod-db"
	app.tabs = []*SessionTab{tab}
	app.presentGuardConfirmation(tab.id, 1, connection, sshproxy.GuardConfirmation{
		ID:       "req-countdown",
		Deadline: time.Now().Add(15 * time.Second),
		Command:  "rm -rf /tmp/demo",
		RuleName: "危险删除",
	})
	tester := ui.NewTester(app.View, 1000, 700)
	tester.Frame()
	if !tester.HasText("rm -rf /tmp/demo") || !tester.HasText("剩余 ") {
		t.Fatalf("expected command preview and countdown badge, got %v", tester.Texts())
	}
}
