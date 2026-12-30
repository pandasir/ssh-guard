package sshproxy

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"ssh-guard/internal/store"

	"github.com/pkg/sftp"
	sshfx "github.com/pkg/sftp/v2/encoding/ssh/filexfer"
	"golang.org/x/crypto/ssh"
)

func TestSFTPBatchRoundTripAndNoUnexpectedOverwrite(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture needs POSIX server staging permissions")
	}
	remoteRoot, sourceRoot, localTarget := canonicalTempDir(t), canonicalTempDir(t), canonicalTempDir(t)
	tree := filepath.Join(sourceRoot, "tree")
	if err := os.MkdirAll(filepath.Join(tree, "empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(tree, "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	standalone := filepath.Join(sourceRoot, "standalone")
	writeBatchFixture(t, standalone, "individual-file")
	writeBatchFixture(t, filepath.Join(tree, "nested", "child"), "nested-content")
	if err := os.Symlink("nested", filepath.Join(tree, "link")); err != nil {
		t.Fatal(err)
	}
	live, _ := connectSFTPTest(t, sftpFixtureHandler(remoteRoot), false)
	ctx := context.Background()
	plan, err := live.PlanSFTPBatch(ctx, SFTPBatchSelection{RemoteDir: remoteRoot, LocalSources: []string{tree, standalone}})
	if err != nil {
		t.Fatal(err)
	}
	writeBatchFixture(t, filepath.Join(remoteRoot, "standalone"), "late-destination")
	out, err := live.RunSFTPBatch(ctx, plan, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	assertBatchState(t, out, "tree/nested/child", BatchComplete)
	assertBatchState(t, out, "tree/empty", BatchComplete)
	assertBatchState(t, out, "tree/link", BatchFailed)
	assertBatchState(t, out, "standalone", BatchFailed)
	logs, err := live.store.ListAuditLogs(500)
	if err != nil {
		t.Fatal(err)
	}
	var firstBatch string
	seen := make(map[string]bool)
	for _, entry := range logs {
		if entry.BatchID == "" {
			continue
		}
		if firstBatch == "" {
			firstBatch = entry.BatchID
		}
		if entry.BatchID != firstBatch || seen[entry.ItemID] {
			t.Fatalf("duplicate or inconsistent batch entry: %+v", entry)
		}
		seen[entry.ItemID] = true
		if entry.Result == "pending" {
			t.Fatalf("unsettled batch entry: %+v", entry)
		}
	}
	if len(seen) != len(plan.Items) {
		t.Fatalf("batch audit rows=%d items=%d", len(seen), len(plan.Items))
	}
	if _, err := live.RunSFTPBatch(ctx, plan, nil, nil); err != nil {
		t.Fatal(err)
	}
	retryLogs, err := live.store.ListAuditLogs(500)
	if err != nil || len(retryLogs) != len(logs) {
		t.Fatalf("retry duplicated audit: before=%d after=%d err=%v", len(logs), len(retryLogs), err)
	}
	if data, err := os.ReadFile(filepath.Join(remoteRoot, "standalone")); err != nil || string(data) != "late-destination" {
		t.Fatalf("late destination changed: %q, %v", data, err)
	}
	writeBatchFixture(t, filepath.Join(localTarget, "standalone"), "unconfirmed")
	down, err := live.PlanSFTPBatch(ctx, SFTPBatchSelection{RemoteDir: remoteRoot, RemoteNames: []string{"tree", "standalone"}, LocalDestination: localTarget})
	if err != nil {
		t.Fatal(err)
	}
	out, err = live.RunSFTPBatch(ctx, down, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	assertBatchState(t, out, "standalone", BatchSkipped)
	assertBatchState(t, out, "tree/nested/child", BatchComplete)
	assertBatchState(t, out, "tree/empty", BatchComplete)
	for rel, want := range map[string]string{"standalone": "unconfirmed", "tree/nested/child": "nested-content"} {
		if data, err := os.ReadFile(filepath.Join(localTarget, filepath.FromSlash(rel))); err != nil || string(data) != want {
			t.Fatalf("download %s: %q, %v", rel, data, err)
		}
	}
	info, err := os.Stat(filepath.Join(localTarget, "tree", "empty"))
	if err != nil || !info.IsDir() {
		t.Fatalf("empty directory not downloaded: %v", err)
	}
}

func TestSFTPBatchAuditFailureStopsAndRecoversPending(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses POSIX permissions")
	}
	remote, source := canonicalTempDir(t), canonicalTempDir(t)
	first, second := filepath.Join(source, "first"), filepath.Join(source, "second")
	writeBatchFixture(t, first, "first")
	writeBatchFixture(t, second, "second")
	live, fixture := connectSFTPTest(t, sftpFixtureHandler(remote), false)
	ctx := context.Background()
	plan, err := live.PlanSFTPBatch(ctx, SFTPBatchSelection{RemoteDir: remote, LocalSources: []string{first, second}})
	if err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(filepath.Dir(fixture.dir), "test.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TRIGGER fail_audit_update BEFORE UPDATE OF result ON audit_logs WHEN OLD.result='pending' BEGIN SELECT RAISE(ABORT,'test failure'); END`); err != nil {
		t.Fatal(err)
	}
	results, err := live.RunSFTPBatch(ctx, plan, nil, nil)
	if err == nil || len(results) != 2 || results[1].State != BatchSkipped {
		t.Fatalf("batch result: %+v %v", results, err)
	}
	if _, err := os.Stat(filepath.Join(remote, "second")); !os.IsNotExist(err) {
		t.Fatalf("second item executed: %v", err)
	}
	if _, err := db.Exec(`DROP TRIGGER fail_audit_update`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	if err := live.store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	logs, err := reopened.ListAuditLogs(50)
	if err != nil {
		t.Fatal(err)
	}
	unknown := 0
	for _, entry := range logs {
		if entry.BatchID != "" && entry.Result == "unknown" {
			unknown++
		}
	}
	if unknown != 2 {
		t.Fatalf("pending entries not recovered: %+v", logs)
	}
}

func TestSFTPBatchLimitsAndUnavailablePublication(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses POSIX server paths")
	}
	remoteRoot, sourceRoot := canonicalTempDir(t), canonicalTempDir(t)
	many := filepath.Join(sourceRoot, "large")
	if err := os.Mkdir(many, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i <= batchDirectoryLimit; i++ {
		writeBatchFixture(t, filepath.Join(many, fmt.Sprintf("entry-%d", i)), "")
	}
	base := filepath.Join(sourceRoot, "regular")
	writeBatchFixture(t, base, "fixture")
	live, _ := connectSFTPTest(t, func(ch ssh.Channel) {
		server, err := sftp.NewServer(&sftpTestResponder{Channel: ch, withoutExtensions: true}, sftp.WithServerWorkingDirectory(remoteRoot))
		if err == nil {
			_ = server.Serve()
		}
	}, false)
	ctx := context.Background()
	plan, err := live.PlanSFTPBatch(ctx, SFTPBatchSelection{RemoteDir: remoteRoot,
		LocalSources: []string{many, filepath.Join(many, "entry-0"), base, base}})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Items) != 4 || !strings.Contains(plan.Items[0].Issue, "2000") || plan.Items[1].Issue == "" || plan.Items[3].Issue == "" {
		t.Fatalf("unexpected batch limits: %+v", plan.Items)
	}
	out, err := live.RunSFTPBatch(ctx, plan, nil, nil)
	if err != nil || out[2].State != BatchFailed || !strings.Contains(out[2].Detail, "hardlink") {
		t.Fatalf("unsafe server did not fail before publication: %+v %v", out, err)
	}
	entries, err := os.ReadDir(remoteRoot)
	if err != nil || len(entries) != 0 {
		t.Fatalf("batch left files or staging behind: %v %v", entries, err)
	}
}

func TestSFTPBatchRejectsLocalDirectorySwappedToLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses POSIX paths and symbolic links")
	}
	remote, local, outside := canonicalTempDir(t), canonicalTempDir(t), canonicalTempDir(t)
	if err := os.Mkdir(filepath.Join(remote, "tree"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeBatchFixture(t, filepath.Join(remote, "tree", "file"), "fixture")
	live, _ := connectSFTPTest(t, sftpFixtureHandler(remote), false)
	ctx := context.Background()
	plan, err := live.PlanSFTPBatch(ctx, SFTPBatchSelection{
		RemoteDir: remote, RemoteNames: []string{"tree"}, LocalDestination: local,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(local, "tree")); err != nil {
		t.Fatal(err)
	}
	out, err := live.RunSFTPBatch(ctx, plan, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	assertBatchState(t, out, "tree", BatchFailed)
	assertBatchState(t, out, "tree/file", BatchSkipped)
	forbidden, err := os.ReadDir(outside)
	if err != nil || len(forbidden) != 0 {
		t.Fatalf("batch escaped the selected directory: %v, %v", forbidden, err)
	}
}

func TestSFTPBatchCancellationKeepsCompletedFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture needs POSIX server staging permissions")
	}
	remote, source := canonicalTempDir(t), canonicalTempDir(t)
	first, second := filepath.Join(source, "first"), filepath.Join(source, "second")
	writeBatchFixture(t, first, "first fixture")
	writeBatchFixture(t, second, "second fixture")
	live, _ := connectSFTPTest(t, sftpFixtureHandler(remote), false)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	plan, err := live.PlanSFTPBatch(ctx, SFTPBatchSelection{RemoteDir: remote, LocalSources: []string{first, second}})
	if err != nil {
		t.Fatal(err)
	}
	results, err := live.RunSFTPBatch(ctx, plan, nil, func(processed, _ int, _ SFTPBatchItem, _, _ int64) {
		if processed == 1 {
			cancel()
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	assertBatchState(t, results, "first", BatchComplete)
	assertBatchState(t, results, "second", BatchCanceled)
	contents, err := os.ReadFile(filepath.Join(remote, "first"))
	if err != nil || string(contents) != "first fixture" {
		t.Fatalf("cancelled batch altered a completed file: %q, %v", contents, err)
	}
	if _, err := os.Stat(filepath.Join(remote, "second")); !os.IsNotExist(err) {
		t.Fatalf("cancelled batch published the next item: %v", err)
	}
}

type cancelDownloadOnRecheck struct {
	ssh.Channel
	cancel   context.CancelFunc
	sentData bool
}

func (s *cancelDownloadOnRecheck) Write(packet []byte) (int, error) {
	if len(packet) >= 9 {
		switch sshfx.PacketType(packet[4]) {
		case sshfx.PacketTypeData:
			s.sentData = true
		case sshfx.PacketTypeAttrs:
			// The first attribute reply after DATA is part of the final source check.
			if s.sentData {
				s.cancel()
				s.sentData = false
			}
		}
	}
	return s.Channel.Write(packet)
}

func TestSFTPBatchDownloadCancelDuringFinalCheck(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses POSIX server paths")
	}
	remote, local := canonicalTempDir(t), canonicalTempDir(t)
	target := filepath.Join(local, "file")
	writeBatchFixture(t, target, "original")
	writeBatchFixture(t, filepath.Join(remote, "file"), "new")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	live, _ := connectSFTPTest(t, func(ch ssh.Channel) {
		responder := &cancelDownloadOnRecheck{Channel: ch, cancel: cancel}
		server, err := sftp.NewServer(responder, sftp.WithServerWorkingDirectory(remote))
		if err == nil {
			_ = server.Serve()
		}
	}, false)
	plan, err := live.PlanSFTPBatch(ctx, SFTPBatchSelection{
		RemoteDir: remote, RemoteNames: []string{"file"}, LocalDestination: local,
	})
	if err != nil {
		t.Fatal(err)
	}
	results, err := live.RunSFTPBatch(ctx, plan, map[string]bool{target: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ctx.Err() == nil {
		t.Fatal("fixture did not cancel during final source verification")
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "original" {
		t.Fatalf("cancelled download changed original: %q, %v", data, err)
	}
	if entries, err := os.ReadDir(local); err != nil || len(entries) != 1 {
		t.Fatalf("cancelled download left staging files: %v, %v", entries, err)
	}
	assertBatchState(t, results, "file", BatchCanceled)
}

func TestSFTPBatchDuplicateDirectoryBlocksDescendantsInPlan(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture needs POSIX server staging permissions")
	}
	remote, sourceA, sourceB := canonicalTempDir(t), canonicalTempDir(t), canonicalTempDir(t)
	dirA := filepath.Join(sourceA, "dup")
	dirB := filepath.Join(sourceB, "dup")
	if err := os.Mkdir(dirA, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dirB, 0o700); err != nil {
		t.Fatal(err)
	}
	writeBatchFixture(t, filepath.Join(dirA, "a.txt"), "from-a")
	writeBatchFixture(t, filepath.Join(dirB, "b.txt"), "from-b")
	// Pre-create b.txt on remote so we verify the blocked descendant is NOT surfaced as an overwrite conflict.
	if err := os.Mkdir(filepath.Join(remote, "dup"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeBatchFixture(t, filepath.Join(remote, "dup", "b.txt"), "existing")

	live, _ := connectSFTPTest(t, sftpFixtureHandler(remote), false)
	plan, err := live.PlanSFTPBatch(context.Background(), SFTPBatchSelection{
		RemoteDir:    remote,
		LocalSources: []string{dirA, dirB},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Expect items: dup (A), dup/a.txt (A), dup (B - duplicate issue), dup/b.txt (B - blocked by parent).
	if len(plan.Items) != 4 {
		t.Fatalf("unexpected plan item count %d: %+v", len(plan.Items), plan.Items)
	}
	if !strings.Contains(plan.Items[2].Issue, "同名目标") {
		t.Fatalf("duplicate dir missing issue: %+v", plan.Items[2])
	}
	if plan.Items[3].Issue == "" || plan.Items[3].Conflict {
		t.Fatalf("descendant of duplicate dir should be blocked without conflict: %+v", plan.Items[3])
	}
}

func writeBatchFixture(t *testing.T, file, content string) {
	t.Helper()
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertBatchState(t *testing.T, results []SFTPBatchResult, relative string, state BatchItemState) {
	t.Helper()
	for _, result := range results {
		if result.Item.Relative == relative {
			if result.State != state {
				t.Fatalf("%s: got %s (%s), want %s", relative, result.State, result.Detail, state)
			}
			return
		}
	}
	t.Fatalf("batch result missing %q", relative)
}
