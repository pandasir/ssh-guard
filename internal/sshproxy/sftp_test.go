package sshproxy

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/store"

	"net"
	"testing"

	"github.com/pkg/sftp"
	sshfx "github.com/pkg/sftp/v2/encoding/ssh/filexfer"
)

// newSFTPTestClient serves the actual SFTP protocol over an in-memory transport.
func newSFTPTestClient(t *testing.T) *sftp.Client {
	t.Helper()
	clientConn, serverConn := net.Pipe()
	server, err := sftp.NewServer(serverConn, sftp.WithServerWorkingDirectory(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		_ = server.Serve()
	}()
	client, err := sftp.NewClientPipe(clientConn, clientConn)
	if err != nil {
		_ = clientConn.Close()
		<-serverDone
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = client.Close()
		_ = clientConn.Close()
		<-serverDone
	})
	return client
}

func TestSFTPTestServer(t *testing.T) {
	client := newSFTPTestClient(t)
	if _, err := client.RealPath("."); err != nil {
		t.Fatalf("resolve server working directory: %v", err)
	}
}

type sftpRecordingFixture struct {
	dir   string
	vault *crypto.Vault
}

func connectSFTPTest(t *testing.T, handler func(ssh.Channel), stall bool) (*LiveSession, sftpRecordingFixture) {
	t.Helper()
	server := newMockSSHServer(t, "testpass", "")
	server.sftpHandler = handler
	server.sftpStall = stall
	st, vault, host, recordings := newTestStoreVaultHost(t, "testpass", false)
	cfg := BridgeConfig{Store: st, Vault: vault, Host: host, RecordingsDir: recordings}
	calls := 0
	cfg.DialConn = func(ctx context.Context, addr string) (net.Conn, error) {
		calls++
		return server.dial(ctx, addr)
	}
	_, err := DialSession(context.Background(), cfg)
	var untrusted *HostKeyUntrustedError
	if !errors.As(err, &untrusted) {
		t.Fatalf("expected TOFU, got %v", err)
	}
	if err := st.UpsertKnownHost(&store.KnownHost{HostID: host.ID, KeyType: untrusted.KeyType, Fingerprint: untrusted.Fingerprint, PublicKeyBase64: untrusted.PublicKeyBase64}); err != nil {
		t.Fatal(err)
	}
	live, err := DialSession(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = live.Close()
		if calls != 2 {
			t.Errorf("SSH dials = %d, want 2 (TOFU and verified connection)", calls)
		}
	})
	return live, sftpRecordingFixture{dir: recordings, vault: vault}
}

