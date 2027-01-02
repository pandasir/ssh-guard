package store

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ssh-guard/internal/crypto"

	"golang.org/x/crypto/ssh"
)

const memoryFixture = `{"project":"/srv/memory-project-742","note":"unusual-deployment-note-fixture"}`

func trustMemoryHost(t *testing.T, s *Store, h *Host) KnownHost {
	t.Helper()
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	h.KnownHostFP = ssh.FingerprintSHA256(key)
	pin := KnownHost{HostID: h.ID, Address: h.Address, Port: h.Port, KeyType: key.Type(), Fingerprint: h.KnownHostFP, PublicKeyBase64: base64.StdEncoding.EncodeToString(key.Marshal())}
	if err := s.UpsertKnownHost(&pin); err != nil {
		t.Fatal(err)
	}
	return pin
}

func readMemory(t *testing.T, s *Store, v *crypto.Vault, h Host) HostMemory {
	t.Helper()
	row, err := s.ReadHostMemory(t.Context(), v, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { clear(row.Data) })
	return row
}

func writeMemory(t *testing.T, s *Store, v *crypto.Vault, prior HostMemory, enabled bool, data json.RawMessage) HostMemory {
	t.Helper()
	row, err := s.WriteHostMemory(t.Context(), v, prior, enabled, data)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { clear(row.Data) })
	return row
}

func TestHostMemoryUpgradeIsEmptyAndAtomic(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "legacy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	legacy := &Store{db: db}
	mustBackupExec(t, legacy, legacySchema)
	for _, migration := range migrations[:24] {
		mustBackupExec(t, legacy, migration)
	}
	mustBackupExec(t, legacy, "PRAGMA user_version = 24")
	v := setupTestVault(t, legacy)
	h := Host{Name: "site", Address: "example.org", Port: 22, Username: "web", AuthType: AuthAgent}
	h.ID, err = testCredentialWriter(t, legacy, v).CreateHost(&h)
	if err != nil {
		t.Fatal(err)
	}
	trustMemoryHost(t, legacy, &h)
	if err := legacy.AppendCommand(t.Context(), v, h, []byte("uptime")); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "upgrade.db")
	mustBackupExec(t, legacy, "VACUUM INTO ?", path)
	upgraded, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer upgraded.Close()
	if row := readMemory(t, upgraded, v, h); row.ID != 0 || row.Revision != 0 || row.Enabled || row.Data != nil {
		t.Fatal("memory was populated by migration")
	}
	if entries, err := upgraded.CommandHistory(t.Context(), v, h); err != nil || len(entries) != 1 {
		t.Fatal("lost existing command history", err)
	} else {
		ClearHistoryBuffers(entries)
	}
	mustBackupExec(t, legacy, `CREATE TRIGGER clear_memory_after_trust_change AFTER UPDATE ON known_hosts BEGIN SELECT 1; END`)
	if err := legacy.migrate(); err == nil {
		t.Fatal("migration conflict was ignored")
	}
	var version, count int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 24 {
		t.Fatal("failed migration advanced schema", err)
	}
	if err := db.QueryRow(`SELECT (SELECT count(*) FROM sqlite_schema WHERE name='ai_host_memory') + (SELECT count(*) FROM pragma_table_info('hosts') WHERE name='memory_generation')`).Scan(&count); err != nil || count != 0 {
		t.Fatal("partial schema left behind", err)
	}
}

