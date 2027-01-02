package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"ssh-guard/internal/crypto"
)

func TestRotateProtectedRecordingAndGuardRule(t *testing.T) {
	s, v, _ := backupTestSource(t)
	dek := bytes.Repeat([]byte{42}, 32)
	wrapped, err := v.WrapRecordingKey("recording", dek)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.UnwrapRecordingKey("other", wrapped); !errors.Is(err, crypto.ErrCorruptedCipher) {
		t.Fatalf("wrong ID: %v", err)
	}
	rule, err := v.EncryptSecret([]byte("dangerous.*"))
	if err != nil {
		t.Fatal(err)
	}
	mustBackupExec(t, s, `INSERT INTO recordings (id,host_id,host_name,file_path,started_at,format,enc_dek) VALUES ('recording',1,'host','recording.cast.enc',CURRENT_TIMESTAMP,'encrypted',?)`, wrapped)
	mustBackupExec(t, s, `INSERT INTO guard_rules (name,action,enc_pattern_dek,enc_pattern_data) VALUES ('rule','block',?,?)`, rule.EncDEK, rule.EncSecret)
	mustBackupExec(t, s, `UPDATE guard_rules SET enc_pattern_dek = 'bad'`)
	if err := s.RotateVault(t.Context(), v, backupTestMaster, backupTestNext); !errors.Is(err, crypto.ErrCorruptedCipher) {
		t.Fatalf("bad rule: %v", err)
	}
	var current string
	if err := s.db.QueryRow(`SELECT enc_dek FROM recordings WHERE id='recording'`).Scan(&current); err != nil || current != wrapped {
		t.Fatalf("rollback: %v", err)
	}
	mustBackupExec(t, s, `UPDATE guard_rules SET enc_pattern_dek = ?`, rule.EncDEK)
	if err := s.RotateVault(t.Context(), v, backupTestMaster, backupTestNext); err != nil {
		t.Fatal(err)
	}
	meta, err := s.GetVaultMeta()
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Unlock(backupTestNext, meta); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow(`SELECT enc_dek FROM recordings WHERE id='recording'`).Scan(&current); err != nil {
		t.Fatal(err)
	}
	unwrapped, err := v.UnwrapRecordingKey("recording", current)
	if err != nil || !bytes.Equal(unwrapped, dek) {
		t.Fatalf("new recording key: %v", err)
	}
	crypto.Zeroize(unwrapped)
	var updated crypto.Envelope
	if err := s.db.QueryRow(`SELECT enc_pattern_dek,enc_pattern_data FROM guard_rules`).Scan(&updated.EncDEK, &updated.EncSecret); err != nil {
		t.Fatal(err)
	}
	if updated.EncSecret != rule.EncSecret || updated.EncDEK == rule.EncDEK {
		t.Fatal("unexpected rule rewrap")
	}
	assertBackupSecret(t, v, updated, "dangerous.*")
}

func TestRotationPreparationRunsAfterPasswordValidation(t *testing.T) {
	s, v, _ := backupTestSource(t)
	called := false
	prepare := func(ctx context.Context) error {
		called = true
		_, err := s.db.ExecContext(ctx, `INSERT INTO audit_logs (event_type) VALUES ('PREPARE_TEST')`)
		return err
	}
	if err := s.RotateVaultPrepared(t.Context(), v, "wrong-password", backupTestNext, prepare); !errors.Is(err, crypto.ErrInvalidMasterKey) {
		t.Fatalf("invalid password: %v", err)
	}
	if called {
		t.Fatal("preparation ran before password validation")
	}
	if err := s.RotateVaultPrepared(t.Context(), v, backupTestMaster, backupTestNext, prepare); err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("preparation did not run")
	}
}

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
	private.ID, err = testCredentialWriter(t, s, v).CreateHost(&private)
	if err != nil {
		t.Fatal(err)
	}
	if err := testCredentialWriter(t, s, v).SaveSSHKey(SSHKey{Name: "shared", Secret: *inline, Pass: *pass}); err != nil {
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

func TestProtectedWritesRejectStaleVaultRevision(t *testing.T) {
	for _, kind := range []string{"recording", "rule", "ai"} {
		t.Run(kind, func(t *testing.T) {
			s, v, host := backupTestSource(t)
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
			go func() {
				switch kind {
				case "recording":
					result <- s.CreateEncryptedRecording(signal, v, &Recording{ID: "stale", HostID: host.ID, HostName: host.Name, FilePath: "stale", StartedAt: time.Now()}, bytes.Repeat([]byte{1}, 32))
				case "rule":
					result <- s.SaveGuardRule(signal, v, GuardRule{Name: "rule", Action: "block", Pattern: "pattern"})
				case "ai":
					result <- s.SaveAISettings(signal, v, AISettings{Policy: "allow", BaseURL: aiTestURL, Model: aiTestModel}, []byte(aiTestKey), false)
				}
			}()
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
				t.Fatalf("stale write: %v", err)
			}
			var count int
			query := map[string]string{
				"recording": "SELECT count(*) FROM recordings WHERE id='stale'",
				"rule":      "SELECT count(*) FROM guard_rules",
				"ai":        "SELECT count(*) FROM ai_settings WHERE revision > 0",
			}[kind]
			if err := s.db.QueryRow(query).Scan(&count); err != nil || count != 0 {
				t.Fatalf("stale row: %d %v", count, err)
			}
		})
	}
}

