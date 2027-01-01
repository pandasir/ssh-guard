package sshproxy

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSFTPRemoteCopyBetweenSessions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("server fixture requires POSIX permissions")
	}
	from, to := canonicalTempDir(t), canonicalTempDir(t)
	for _, dir := range []string{"tree/nested", "tree/empty"} {
		if err := os.MkdirAll(filepath.Join(from, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	content := strings.Repeat("large data", 140000)
	writeBatchFixture(t, filepath.Join(from, "tree/nested/file"), content)
	writeBatchFixture(t, filepath.Join(from, "empty"), "")
	writeBatchFixture(t, filepath.Join(from, "conflict"), "replacement")
	writeBatchFixture(t, filepath.Join(to, "conflict"), "old")
	writeBatchFixture(t, filepath.Join(from, "changed"), "before")
	if err := os.Symlink("nested", filepath.Join(from, "tree/link")); err != nil {
		t.Fatal(err)
	}
	source, _ := connectSFTPTest(t, sftpFixtureHandler(from), false)
	destination, _ := connectSFTPTest(t, sftpFixtureHandler(to), false)
	ctx := context.Background()
	plan, err := source.PlanRemoteCopy(ctx, from, []string{"tree", "empty", "conflict", "changed"}, destination, to)
	if err != nil {
		t.Fatal(err)
	}
	writeBatchFixture(t, filepath.Join(from, "changed"), "changed after preview")
	if _, err := destination.RunSFTPBatch(ctx, plan, nil, nil); err == nil {
		t.Fatal("unrelated source accepted a plan")
	}
	results, err := source.RunSFTPBatch(ctx, plan, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	assertBatchState(t, results, "tree/nested/file", BatchComplete)
	assertBatchState(t, results, "tree/empty", BatchComplete)
	assertBatchState(t, results, "tree/link", BatchFailed)
	assertBatchState(t, results, "empty", BatchComplete)
	assertBatchState(t, results, "conflict", BatchSkipped)
	assertBatchState(t, results, "changed", BatchFailed)
	for name, expected := range map[string]string{"tree/nested/file": content, "empty": "", "conflict": "old"} {
		data, err := os.ReadFile(filepath.Join(to, name))
		if err != nil || string(data) != expected {
			t.Fatalf("unexpected destination %s (%d bytes, %v)", name, len(data), err)
		}
	}
	if _, err := os.Stat(filepath.Join(to, "changed")); !os.IsNotExist(err) {
		t.Fatal("published a changed source")
	}
	for _, live := range []*LiveSession{source, destination} {
		logs, err := live.store.ListAuditLogs(100)
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, log := range logs {
			if log.BatchID != "" {
				count++
				if log.Result == "pending" || log.TargetPath == "" {
					t.Fatalf("unsettled copy audit: %+v", log)
				}
			}
		}
		if count != len(plan.Items) {
			t.Fatalf("audit rows=%d items=%d", count, len(plan.Items))
		}
	}
}

func TestSFTPRemoteCopyWithinSession(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("server fixture requires POSIX permissions")
	}
	ctx := context.Background()
	from := canonicalTempDir(t)
	to := filepath.Join(from, "target")
	if err := os.Mkdir(to, 0o700); err != nil {
		t.Fatal(err)
	}
	writeBatchFixture(t, filepath.Join(from, "item"), "new")
	writeBatchFixture(t, filepath.Join(to, "item"), "old")
	live, _ := connectSFTPTest(t, sftpFixtureHandler(from), false)
	for _, dir := range []string{from, to} {
		if _, err := live.PlanRemoteCopy(ctx, from, []string{"target"}, live, dir); err == nil {
			t.Fatalf("overlap accepted for %s", dir)
		}
	}
	plan, err := live.PlanRemoteCopy(ctx, from, []string{"item"}, live, to)
	if err != nil {
		t.Fatal(err)
	}
	results, err := live.RunSFTPBatch(ctx, plan, map[string]bool{filepath.Join(to, "item"): true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	assertBatchState(t, results, "item", BatchComplete)
	if data, err := os.ReadFile(filepath.Join(to, "item")); err != nil || string(data) != "new" {
		t.Fatalf("copied %q, err %v", data, err)
	}
}

func TestSFTPRemoteCopyCancellation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("server fixture requires POSIX permissions")
	}
	from, to := canonicalTempDir(t), canonicalTempDir(t)
	source, _ := connectSFTPTest(t, sftpFixtureHandler(from), false)
	destination, _ := connectSFTPTest(t, sftpFixtureHandler(to), false)
	file := "data.bin"
	target := filepath.Join(to, file)
	writeBatchFixture(t, filepath.Join(from, file), strings.Repeat("data", 512*1024))
	writeBatchFixture(t, target, "keep")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	plan, err := source.PlanRemoteCopy(ctx, from, []string{file}, destination, to)
	if err != nil {
		t.Fatal(err)
	}
	results, err := source.RunSFTPBatch(ctx, plan, map[string]bool{target: true}, func(_, _ int, _ SFTPBatchItem, copied, _ int64) {
		if copied > 0 {
			cancel()
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	assertBatchState(t, results, file, BatchCanceled)
	if data, err := os.ReadFile(target); err != nil || string(data) != "keep" {
		t.Fatalf("cancel replaced original destination: %v", err)
	}
	for _, live := range []*LiveSession{source, destination} {
		if err := live.waitTransferSlot(t.Context()); err != nil {
			t.Fatal(err)
		}
		listing, err := live.ListRemoteFiles(t.Context(), "")
		if err != nil || len(listing.Entries) != 1 || listing.Entries[0].Name() != file {
			t.Fatalf("unexpected files after cancellation: %+v / %v", listing, err)
		}
	}
}
