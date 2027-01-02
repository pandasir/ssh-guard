package sshproxy

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"ssh-guard/internal/store"
)

func TestRecordingSetupFailureKeepsSessionUsable(t *testing.T) {
	server := newMockSSHServer(t, "test", "")
	st, vault, host, dir := newTestStoreVaultHost(t, "test", false)
	if err := st.UpsertKnownHost(&store.KnownHost{HostID: host.ID, KeyType: server.hostPubKey.Type(), Fingerprint: ssh.FingerprintSHA256(server.hostPubKey), PublicKeyBase64: base64.StdEncoding.EncodeToString(server.hostPubKey.Marshal())}); err != nil {
		t.Fatal(err)
	}
	invalidDir := filepath.Join(dir, "not-a-directory")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(invalidDir, []byte("file"), 0600); err != nil {
		t.Fatal(err)
	}
	var status string
	live, err := DialSession(context.Background(), BridgeConfig{Store: st, Vault: vault, Host: host, RecordingsDir: invalidDir, DialConn: server.dial, OnStatus: func(message string) { status = message }})
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	if !strings.Contains(status, "录像启动失败") {
		t.Fatalf("missing recording error: %q", status)
	}
	if _, err := live.Write([]byte("hello\n")); err != nil {
		t.Fatalf("session stopped: %v", err)
	}
}

