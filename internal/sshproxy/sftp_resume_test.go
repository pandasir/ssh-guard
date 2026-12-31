package sshproxy

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

func resumeFixture(t *testing.T) (*LiveSession, string, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fixture server requires POSIX permissions")
	}
	dir := canonicalTempDir(t)
	live, _ := connectSFTPTest(t, func(ch ssh.Channel) {
		server, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(dir))
		if err == nil {
			_ = server.Serve()
		}
	}, false)
	return live, filepath.Join(canonicalTempDir(t), "local"), filepath.Join(dir, "remote")
}

func pauseFixture(t *testing.T, live *LiveSession, job *SFTPTransfer) int64 {
	t.Helper()
	ctx, pause := context.WithCancelCause(t.Context())
	defer pause(context.Canceled)
	err := live.RunSFTPTransfer(ctx, job, job.NeedsOverwrite(), func(copied, total int64) {
		if copied > 0 && copied < total {
			pause(ErrTransferPaused)
		}
	})
	if !errors.Is(err, ErrTransferPaused) || !job.HasPartial() {
		t.Fatalf("pause failed: %v", err)
	}
	info, err := os.Stat(job.PartPath())
	if err != nil || info.Size() <= 0 || info.Mode().Perm() != 0o600 {
		t.Fatalf("invalid part: %v / %v", info, err)
	}
	return info.Size()
}

func TestResumeSFTPStartsAtVerifiedOffset(t *testing.T) {
	for _, upload := range []bool{false, true} {
		t.Run(map[bool]string{false: "download", true: "upload"}[upload], func(t *testing.T) {
			live, local, remote := resumeFixture(t)
			source, target := remote, local
			if upload {
				source, target = local, remote
			}
			data := bytes.Repeat([]byte("large file contents\n"), 100000)
			if err := os.WriteFile(source, data, 0o600); err != nil {
				t.Fatal(err)
			}
			writeBatchFixture(t, target, "original")
			job, err := live.PrepareSFTPTransfer(t.Context(), upload, local, remote)
			if err != nil || !job.NeedsOverwrite() {
				t.Fatal(err)
			}
			if err = live.RunSFTPTransfer(t.Context(), job, false, nil); !errors.Is(err, ErrTransferChanged) {
				t.Fatal("overwrite was not checked", err)
			}
			offset := pauseFixture(t, live, job)
			if offset >= int64(len(data)) {
				t.Fatalf("paused too late: %d", offset)
			}
			if old, _ := os.ReadFile(target); string(old) != "original" {
				t.Fatal("pause replaced live target")
			}
			if live.serverFingerprint == "" {
				t.Fatal("missing verified fingerprint")
			}
			other := &LiveSession{host: live.host, serverFingerprint: "different"}
			if err = other.RunSFTPTransfer(t.Context(), job, true, nil); !errors.Is(err, ErrTransferChanged) {
				t.Fatal("destination identity not checked", err)
			}
			var start, total int64
			err = live.RunSFTPTransfer(t.Context(), job, true, func(copied, size int64) {
				if start == 0 {
					start = copied
				}
				total = size
			})
			if err != nil || start != offset || total != int64(len(data)) || job.HasPartial() {
				t.Fatalf("resume = %d/%d, want %d/%d: %v", start, total, offset, len(data), err)
			}
			if got, err := os.ReadFile(target); err != nil || !bytes.Equal(data, got) {
				t.Fatalf("resumed contents differ: %v", err)
			}
			if _, err := os.Lstat(job.PartPath()); !os.IsNotExist(err) {
				t.Fatal("part not removed")
			}
			logs, err := live.store.ListAuditLogs(2)
			if err != nil || len(logs) != 2 || logs[0].BytesTransferred != total-start || logs[1].Result != "paused" {
				t.Fatalf("expected per-attempt audit: %+v %v", logs, err)
			}
			if err = live.RunSFTPTransfer(t.Context(), job, true, nil); !errors.Is(err, ErrTransferChanged) {
				t.Fatal("replayed completed transfer")
			}
		})
	}
}

