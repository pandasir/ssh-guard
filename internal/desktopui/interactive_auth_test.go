package desktopui

import (
	"context"
	"errors"
	"testing"
	"time"

	"ssh-guard/internal/sshproxy"

	"github.com/egoist/mygo/ui"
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

func TestInteractivePromptMultiQuestionEnterOnlySubmitsOnLastField(t *testing.T) {
	app := newUnlockedTestApp(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tab := &SessionTab{id: 1, dialAttempt: 1, dialCancel: cancel}
	app.tabs = []*SessionTab{tab}
	gotAnswers := make(chan []string, 1)
	go func() {
		ans, _ := app.promptSSHAuthentication(ctx, tab.id, 1, sshproxy.AuthChallenge{
			HostName:    "mfa-host",
			Endpoint:    "10.0.0.1:22",
			Instruction: "Enter password then OTP",
			Questions:   []string{"Password:", "OTP:"},
			Echo:        []bool{false, true},
		})
		gotAnswers <- ans
	}()
	waitCond(t, time.Second, func() bool {
		app.uiMu.Lock()
		defer app.uiMu.Unlock()
		return tab.authPrompt != nil
	}, "multi-question challenge")

	tester := ui.NewTester(app.View, 1000, 700)
	tester.Frame()
	if !tester.HasText("Enter password then OTP") {
		t.Fatalf("expected instruction text, got %v", tester.Texts())
	}
	tester.Type("my-pass")
	tester.Key(0, ui.KeyEnter)
	tester.Frame()
	// Must NOT have submitted yet on field 0!
	if tab.authPrompt == nil {
		t.Fatal("Enter on first question submitted incomplete multi-question challenge")
	}
	if err := tester.Click("OTP:"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	tester.Type("123456")
	tester.Key(0, ui.KeyEnter)
	tester.Frame()
	if tab.authPrompt != nil {
		t.Fatal("Enter on final question did not submit challenge")
	}
	ans := <-gotAnswers
	if len(ans) != 2 || ans[0] != "my-pass" || ans[1] != "123456" {
		t.Fatalf("unexpected submitted answers: %v", ans)
	}
}
