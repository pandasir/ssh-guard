package desktopui

import (
	"context"
	"errors"
	"testing"
	"time"

	"ssh-guard/internal/sshproxy"
)

func TestInteractivePromptOnlyCurrentTabCanSubmitAndLockCancels(t *testing.T) {
	app, err := NewApp(Options{DataDir: t.TempDir(), SkipLoadVT: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Shutdown()
	app.unlocked = true
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tab := &SessionTab{id: 1, dialAttempt: 1, dialCancel: cancel}
	other := &SessionTab{id: 2}
	app.tabs = []*SessionTab{tab, other}
	result := make(chan error, 1)
	go func() {
		_, err := app.promptSSHAuthentication(ctx, tab.id, 1, sshproxy.AuthChallenge{
			HostName: "test", Questions: []string{"OTP"}, Echo: []bool{false},
		})
		result <- err
	}()
	waitCond(t, time.Second, func() bool {
		app.uiMu.Lock()
		defer app.uiMu.Unlock()
		return tab.authPrompt != nil
	}, "SSH challenge")
	app.uiMu.Lock()
	dialog := tab.authPrompt
	dialog.answers[0] = "fixture-otp"
	app.activeTab = 1
	app.finishSSHAuthPrompt(tab, dialog, true)
	retained := tab.authPrompt == dialog
	app.LockVault("")
	app.uiMu.Unlock()
	if !retained || dialog.answers[0] != "" || tab.authPrompt != nil {
		t.Fatal("wrong tab submitted the prompt or lock retained its answer")
	}
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("lock did not cancel authentication: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("authentication survived vault lock")
	}
}