func TestResumeRejectsChangedSourceAndDiscardsPart(t *testing.T) {
	live, local, remote := resumeFixture(t)
	data := bytes.Repeat([]byte("a"), 2<<20)
	if err := os.WriteFile(remote, data, 0o600); err != nil {
		t.Fatal(err)
	}
	job, err := live.PrepareSFTPTransfer(t.Context(), false, local, remote)
	if err != nil {
		t.Fatal(err)
	}
	pauseFixture(t, live, job)
	data[0] = 'b'
	info, _ := os.Stat(remote)
	if err := os.WriteFile(remote, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(remote, time.Now(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err = live.RunSFTPTransfer(t.Context(), job, false, nil); !errors.Is(err, ErrTransferChanged) {
		t.Fatal("did not reject changed source", err)
	}
	if err = live.DiscardTransfer(t.Context(), job); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{local, job.PartPath()} {
		if _, err := os.Lstat(name); !os.IsNotExist(err) {
			t.Fatalf("unexpected file %s", name)
		}
	}
}

func TestResumeRejectsChangedMiddleOfUploadedPart(t *testing.T) {
	live, local, remote := resumeFixture(t)
	if err := os.WriteFile(local, bytes.Repeat([]byte("x"), 2<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	job, err := live.PrepareSFTPTransfer(t.Context(), true, local, remote)
	if err != nil {
		t.Fatal(err)
	}
	// The first window of outstanding writes drains on pause.
	offset := pauseFixture(t, live, job)
	if offset < 4*sftpBlockSize {
		t.Fatalf("insufficient data for middle-block test: %d", offset)
	}
	info, err := os.Stat(job.PartPath())
	if err != nil {
		t.Fatal(err)
	}
	part, err := os.OpenFile(job.PartPath(), os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := part.WriteAt([]byte("y"), offset/2)
	if err := errors.Join(writeErr, part.Close()); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(job.PartPath(), time.Now(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := live.RunSFTPTransfer(t.Context(), job, false, nil); !errors.Is(err, ErrTransferChanged) {
		t.Fatalf("changed middle block accepted: %v", err)
	}
	if _, err := os.Lstat(remote); !os.IsNotExist(err) {
		t.Fatal("published a file with a modified prefix")
	}
}

func TestQueuedUploadUnknownPublishCannotRetry(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture server requires POSIX permissions")
	}
	dir := canonicalTempDir(t)
	destination := filepath.Join(dir, "published")
	source := filepath.Join(t.TempDir(), "source")
	writeBatchFixture(t, source, "once")
	live, _ := connectSFTPTest(t, func(ch ssh.Channel) {
		responder := &sftpTestResponder{Channel: ch, dropAfterPublish: destination}
		server, err := sftp.NewServer(responder, sftp.WithServerWorkingDirectory(dir))
		if err == nil {
			_ = server.Serve()
		}
	}, false)
	ticket, err := live.PrepareSFTPTransfer(t.Context(), true, source, destination)
	if err != nil {
		t.Fatal(err)
	}
	var unknown *UnknownPublicationError
	if err := live.RunSFTPTransfer(t.Context(), ticket, false, nil); !errors.As(err, &unknown) || ticket.CanRetry() {
		t.Fatalf("ambiguous publication replayable: %v", err)
	}
	if err := live.RunSFTPTransfer(t.Context(), ticket, false, nil); !errors.Is(err, ErrTransferChanged) {
		t.Fatalf("retried uncertain publication: %v", err)
	}
	if data, err := os.ReadFile(destination); err != nil || string(data) != "once" {
		t.Fatalf("lost publication: %v", err)
	}
}

func TestResumeRejectsReplacedPartAndDestination(t *testing.T) {
	live, local, remote := resumeFixture(t)
	if err := os.WriteFile(remote, make([]byte, 2<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	ticket, err := live.PrepareSFTPTransfer(t.Context(), false, local, remote)
	if err != nil {
		t.Fatal(err)
	}
	pauseFixture(t, live, ticket)
	writeBatchFixture(t, local, "concurrent write")
	if err := live.RunSFTPTransfer(t.Context(), ticket, false, nil); !errors.Is(err, ErrTransferChanged) {
		t.Fatal("new target was overwritten", err)
	}
	if err := os.Remove(local); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(ticket.PartPath(), ticket.PartPath()+".original"); err != nil {
		t.Fatal(err)
	}
	writeBatchFixture(t, ticket.PartPath(), "unrelated")
	if err := live.RunSFTPTransfer(t.Context(), ticket, false, nil); !errors.Is(err, ErrTransferChanged) {
		t.Fatal("resumed another file", err)
	}
	if err := live.DiscardTransfer(t.Context(), ticket); !errors.Is(err, ErrTransferChanged) {
		t.Fatal("discard should reject replacement", err)
	}
	if data, err := os.ReadFile(ticket.PartPath()); err != nil || string(data) != "unrelated" {
		t.Fatal("unrelated part lost", err)
	}
}
