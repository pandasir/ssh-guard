package sshproxy

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

func TestSFTPInteractiveJumpRejectsTargetFileOperations(t *testing.T) {
	live := &LiveSession{ptyJumpMode: true, routeHosts: []HostEndpoint{{Name: "first"}, {Name: "bastion", Address: "gateway.test", Port: 2222}}}
	if endpoint := live.SFTPEndpoint(); endpoint.String() != "gateway.test:2222" {
		t.Fatalf("wrong file endpoint: %v", endpoint)
	}
	_, creation := live.CreateRemoteFile(t.Context(), "/", "new")
	for _, err := range []error{
		creation,
		live.MoveRemoteEntry(t.Context(), "/", nil, "/tmp"),
		live.DeleteRemoteTree(t.Context(), "/", nil),
		live.CompressRemoteEntry(t.Context(), "/", nil, "a.zip"),
		live.ExtractRemoteArchive(t.Context(), "/", nil, "unpacked"),
	} {
		if !errors.Is(err, errSFTPInteractiveJump) {
			t.Fatalf("target-only operation accepted an interactive jump: %v", err)
		}
	}
}

func TestSFTPRemoteFileOperations(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture assumes a POSIX remote")
	}
	dir := canonicalTempDir(t)
	target := filepath.Join(dir, "sub dir")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	live, _ := connectSFTPTest(t, sftpFixtureHandler(dir), false)
	ctx := t.Context()
	file, err := live.CreateRemoteFile(ctx, dir, "run.sh")
	if err != nil {
		t.Fatal(err)
	}
	if stat, err := os.Stat(file); err != nil || stat.Size() != 0 || stat.Mode().Perm() != 0o600 {
		t.Fatalf("new file: %v / %v", stat, err)
	}
	if err := os.Chmod(file, 0o751); err != nil {
		t.Fatal(err)
	}
	_, rev, err := live.OpenRemoteText(ctx, file)
	if err != nil {
		t.Fatal(err)
	}
	if err := live.SaveRemoteText(ctx, rev, []byte("script")); err != nil {
		t.Fatal(err)
	}
	if stat, err := os.Stat(file); err != nil || stat.Mode().Perm() != 0o751 {
		t.Fatalf("editing discarded execute permission: %v / %v", stat, err)
	}
	if _, err := live.CreateRemoteFile(ctx, dir, "run.sh"); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("overwrote existing file: %v", err)
	}
	listing, err := live.ListRemoteFiles(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	entry := fixtureEntry(t, listing, "run.sh")
	if err := live.MoveRemoteEntry(ctx, dir, entry, target); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(target, "run.sh")
	if data, err := os.ReadFile(dest); err != nil || string(data) != "script" {
		t.Fatalf("move: %q %v", data, err)
	}
	if err := os.WriteFile(file, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	listing, err = live.ListRemoteFiles(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := live.MoveRemoteEntry(ctx, dir, fixtureEntry(t, listing, "run.sh"), target); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("move overwrite: %v", err)
	}
	if err := live.MoveRemoteEntry(ctx, dir, fixtureEntry(t, listing, "sub dir"), target); err == nil {
		t.Fatal("accepted move into self")
	}
	if err := os.Symlink(file, filepath.Join(target, "link")); err != nil {
		t.Fatal(err)
	}
	listing, err = live.ListRemoteFiles(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := live.DeleteRemoteTree(ctx, dir, fixtureEntry(t, listing, "sub dir")); err == nil {
		t.Fatal("deleted a folder containing a link")
	}
	for _, expected := range []string{file, dest} {
		if _, err := os.Stat(expected); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(filepath.Join(target, "link")); err != nil {
		t.Fatal(err)
	}
	listing, err = live.ListRemoteFiles(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := live.DeleteRemoteTree(ctx, dir, fixtureEntry(t, listing, "sub dir")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("folder still exists: %v", err)
	}
	logs, err := live.store.ListAuditLogs(50)
	if err != nil {
		t.Fatal(err)
	}
	missing := map[string]bool{"SFTP_CREATE": true, "SFTP_MOVE": true, "SFTP_DELETE_TREE": true}
	for _, record := range logs {
		if record.Result == "complete" {
			delete(missing, record.EventType)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("missing audits: %v", missing)
	}
}

func TestSFTPArchiveRoundTrip(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture assumes a POSIX remote")
	}
	dir := canonicalTempDir(t)
	root := filepath.Join(dir, "source")
	if err := os.MkdirAll(filepath.Join(root, "子目录", "empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	data := make([]byte, 3*sftpBlockSize+777)
	if _, err := rand.Read(data); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "子目录", "test data"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	live, _ := connectSFTPTest(t, sftpFixtureHandler(dir), false)
	ctx := t.Context()
	for _, ext := range []string{".zip", ".tar.gz", ".tar"} {
		t.Run(ext, func(t *testing.T) {
			listing, err := live.ListRemoteFiles(ctx, dir)
			if err != nil {
				t.Fatal(err)
			}
			name := "test" + ext
			if err := live.CompressRemoteEntry(ctx, dir, fixtureEntry(t, listing, "source"), name); err != nil {
				t.Fatal(err)
			}
			if err := live.CompressRemoteEntry(ctx, dir, fixtureEntry(t, listing, "source"), name); !errors.Is(err, fs.ErrExist) {
				t.Fatalf("accepted existing archive: %v", err)
			}
			listing, err = live.ListRemoteFiles(ctx, dir)
			if err != nil {
				t.Fatal(err)
			}
			entry := fixtureEntry(t, listing, name)
			out := "unpacked" + ext
			if err := live.ExtractRemoteArchive(ctx, dir, entry, out); err != nil {
				t.Fatal(err)
			}
			if err := live.ExtractRemoteArchive(ctx, dir, entry, out); !errors.Is(err, fs.ErrExist) {
				t.Fatalf("accepted existing destination: %v", err)
			}
			target := filepath.Join(dir, out, "source", "子目录")
			got, err := os.ReadFile(filepath.Join(target, "test data"))
			if err != nil || !bytes.Equal(data, got) {
				t.Fatalf("archive corrupted: %v", err)
			}
			if info, err := os.Stat(filepath.Join(target, "empty")); err != nil || !info.IsDir() {
				t.Fatalf("empty folder: %v", err)
			}
		})
	}
	logs, err := live.store.ListAuditLogs(50)
	if err != nil {
		t.Fatal(err)
	}
	observed := make(map[string]int)
	for _, record := range logs {
		if record.EventType == "SFTP_COMPRESS" || record.EventType == "SFTP_EXTRACT" {
			if record.TargetPath == "" || record.Result == "complete" && record.BytesTransferred == 0 {
				t.Fatalf("incomplete archive audit: %+v", record)
			}
			observed[record.EventType+"/"+record.Result]++
		}
	}
	for _, action := range []string{"SFTP_COMPRESS", "SFTP_EXTRACT"} {
		if observed[action+"/complete"] != 3 || observed[action+"/failed"] != 3 {
			t.Fatalf("missing archive audit: %+v", observed)
		}
	}
}

type stageObserver struct {
	ssh.Channel
	dir     string
	onStage func(string)
}

func (s *stageObserver) Write(data []byte) (int, error) {
	if staged, _ := filepath.Glob(filepath.Join(s.dir, ".ssh-guard-*.part")); len(staged) > 0 {
		s.onStage(staged[0])
	}
	return s.Channel.Write(data)
}

func observeStage(dir string, onStage func(string)) func(ssh.Channel) {
	return func(ch ssh.Channel) {
		fixture := &stageObserver{Channel: ch, dir: dir, onStage: onStage}
		server, err := sftp.NewServer(fixture, sftp.WithServerWorkingDirectory(dir))
		if err == nil {
			_ = server.Serve()
		}
	}
}

func TestSFTPRemoteEditRejectsUnconfirmedMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture assumes a POSIX remote")
	}
	dir := canonicalTempDir(t)
	name := filepath.Join(dir, "run.sh")
	if err := os.WriteFile(name, []byte("original"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Simulate a server that acknowledges chmod but forces files to 0600.
	live, _ := connectSFTPTest(t, observeStage(dir, func(staged string) { _ = os.Chmod(staged, 0o600) }), false)
	_, revision, err := live.OpenRemoteText(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}
	if err := live.SaveRemoteText(t.Context(), revision, []byte("edited")); err == nil {
		t.Fatal("published a script with missing execute permission")
	}
	if content, err := os.ReadFile(name); err != nil || string(content) != "original" {
		t.Fatalf("original replaced: %q %v", content, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("staging not cleaned: %v %v", entries, err)
	}
}

func TestSFTPArchiveCancellation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture assumes a POSIX remote")
	}
	dir := canonicalTempDir(t)
	writeBatchFixture(t, filepath.Join(dir, "source"), "original")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	live, _ := connectSFTPTest(t, observeStage(dir, func(string) { cancel() }), false)
	listing, err := live.ListRemoteFiles(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	err = live.CompressRemoteEntry(ctx, dir, fixtureEntry(t, listing, "source"), "cancelled.zip")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation: %v", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 || entries[0].Name() != "source" {
		t.Fatalf("staging not cleaned: %v %v", entries, err)
	}
	logs, err := live.store.ListAuditLogs(20)
	if err != nil {
		t.Fatal(err)
	}
	for _, record := range logs {
		if record.EventType == "SFTP_COMPRESS" && record.Result == "cancelled" {
			return
		}
	}
	t.Fatalf("missing cancellation audit: %v", logs)
}

func TestSFTPArchiveRejectsUnsafeEntries(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture assumes a POSIX remote")
	}
	dir := canonicalTempDir(t)
	live, _ := connectSFTPTest(t, sftpFixtureHandler(dir), false)
	ctx := t.Context()
	for _, name := range []string{"../outside", "/absolute", "./../escape", "C:\\windows", "a/../../bad", "link", "safe"} {
		var buf bytes.Buffer
		w := zip.NewWriter(&buf)
		if _, err := w.Create("safe"); err != nil {
			t.Fatal(err)
		}
		header := &zip.FileHeader{Name: name}
		if name == "link" {
			header.SetMode(fs.ModeSymlink | 0o777)
		}
		if _, err := w.CreateHeader(header); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "test.zip"), buf.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		listing, err := live.ListRemoteFiles(ctx, dir)
		if err != nil {
			t.Fatal(err)
		}
		if err := live.ExtractRemoteArchive(ctx, dir, fixtureEntry(t, listing, "test.zip"), "out"); err == nil {
			t.Fatalf("accepted unsafe path or duplicate %q", name)
		}
		if files, err := os.ReadDir(dir); err != nil || len(files) != 1 || files[0].Name() != "test.zip" {
			t.Fatalf("unexpected leftovers for %q: %v %v", name, files, err)
		}
	}
}
