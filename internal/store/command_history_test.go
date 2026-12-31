package store

import (
	"errors"
	"strings"
	"testing"

	"ssh-guard/internal/crypto"
)

func TestHistoryAndWorkspaceVaultLifecycle(t *testing.T) {
	s, v, host := backupTestSource(t)
	ctx := t.Context()
	const command = "journalctl --since yesterday"
	const name = "private layout"
	ws := Workspace{Name: name, Groups: []WorkspacePane{{HostID: host.ID, Address: host.Address, Username: host.Username, Port: host.Port}}}
	if err := s.SaveWorkspace(ctx, v, ws); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveWorkspace(ctx, v, ws); !errors.Is(err, ErrWorkspaceChanged) {
		t.Fatal("concurrent duplicate was accepted", err)
	}
	workspaces, err := s.ListWorkspaces(ctx, v)
	if err != nil || len(workspaces) != 1 || workspaces[0].Name != name {
		t.Fatal("workspace missing", err)
	}
	stale := workspaces[0]
	if err := s.SaveWorkspace(ctx, v, stale); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteWorkspace(ctx, v, stale); !errors.Is(err, ErrWorkspaceChanged) {
		t.Fatalf("stale workspace delete: %v", err)
	}
	for _, cmd := range []string{" echo hide", "psql postgres://user:word@server", "curl -H 'Authorization: Bearer SECRET'", "mysql -pSECRET", "secret=hidden", "echo one\nsecond", "OPTS=hi cmd", command} {
		if err := s.AppendCommand(ctx, v, host, []byte(cmd)); err != nil {
			t.Fatal(err)
		}
	}
	var layout, payload string
	var count int
	if err := s.db.QueryRow(`SELECT w.enc_layout_data,h.enc_cmd_data,count(*) FROM workspaces w, command_history h`).Scan(&layout, &payload, &count); err != nil || count != 1 || strings.Contains(layout, name) || strings.Contains(payload, command) {
		t.Fatalf("plaintext or sensitive row persisted: count=%d err=%v", count, err)
	}
	if err := s.RotateVault(ctx, v, backupTestMaster, backupTestNext); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CommandHistory(ctx, v, host); !errors.Is(err, crypto.ErrVaultLocked) {
		t.Fatalf("locked history: %v", err)
	}
	if _, err := s.ListWorkspaces(ctx, v); !errors.Is(err, crypto.ErrVaultLocked) {
		t.Fatalf("locked workspaces: %v", err)
	}
	meta, err := s.GetVaultMeta()
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Unlock(backupTestNext, meta); err != nil {
		t.Fatal(err)
	}
	restored, err := s.ListWorkspaces(ctx, v)
	if err != nil || len(restored) != 1 || restored[0].Name != name {
		t.Fatal("workspace after rotation", err)
	}
	history, err := s.CommandHistory(ctx, v, host)
	if err != nil || len(history) != 1 || string(history[0].Command) != command {
		t.Fatal("history after rotation", err)
	}
	ClearHistoryBuffers(history)
	other := host
	other.Username = "other"
	if err := testCredentialWriter(t, s, v).UpdateHost(&other); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendCommand(ctx, v, host, []byte(command)); err != nil {
		t.Fatal(err)
	}
	if got, err := s.CommandHistory(ctx, v, other); err != nil || len(got) != 0 {
		t.Fatal("old connection leaked history across host edit", err)
	}
}
