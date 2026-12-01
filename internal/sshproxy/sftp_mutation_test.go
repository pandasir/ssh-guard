package sshproxy

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

func TestSFTPRemoteMutations(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses POSIX permissions")
	}
	dir := canonicalTempDir(t)
	file := filepath.Join(dir, "regular")
	sub := filepath.Join(dir, "dir")
	if err := os.WriteFile(file, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	live, _ := connectSFTPTest(t, sftpFixtureHandler(dir), false)
	ctx := context.Background()
	listing, err := live.ListRemoteFiles(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	regular, dirEntry, link := fixtureEntry(t, listing, "regular"), fixtureEntry(t, listing, "dir"), fixtureEntry(t, listing, "link")
	if err := live.DeleteRemoteFile(ctx, listing.Path, link); err == nil {
		t.Fatal("symbolic link was accepted")
	}
	if err := live.DeleteRemoteFile(ctx, listing.Path, dirEntry); err == nil {
		t.Fatal("directory deletion was accepted")
	}
	for _, raw := range []string{"64", "180", "4640", "06401"} {
		if _, err := ParseSFTPMode(raw); err == nil {
			t.Fatalf("accepted invalid mode %q", raw)
		}
	}
	mode, err := ParseSFTPMode("0640")
	if err != nil || mode != 0o640 {
		t.Fatalf("parsed %v, %v", mode, err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := live.DeleteRemoteFile(canceled, listing.Path, regular); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled mutation: %v", err)
	}
	if err := live.ChmodRemoteEntry(ctx, listing.Path, regular, mode); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(file)
	if err != nil || fi.Mode().Perm() != 0o640 {
		t.Fatalf("file mode: %v, %v", fi, err)
	}
	if err := live.DeleteRemoteFile(ctx, listing.Path, regular); err == nil {
		t.Fatal("stale listing permitted delete")
	}
	if err := live.ChmodRemoteEntry(ctx, listing.Path, dirEntry, 0o750); err != nil {
		t.Fatal(err)
	}
	fi, err = os.Stat(sub)
	if err != nil || fi.Mode().Perm() != 0o750 {
		t.Fatalf("directory mode: %v, %v", fi, err)
	}
	listing, err = live.ListRemoteFiles(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := live.DeleteRemoteFile(ctx, listing.Path, fixtureEntry(t, listing, "regular")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("file was not deleted: %v", err)
	}
	logs, err := live.store.ListAuditLogs(100)
	if err != nil {
		t.Fatal(err)
	}
	var chmod, deleted bool
	for _, entry := range logs {
		if entry.EventType == "SFTP_CHMOD" && entry.Result == "complete" && entry.RequestedMode == "640" {
			chmod = true
		}
		if entry.EventType == "SFTP_DELETE" && entry.Result == "complete" && entry.RemotePath == file {
			deleted = true
		}
	}
	if !chmod || !deleted {
		t.Fatalf("missing mutation audit: %+v", logs)
	}
}

func TestSFTPRemoveReportsUnknownAcknowledgement(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses POSIX paths")
	}
	dir := canonicalTempDir(t)
	file := filepath.Join(dir, "victim")
	if err := os.WriteFile(file, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	live, _ := connectSFTPTest(t, func(ch ssh.Channel) {
		server, err := sftp.NewServer(&sftpDropRemoveReply{Channel: ch, removed: file}, sftp.WithServerWorkingDirectory(dir))
		if err == nil {
			_ = server.Serve()
		}
	}, false)
	listing, err := live.ListRemoteFiles(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	err = live.DeleteRemoteFile(context.Background(), listing.Path, fixtureEntry(t, listing, "victim"))
	var unknown *UnknownMutationError
	if !errors.As(err, &unknown) || unknown.Path != file {
		t.Fatalf("lost reply did not report original destination: %v", err)
	}
	logs, err := live.store.ListAuditLogs(100)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, entry := range logs {
		if entry.EventType == "SFTP_DELETE" && entry.Result == "unknown" && entry.RemotePath == file {
			found = true
		}
	}
	if !found {
		t.Fatalf("unknown mutation audit missing: %+v", logs)
	}
}

type sftpDropRemoveReply struct {
	ssh.Channel
	removed string
}

func (c *sftpDropRemoveReply) Write(p []byte) (int, error) {
	if _, err := os.Lstat(c.removed); errors.Is(err, fs.ErrNotExist) {
		c.Close()
		return 0, io.ErrClosedPipe
	}
	return c.Channel.Write(p)
}

func canonicalTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func sftpFixtureHandler(dir string) func(ssh.Channel) {
	return func(ch ssh.Channel) {
		server, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(dir))
		if err == nil {
			_ = server.Serve()
		}
	}
}

func fixtureEntry(t *testing.T, listing RemoteDirectory, name string) fs.FileInfo {
	t.Helper()
	for _, entry := range listing.Entries {
		if entry.Name() == name {
			return entry
		}
	}
	t.Fatalf("fixture missing entry %q", name)
	return nil
}