func TestProtectedWritesRejectKeyRotatedByAnotherStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vault.db")
	primary, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { primary.Close() })
	other, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { other.Close() })
	current, stale := crypto.NewVault(), crypto.NewVault()
	t.Cleanup(current.Lock)
	t.Cleanup(stale.Lock)
	meta, err := current.Setup(backupTestMaster)
	if err != nil {
		t.Fatal(err)
	}
	if err := primary.SaveVaultMeta(meta); err != nil {
		t.Fatal(err)
	}
	if err := stale.Unlock(backupTestMaster, meta); err != nil {
		t.Fatal(err)
	}

	ctx := t.Context()
	rule := GuardRule{Name: "original", Action: "confirm", Pattern: "fixture"}
	if err := other.SaveGuardRule(ctx, stale, rule); err != nil {
		t.Fatal(err)
	}
	rules, err := other.ListGuardRules(ctx, stale)
	if err != nil || len(rules) != 1 {
		t.Fatalf("initial rules: %v, %v", rules, err)
	}
	rule = rules[0]
	if err := primary.RotateVault(ctx, current, backupTestMaster, backupTestNext); err != nil {
		t.Fatal(err)
	}

	rec := &Recording{ID: "fixture", HostID: 1, HostName: "fixture", FilePath: "fixture.cast.enc", StartedAt: time.Now()}
	key := bytes.Repeat([]byte{42}, 32)
	if err := other.CreateEncryptedRecording(ctx, stale, rec, key); !errors.Is(err, ErrVaultChanged) {
		t.Fatalf("stale recording key: %v", err)
	}
	if _, err := primary.GetRecording(rec.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stale recording was committed: %v", err)
	}
	if err := other.SaveGuardRule(ctx, stale, GuardRule{Name: "new", Action: "confirm", Pattern: "fixture"}); !errors.Is(err, ErrVaultChanged) {
		t.Fatalf("stale rule insert: %v", err)
	}
	if err := other.SaveAISettings(ctx, stale, AISettings{Policy: "disabled"}, nil, false); !errors.Is(err, ErrVaultChanged) {
		t.Fatalf("stale AI settings: %v", err)
	}
	if _, err := other.SaveSnippet(ctx, stale, Snippet{Title: "stale", Scope: SnippetGlobal}, []byte("echo fixture")); !errors.Is(err, ErrVaultChanged) {
		t.Fatalf("stale snippet insert: %v", err)
	}
	rule.Pattern = "updated"
	if err := other.SaveGuardRule(ctx, stale, rule); !errors.Is(err, ErrVaultChanged) {
		t.Fatalf("stale rule update: %v", err)
	}

	meta, err = other.GetVaultMeta()
	if err != nil {
		t.Fatal(err)
	}
	if err := stale.Unlock(backupTestNext, meta); err != nil {
		t.Fatal(err)
	}
	rules, err = primary.ListGuardRules(ctx, stale)
	if err != nil || len(rules) != 1 || rules[0].Pattern != "fixture" {
		t.Fatalf("stale writes changed the rotated rules: %v, %v", rules, err)
	}
	if err := other.SaveGuardRule(ctx, stale, rule); err != nil {
		t.Fatalf("rule update after unlocking with the new key: %v", err)
	}
	if err := other.CreateEncryptedRecording(ctx, stale, rec, key); err != nil {
		t.Fatalf("recording creation after unlocking with the new key: %v", err)
	}
	saved, err := primary.GetRecording(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	dek, err := stale.UnwrapRecordingKey(rec.ID, saved.EncDEK)
	defer crypto.Zeroize(dek)
	if err != nil || !bytes.Equal(dek, key) {
		t.Fatalf("new recording key could not be unwrapped: %v", err)
	}
}

