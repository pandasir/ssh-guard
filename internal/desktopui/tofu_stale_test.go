package desktopui

import (
	"errors"
	"testing"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"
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
