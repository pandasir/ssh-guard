package store

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"ssh-guard/internal/crypto"
)

func TestSnippetUpgradeAndScope(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "vault.db")
	makeV110Database(t, path)
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, migration := range migrations[7:12] {
		if _, err := legacy.Exec(migration); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := legacy.Exec("PRAGMA user_version=12"); err != nil {
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	host, err := st.GetHost(1)
	if err != nil || host.Name != "old" {
		t.Fatalf("old host: %+v %v", host, err)
	}
	vault := crypto.NewVault()
	defer vault.Lock()
	meta, err := vault.Setup(backupTestMaster)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveVaultMeta(meta); err != nil {
		t.Fatal(err)
	}
	if snippets, err := st.ListSnippets(ctx, vault); err != nil || len(snippets) != 0 {
		t.Fatalf("old vault did not start with empty snippets: %+v %v", snippets, err)
	}
	if err := st.SaveHostLabel(GroupLabel, 0, "ops"); err != nil {
		t.Fatal(err)
	}
	groups, err := st.ListHostLabels(GroupLabel)
	if err != nil || len(groups) != 1 {
		t.Fatalf("host groups: %+v %v", groups, err)
	}
	host.GroupID = groups[0].ID
	if err := testCredentialWriter(t, st, vault).UpdateHost(host); err != nil {
		t.Fatal(err)
	}
	command := []byte("echo offline-test-marker")
	for _, scope := range []Snippet{
		{Title: "local", Tags: []string{" Ops ", "ops"}, Scope: SnippetHost, HostID: host.ID},
		{Title: "group", Scope: SnippetGroup, GroupID: host.GroupID},
	} {
		id, err := st.SaveSnippet(ctx, vault, scope, command)
		if err != nil {
			t.Fatal(err)
		}
		got, plain, err := st.ReadSnippet(ctx, vault, id)
		if err != nil || got.Title != scope.Title || !got.AppliesTo(*host) || got.AppliesTo(Host{}) || !bytes.Equal(plain, command) {
			t.Fatalf("unexpected scoped snippet: %+v err=%v", got, err)
		}
		crypto.Zeroize(plain)
		var storedDEK, storedCommand string
		if err := st.db.QueryRow("SELECT enc_cmd_dek,enc_cmd_data FROM snippets WHERE id=?", id).Scan(&storedDEK, &storedCommand); err != nil {
			t.Fatal(err)
		}
		if storedDEK == "" || storedCommand == "" || bytes.Contains([]byte(storedDEK+storedCommand), command) {
			t.Fatal("snippet persisted without a ciphertext envelope")
		}
	}
	if err := st.DeleteHost(host.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteHostLabel(GroupLabel, host.GroupID); err != nil {
		t.Fatal(err)
	}
	list, err := st.ListSnippets(ctx, vault)
	if err != nil || len(list) != 2 {
		t.Fatalf("retained snippets: %+v %v", list, err)
	}
	for _, snippet := range list {
		if snippet.HostID != 0 || snippet.GroupID != 0 || snippet.AppliesTo(Host{}) || snippet.AppliesTo(*host) {
			t.Fatalf("lost scope became global: %+v", snippet)
		}
	}
	vault.Lock()
	if _, err := st.ListSnippets(ctx, vault); !errors.Is(err, crypto.ErrVaultLocked) {
		t.Fatalf("locked list: %v", err)
	}
	if _, _, err := st.ReadSnippet(ctx, vault, list[0].ID); !errors.Is(err, crypto.ErrVaultLocked) {
		t.Fatalf("locked read: %v", err)
	}
	if _, err := st.SaveSnippet(ctx, vault, Snippet{Title: "locked", Scope: SnippetGlobal}, command); !errors.Is(err, crypto.ErrVaultLocked) {
		t.Fatalf("locked save: %v", err)
	}
}

func TestSnippetBackupRestoreAndRotation(t *testing.T) {
	ctx := t.Context()
	st, vault, host := backupTestSource(t)
	command := []byte("echo portable-snippet-marker")
	snippet := Snippet{Title: "portable", Tags: []string{"ops"}, Scope: SnippetHost, HostID: host.ID}
	id, err := st.SaveSnippet(ctx, vault, snippet, command)
	if err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(t.TempDir(), "v3.sshguard")
	if err := st.ExportVault(ctx, vault, backupTestPass, backup); err != nil {
		t.Fatal(err)
	}
	ciphertext, err := os.ReadFile(backup)
	if err != nil || len(ciphertext) < 17 || ciphertext[16] != 3 || bytes.Contains(ciphertext, command) {
		t.Fatalf("missing private v3 backup: %v", err)
	}
	wrapped := func() (string, string) {
		t.Helper()
		var dek, data string
		if err := st.db.QueryRow("SELECT enc_cmd_dek,enc_cmd_data FROM snippets WHERE id=?", id).Scan(&dek, &data); err != nil {
			t.Fatal(err)
		}
		return dek, data
	}
	beforeDEK, beforeData := wrapped()
	mustBackupExec(t, st, `CREATE TRIGGER reject_rotation BEFORE UPDATE ON vault_meta BEGIN SELECT RAISE(ABORT, 'fixture write failure'); END`)
	if err := st.RotateVault(ctx, vault, backupTestMaster, backupTestNext); err == nil {
		t.Fatal("rotation succeeded despite a verifier write error")
	}
	if dek, data := wrapped(); dek != beforeDEK || data != beforeData || !vault.IsUnlocked() {
		t.Fatal("failed rotation altered the snippet or locked the vault")
	}
	mustBackupExec(t, st, "DROP TRIGGER reject_rotation")
	if err := st.RotateVault(ctx, vault, backupTestMaster, backupTestNext); err != nil {
		t.Fatal(err)
	}
	if dek, data := wrapped(); dek == beforeDEK || data != beforeData {
		t.Fatal("rotation did not limit changes to the command DEK wrapper")
	}

	destination := backupTestStore(t)
	ciphertext[len(ciphertext)-1] ^= 1
	tampered := filepath.Join(t.TempDir(), "tampered.sshguard")
	if err := os.WriteFile(tampered, ciphertext, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := destination.RestoreVault(ctx, tampered, backupTestPass, backupTestNext); !errors.Is(err, crypto.ErrInvalidBackup) {
		t.Fatalf("tampered v3 restore: %v", err)
	}
	if err := checkVaultEmpty(ctx, destination.db); err != nil {
		t.Fatalf("tampered restore wrote partial records: %v", err)
	}
	if err := destination.RestoreVault(ctx, backup, backupTestPass, backupTestNext); err != nil {
		t.Fatal(err)
	}
	for _, db := range []*Store{st, destination} {
		meta, err := db.GetVaultMeta()
		if err != nil {
			t.Fatal(err)
		}
		if err := vault.Unlock(backupTestNext, meta); err != nil {
			t.Fatal(err)
		}
		got, plain, err := db.ReadSnippet(ctx, vault, id)
		equal := bytes.Equal(plain, command)
		crypto.Zeroize(plain)
		if err != nil || !equal || got.Title != snippet.Title || !got.AppliesTo(host) || len(got.Tags) != 1 || got.Tags[0] != snippet.Tags[0] {
			t.Fatalf("snippet did not survive rotation or restore: %+v %v", got, err)
		}
		vault.Lock()
	}
}
