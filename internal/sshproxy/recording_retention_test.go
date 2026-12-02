package sshproxy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ssh-guard/internal/privatefile"
	"ssh-guard/internal/store"
)

func TestConcurrentRecordingSweepsShareCapacitySnapshot(t *testing.T) {
	st, vault, host, dir := newTestStoreVaultHost(t, "test", false)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	ids := []string{"oldest", "middle", "newest"}
	for i, id := range ids {
		path := filepath.Join(dir, id+".cast")
		if err := os.WriteFile(path, bytes.Repeat([]byte("x"), 10), 0600); err != nil {
			t.Fatal(err)
		}
		started := time.Now().Add(time.Duration(i-72) * time.Hour)
		if err := st.CreateRecording(&store.Recording{ID: id, HostID: host.ID, HostName: host.Name, FilePath: path, StartedAt: started}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SetRecordingRetention(t.Context(), store.RecordingRetention{Enabled: true, MaxBytes: 20}); err != nil {
		t.Fatal(err)
	}
	other, err := store.Open(filepath.Join(filepath.Dir(dir), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()

	// Hold the sweep lock through a competing caller's deadline.
	lock, err := privatefile.TryLock(filepath.Join(dir, recordingSweepLockName))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	waitCtx, stopWaiting := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer stopWaiting()
	if _, err := SweepRecordings(waitCtx, other, vault, dir); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("competing sweep did not respect its deadline: %v", err)
	}
	for _, id := range ids {
		if _, err := os.Stat(filepath.Join(dir, id+".cast")); err != nil {
			t.Fatalf("competing sweep changed %s: %v", id, err)
		}
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, instance := range []*store.Store{st, other} {
		go func() {
			<-start
			pending, err := SweepRecordings(ctx, instance, vault, dir)
			if err == nil && pending {
				err = errors.New("capacity still exceeded")
			}
			results <- err
		}()
	}
	close(start)
	for range 2 {
		if err := <-results; err != nil {
			t.Errorf("sweep failed: %v", err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ids[0]+".cast")); !os.IsNotExist(err) {
		t.Fatalf("oldest recording was not deleted: %v", err)
	}
	for _, id := range ids[1:] {
		if _, err := os.Stat(filepath.Join(dir, id+".cast")); err != nil {
			t.Fatalf("sweeps deleted too many recordings, %s: %v", id, err)
		}
	}
}

func TestRecordingRetentionDefaultsAndProtectsActiveFiles(t *testing.T) {
	st, vault, host, dir := newTestStoreVaultHost(t, "test", false)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{"one", "two", "three"} {
		path := filepath.Join(dir, id+".cast")
		if err := os.WriteFile(path, bytes.Repeat([]byte("x"), 10), 0600); err != nil {
			t.Fatal(err)
		}
		started := time.Now().Add(time.Duration(i-72) * time.Hour)
		if err := st.CreateRecording(&store.Recording{ID: id, HostID: host.ID, HostName: host.Name, FilePath: path, StartedAt: started}); err != nil {
			t.Fatal(err)
		}
		if err := st.FinishRecording(id, started, 10); err != nil {
			t.Fatal(err)
		}
	}
	policy, err := st.GetRecordingRetention(t.Context())
	if err != nil || policy.Enabled {
		t.Fatalf("default policy: %+v %v", policy, err)
	}
	if _, err := SweepRecordings(t.Context(), st, vault, dir); err != nil {
		t.Fatal(err)
	}
	lock, err := privatefile.TryLock(filepath.Join(dir, "one.cast.lock"))
	if err != nil {
		t.Fatal(err)
	}
	policy = store.RecordingRetention{Enabled: true, MaxBytes: 15}
	if err := st.SetRecordingRetention(t.Context(), policy); err != nil {
		t.Fatal(err)
	}
	pending, err := SweepRecordings(t.Context(), st, vault, dir)
	if err != nil || pending {
		t.Fatalf("sweep: pending=%v err=%v", pending, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "one.cast")); err != nil {
		t.Fatalf("active file deleted: %v", err)
	}
	for _, id := range []string{"two", "three"} {
		if _, err := st.GetRecording(id); err == nil {
			t.Fatalf("%s retained", id)
		}
	}
	lock.Close()
	policy = store.RecordingRetention{Enabled: true, Days: 1}
	if err := st.SetRecordingRetention(t.Context(), policy); err != nil {
		t.Fatal(err)
	}
	if _, err := SweepRecordings(t.Context(), st, vault, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetRecording("one"); err == nil {
		t.Fatal("expired recording retained")
	}
}

func TestRecordingRetentionDoesNotRemoveOutsideManagedDirectory(t *testing.T) {
	st, vault, host, dir := newTestStoreVaultHost(t, "test", false)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.cast")
	if err := os.WriteFile(outside, []byte("important"), 0600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-72 * time.Hour)
	if err := st.CreateRecording(&store.Recording{ID: "outside", HostID: host.ID, HostName: host.Name, FilePath: outside, StartedAt: old}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetRecordingRetention(t.Context(), store.RecordingRetention{Enabled: true, Days: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := SweepRecordings(t.Context(), st, vault, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("external recording removed: %v", err)
	}
	if _, err := st.GetRecording("outside"); err != nil {
		t.Fatalf("external metadata removed: %v", err)
	}
}

func TestRecordingRetentionRetriesInterruptedDeletion(t *testing.T) {
	st, vault, host, dir := newTestStoreVaultHost(t, "test", false)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "interrupted.cast")
	if err := os.WriteFile(path, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-72 * time.Hour)
	if err := st.CreateRecording(&store.Recording{ID: "interrupted", HostID: host.ID, HostName: host.Name, FilePath: path, StartedAt: old}); err != nil {
		t.Fatal(err)
	}
	policy := store.RecordingRetention{Enabled: true, Days: 1}
	if err := st.SetRecordingRetention(t.Context(), policy); err != nil {
		t.Fatal(err)
	}
	revision, err := vault.Revision()
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := st.MarkRecordingDeleting(t.Context(), vault, revision, policy, "interrupted")
	if err != nil || !claimed {
		t.Fatalf("claim: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := SweepRecordings(t.Context(), st, vault, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetRecording("interrupted"); err == nil {
		t.Fatal("interrupted deletion not finished")
	}
}

func TestRecordingRetentionReportsPendingWhileOnlyFileInUse(t *testing.T) {
	st, vault, host, dir := newTestStoreVaultHost(t, "test", false)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "busy.cast")
	if err := os.WriteFile(path, bytes.Repeat([]byte("a"), 20), 0600); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateRecording(&store.Recording{ID: "busy", HostID: host.ID, HostName: host.Name, FilePath: path, StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetRecordingRetention(t.Context(), store.RecordingRetention{Enabled: true, MaxBytes: 10}); err != nil {
		t.Fatal(err)
	}
	lock, err := privatefile.TryLock(path + ".lock")
	if err != nil {
		t.Fatal(err)
	}
	pending, err := SweepRecordings(t.Context(), st, vault, dir)
	if err != nil || !pending {
		t.Fatalf("busy file: pending=%v err=%v", pending, err)
	}
	lock.Close()
	pending, err = SweepRecordings(t.Context(), st, vault, dir)
	if err != nil || pending {
		t.Fatalf("released file: pending=%v err=%v", pending, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("released file retained: %v", err)
	}
}

func TestRecordingRetentionPagesEqualTimestamps(t *testing.T) {
	st, vault, host, dir := newTestStoreVaultHost(t, "test", false)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-72 * time.Hour)
	for i := 0; i < 70; i++ {
		id := fmt.Sprintf("item-%03d", i)
		path := filepath.Join(dir, id+".cast")
		if err := os.WriteFile(path, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := st.CreateRecording(&store.Recording{ID: id, HostID: host.ID, HostName: host.Name, FilePath: path, StartedAt: old}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SetRecordingRetention(t.Context(), store.RecordingRetention{Enabled: true, Days: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := SweepRecordings(t.Context(), st, vault, dir); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 70; i++ {
		id := fmt.Sprintf("item-%03d", i)
		if _, err := st.GetRecording(id); err == nil {
			t.Fatalf("%s retained", id)
		}
	}
}

func TestRecordingRetentionCountsActiveStaging(t *testing.T) {
	st, vault, host, dir := newTestStoreVaultHost(t, "test", false)
	key := bytes.Repeat([]byte{4}, 32)
	recorder, err := NewEncryptedCastRecorder(dir, "active", "test", 80, 24, key)
	if err != nil {
		t.Fatal(err)
	}
	defer recorder.abort()
	if err := st.CreateEncryptedRecording(t.Context(), vault, &store.Recording{ID: "active", HostID: host.ID, HostName: host.Name, FilePath: recorder.FilePath(), StartedAt: time.Now()}, key); err != nil {
		t.Fatal(err)
	}
	if err := st.SetRecordingRetention(t.Context(), store.RecordingRetention{Enabled: true, MaxBytes: 1}); err != nil {
		t.Fatal(err)
	}
	pending, err := SweepRecordings(t.Context(), st, vault, dir)
	if err != nil || !pending {
		t.Fatalf("active staging not counted: pending=%v err=%v", pending, err)
	}
	if _, err := os.Stat(recorder.stagingPath); err != nil {
		t.Fatalf("active staging removed: %v", err)
	}
}
