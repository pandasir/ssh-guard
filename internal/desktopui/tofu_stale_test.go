package desktopui

import (
	"errors"
	"testing"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

func TestTOFURejectsStaleJumpEndpoint(t *testing.T) {
	app, err := NewApp(Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Shutdown()
	app.unlocked = true
	jump := &store.Host{Name: "jump", Address: "jump.example", Port: 22, Username: "ops", AuthType: store.AuthPassword}
	jump.ID, err = app.store.CreateHost(jump)
	if err != nil {
		t.Fatal(err)
	}
	target := &store.Host{Name: "target", Address: "target.example", Port: 22, Username: "ops", AuthType: store.AuthPassword, JumpIDs: []int64{jump.ID}}
	target.ID, err = app.store.CreateHost(target)
	if err != nil {
		t.Fatal(err)
	}
	tab := &SessionTab{id: 1, dialAttempt: 2, host: *target}
	app.tabs = []*SessionTab{tab}
	app.enqueueTofu(&tofuItem{tabID: tab.id, attempt: tab.dialAttempt, endpoint: sshproxy.HostEndpoint{ID: jump.ID, Address: jump.Address, Port: jump.Port}})
	jump.Port = 2200
	if err := app.store.UpdateHost(jump); err != nil {
		t.Fatal(err)
	}
	app.confirmActiveTofu()
	if app.tofuPending != nil {
		t.Fatal("stale prompt remained active")
	}
	if _, err := app.store.GetKnownHost(jump.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("stale endpoint was persisted: %v", err)
	}
}

func TestTOFUModalKeyHintQueueAndCopy(t *testing.T) {
	app := newUnlockedTestApp(t)
	app.enqueueTofu(&tofuItem{
		tabID:       1,
		attempt:     1,
		endpoint:    sshproxy.HostEndpoint{Name: "web", Address: "10.0.0.1", Port: 22},
		keyType:     "ssh-rsa",
		fingerprint: "SHA256:TESTRSAFP",
		expectedFP:  "SHA256:OLDFP",
		message:     "mismatch",
		isMismatch:  true,
	})
	app.enqueueTofu(&tofuItem{
		tabID:       2,
		attempt:     1,
		endpoint:    sshproxy.HostEndpoint{Name: "db", Address: "10.0.0.2", Port: 22},
		keyType:     "ssh-ed25519",
		fingerprint: "SHA256:DBFP",
		message:     "new",
	})
	tester := ui.NewTester(app.View, 1000, 700)
	tester.Frame()
	if !tester.HasText("另有 1 项待验证") {
		t.Fatalf("expected queue count indicator, got %v", tester.Texts())
	}
	if !tester.HasText("ssh_host_rsa_key.pub") {
		t.Fatalf("expected RSA key hint in ssh-keygen command, got %v", tester.Texts())
	}
	if err := tester.Click("复制指纹"); err != nil {
		t.Fatalf("click copy fingerprint: %v", err)
	}
	tester.Frame()
	if got := tester.Clipboard(); got != "SHA256:TESTRSAFP" {
		t.Fatalf("clipboard fingerprint = %q, want SHA256:TESTRSAFP", got)
	}
}
