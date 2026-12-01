package sshproxy

import (
	"bytes"
	"context"
	"encoding/base64"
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
	rec := store.Recording{ID: "recover", HostID: host.ID, HostName: host.Name, FilePath: recorder.FilePath(), StartedAt: time.Now()}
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
	if err != nil || saved.State != "complete" || saved.SizeBytes == 0 {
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
	if err := RecoverRecordings(t.Context(), st, vault, dir); err != nil {
		t.Fatal(err)
	}
	saved, err := st.GetRecording(rec.ID)
	if err != nil || saved.State == "complete" {
		t.Fatalf("corrupt recording marked complete: %+v %v", saved, err)
	}
}