func TestSFTPRoundTrip(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture requires a server filesystem that reports POSIX staging permissions")
	}
	for _, backend := range []string{"in-process", "openssh"} {
		t.Run(backend, func(t *testing.T) {
			dir := t.TempDir()
			if backend == "openssh" && runtime.GOOS != "darwin" {
				t.Skip("OpenSSH sftp-server fixture uses the macOS system path")
			}
			live, recordings := connectSFTPTest(t, func(ch ssh.Channel) {
				if backend == "openssh" {
					cmd := exec.Command("/usr/libexec/sftp-server", "-d", dir)
					cmd.Stdin, cmd.Stdout, cmd.Stderr = ch, ch, ch.Stderr()
					_ = cmd.Run()
					return
				}
				server, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(dir))
				if err == nil {
					_ = server.Serve()
				}
			}, false)
			ctx := context.Background()
			listing, err := live.ListRemoteFiles(ctx, "")
			if err != nil || len(listing.Entries) != 0 {
				t.Fatalf("initial listing: %#v, %v", listing, err)
			}
			target, err := RemoteFilePath(listing.Path, "remote.txt")
			if err != nil {
				t.Fatal(err)
			}
			localDir := t.TempDir()
			src := filepath.Join(localDir, "source.txt")
			dst := filepath.Join(localDir, "download.txt")
			content := bytes.Repeat([]byte("transfer-data-not-terminal-output\n"), 90_000)
			if err := os.WriteFile(src, content, 0o600); err != nil {
				t.Fatal(err)
			}
			var transferred int64
			if err := live.UploadFile(ctx, src, target, false, func(n, _ int64) { transferred = n }); err != nil {
				t.Fatal(err)
			}
			if transferred != int64(len(content)) {
				t.Fatalf("progress = %d", transferred)
			}
			logs, err := live.store.ListAuditLogs(100)
			if err != nil {
				t.Fatal(err)
			}
			var foundUpload bool
			for _, entry := range logs {
				if entry.EventType == "SFTP_UPLOAD" && entry.Result == "complete" && entry.RemotePath == target && entry.BytesTransferred == int64(len(content)) {
					foundUpload = true
					if strings.Contains(entry.Detail, localDir) || entry.TargetPath != "" {
						t.Fatal("audit leaked a local path")
					}
				}
			}
			if !foundUpload {
				t.Fatal("completed upload audit missing")
			}
			if info, err := os.Stat(filepath.Join(dir, "remote.txt")); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
				t.Fatalf("remote permissions: %v, %v", info, err)
			}
			listing, err = live.ListRemoteFiles(ctx, listing.Path)
			if err != nil || len(listing.Entries) != 1 || listing.Entries[0].Name() != "remote.txt" {
				t.Fatalf("listing: %#v, %v", listing, err)
			}
			assertContent := func(p string, want []byte) {
				t.Helper()
				got, err := os.ReadFile(p)
				if err != nil || !bytes.Equal(got, want) {
					t.Fatalf("%s: got %d bytes, want %d, error %v", p, len(got), len(want), err)
				}
			}
			if err := live.DownloadFile(ctx, target, dst, false, nil); err != nil {
				t.Fatal(err)
			}
			assertContent(dst, content)
			if err := live.UploadFile(ctx, src, target, false, nil); !errors.Is(err, fs.ErrExist) {
				t.Fatalf("expected conflict, got %v", err)
			}
			replacement := []byte("replacement payload")
			if err := os.WriteFile(src, replacement, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := live.UploadFile(ctx, src, target, true, nil); err != nil {
				t.Fatal(err)
			}
			if err := live.DownloadFile(ctx, target, dst, true, nil); err != nil {
				t.Fatal(err)
			}
			assertContent(dst, replacement)
			emptyDir := filepath.Join(dir, "subdir")
			if err := os.Mkdir(emptyDir, 0o700); err != nil {
				t.Fatal(err)
			}
			subdir, _ := RemoteFilePath(listing.Path, "subdir")
			child, err := live.ListRemoteFiles(ctx, subdir)
			if err != nil || child.Path != subdir || len(child.Entries) != 0 {
				t.Fatalf("directory navigation: %#v, %v", child, err)
			}
			if err := os.Symlink(filepath.Join(dir, "remote.txt"), filepath.Join(dir, "link.txt")); err == nil {
				parent, err := live.ListRemoteFiles(ctx, path.Dir(child.Path))
				if err != nil {
					t.Fatal(err)
				}
				var linkListed bool
				for _, entry := range parent.Entries {
					if entry.Name() == "link.txt" {
						linkListed = entry.Mode()&fs.ModeSymlink != 0 && !IsRegularTransferFile(entry)
					}
				}
				if !linkListed {
					t.Fatal("listing did not identify the symbolic link")
				}
				link, err := RemoteFilePath(listing.Path, "link.txt")
				if err != nil {
					t.Fatal(err)
				}
				if err := live.DownloadFile(ctx, link, dst, true, nil); err == nil {
					t.Fatal("link transfer succeeded")
				}
				assertContent(dst, replacement)
			}
			if err := live.Close(); err != nil {
				t.Fatal(err)
			}
			recording, err := os.ReadFile(filepath.Join(recordings.dir, live.SessionID()+".cast.enc"))
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(recording, []byte("transfer-data-not-terminal-output")) || bytes.Contains(recording, replacement) {
				t.Fatal("recording contains transferred data")
			}
			rec, err := live.store.GetRecording(live.SessionID())
			if err != nil {
				t.Fatal(err)
			}
			reader, err := OpenRecordingReader(*rec, recordings.vault)
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			for {
				event, err := reader.Next()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(event.Data, "transfer-data-not-terminal-output") || strings.Contains(event.Data, string(replacement)) {
					t.Fatal("decrypted recording contains transferred data")
				}
			}
		})
	}
}

func TestSFTPMissingSubsystemPreservesTerminal(t *testing.T) {
	live, _ := connectSFTPTest(t, nil, false)
	if _, err := live.ListRemoteFiles(context.Background(), ""); err == nil {
		t.Fatal("expected subsystem rejection")
	}
	if _, err := live.Write([]byte("hello\n")); err != nil {
		t.Fatalf("terminal write after SFTP rejection: %v", err)
	}
	select {
	case <-live.Done():
		t.Fatal("terminal closed after SFTP rejection")
	default:
	}
}

