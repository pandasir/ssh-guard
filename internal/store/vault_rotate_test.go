package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"ssh-guard/internal/crypto"
)

func TestRotateVaultAtomicAndCompatibleWithEarlierBackup(t *testing.T) {
	s, v, h := backupTestSource(t)
	inline, err := v.EncryptSecret([]byte("fixture-inline-private-key"))
	if err != nil {
		t.Fatal(err)
	}
	pass, err := v.EncryptSecret([]byte("fixture-key-passphrase"))
	if err != nil {
		t.Fatal(err)
	}
	private := Host{Name: "inline", Address: "example.net", Port: 22, Username: "user",
		AuthType: AuthPrivateKey, EncSecretDEK: inline.EncDEK, EncSecretData: inline.EncSecret,
		EncPassDEK: pass.EncDEK, EncPassData: pass.EncSecret}
	private.ID, err = s.CreateHost(&private)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSSHKey(SSHKey{Name: "shared", Secret: *inline, Pass: *pass}); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(t.TempDir(), "before-rotation")
	if err := s.ExportVault(t.Context(), v, backupTestPass, backup); err != nil {
		t.Fatal(err)
	}
	meta, err := s.GetVaultMeta()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RotateVault(t.Context(), v, "incorrect-password", backupTestNext); !errors.Is(err, crypto.ErrInvalidMasterKey) {
		t.Fatalf("incorrect current password: %v", err)
	}
	mustBackupExec(t, s, `CREATE TRIGGER reject_rotation BEFORE UPDATE ON vault_meta BEGIN SELECT RAISE(ABORT, 'fixture write failure'); END`)
	if err := s.RotateVault(t.Context(), v, backupTestMaster, backupTestNext); err == nil {
		t.Fatal("rotation succeeded despite a verifier write error")
	}
	mustBackupExec(t, s, "DROP TRIGGER reject_rotation")
	mustBackupExec(t, s, "UPDATE ssh_keys SET enc_pass_dek = 'broken' WHERE id = 1")
	if err := s.RotateVault(t.Context(), v, backupTestMaster, backupTestNext); !errors.Is(err, crypto.ErrCorruptedCipher) {
		t.Fatalf("rotation with corrupted wrapping: %v", err)
	}
	mustBackupExec(t, s, "UPDATE ssh_keys SET enc_pass_dek = ? WHERE id = 1", pass.EncDEK)
	before, err := s.GetHost(h.ID)
	if err != nil || before.EncSecretDEK != h.EncSecretDEK || !v.IsUnlocked() {
		t.Fatalf("unsuccessful rotation modified or locked vault: %v", err)
	}
	stored, err := s.GetVaultMeta()
	if err != nil || *stored != *meta {
		t.Fatalf("unsuccessful rotation modified verifier: %v", err)
	}
	if err := s.RotateVault(t.Context(), v, backupTestMaster, backupTestNext); err != nil {
		t.Fatal(err)
	}
	if v.IsUnlocked() {
		t.Fatal("rotation left active vault unlocked")
	}
	dbPath := ""
	if err := s.db.QueryRow("SELECT file FROM pragma_database_list WHERE name = 'main'").Scan(&dbPath); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	stored, err = reopened.GetVaultMeta()
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Unlock(backupTestMaster, stored); !errors.Is(err, crypto.ErrInvalidMasterKey) {
		t.Fatalf("previous master password: %v", err)
	}
	if err := v.Unlock(backupTestNext, stored); err != nil {
		t.Fatal(err)
	}
	host, err := reopened.GetHost(h.ID)
	if err != nil || host.EncSecretDEK == h.EncSecretDEK || host.EncSecretData != h.EncSecretData {
		t.Fatalf("host credential did not rewrap as expected: %v", err)
	}
	assertBackupSecret(t, v, crypto.Envelope{EncDEK: host.EncSecretDEK, EncSecret: host.EncSecretData}, "fixture-host-password")
	rekeyed, err := reopened.GetHost(private.ID)
	if err != nil || rekeyed.EncSecretData != inline.EncSecret || rekeyed.EncPassData != pass.EncSecret {
		t.Fatalf("inline key ciphertext changed: %v", err)
	}
	assertBackupSecret(t, v, crypto.Envelope{EncDEK: rekeyed.EncSecretDEK, EncSecret: rekeyed.EncSecretData}, "fixture-inline-private-key")
	assertBackupSecret(t, v, crypto.Envelope{EncDEK: rekeyed.EncPassDEK, EncSecret: rekeyed.EncPassData}, "fixture-key-passphrase")
	shared, err := reopened.GetSSHKey(1)
	if err != nil || shared.Secret.EncSecret != inline.EncSecret || shared.Pass.EncSecret != pass.EncSecret {
		t.Fatalf("shared key ciphertext changed: %v", err)
	}
	assertBackupSecret(t, v, shared.Secret, "fixture-inline-private-key")
	assertBackupSecret(t, v, shared.Pass, "fixture-key-passphrase")
	if err := backupTestStore(t).RestoreVault(t.Context(), backup, backupTestPass, backupTestMaster); err != nil {
		t.Fatalf("backup made before rotation no longer restores: %v", err)
	}
}

type signalVaultRead struct {
	context.Context
	reading chan struct{}
}

func (c *signalVaultRead) Done() <-chan struct{} {
	select {
	case <-c.reading:
	default:
		close(c.reading)
	}
	return c.Context.Done()
}

func TestRotationBlockedOnDatabaseDoesNotSurviveLockAndUnlock(t *testing.T) {
	s, v, h := backupTestSource(t)
	meta, err := s.GetVaultMeta()
	if err != nil {
		t.Fatal(err)
	}
	conn, err := s.db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	signal := &signalVaultRead{ctx, make(chan struct{})}
	result := make(chan error, 1)
	go func() { result <- s.RotateVault(signal, v, backupTestMaster, backupTestNext) }()
	select {
	case <-signal.reading:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	v.Lock()
	if err := v.Unlock(backupTestMaster, meta); err != nil {
		t.Fatal(err)
	}
	conn.Close()
	if err := <-result; !errors.Is(err, crypto.ErrVaultLocked) {
		t.Fatalf("stale rotation after lock/unlock: %v", err)
	}
	host, err := s.GetHost(h.ID)
	if err != nil || host.EncSecretDEK != h.EncSecretDEK {
		t.Fatalf("aborted rotation changed DEK: %v", err)
	}
	stored, err := s.GetVaultMeta()
	if err != nil || *stored != *meta {
		t.Fatalf("aborted rotation changed verifier: %v", err)
	}
}