func TestCredentialWritesRejectRotatedVaultAndRollback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vault.db")
	primary, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer primary.Close()
	current := setupTestVault(t, primary)
	other, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	meta, err := other.GetVaultMeta()
	if err != nil {
		t.Fatal(err)
	}
	stale := crypto.NewVault()
	defer stale.Lock()
	if err := stale.Unlock(backupTestMaster, meta); err != nil {
		t.Fatal(err)
	}
	writer := testCredentialWriter(t, other, stale)
	secret, err := stale.EncryptSecret([]byte("before rotation"))
	if err != nil {
		t.Fatal(err)
	}
	host := Host{Name: "original", Address: "one.test", Port: 22, Username: "user", AuthType: AuthPassword,
		EncSecretDEK: secret.EncDEK, EncSecretData: secret.EncSecret}
	host.ID, err = writer.CreateHost(&host)
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.SaveSSHKey(SSHKey{Name: "original", Secret: *secret}); err != nil {
		t.Fatal(err)
	}
	if err := primary.RotateVault(t.Context(), current, backupTestMaster, backupTestNext); err != nil {
		t.Fatal(err)
	}

	// An edit begun before rotation must not put back the old wrapping.
	host.Name = "edited"
	if err := writer.UpdateHost(&host); !errors.Is(err, ErrVaultChanged) {
		t.Fatalf("stale update: %v", err)
	}
	// Even a brand new operation in the other instance still uses the old unlock.
	writer = testCredentialWriter(t, other, stale)
	secret, err = stale.EncryptSecret([]byte("after rotation"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.CreateHost(&Host{Name: "stale", Address: "two.test", Port: 22, Username: "user",
		AuthType: AuthPassword, EncSecretDEK: secret.EncDEK, EncSecretData: secret.EncSecret}); !errors.Is(err, ErrVaultChanged) {
		t.Fatalf("stale host: %v", err)
	}
	for _, id := range []int64{0, 1} {
		if err := writer.SaveSSHKey(SSHKey{ID: id, Name: "stale", Secret: *secret}); !errors.Is(err, ErrVaultChanged) {
			t.Fatalf("stale key %d: %v", id, err)
		}
	}
	batch := []ImportHost{
		{Host: Host{Name: "first", Address: "first.test", Port: 22, Username: "user", AuthType: AuthPending}},
		{Host: Host{Name: "second", Address: "second.test", Port: 22, Username: "user"}, Key: &SSHKey{Name: "imported", Secret: *secret}},
	}
	if err := writer.ImportHosts(t.Context(), batch); !errors.Is(err, ErrVaultChanged) {
		t.Fatalf("stale batch: %v", err)
	}
	if hosts, err := primary.ListHosts(); err != nil || len(hosts) != 1 || hosts[0].Name != "original" {
		t.Fatalf("stale writes changed host inventory, count=%d err=%v", len(hosts), err)
	}
	if keys, err := primary.ListSSHKeys(); err != nil || len(keys) != 1 || keys[0].Name != "original" {
		t.Fatalf("stale writes changed key inventory, count=%d err=%v", len(keys), err)
	}
	meta, err = other.GetVaultMeta()
	if err != nil {
		t.Fatal(err)
	}
	if err := stale.Unlock(backupTestNext, meta); err != nil {
		t.Fatal(err)
	}
	if err := writer.UpdateHost(&host); !errors.Is(err, crypto.ErrVaultLocked) {
		t.Fatalf("old writer survived re-unlock: %v", err)
	}
	fresh, err := other.GetHost(host.ID)
	if err != nil {
		t.Fatal(err)
	}
	fresh.Notes = "after re-unlock"
	if err := testCredentialWriter(t, other, stale).UpdateHost(fresh); err != nil {
		t.Fatal(err)
	}
	if err := primary.ExportVault(t.Context(), stale, backupTestPass, filepath.Join(t.TempDir(), "vault.sshguard")); err != nil {
		t.Fatalf("backup after rejected writes: %v", err)
	}
}

func TestBeginImmediateWaitsForConcurrentWALWriter(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "wal-immediate.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	v := crypto.NewVault()
	meta, err := v.Setup(backupTestMaster)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Lock()
	if err := s.SaveVaultMeta(meta); err != nil {
		t.Fatal(err)
	}

	// Open an independent SQLite writer holding a WAL write transaction briefly.
	other, err := sql.Open("sqlite", "file:"+dbPath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()

	tx, err := other.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`INSERT INTO audit_logs(host_id, host_name, event_type, severity, client_ip, detail) VALUES (0, 'other', 'TEST', 'INFO', '127.0.0.1', 'brief write')`); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}

	// Release the competing write transaction after 150ms.
	go func() {
		time.Sleep(150 * time.Millisecond)
		_ = tx.Commit()
	}()

	// With BEGIN IMMEDIATE, RotateVault waits for busy_timeout instead of immediately
	// failing with SQLITE_BUSY on a deferred read-to-write lock upgrade.
	if err := s.RotateVault(context.Background(), v, backupTestMaster, backupTestNext); err != nil {
		t.Fatalf("RotateVault failed under concurrent WAL writer: %v", err)
	}
}