func TestSFTPCancelStalledSubsystem(t *testing.T) {
	live, _ := connectSFTPTest(t, nil, true)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, err := live.ListRemoteFiles(ctx, ""); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	if time.Since(started) > SFTPCleanupBudget+time.Second {
		t.Fatal("cancellation exceeded its deadline")
	}
	select {
	case <-live.Done():
		t.Fatal("SFTP cancellation closed the shell")
	default:
	}
}

// sftpTestResponder can alter only the server's announcement or withhold a
// response after the fixture has successfully published the new file.
type sftpTestResponder struct {
	ssh.Channel
	withoutExtensions bool
	dropAfterPublish  string
	collideAtPublish  string
}

func (s *sftpTestResponder) Write(packet []byte) (int, error) {
	if s.withoutExtensions && len(packet) >= 9 && packet[4] == byte(sshfx.PacketTypeVersion) {
		version := sshfx.VersionPacket{Version: 3}
		data, err := version.MarshalBinary()
		if err != nil {
			return 0, err
		}
		if _, err = s.Channel.Write(data); err != nil {
			return 0, err
		}
		return len(packet), nil
	}
	if s.collideAtPublish != "" && len(packet) >= 13 && packet[4] == byte(sshfx.PacketTypeStatus) &&
		binary.BigEndian.Uint32(packet[9:13]) == uint32(sshfx.StatusNoSuchFile) {
		staged, _ := filepath.Glob(filepath.Join(filepath.Dir(s.collideAtPublish), ".ssh-guard-*.part"))
		if len(staged) == 1 {
			if err := os.WriteFile(s.collideAtPublish, []byte("concurrent file"), 0o600); err != nil {
				return 0, err
			}
		}
	}
	if s.dropAfterPublish != "" {
		if _, err := os.Stat(s.dropAfterPublish); err == nil {
			_ = s.Close()
			return 0, io.ErrClosedPipe
		}
	}
	return s.Channel.Write(packet)
}

