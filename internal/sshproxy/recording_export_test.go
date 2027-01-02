package sshproxy

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/store"
)

func TestRecordingRouteSurvivesRotationAndStaysOutOfCast(t *testing.T) {
	st, vault, target, dir := newTestStoreVaultHost(t, "fixture", false)
	writer := testCredentialWriter(t, st, vault)
	jump := *target
	jump.Name, jump.Address, jump.Username = "jump", "jump.example", "jump-user"
	var err error
	jump.ID, err = writer.CreateHost(&jump)
	if err != nil {
		t.Fatal(err)
	}
	target.JumpIDs = []int64{jump.ID}
	if err := writer.UpdateHost(target); err != nil {
		t.Fatal(err)
	}
	outer, inner := newMockSSHServer(t, "fixture", ""), newMockSSHServer(t, "fixture", "")
	trustFixtureHost(t, st, &jump, outer.hostPubKey)
	trustFixtureHost(t, st, target, inner.hostPubKey)
	outer.forward = func(addr string) (net.Conn, error) { return inner.dial(t.Context(), addr) }
	live, err := DialSession(t.Context(), BridgeConfig{Store: st, Vault: vault, Host: target, RecordingsDir: dir, DialConn: outer.dial})
	if err != nil {
		t.Fatal(err)
	}
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	const nextMaster = "recording-test-next-master"
	if err := st.RotateVault(t.Context(), vault, "TestMasterPass!2026", nextMaster); err != nil {
		t.Fatal(err)
	}
	meta, err := st.GetVaultMeta()
	if err != nil {
		t.Fatal(err)
	}
	if err := vault.Unlock(nextMaster, meta); err != nil {
		t.Fatal(err)
	}
	rec, err := st.GetRecording(live.SessionID())
	if err != nil {
		t.Fatal(err)
	}
	inv, err := st.ReadRouteInventory(t.Context(), []int64{target.ID})
	if err != nil {
		t.Fatal(err)
	}
	route, err := inv.ResolveRoute(target.ID)
	if err != nil || len(route) != 2 || !RecordingMatchesRoute(*rec, vault, route) {
		t.Fatal("lost recorded route or verified host key after rotation", err)
	}
	if RecordingMatchesRoute(*rec, vault, route[1:]) {
		t.Fatal("accepted a missing jump")
	}
	route[0].Username = "other"
	if RecordingMatchesRoute(*rec, vault, route) {
		t.Fatal("accepted a different login at the original jump")
	}
	path := filepath.Join(t.TempDir(), "export.cast")
	if err := ExportRecording(t.Context(), vault, *rec, path, false); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || bytes.Contains(data, []byte(rec.SourceTag)) || bytes.Contains(data, []byte(jump.Address)) || bytes.Contains(data, []byte(jump.Username)) {
		t.Fatal("local source metadata leaked into the exported cast", err)
	}
}

func TestExportRecordingAuthenticatedAndPrivate(t *testing.T) {
	vault := crypto.NewVault()
	if _, err := vault.Setup("recording-export-test"); err != nil {
		t.Fatal(err)
	}
	defer vault.Lock()
	key := bytes.Repeat([]byte{3}, 32)
	wrapped, err := vault.WrapRecordingKey("test", key)
	if err != nil {
		t.Fatal(err)
	}
	var encrypted bytes.Buffer
	writer, err := crypto.NewRecordingWriter(&encrypted, "test", key)
	if err != nil {
		t.Fatal(err)
	}
	plain := []byte("{\"version\":2,\"width\":80,\"height\":24}\n[0,\"o\",\"hello\"]\n")
	if _, err := writer.Write(plain); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	source := filepath.Join(dir, "source.enc")
	if err := os.WriteFile(source, encrypted.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	rec := store.Recording{ID: "test", FilePath: source, Format: "encrypted", State: "complete", EncDEK: wrapped, StartedAt: time.Now()}
	dest := filepath.Join(dir, "output.cast")
	if err := ExportRecording(t.Context(), vault, rec, dest, false); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dest)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("export: %v", err)
	}
	assertRecordingExportPrivate(t, dest)
	if err := os.WriteFile(source, encrypted.Bytes()[:encrypted.Len()-1], 0600); err != nil {
		t.Fatal(err)
	}
	if err := ExportRecording(t.Context(), vault, rec, dest, true); err == nil {
		t.Fatal("truncated recording exported")
	}
	got, err = os.ReadFile(dest)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatal("failed export changed target")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := ExportRecording(ctx, vault, rec, dest, true); err == nil {
		t.Fatal("cancelled export succeeded")
	}
	if err := ExportRecording(t.Context(), vault, rec, source, true); err == nil {
		t.Fatal("source overwrite succeeded")
	}
	staged, err := filepath.Glob(filepath.Join(dir, ".ssh-guard-export-*"))
	if err != nil || len(staged) != 0 {
		t.Fatalf("export left staging files: %v (%v)", staged, err)
	}
	if err := os.WriteFile(source, encrypted.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest, []byte("existing destination"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ExportRecording(t.Context(), vault, rec, dest, false); err == nil {
		t.Fatal("unconfirmed overwrite succeeded")
	}
	if got, err := os.ReadFile(dest); err != nil || string(got) != "existing destination" {
		t.Fatalf("unconfirmed overwrite changed target: %v", err)
	}
	if err := ExportRecording(t.Context(), vault, rec, dest, true); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(dest); err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("confirmed overwrite did not publish recording: %v", err)
	}
	assertRecordingExportPrivate(t, dest)
}

func TestRecordingReaderEncryptedAndCorrupted(t *testing.T) {
	vault := crypto.NewVault()
	if _, err := vault.Setup("recording-replay-test"); err != nil {
		t.Fatal(err)
	}
	defer vault.Lock()
	key := bytes.Repeat([]byte{4}, 32)
	wrapped, err := vault.WrapRecordingKey("replay", key)
	if err != nil {
		t.Fatal(err)
	}
	var enc bytes.Buffer
	writer, err := crypto.NewRecordingWriter(&enc, "replay", key)
	if err != nil {
		t.Fatal(err)
	}
	plain := []byte("{\"version\":2,\"width\":80,\"height\":24}\n[0,\"o\",\"first\"]\n[1,\"o\",\"second\"]\n")
	if _, err := writer.Write(plain); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "replay.enc")
	if err := os.WriteFile(path, enc.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	rec := store.Recording{ID: "replay", FilePath: path, Format: "encrypted", State: "complete", EncDEK: wrapped}
	reader, err := OpenRecordingReader(rec, vault)
	if err != nil {
		t.Fatal(err)
	}
	one, err := reader.Next()
	if err != nil || one.Data != "first" {
		t.Fatalf("first event %+v %v", one, err)
	}
	two, err := reader.Next()
	if err != nil || two.Data != "second" {
		t.Fatalf("second event %+v %v", two, err)
	}
	if _, err := reader.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("footer: %v", err)
	}
	reader.Close()
	if err := os.WriteFile(path, enc.Bytes()[:enc.Len()-1], 0600); err != nil {
		t.Fatal(err)
	}
	reader, err = OpenRecordingReader(rec, vault)
	if err != nil {
		return
	}
	defer reader.Close()
	for {
		_, err = reader.Next()
		if err != nil {
			break
		}
	}
	if errors.Is(err, io.EOF) {
		t.Fatal("truncated stream accepted")
	}
}
