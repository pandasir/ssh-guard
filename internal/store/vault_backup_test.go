package store

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"ssh-guard/internal/crypto"

	"golang.org/x/crypto/ssh"
)

const (
	backupTestMaster = "fixture-master-password"
	backupTestPass   = "fixture-offline-password"
	backupTestNext   = "fixture-replacement-password"
)

func backupTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "vault.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func setupTestVault(t *testing.T, s *Store) *crypto.Vault {
	t.Helper()
	v := crypto.NewVault()
	t.Cleanup(v.Lock)
	meta, err := v.Setup(backupTestMaster)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveVaultMeta(meta); err != nil {
		t.Fatal(err)
	}
	return v
}

func testCredentialWriter(t *testing.T, s *Store, vault *crypto.Vault) *CredentialWriter {
	t.Helper()
	writer, err := s.NewCredentialWriter(vault)
	if err != nil {
		t.Fatal(err)
	}
	return writer
}

func backupTestSource(t *testing.T) (*Store, *crypto.Vault, Host) {
	t.Helper()
	s := backupTestStore(t)
	v := setupTestVault(t, s)
	env, err := v.EncryptSecret([]byte("fixture-host-password"))
	if err != nil {
		t.Fatal(err)
	}
	h := Host{Name: "private-inventory-label", Address: "private-address.example", Port: 22, Username: "root",
		AuthType: AuthPassword, EncSecretDEK: env.EncDEK, EncSecretData: env.EncSecret, AgentPipe: "private-machine-pipe"}
	h.ID, err = testCredentialWriter(t, s, v).CreateHost(&h)
	if err != nil {
		t.Fatal(err)
	}
	s.AddAuditLog(h.ID, h.Name, "CONNECT", "INFO", "", "private-audit-detail")
	return s, v, h
}