func TestHostMemoryIdentityAndTrust(t *testing.T) {
	ctx := t.Context()
	s, v, h := backupTestSource(t)
	if _, err := s.ReadHostMemory(ctx, v, h); !errors.Is(err, ErrHostMemoryUntrusted) {
		t.Fatal("untrusted host accepted", err)
	}
	pin := trustMemoryHost(t, s, &h)
	empty := readMemory(t, s, v, h)
	if _, err := s.WriteHostMemory(ctx, v, empty, false, []byte(memoryFixture)); !errors.Is(err, ErrHostMemoryChanged) {
		t.Fatal("created a disabled document")
	}
	row := writeMemory(t, s, v, empty, true, []byte(memoryFixture))
	writer := testCredentialWriter(t, s, v)
	h.Name = "new label"
	if err := writer.UpdateHost(&h); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertKnownHost(&pin); err != nil {
		t.Fatal(err)
	}
	if got := readMemory(t, s, v, h); got.ID != row.ID || !got.Enabled || string(got.Data) != memoryFixture {
		t.Fatal("name or identical pin erased data")
	}
	for _, change := range []string{"user", "port", "address"} {
		before := h
		switch change {
		case "user":
			h.Username = "web"
		case "port":
			h.Port = 2222
		case "address":
			h.Address = "new.example.org"
		}
		if err := writer.UpdateHost(&h); err != nil {
			t.Fatal(err)
		}
		if has, err := s.HasHostMemory(ctx, h.ID); has || err != nil {
			t.Fatalf("%s kept an old row: %v", change, err)
		}
		if _, err := s.ReadHostMemory(ctx, v, before); !errors.Is(err, ErrHostMemoryUntrusted) {
			t.Fatal("stale identity accepted", err)
		}
		if err := s.CheckHostMemory(ctx, v, row); !errors.Is(err, ErrHostMemoryChanged) {
			t.Fatal("stale reference accepted", err)
		}
		pin = trustMemoryHost(t, s, &h)
		row = writeMemory(t, s, v, readMemory(t, s, v, h), true, []byte(memoryFixture))
	}
	if err := s.DeleteKnownHost(h.ID); err != nil {
		t.Fatal(err)
	}
	if has, err := s.HasHostMemory(ctx, h.ID); has || err != nil {
		t.Fatal("trust removal retained data", err)
	}
	if err := s.UpsertKnownHost(&pin); err != nil {
		t.Fatal(err)
	}
	if _, err := s.WriteHostMemory(ctx, v, row, true, nil); !errors.Is(err, ErrHostMemoryChanged) {
		t.Fatal("reattached stale data", err)
	}
	empty = readMemory(t, s, v, h)
	if err := s.DeleteKnownHost(h.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertKnownHost(&pin); err != nil {
		t.Fatal(err)
	}
	if _, err := s.WriteHostMemory(ctx, v, empty, true, nil); !errors.Is(err, ErrHostMemoryChanged) {
		t.Fatal("replayed initial enable after trust reset", err)
	}
	writeMemory(t, s, v, readMemory(t, s, v, h), true, []byte(memoryFixture))
	previous := h
	pin = trustMemoryHost(t, s, &h)
	if _, err := s.ReadHostMemory(ctx, v, previous); !errors.Is(err, ErrHostMemoryUntrusted) {
		t.Fatal("accepted former key", err)
	}
	if got := readMemory(t, s, v, h); got.ID != 0 {
		t.Fatal("different key kept the old document")
	}
	writeMemory(t, s, v, readMemory(t, s, v, h), true, []byte(memoryFixture))
	bad := pin
	bad.PublicKeyBase64 = "broken"
	if err := s.UpsertKnownHost(&bad); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadHostMemory(ctx, v, h); !errors.Is(err, ErrHostMemoryUntrusted) {
		t.Fatal("accepted a fingerprint without its key", err)
	}
	if err := s.UpsertKnownHost(&pin); err != nil {
		t.Fatal(err)
	}
	if got := readMemory(t, s, v, h); got.ID != 0 {
		t.Fatal("key bytes changed without cleaning data")
	}
	writeMemory(t, s, v, readMemory(t, s, v, h), true, []byte(memoryFixture))
	if err := s.DeleteHost(h.ID); err != nil {
		t.Fatal(err)
	}
	if has, err := s.HasHostMemory(ctx, h.ID); has || err != nil {
		t.Fatal("cascade failed", err)
	}
	id, err := writer.CreateHost(&h)
	if err != nil || id == h.ID {
		t.Fatal("rebuild host", err)
	}
	h.ID, pin.HostID = id, id
	if err := s.UpsertKnownHost(&pin); err != nil {
		t.Fatal(err)
	}
	if got := readMemory(t, s, v, h); got.ID != 0 {
		t.Fatal("recreated host inherited memory")
	}
}

func TestHostMemoryCASAndDispatch(t *testing.T) {
	ctx := t.Context()
	s, v, h := backupTestSource(t)
	trustMemoryHost(t, s, &h)
	var dbPath string
	if err := s.db.QueryRow(`SELECT file FROM pragma_database_list WHERE name='main'`).Scan(&dbPath); err != nil {
		t.Fatal(err)
	}
	other, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	empty := readMemory(t, s, v, h)
	has, err := other.HasHostMemory(ctx, h.ID)
	if err != nil || has {
		t.Fatal("new host already enabled")
	}
	row := writeMemory(t, s, v, empty, true, []byte(memoryFixture))
	if row.ID < 1 || row.Revision != 1 || !row.Enabled {
		t.Fatal("first enable lacks version")
	}
	clear(row.Data)
	row.Data = nil
	if err := other.CheckHostMemory(ctx, v, row); err != nil {
		t.Fatal("check needed the plaintext", err)
	}
	results := make(chan error, 2)
	for _, window := range []*Store{s, other} {
		go func() {
			written, err := window.WriteHostMemory(ctx, v, row, true, []byte(`{"project":"revised"}`))
			clear(written.Data)
			results <- err
		}()
	}
	a, b := <-results, <-results
	if a != nil && b != nil || !errors.Is(errors.Join(a, b), ErrHostMemoryChanged) {
		t.Fatalf("concurrent outcomes: %v %v", a, b)
	}
	if err := s.CheckHostMemory(ctx, v, row); !errors.Is(err, ErrHostMemoryChanged) {
		t.Fatal("edited reference still usable", err)
	}
	if err := s.ClearHostMemory(ctx, v, row); !errors.Is(err, ErrHostMemoryChanged) {
		t.Fatal("stale clear succeeded", err)
	}
	winner := readMemory(t, s, v, h)
	if winner.Revision != 2 || winner.ID != row.ID {
		t.Fatal("wrong winner")
	}
	off := writeMemory(t, other, v, winner, false, nil)
	if off.Enabled || !bytes.Equal(off.Data, winner.Data) {
		t.Fatal("disable lost the retained data")
	}
	if err := s.CheckHostMemory(ctx, v, off); !errors.Is(err, ErrHostMemoryChanged) {
		t.Fatal("disabled reference usable", err)
	}
	on := writeMemory(t, s, v, off, true, nil)
	if !on.Enabled || on.Revision != 4 || !bytes.Equal(on.Data, winner.Data) {
		t.Fatal("re-enable changed retained contents")
	}
	if err := other.ClearHostMemory(ctx, v, on); err != nil {
		t.Fatal(err)
	}
	for _, stale := range []HostMemory{empty, winner, on} {
		if _, err := s.WriteHostMemory(ctx, v, stale, true, []byte(memoryFixture)); !errors.Is(err, ErrHostMemoryChanged) {
			t.Fatal("revived deleted memory", err)
		}
	}
	fresh := writeMemory(t, s, v, readMemory(t, s, v, h), true, nil)
	if fresh.ID <= row.ID || fresh.Revision != 1 || string(fresh.Data) != "{}" {
		t.Fatal("fresh enable reused the old row")
	}
	if err := other.ClearHostMemory(ctx, v, on); !errors.Is(err, ErrHostMemoryChanged) {
		t.Fatal("old clear removed new row", err)
	}
}

func TestHostMemoryChecksCommitVersionsAndUnlock(t *testing.T) {
	ctx := t.Context()
	s, v, h := backupTestSource(t)
	trustMemoryHost(t, s, &h)
	row := readMemory(t, s, v, h)
	inventory, err := s.InventoryRevision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var ai int64
	row.ExpectedAIRevision, row.ExpectedInventoryRevision = &ai, &inventory
	mustBackupExec(t, s, `UPDATE hosts SET notes='updated' WHERE id=?`, h.ID)
	if _, err := s.WriteHostMemory(ctx, v, row, true, nil); !errors.Is(err, ErrHostMemoryChanged) {
		t.Fatal("old inventory accepted", err)
	}
	inventory, err = s.InventoryRevision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveAISettings(ctx, v, AISettings{Policy: "disabled"}, nil, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.WriteHostMemory(ctx, v, row, true, nil); !errors.Is(err, ErrHostMemoryChanged) {
		t.Fatal("old AI policy accepted", err)
	}
	ai++
	row = writeMemory(t, s, v, row, true, []byte(memoryFixture))
	if row.ExpectedAIRevision != nil || row.ExpectedInventoryRevision != nil {
		t.Fatal("retained old preconditions")
	}
	ai++
	row.ExpectedAIRevision = &ai
	row = writeMemory(t, s, v, row, false, nil)
	row = writeMemory(t, s, v, row, true, nil)
	meta, err := s.GetVaultMeta()
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"read", "write", "clear", "check"} {
		prior := readMemory(t, s, v, h)
		conn, err := s.db.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		waiting := &signalVaultRead{ctx, make(chan struct{})}
		finished := make(chan error, 1)
		go func() {
			var err error
			switch kind {
			case "read":
				_, err = s.ReadHostMemory(waiting, v, h)
			case "write":
				_, err = s.WriteHostMemory(waiting, v, prior, true, []byte(`{"stale":true}`))
			case "clear":
				err = s.ClearHostMemory(waiting, v, prior)
			case "check":
				err = s.CheckHostMemory(waiting, v, prior)
			}
			finished <- err
		}()
		select {
		case <-waiting.reading:
		case <-time.After(5 * time.Second):
			conn.Close()
			t.Fatal("operation did not wait for database")
		}
		v.Lock()
		if err := v.Unlock(backupTestMaster, meta); err != nil {
			conn.Close()
			t.Fatal(err)
		}
		conn.Close()
		if err := <-finished; !errors.Is(err, crypto.ErrVaultLocked) {
			t.Fatalf("%s crossed lock: %v", kind, err)
		}
	}
	if got := readMemory(t, s, v, h); got.ID != row.ID || got.Revision != row.Revision || !bytes.Equal(got.Data, row.Data) {
		t.Fatal("late write changed the row")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	fresh := readMemory(t, s, v, h)
	if _, err := s.WriteHostMemory(cancelled, v, fresh, true, nil); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled write succeeded", err)
	}
}

func memoryEnvelope(t *testing.T, s *Store, hostID int64) crypto.Envelope {
	t.Helper()
	var env crypto.Envelope
	if err := s.db.QueryRow(`SELECT enc_memory_dek,enc_memory_data FROM ai_host_memory WHERE host_id=?`, hostID).Scan(&env.EncDEK, &env.EncSecret); err != nil {
		t.Fatal(err)
	}
	return env
}

func TestHostMemoryBoundedEncryptedAndIsolated(t *testing.T) {
	ctx := t.Context()
	s, v, h := backupTestSource(t)
	pin := trustMemoryHost(t, s, &h)
	other := h
	id, err := testCredentialWriter(t, s, v).CreateHost(&other)
	if err != nil {
		t.Fatal(err)
	}
	other.ID, pin.HostID = id, id
	if err := s.UpsertKnownHost(&pin); err != nil {
		t.Fatal(err)
	}
	empty := readMemory(t, s, v, h)
	for _, bad := range []string{"null", "[]", `{"name":"a","name":"b"}`, "{\xff}"} {
		if _, err := s.WriteHostMemory(ctx, v, empty, true, []byte(bad)); !errors.Is(err, ErrHostMemoryInvalid) {
			t.Fatalf("invalid JSON accepted: %v", err)
		}
	}
	data := append([]byte(memoryFixture), bytes.Repeat([]byte(" "), MaxHostMemoryDataBytes-len(memoryFixture))...)
	row := writeMemory(t, s, v, empty, true, data)
	data[0] = 'z'
	if row.Data[0] != '{' {
		t.Fatal("data borrowed from caller")
	}
	large := append(bytes.Clone(row.Data), ' ')
	if _, err := s.WriteHostMemory(ctx, v, row, true, large); !errors.Is(err, ErrHostMemoryTooLarge) {
		t.Fatal("oversized document accepted", err)
	}
	if got := readMemory(t, s, v, h); !bytes.Equal(row.Data, got.Data) || got.Revision != 1 {
		t.Fatal("byte limit changed valid data")
	}
	env := memoryEnvelope(t, s, h.ID)
	plain, err := v.DecryptSecret(&env)
	if err != nil || len(plain) != MaxHostMemoryBytes {
		t.Fatalf("plaintext size: %d, %v", len(plain), err)
	}
	clear(plain)
	var dbPath string
	if err := s.db.QueryRow(`SELECT file FROM pragma_database_list WHERE name='main'`).Scan(&dbPath); err != nil {
		t.Fatal(err)
	}
	for _, filename := range []string{dbPath, dbPath + "-wal"} {
		raw, err := os.ReadFile(filename)
		if err != nil {
			t.Fatal(err)
		}
		for _, marker := range []string{"memory-project-742", "unusual-deployment-note-fixture"} {
			if bytes.Contains(raw, []byte(marker)) {
				t.Fatal("memory plaintext found on disk")
			}
		}
	}
	before := readMemory(t, s, v, other)
	if before.ID != 0 {
		t.Fatal("same endpoint and key inherited another host's memory")
	}
	second := writeMemory(t, s, v, before, true, []byte(`{"project":"other"}`))
	mustBackupExec(t, s, `UPDATE ai_host_memory SET enc_memory_dek=?,enc_memory_data=? WHERE host_id=?`, env.EncDEK, env.EncSecret, other.ID)
	broken, err := s.ReadHostMemory(ctx, v, other)
	if !errors.Is(err, crypto.ErrCorruptedCipher) || broken.ID != second.ID || broken.Data != nil || broken.Enabled {
		t.Fatal("wrong-host envelope released", err)
	}
	if err := s.CheckHostMemory(ctx, v, second); !errors.Is(err, ErrHostMemoryChanged) {
		t.Fatal("swapped key not detected", err)
	}
	if _, err := s.WriteHostMemory(ctx, v, broken, true, nil); !errors.Is(err, crypto.ErrCorruptedCipher) {
		t.Fatal("overwrote corrupt data", err)
	}
	if err := s.ClearHostMemory(ctx, v, broken); err != nil {
		t.Fatal(err)
	}
	if got := readMemory(t, s, v, h); got.ID != row.ID || !bytes.Equal(got.Data, row.Data) {
		t.Fatal("other host was affected")
	}
	mustBackupExec(t, s, `UPDATE ai_host_memory SET enc_memory_data=zeroblob(?) WHERE host_id=?`, 2*MaxHostMemoryBytes, h.ID)
	if err := s.CheckHostMemory(ctx, v, row); !errors.Is(err, ErrHostMemoryChanged) {
		t.Fatal("damaged data retained a dispatchable reference", err)
	}
	broken, err = s.ReadHostMemory(ctx, v, h)
	if !errors.Is(err, crypto.ErrCorruptedCipher) || broken.ID != row.ID || broken.Data != nil {
		t.Fatal("unbounded damaged row", err)
	}
	if err := s.ClearHostMemory(ctx, v, broken); err != nil {
		t.Fatal(err)
	}
}

func TestHostMemoryRotationRollbackAndRestore(t *testing.T) {
	ctx := t.Context()
	s, v, h := backupTestSource(t)
	trustMemoryHost(t, s, &h)
	row := writeMemory(t, s, v, readMemory(t, s, v, h), true, []byte(memoryFixture))
	env := memoryEnvelope(t, s, h.ID)
	meta, err := s.GetVaultMeta()
	if err != nil {
		t.Fatal(err)
	}
	other := crypto.NewVault()
	defer other.Lock()
	if err := other.Unlock(backupTestMaster, meta); err != nil {
		t.Fatal(err)
	}
	stale := readMemory(t, s, other, h)
	mustBackupExec(t, s, `UPDATE ai_host_memory SET enc_memory_dek='broken'`)
	if err := s.RotateVault(ctx, v, backupTestMaster, backupTestNext); !errors.Is(err, crypto.ErrCorruptedCipher) {
		t.Fatal("bad memory wrapper allowed rotation", err)
	}
	if host, err := s.GetHost(h.ID); err != nil || host.EncSecretDEK != h.EncSecretDEK || !v.IsUnlocked() {
		t.Fatal("failed rotation changed machine credentials", err)
	}
	mustBackupExec(t, s, `UPDATE ai_host_memory SET enc_memory_dek=?`, env.EncDEK)
	// Fail at COMMIT, after all wrappers and metadata have been updated.
	mustBackupExec(t, s, `CREATE TABLE blocked_rotation (host_id INTEGER REFERENCES hosts(id) DEFERRABLE INITIALLY DEFERRED);
		CREATE TRIGGER fail_memory_rotate AFTER UPDATE ON vault_meta BEGIN INSERT INTO blocked_rotation VALUES(-1); END`)
	if err := s.RotateVault(ctx, v, backupTestMaster, backupTestNext); err == nil {
		t.Fatal("failed rotation committed")
	}
	mustBackupExec(t, s, `DROP TRIGGER fail_memory_rotate; DROP TABLE blocked_rotation`)
	cancelled, cancel := context.WithCancel(ctx)
	if err := s.RotateVaultPrepared(cancelled, v, backupTestMaster, backupTestNext, func(context.Context) error { cancel(); return nil }); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled rotation committed", err)
	}
	if after := memoryEnvelope(t, s, h.ID); after != env {
		t.Fatal("failed rotation changed memory envelope")
	}
	if got := readMemory(t, s, v, h); !bytes.Equal(got.Data, row.Data) {
		t.Fatal("memory unreadable with original key")
	}
	if err := s.RotateVault(ctx, v, backupTestMaster, backupTestNext); err != nil {
		t.Fatal(err)
	}
	if v.IsUnlocked() {
		t.Fatal("old active vault stayed unlocked")
	}
	if err := s.CheckHostMemory(ctx, other, stale); !errors.Is(err, ErrVaultChanged) {
		t.Fatal("stale dispatch after rotation", err)
	}
	if err := s.ClearHostMemory(ctx, other, stale); !errors.Is(err, ErrVaultChanged) {
		t.Fatal("stale delete after rotation", err)
	}
	if _, err := s.WriteHostMemory(ctx, other, stale, true, nil); !errors.Is(err, ErrVaultChanged) {
		t.Fatal("stale write after rotation", err)
	}
	after := memoryEnvelope(t, s, h.ID)
	if after.EncDEK == env.EncDEK || after.EncSecret != env.EncSecret {
		t.Fatal("rotation did not preserve the memory ciphertext")
	}
	meta, err = s.GetVaultMeta()
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Unlock(backupTestNext, meta); err != nil {
		t.Fatal(err)
	}
	if got := readMemory(t, s, v, h); got.ID != row.ID || got.Revision != row.Revision || !bytes.Equal(got.Data, row.Data) {
		t.Fatal("rotation changed the document")
	}
	path := filepath.Join(t.TempDir(), "offline.sshguard")
	if err := s.ExportVault(ctx, v, backupTestPass, path); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	reader := bytes.NewReader(raw)
	cipher, err := crypto.ReadBackupCipher(reader, backupTestPass)
	if err != nil {
		t.Fatal(err)
	}
	defer cipher.Close()
	records := cipher.Reader(reader)
	for {
		line, err := records.Record()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(line, []byte("memory-project-742")) || bytes.Contains(line, []byte(after.EncSecret)) || bytes.Contains(line, []byte(after.EncDEK)) {
			t.Fatal("host memory leaked into offline backup")
		}
		clear(line)
	}
	restored := backupTestStore(t)
	if err := restored.RestoreVault(ctx, path, backupTestPass, backupTestMaster); err != nil {
		t.Fatal(err)
	}
	meta, err = restored.GetVaultMeta()
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Unlock(backupTestMaster, meta); err != nil {
		t.Fatal(err)
	}
	target, err := restored.GetHost(h.ID)
	if err != nil || target.KnownHostFP != h.KnownHostFP {
		t.Fatal("trusted host missing", err)
	}
	assertBackupSecret(t, other, crypto.Envelope{EncDEK: target.EncSecretDEK, EncSecret: target.EncSecretData}, "fixture-host-password")
	if got := readMemory(t, restored, other, *target); got.ID != 0 || got.Enabled || got.Data != nil {
		t.Fatal("restore populated host memory")
	}
	// A damaged orphan in a partially recovered store must still prevent a
	// restore, even with no vault metadata or inventory left in that store.
	occupied := backupTestStore(t)
	mustBackupExec(t, occupied, `PRAGMA foreign_keys=OFF; INSERT INTO ai_host_memory(host_id,revision,enc_memory_dek,enc_memory_data) VALUES(1,1,'other','other'); PRAGMA foreign_keys=ON`)
	if err := occupied.RestoreVault(ctx, path, backupTestPass, backupTestMaster); !errors.Is(err, ErrVaultNotEmpty) {
		t.Fatal("restored over orphaned memory", err)
	}
}