func TestSFTPRejectsUnsupportedUploadBeforeCopy(t *testing.T) {
	dir := t.TempDir()
	live, _ := connectSFTPTest(t, func(ch ssh.Channel) {
		server, err := sftp.NewServer(&sftpTestResponder{Channel: ch, withoutExtensions: true}, sftp.WithServerWorkingDirectory(dir))
		if err == nil {
			_ = server.Serve()
		}
	}, false)
	ctx := context.Background()
	listing, err := live.ListRemoteFiles(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	target, _ := RemoteFilePath(listing.Path, "new")
	err = live.UploadFile(ctx, filepath.Join(t.TempDir(), "missing-local-source"), target, false, nil)
	if err == nil || !strings.Contains(err.Error(), "hardlink@openssh.com") {
		t.Fatalf("expected extension error before opening local source, got %v", err)
	}
	items, err := os.ReadDir(dir)
	if err != nil || len(items) != 0 {
		t.Fatalf("remote staging unexpectedly changed: %v %v", items, err)
	}
}

func TestSFTPLostPublicationAcknowledgement(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture requires a server filesystem that reports POSIX staging permissions")
	}
	dir := t.TempDir()
	localTarget := filepath.Join(dir, "published")
	live, _ := connectSFTPTest(t, func(ch ssh.Channel) {
		server, err := sftp.NewServer(&sftpTestResponder{Channel: ch, dropAfterPublish: localTarget}, sftp.WithServerWorkingDirectory(dir))
		if err == nil {
			_ = server.Serve()
		}
	}, false)
	ctx := context.Background()
	listing, err := live.ListRemoteFiles(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	target, _ := RemoteFilePath(listing.Path, "published")
	src := filepath.Join(t.TempDir(), "source")
	if err := os.WriteFile(src, []byte("committed"), 0o600); err != nil {
		t.Fatal(err)
	}
	err = live.UploadFile(ctx, src, target, false, nil)
	var unknown *UnknownPublicationError
	if !errors.As(err, &unknown) || unknown.Destination != target {
		t.Fatalf("expected unknown outcome for %q, got %v", target, err)
	}
	b, err := os.ReadFile(localTarget)
	if err != nil || string(b) != "committed" {
		t.Fatalf("fixture lost published data: %q %v", b, err)
	}
}

func TestSFTPCancelDuringCopyPreservesTarget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture requires a server filesystem that reports POSIX staging permissions")
	}
	dir := t.TempDir()
	live, _ := connectSFTPTest(t, func(ch ssh.Channel) {
		server, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(dir))
		if err == nil {
			_ = server.Serve()
		}
	}, false)
	targetOnDisk := filepath.Join(dir, "existing")
	if err := os.WriteFile(targetOnDisk, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	listing, err := live.ListRemoteFiles(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	target, _ := RemoteFilePath(listing.Path, "existing")
	src := filepath.Join(t.TempDir(), "source")
	if err := os.WriteFile(src, make([]byte, 256*1024), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	updates := 0
	err = live.UploadFile(ctx, src, target, true, func(_, _ int64) {
		updates++
		cancel()
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	b, err := os.ReadFile(targetOnDisk)
	if err != nil || string(b) != "original" {
		t.Fatalf("existing target changed: %q %v", b, err)
	}
	items, err := os.ReadDir(dir)
	if err != nil || len(items) != 1 {
		t.Fatalf("temporary file not cleaned: %v %v", items, err)
	}
	// All eight WRITEs fit in the first window. The UI stopped at the first
	// acknowledgement, while the audit must include the remaining replies.
	logs, err := live.store.ListAuditLogs(1)
	if err != nil || len(logs) != 1 || logs[0].Result != "cancelled" || logs[0].BytesTransferred != 256*1024 || updates != 1 {
		t.Fatalf("cancelled upload: %d progress updates, audit=%v, err=%v", updates, logs, err)
	}
}

func TestSFTPLocalPublication(t *testing.T) {
	dir := t.TempDir()
	staging := filepath.Join(dir, "staging")
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := createPrivateLocal(staging)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("replacement"); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(staging)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("non-private staging file: %v, %v", info, err)
		}
	}
	if err := publishLocal(staging, target, false); err == nil {
		t.Fatal("publication without permission replaced an existing file")
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "original" {
		t.Fatalf("no-replace left %q: %v", data, err)
	}
	if err := publishLocal(staging, target, true); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(target)
	if err != nil || string(data) != "replacement" {
		t.Fatalf("confirmed replacement left %q: %v", data, err)
	}
}

func TestSFTPNoReplaceAtPublication(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture requires POSIX staging permissions")
	}
	dir := t.TempDir()
	concurrent := filepath.Join(dir, "created-during-publish")
	live, _ := connectSFTPTest(t, func(ch ssh.Channel) {
		server, err := sftp.NewServer(&sftpTestResponder{Channel: ch, collideAtPublish: concurrent}, sftp.WithServerWorkingDirectory(dir))
		if err == nil {
			_ = server.Serve()
		}
	}, false)
	ctx := context.Background()
	listing, err := live.ListRemoteFiles(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	target, _ := RemoteFilePath(listing.Path, filepath.Base(concurrent))
	local := filepath.Join(t.TempDir(), "source")
	if err := os.WriteFile(local, []byte("upload"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := live.UploadFile(ctx, local, target, false, nil); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("expected collision, got %v", err)
	}
	data, err := os.ReadFile(concurrent)
	if err != nil || string(data) != "concurrent file" {
		t.Fatalf("concurrent target changed: %q, %v", data, err)
	}
	items, err := os.ReadDir(dir)
	if err != nil || len(items) != 1 {
		t.Fatalf("expected only concurrent target: %v, %v", items, err)
	}
}

func TestSFTPOpenSSHPublicationWithCleanupRefused(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("OpenSSH sftp-server fixture uses the macOS system path")
	}
	dir := t.TempDir()
	live, _ := connectSFTPTest(t, func(ch ssh.Channel) {
		cmd := exec.Command("/usr/libexec/sftp-server", "-d", dir, "-P", "remove")
		cmd.Stdin, cmd.Stdout, cmd.Stderr = ch, ch, ch.Stderr()
		_ = cmd.Run()
	}, false)
	ctx := context.Background()
	listing, err := live.ListRemoteFiles(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	target, _ := RemoteFilePath(listing.Path, "published")
	local := filepath.Join(t.TempDir(), "source")
	if err := os.WriteFile(local, []byte("upload"), 0o600); err != nil {
		t.Fatal(err)
	}
	err = live.UploadFile(ctx, local, target, false, nil)
	var cleanup *StagingCleanupError
	if !errors.As(err, &cleanup) || !cleanup.Published || cleanup.Path == "" {
		t.Fatalf("expected confirmed publication with cleanup warning, got %v", err)
	}
	logs, err := live.store.ListAuditLogs(50)
	if err != nil {
		t.Fatal(err)
	}
	foundCleanup := false
	for _, entry := range logs {
		if entry.EventType == "SFTP_UPLOAD" && entry.Result == "complete" && entry.Reason == "cleanup_failed" {
			foundCleanup = true
		}
	}
	if !foundCleanup {
		t.Fatalf("confirmed publication cleanup audit missing: %+v", logs)
	}
	for _, name := range []string{"published", path.Base(cleanup.Path)} {
		content, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(content) != "upload" {
			t.Fatalf("expected published data at %s: %q %v", name, content, err)
		}
	}
}

func TestSFTPCreateDirAndRename(t *testing.T) {
	dir := t.TempDir()
	live, _ := connectSFTPTest(t, func(ch ssh.Channel) {
		server, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(dir))
		if err == nil {
			_ = server.Serve()
		}
	}, false)
	ctx := context.Background()
	listing, err := live.ListRemoteFiles(ctx, "")
	if err != nil {
		t.Fatal(err)
	}

	// Reject invalid single-segment names locally without mutating remote state.
	for _, bad := range []string{"", ".", "..", "a/b", "bad\x00name", "bad\nname"} {
		if _, err := live.CreateRemoteDir(ctx, listing.Path, bad); err == nil {
			t.Fatalf("CreateRemoteDir(%q) unexpectedly succeeded", bad)
		}
		if _, err := live.RenameRemoteEntry(ctx, listing.Path, "source.txt", bad); err == nil {
			t.Fatalf("RenameRemoteEntry(_, %q) unexpectedly succeeded", bad)
		}
	}

	// Create valid remote directory.
	created, err := live.CreateRemoteDir(ctx, listing.Path, "releases")
	if err != nil {
		t.Fatalf("CreateRemoteDir failed: %v", err)
	}
	if created != path.Join(listing.Path, "releases") {
		t.Fatalf("created path = %q, want %q", created, path.Join(listing.Path, "releases"))
	}
	info, err := os.Stat(filepath.Join(dir, "releases"))
	if err != nil || !info.IsDir() {
		t.Fatalf("expected remote directory on disk: %v", err)
	}

	// Rename entry to an unused name.
	if err := os.WriteFile(filepath.Join(dir, "draft.txt"), []byte("v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "existing.txt"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	renamed, err := live.RenameRemoteEntry(ctx, listing.Path, "draft.txt", "final.txt")
	if err != nil {
		t.Fatalf("RenameRemoteEntry failed: %v", err)
	}
	if renamed != path.Join(listing.Path, "final.txt") {
		t.Fatalf("renamed path = %q", renamed)
	}
	got, err := os.ReadFile(filepath.Join(dir, "final.txt"))
	if err != nil || string(got) != "v1" {
		t.Fatalf("renamed content = %q, %v", got, err)
	}

	// Reject rename when destination already exists without overwriting it.
	if _, err := live.RenameRemoteEntry(ctx, listing.Path, "final.txt", "existing.txt"); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("expected fs.ErrExist on conflict rename, got %v", err)
	}
	kept, err := os.ReadFile(filepath.Join(dir, "existing.txt"))
	if err != nil || string(kept) != "keep" {
		t.Fatalf("existing target was modified: %q, %v", kept, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "final.txt")); err != nil {
		t.Fatalf("source file should remain intact after rejected rename: %v", err)
	}
	logs, err := live.store.ListAuditLogs(100)
	if err != nil {
		t.Fatal(err)
	}
	var mkdir, rename bool
	for _, entry := range logs {
		if entry.EventType == "SFTP_MKDIR" && entry.Result == "complete" && entry.RemotePath == created {
			mkdir = true
		}
		if entry.EventType == "SFTP_RENAME" && entry.Result == "complete" && entry.RemotePath == path.Join(listing.Path, "draft.txt") && entry.TargetPath == renamed {
			rename = true
		}
	}
	if !mkdir || !rename {
		t.Fatalf("missing mkdir or rename audit: %+v", logs)
	}
}

func TestSFTPAuditFailurePreventsMutation(t *testing.T) {
	dir := canonicalTempDir(t)
	live, _ := connectSFTPTest(t, sftpFixtureHandler(dir), false)
	local := filepath.Join(t.TempDir(), "input")
	if err := os.WriteFile(local, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := live.store.Close(); err != nil {
		t.Fatal(err)
	}
	target := path.Join(dir, "must-not-exist")
	if err := live.UploadFile(context.Background(), local, target, false, nil); err == nil {
		t.Fatal("upload proceeded without audit")
	}
	if _, err := os.Stat(filepath.Join(dir, "must-not-exist")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("destination changed: %v", err)
	}
}
