package store

import (
	"context"
	"errors"
	"strings"
	"testing"

	"ssh-guard/internal/crypto"
)

func TestCommandHistoryByIDs(t *testing.T) {
	s, v, host := backupTestSource(t)
	ctx := t.Context()
	for _, cmd := range []string{"ls", "uptime", "df -h", "whoami"} {
		if err := s.AppendCommand(ctx, v, host, []byte(cmd)); err != nil {
			t.Fatal(err)
		}
	}
	all, err := s.CommandHistory(ctx, v, host)
	if err != nil || len(all) != 4 {
		t.Fatal("missing fixture history", err)
	}
	defer ClearHistoryBuffers(all)
	// Simulate an older, now ineligible entry and a damaged, unrelated one.
	old, err := v.EncryptSecret([]byte(" secret command"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE command_history SET enc_cmd_dek=?, enc_cmd_data=? WHERE id=?", old.EncDEK, old.EncSecret, all[1].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE command_history SET enc_cmd_data='invalid' WHERE id=?", all[2].ID); err != nil {
		t.Fatal(err)
	}
	for _, ids := range [][]int64{nil, {}, {0, -1}} {
		if got, err := s.CommandHistoryByIDs(ctx, v, host, ids); err != nil || len(got) != 0 {
			t.Fatal("empty selection read history", err)
		}
	}
	ids := []int64{all[3].ID, all[1].ID, all[0].ID, all[3].ID}
	got, err := s.CommandHistoryByIDs(ctx, v, host, ids)
	defer ClearHistoryBuffers(got)
	if err != nil || len(got) != 2 || got[0].ID != all[0].ID || string(got[0].Command) != "whoami" ||
		got[1].ID != all[3].ID || string(got[1].Command) != "ls" {
		t.Fatal("expected only eligible selected commands in history order", err)
	}
	other := host
	other.Username = "other"
	if got, err := s.CommandHistoryByIDs(ctx, v, other, ids); err != nil || len(got) != 0 {
		t.Fatal("history crossed host identities", err)
	}
	if got, err := s.CommandHistoryByIDs(ctx, v, host, []int64{all[0].ID, all[2].ID}); !errors.Is(err, crypto.ErrCorruptedCipher) || got != nil {
		t.Fatal("damaged selection returned partial history", err)
	}
	if err := s.DeleteCommandHistory(ctx, v, host, all[0].ID); err != nil {
		t.Fatal(err)
	}
	if got, err := s.CommandHistoryByIDs(ctx, v, host, []int64{all[0].ID}); err != nil || len(got) != 0 {
		t.Fatal("deleted command returned", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if got, err := s.CommandHistoryByIDs(cancelled, v, host, ids); !errors.Is(err, context.Canceled) || got != nil {
		t.Fatal("cancelled read returned history", err)
	}
	v.Lock()
	if got, err := s.CommandHistoryByIDs(ctx, v, host, ids); !errors.Is(err, crypto.ErrVaultLocked) || got != nil {
		t.Fatal("locked vault returned history", err)
	}
}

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