func TestExportVaultPrivatePortableAndFailureSafe(t *testing.T) {
	s, v, h := backupTestSource(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "vault.sshguard")
	if err := s.ExportVault(t.Context(), v, backupTestPass, path); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("backup has shared permissions: %v", info.Mode())
	}
	for _, marker := range []string{h.Name, h.Address, "fixture-host-password", "private-machine-pipe", "private-audit-detail", h.EncSecretData} {
		if bytes.Contains(raw, []byte(marker)) {
			t.Fatalf("plaintext marker %q in encrypted backup", marker)
		}
	}
	reader := bytes.NewReader(raw)
	c, err := crypto.ReadBackupCipher(reader, backupTestPass)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	records := c.Reader(reader)
	line, err := records.Record()
	if err != nil || !bytes.Contains(line, []byte(h.Name)) || !bytes.Contains(line, []byte(h.EncSecretData)) || bytes.Contains(line, []byte(h.EncSecretDEK)) || bytes.Contains(line, []byte("private-machine-pipe")) {
		t.Fatalf("unexpected portable snapshot: %s (%v)", line, err)
	}
	if _, err := records.Record(); err != io.EOF {
		t.Fatalf("unexpected extra records or missing footer: %v", err)
	}
	if err := s.ExportVault(t.Context(), v, backupTestPass, path); !errors.Is(err, os.ErrExist) {
		t.Fatalf("existing destination: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.ExportVault(ctx, v, backupTestPass, path); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled export: %v", err)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(raw, got) {
		t.Fatalf("existing backup changed: %v", err)
	}
	if _, err := s.db.Exec("UPDATE hosts SET notes = ? WHERE id = ?", strings.Repeat("x", 4<<20), h.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.ExportVault(t.Context(), v, backupTestPass, filepath.Join(dir, "oversize")); err == nil {
		t.Fatal("oversize record exported")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("failed export left files: %v (%v)", entries, err)
	}
}

func TestRestoreVaultPortabilityAndAtomicRejection(t *testing.T) {
	s, v, h := backupTestSource(t)
	enc, err := v.EncryptSecret([]byte("fixture-shared-key"))
	if err != nil {
		t.Fatal(err)
	}
	mustBackupExec(t, s, "INSERT INTO host_groups (id, name) VALUES (7, 'group')")
	mustBackupExec(t, s, "INSERT INTO tags (id, name) VALUES (8, 'tag')")
	mustBackupExec(t, s, "INSERT INTO ssh_keys (id, name, enc_secret_dek, enc_secret_data) VALUES (9, 'key', ?, ?)", enc.EncDEK, enc.EncSecret)
	target := Host{Name: "target", Address: "target.example", Port: 2222, Username: "user", AuthType: AuthPrivateKey,
		SSHKeyID: 9, GroupID: 7, TagIDs: []int64{8}, JumpIDs: []int64{h.ID}, KeepAliveSeconds: 20}
	target.ID, err = testCredentialWriter(t, s, v).CreateHost(&target)
	if err != nil {
		t.Fatal(err)
	}
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	pin := KnownHost{HostID: target.ID, Address: target.Address, Port: target.Port, KeyType: key.Type(),
		Fingerprint: ssh.FingerprintSHA256(key), PublicKeyBase64: base64.StdEncoding.EncodeToString(key.Marshal())}
	if err := s.UpsertKnownHost(&pin); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveForwardRule(ForwardRule{HostID: target.ID, Kind: ForwardDynamic, Listen: "127.0.0.1:1080"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "snapshot")
	if err := s.ExportVault(t.Context(), v, backupTestPass, path); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(t.TempDir(), "broken")
	restore := backupTestStore(t)
	for name, contents := range map[string][]byte{
		"truncated": data[:len(data)-1],
		"tampered":  append(append([]byte(nil), data[:len(data)-1]...), data[len(data)-1]^0x80),
		"trailing":  append(append([]byte(nil), data...), 0),
		"version":   append([]byte("SSH-GUARD-BACKUP\x7f"), data[len("SSH-GUARD-BACKUP\x01"):]...),
	} {
		if err := os.WriteFile(broken, contents, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := restore.RestoreVault(t.Context(), broken, backupTestPass, backupTestNext); !errors.Is(err, crypto.ErrInvalidBackup) {
			t.Fatalf("%s: %v", name, err)
		}
		if err := checkVaultEmpty(t.Context(), restore.db); err != nil {
			t.Fatalf("%s left changes: %v", name, err)
		}
	}
	if err := restore.RestoreVault(t.Context(), path, "wrong-backup-password", backupTestNext); !errors.Is(err, crypto.ErrInvalidBackup) {
		t.Fatalf("wrong backup password: %v", err)
	}
	// Build an authenticated snapshot with a dangling jump, after a valid host
	// record has already been staged.
	b, err := crypto.NewBackupCipher(backupTestPass)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	var invalid bytes.Buffer
	w, err := b.Writer(&invalid)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	line := fmt.Sprintf(`{"kind":"host","data":{"Host":{"id":1,"name":"broken","address":"example.org","port":22,"username":"user","auth_type":"pending","jump_ids":[99],"created_at":%q,"updated_at":%q}}}`, now, now)
	if err := w.Record([]byte(line)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(broken, invalid.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := restore.RestoreVault(t.Context(), broken, backupTestPass, backupTestNext); err == nil {
		t.Fatal("restored a dangling route")
	}
	if err := checkVaultEmpty(t.Context(), restore.db); err != nil {
		t.Fatal(err)
	}
	occupied := backupTestStore(t)
	mustBackupExec(t, occupied, "INSERT INTO tags (name) VALUES ('existing')")
	if err := occupied.RestoreVault(t.Context(), path, backupTestPass, backupTestNext); !errors.Is(err, ErrVaultNotEmpty) {
		t.Fatalf("restore into an occupied vault: %v", err)
	}
	if err := restore.RestoreVault(t.Context(), path, backupTestPass, backupTestNext); err != nil {
		t.Fatal(err)
	}
	if err := restore.RestoreVault(t.Context(), path, backupTestPass, backupTestNext); !errors.Is(err, ErrVaultNotEmpty) {
		t.Fatalf("existing verifier overwritten: %v", err)
	}
	recovered, err := restore.GetHost(target.ID)
	if err != nil || recovered.SSHKeyID != 9 || recovered.GroupID != 7 || !slices.Equal(recovered.TagIDs, []int64{8}) ||
		!slices.Equal(recovered.JumpIDs, []int64{h.ID}) || recovered.KnownHostFP != pin.Fingerprint || recovered.KeepAliveSeconds != 20 {
		t.Fatalf("restored host: %+v (%v)", recovered, err)
	}
	rules, err := restore.ListForwardRules(target.ID)
	if err != nil || len(rules) != 1 || rules[0].Listen != "127.0.0.1:1080" {
		t.Fatalf("restored forwards: %+v (%v)", rules, err)
	}
	logs, err := restore.ListAuditLogs(10)
	if err != nil || len(logs) != 0 {
		t.Fatalf("audit included: %+v (%v)", logs, err)
	}
	fresh := crypto.NewVault()
	defer fresh.Lock()
	meta, err := restore.GetVaultMeta()
	if err != nil {
		t.Fatal(err)
	}
	if err := fresh.Unlock(backupTestNext, meta); err != nil {
		t.Fatal(err)
	}
	recoveredJump, err := restore.GetHost(h.ID)
	if err != nil || recoveredJump.AgentPipe != "" || recoveredJump.EncSecretData != h.EncSecretData {
		t.Fatalf("restored inline credentials: %+v (%v)", recoveredJump, err)
	}
	assertBackupSecret(t, fresh, crypto.Envelope{EncDEK: recoveredJump.EncSecretDEK, EncSecret: recoveredJump.EncSecretData}, "fixture-host-password")
	shared, err := restore.GetSSHKey(9)
	if err != nil || shared.Secret.EncSecret != enc.EncSecret {
		t.Fatalf("restored shared key: %+v (%v)", shared, err)
	}
	assertBackupSecret(t, fresh, shared.Secret, "fixture-shared-key")
}

func mustBackupExec(t *testing.T, s *Store, query string, args ...any) {
	t.Helper()
	if _, err := s.db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

func assertBackupSecret(t *testing.T, v *crypto.Vault, env crypto.Envelope, want string) {
	t.Helper()
	plain, err := v.DecryptSecret(&env)
	defer crypto.Zeroize(plain)
	if err != nil || string(plain) != want {
		t.Fatalf("could not read expected credential: %v", err)
	}
}

func TestVaultBackupExportDoesNotStallConcurrentStoreWrites(t *testing.T) {
	s, v, h := backupTestSource(t)
	dest := filepath.Join(t.TempDir(), "concurrent-export.sgvault")

	exportDone := make(chan error, 1)
	go func() {
		exportDone <- s.ExportVault(context.Background(), v, "ExportPass!2026", dest)
	}()

	// While ExportVault runs Argon2id KDF and streams the read snapshot on auditReader,
	// concurrent writes on s.db (audit logs / SFTP audit) must succeed promptly.
	writeDone := make(chan error, 1)
	go func() {
		time.Sleep(15 * time.Millisecond)
		s.AddAuditLog(h.ID, h.Name, "SFTP_AUDIT", "INFO", "127.0.0.1", "write during export")
		opID := "op-export-concurrent"
		if err := s.BeginSFTPAudits(context.Background(), []SFTPAuditIntent{{
			OperationID: opID,
			HostID:      h.ID,
			HostName:    h.Name,
			Event:       "SFTP_UPLOAD",
			RemotePath:  "/tmp/test",
		}}); err != nil {
			writeDone <- err
			return
		}
		writeDone <- s.FinishSFTPAudit(opID, "OK", "", 42)
	}()

	select {
	case err := <-writeDone:
		if err != nil {
			t.Fatalf("concurrent store write failed during ExportVault: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("concurrent store write stalled behind ExportVault")
	}

	if err := <-exportDone; err != nil {
		t.Fatalf("ExportVault failed: %v", err)
	}
}
