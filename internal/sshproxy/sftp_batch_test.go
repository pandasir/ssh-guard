package sshproxy

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/pkg/sftp"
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