func TestEncryptedRecorderWriteErrorDoesNotPublish(t *testing.T) {
	dir := t.TempDir()
	recorder, err := NewEncryptedCastRecorder(dir, "write-error", "test", 80, 24, bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer recorder.releaseLock()
	if err := recorder.file.Close(); err != nil {
		t.Fatal(err)
	}
	recorder.RecordOutput(bytes.Repeat([]byte("a"), 64<<10))
	if _, err := recorder.Close(); err == nil {
		t.Fatal("failed recording was reported as complete")
	}
	if _, err := os.Stat(recorder.FilePath()); !os.IsNotExist(err) {
		t.Fatalf("failed recording published: %v", err)
	}
}

func TestRecordingRecoveryRespectsActiveLockAndAuthenticates(t *testing.T) {
	st, vault, host, dir := newTestStoreVaultHost(t, "test", false)
	key := bytes.Repeat([]byte{19}, 32)
	recorder, err := NewEncryptedCastRecorder(dir, "recover", "test", 80, 24, key)
	if err != nil {
		t.Fatal(err)
	}
	defer recorder.abort()
	rec := store.Recording{ID: "recover", HostID: host.ID, HostName: host.Name, FilePath: recorder.FilePath(), StartedAt: time.Now(), SourceTag: "fixture-binding"}
	if err := st.CreateEncryptedRecording(t.Context(), vault, &rec, key); err != nil {
		t.Fatal(err)
	}
	recorder.RecordOutput([]byte("visible"))
	if err := recorder.writer.Flush(); err != nil {
		t.Fatal(err)
	}
	staged, err := os.ReadFile(rec.FilePath + ".part")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(staged, []byte("visible")) || bytes.Contains(staged, []byte("\"version\"")) {
		t.Fatal("staging file contains plaintext")
	}
	if _, err := recorder.Close(); err != nil {
		t.Fatal(err)
	}
	if err := RecoverRecordings(t.Context(), st, vault, dir); err != nil {
		t.Fatal(err)
	}
	saved, err := st.GetRecording(rec.ID)
	if err != nil || saved.State != "writing" {
		t.Fatalf("active recorder recovered: %+v %v", saved, err)
	}
	recorder.releaseLock()
	if err := os.Rename(rec.FilePath, rec.FilePath+".part"); err != nil {
		t.Fatal(err)
	}
	if err := RecoverRecordings(t.Context(), st, vault, dir); err != nil {
		t.Fatal(err)
	}
	saved, err = st.GetRecording(rec.ID)
	if err != nil || saved.State != "complete" || saved.SizeBytes == 0 || saved.SourceTag != rec.SourceTag {
		t.Fatalf("recovery failed: %+v %v", saved, err)
	}
	if _, err := os.Stat(filepath.Clean(rec.FilePath)); err != nil {
		t.Fatal(err)
	}
}

func TestRecordingRecoveryRejectsTruncatedFile(t *testing.T) {
	st, vault, host, dir := newTestStoreVaultHost(t, "test", false)
	key := bytes.Repeat([]byte{20}, 32)
	recorder, err := NewEncryptedCastRecorder(dir, "broken", "test", 80, 24, key)
	if err != nil {
		t.Fatal(err)
	}
	defer recorder.abort()
	rec := store.Recording{ID: "broken", HostID: host.ID, HostName: host.Name, FilePath: recorder.FilePath(), StartedAt: time.Now()}
	if err := st.CreateEncryptedRecording(t.Context(), vault, &rec, key); err != nil {
		t.Fatal(err)
	}
	if _, err := recorder.Close(); err != nil {
		t.Fatal(err)
	}
	recorder.releaseLock()
	info, err := os.Stat(rec.FilePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(rec.FilePath, info.Size()-1); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rec.FilePath+".part", []byte("truncated staging"), 0600); err != nil {
		t.Fatal(err)
	}
	healthy := &store.Recording{ID: "healthy", FilePath: filepath.Join(dir, "healthy.cast"), StartedAt: time.Now()}
	if err := os.WriteFile(healthy.FilePath, []byte("good"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateRecording(healthy); err != nil {
		t.Fatal(err)
	}
	if err := st.SetRecordingRetention(t.Context(), store.RecordingRetention{Enabled: true, MaxBytes: 4}); err != nil {
		t.Fatal(err)
	}
	if pending, err := SweepRecordings(t.Context(), st, vault, dir); err != nil || pending {
		t.Fatalf("abandoned recording counted against quota: pending=%v err=%v", pending, err)
	}
	if err := RecoverRecordings(t.Context(), st, vault, dir); err != nil {
		t.Fatal(err)
	}
	saved, err := st.GetRecording(rec.ID)
	if err != nil || saved.State != store.RecordingStateDamaged {
		t.Fatalf("corrupt recording was not marked damaged: %+v %v", saved, err)
	}
	if pending, err := st.PendingRecordings(t.Context(), ""); err != nil || len(pending) != 0 {
		t.Fatalf("damaged recording still pending recovery: %+v %v", pending, err)
	}
	if pending, err := SweepRecordings(t.Context(), st, vault, dir); err != nil || pending {
		t.Fatalf("damaged recording counted against quota: pending=%v err=%v", pending, err)
	}
	if _, err := os.Stat(healthy.FilePath); err != nil {
		t.Fatalf("healthy recording removed: %v", err)
	}
	staging := rec.FilePath + ".part"
	if err := os.Remove(staging); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(staging, 0700); err != nil {
		t.Fatal(err)
	}
	if err := DeleteDamagedRecording(t.Context(), st, vault, dir, *saved); err == nil {
		t.Fatal("cleanup accepted a non-regular staging path")
	}
	if _, err := os.Stat(rec.FilePath); err != nil {
		t.Fatalf("failed cleanup removed the recording file: %v", err)
	}
	if err := os.Remove(staging); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(staging, []byte("damaged staging"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := DeleteDamagedRecording(t.Context(), st, vault, dir, *saved); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{rec.FilePath, staging} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("damaged file %s remained: %v", path, err)
		}
	}
	if _, err := st.GetRecording(rec.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("damaged recording still listed: %v", err)
	}
}

func TestRecordingRecoveryMarksMissingFile(t *testing.T) {
	st, vault, host, dir := newTestStoreVaultHost(t, "test", false)
	rec := store.Recording{ID: "missing", HostID: host.ID, FilePath: filepath.Join(dir, "missing.cast.enc"), StartedAt: time.Now()}
	if err := st.CreateEncryptedRecording(t.Context(), vault, &rec, bytes.Repeat([]byte{1}, 32)); err != nil {
		t.Fatal(err)
	}
	if err := RecoverRecordings(t.Context(), st, vault, dir); err != nil {
		t.Fatal(err)
	}
	saved, err := st.GetRecording(rec.ID)
	if err != nil || saved.State != store.RecordingStateDamaged {
		t.Fatalf("missing recording was not marked damaged: %+v %v", saved, err)
	}
	if err := DeleteDamagedRecording(t.Context(), st, vault, dir, *saved); err != nil {
		t.Fatal(err)
	}
}

func TestRecordingRecoveryRetriesFileAccessFailure(t *testing.T) {
	st, vault, host, dir := newTestStoreVaultHost(t, "test", false)
	key := bytes.Repeat([]byte{9}, 32)
	recorder, err := NewEncryptedCastRecorder(dir, "retry", "test", 80, 24, key)
	if err != nil {
		t.Fatal(err)
	}
	defer recorder.abort()
	rec := store.Recording{ID: "retry", HostID: host.ID, FilePath: recorder.FilePath(), StartedAt: time.Now()}
	if err := st.CreateEncryptedRecording(t.Context(), vault, &rec, key); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(rec.FilePath, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := recorder.Close(); err == nil {
		t.Fatal("fixture unexpectedly published")
	}
	recorder.releaseLock()
	if err := RecoverRecordings(t.Context(), st, vault, dir); err == nil {
		t.Fatal("file access failure was suppressed")
	}
	saved, err := st.GetRecording(rec.ID)
	if err != nil || saved.State != store.RecordingStateFailed {
		t.Fatalf("recording was not left recoverable: %+v %v", saved, err)
	}
	if err := DeleteDamagedRecording(t.Context(), st, vault, dir, *saved); err == nil {
		t.Fatal("potentially recoverable recording was accepted for cleanup")
	}
	if err := os.Remove(rec.FilePath); err != nil {
		t.Fatal(err)
	}
	if err := RecoverRecordings(t.Context(), st, vault, dir); err != nil {
		t.Fatal(err)
	}
	saved, err = st.GetRecording(rec.ID)
	if err != nil || saved.State != "complete" || saved.SizeBytes == 0 {
		t.Fatalf("retry did not recover recording: %+v %v", saved, err)
	}
}
