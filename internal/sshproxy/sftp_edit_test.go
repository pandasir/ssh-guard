package sshproxy

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

func TestSFTPRemoteTextEditing(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture requires POSIX staging permissions")
	}
	ctx := t.Context()
	dir := t.TempDir()
	client, recording := connectSFTPTest(t, func(ch ssh.Channel) {
		server, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(dir))
		if err == nil {
			_ = server.Serve()
		}
	}, false)
	put := func(name string, content []byte) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, content, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	remote := put("edit.txt", []byte("ordinary test file\n"))
	full := bytes.Repeat([]byte("x"), MaxRemoteTextBytes)
	atLimit := put("limit.txt", full)
	oversize := put("oversize.txt", append(bytes.Clone(full), 'x'))
	binary := put("binary.txt", []byte{0, 0xff, 0x41})
	link := filepath.Join(dir, "link.txt")
	if err := os.Symlink(remote, link); err != nil {
		t.Fatal(err)
	}
	data, _, err := client.OpenRemoteText(ctx, atLimit)
	if err != nil || len(data) != MaxRemoteTextBytes {
		t.Fatalf("read at limit: %d %v", len(data), err)
	}
	clear(data)
	for _, target := range []string{oversize, binary, link} {
		if _, _, err := client.OpenRemoteText(ctx, target); !errors.Is(err, ErrRemoteTextUnsupported) {
			t.Fatalf("unexpected edit of %q: %v", target, err)
		}
	}
	data, revision, err := client.OpenRemoteText(ctx, remote)
	if err != nil || string(data) != "ordinary test file\n" {
		t.Fatalf("read original: %q %v", data, err)
	}
	clear(data)
	info, err := os.Stat(remote)
	if err != nil {
		t.Fatal(err)
	}
	put("edit.txt", []byte("changed! test file\n"))
	if err := os.Chtimes(remote, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := client.SaveRemoteText(ctx, revision, []byte("do not replace")); !errors.Is(err, ErrRemoteTextChanged) {
		t.Fatalf("same-metadata concurrent edit: %v", err)
	}
	data, revision, err = client.OpenRemoteText(ctx, remote)
	clear(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.SaveRemoteText(ctx, revision, append(bytes.Clone(full), 'x')); !errors.Is(err, ErrRemoteTextUnsupported) {
		t.Fatalf("save after exceeding size limit: %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := client.SaveRemoteText(cancelled, revision, []byte("cancelled")); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled save: %v", err)
	}
	if err := client.SaveRemoteText(ctx, revision, []byte("独立文件内容\n")); err != nil {
		t.Fatal(err)
	}
	updated, err := os.ReadFile(remote)
	if err != nil || string(updated) != "独立文件内容\n" {
		t.Fatalf("remote text: %q %v", updated, err)
	}
	if info, err := os.Stat(remote); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("replacement permissions: %v %v", info, err)
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	entries, err := client.store.ListAuditLogs(50)
	if err != nil {
		t.Fatal(err)
	}
	audited := false
	for _, entry := range entries {
		if entry.EventType == "SFTP_UPLOAD" && entry.Result == "complete" && entry.RemotePath == remote && entry.BytesTransferred == int64(len(updated)) {
			audited = true
		}
		if strings.Contains(entry.Detail, string(updated)) {
			t.Fatal("edit content reached audit metadata")
		}
	}
	if !audited {
		t.Fatal("completed edit not audited as an upload")
	}
	rec, err := client.store.GetRecording(client.SessionID())
	if err != nil {
		t.Fatal(err)
	}
	reader, err := OpenRecordingReader(*rec, recording.vault)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	for {
		event, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil || strings.Contains(event.Data, string(updated)) {
			t.Fatalf("edit content reached the terminal recording: %v", err)
		}
	}
}

type editReplyFixture struct {
	sftpTestResponder
	target string
}

func (s *editReplyFixture) Write(packet []byte) (int, error) {
	if s.target != "" {
		if content, err := os.ReadFile(s.target); err == nil && string(content) == "edited" {
			_ = s.Close()
			return 0, io.ErrClosedPipe
		}
	}
	return s.sftpTestResponder.Write(packet)
}

func TestSFTPRemoteTextNeedsAtomicPublishAndReportsUnknown(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture requires POSIX staging permissions")
	}
	for _, missing := range []bool{true, false} {
		dir := t.TempDir()
		target := filepath.Join(dir, "edit.txt")
		if err := os.WriteFile(target, []byte("original"), 0o600); err != nil {
			t.Fatal(err)
		}
		live, _ := connectSFTPTest(t, func(ch ssh.Channel) {
			fixture := &editReplyFixture{sftpTestResponder: sftpTestResponder{Channel: ch, withoutExtensions: missing}}
			if !missing {
				fixture.target = target
			}
			server, err := sftp.NewServer(fixture, sftp.WithServerWorkingDirectory(dir))
			if err == nil {
				_ = server.Serve()
			}
		}, false)
		data, revision, err := live.OpenRemoteText(t.Context(), target)
		clear(data)
		if err != nil {
			t.Fatal(err)
		}
		err = live.SaveRemoteText(t.Context(), revision, []byte("edited"))
		var unknown *UnknownPublicationError
		if missing {
			if err == nil || !strings.Contains(err.Error(), "posix-rename@openssh.com") {
				t.Fatalf("missing extension did not stop edit: %v", err)
			}
			if stored, err := os.ReadFile(target); err != nil || string(stored) != "original" {
				t.Fatalf("missing extension modified original: %v", err)
			}
		} else if !errors.As(err, &unknown) || unknown.Destination != target {
			t.Fatalf("unexpected lost acknowledgement result: %v", err)
		}
	}
}
