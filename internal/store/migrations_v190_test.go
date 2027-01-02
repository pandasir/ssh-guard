package store

import (
	"database/sql"
	"path/filepath"
	"testing"

	"ssh-guard/internal/crypto"
)

func TestV190UpgradePreservesV180DataAndRollsBack(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "v180.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	legacy := &Store{db: db}
	mustBackupExec(t, legacy, legacySchema)
	for _, migration := range migrations[:21] {
		mustBackupExec(t, legacy, migration)
	}
	mustBackupExec(t, legacy, "PRAGMA user_version = 21")
	vault := setupTestVault(t, legacy)
	env, err := vault.EncryptSecret([]byte("original password"))
	if err != nil {
		t.Fatal(err)
	}
	host := Host{Name: "original", Address: "example.org", Username: "ops", Port: 22,
		AuthType: AuthPassword, EncSecretDEK: env.EncDEK, EncSecretData: env.EncSecret}
	host.ID, err = testCredentialWriter(t, legacy, vault).CreateHost(&host)
	if err != nil {
		t.Fatal(err)
	}
	if err := legacy.UpsertKnownHost(&KnownHost{HostID: host.ID, Fingerprint: "original-pin"}); err != nil {
		t.Fatal(err)
	}
	id, err := legacy.SaveSnippet(t.Context(), vault, Snippet{Title: "disk", Scope: SnippetHost, HostID: host.ID}, []byte("df -h"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "upgrade.db")
	mustBackupExec(t, legacy, "VACUUM INTO ?", path)
	upgraded, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer upgraded.Close()
	assertAIDefaults(t, upgraded, vault)
	got, err := upgraded.GetHost(host.ID)
	if err != nil || got.Name != host.Name {
		t.Fatal("host after upgrade", err)
	}
	assertBackupSecret(t, vault, crypto.Envelope{EncDEK: got.EncSecretDEK, EncSecret: got.EncSecretData}, "original password")
	pin, err := upgraded.GetKnownHost(host.ID)
	if err != nil || pin.Fingerprint != "original-pin" || pin.Address != host.Address {
		t.Fatal("host key after upgrade", err)
	}
	snippet, command, err := upgraded.ReadSnippet(t.Context(), vault, id)
	defer crypto.Zeroize(command)
	if err != nil || !snippet.AppliesTo(host) || string(command) != "df -h" {
		t.Fatal("snippet after upgrade", err)
	}

	// A conflict after the singleton table is created must roll back its DDL too.
	mustBackupExec(t, legacy, "CREATE TABLE ai_source_policies (id INTEGER)")
	if err := legacy.migrate(); err == nil {
		t.Fatal("expected migration conflict")
	}
	var version, tables int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 21 {
		t.Fatalf("version after failed upgrade: %d, %v", version, err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM sqlite_schema WHERE name='ai_settings'`).Scan(&tables); err != nil || tables != 0 {
		t.Fatal("partial migration committed", err)
	}
}
