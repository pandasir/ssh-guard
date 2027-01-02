package sshproxy

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ssh-guard/internal/store"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

const (
	initialConfig = "server 127.0.0.1:8002;\n"
	updatedConfig = "server 127.0.0.1:8102;\n"
)

func configFixture(t *testing.T) (string, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("requires a POSIX fixture with UID and GID")
	}
	dir := canonicalTempDir(t)
	config, backup := filepath.Join(dir, "upstream.conf"), filepath.Join(dir, "backups")
	if err := os.Mkdir(backup, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, []byte(initialConfig), 0640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(config, 0640); err != nil {
		t.Fatal(err)
	}
	return config, backup
}

func approvedFile() error { return nil }

// Mirror the review coordinator's Begin/Claim/Finish contract. The file
// layer must not accept a context containing an unrecorded decision.
func fileApproval(t *testing.T, p *RemediationFile, content []byte) (context.Context, store.RemediationAudit) {
	t.Helper()
	s := p.original.session
	mode, uid, gid := p.original.Metadata()
	r := store.RemediationAudit{
		TaskID: rand.Text(), OperationID: rand.Text(), SessionID: s.SessionID(), Step: 1, Version: 1, Kind: "save",
		Path: p.original.Path(), BackupPath: p.BackupPath(), BeforeDigest: p.original.Digest(),
		AfterDigest: fmt.Sprintf("%x", sha256.Sum256(content)), Mode: uint32(mode), UID: uid, GID: gid,
	}
	if p.restore != nil {
		r.Kind = "rollback"
	}
	if err := s.store.BeginRemediation(t.Context(), *s.host, r); err != nil {
		t.Fatal(err)
	}
	return WithRemediationAudit(t.Context(), r), r
}

func publishApproved(t *testing.T, p *RemediationFile, content []byte) (*RemoteTextRevision, error) {
	t.Helper()
	ctx, r := fileApproval(t, p, content)
	revision, err := p.Publish(ctx, content, approvedFile)
	status := "success"
	var unknown *UnknownPublicationError
	if errors.As(err, &unknown) || errors.Is(err, ErrRemediationPublished) {
		status = "unknown"
	} else if err != nil {
		status = "failed"
	}
	if finishErr := p.original.session.store.FinishRemediation(ctx, r.OperationID, status); finishErr != nil {
		t.Fatal(finishErr)
	}
	return revision, err
}

func TestRemediationFilePublishAndRollback(t *testing.T) {
	ctx := t.Context()
	config, dir := configFixture(t)
	live, _ := connectSFTPTest(t, sftpFixtureHandler(filepath.Dir(config)), false)
	data, initial, err := live.OpenRemediationText(ctx, config)
	if err != nil || string(data) != initialConfig {
		t.Fatalf("open original: %v", err)
	}
	clear(data)
	mode, uid, gid := initial.Metadata()
	if mode != 0640 || initial.Path() != config || initial.Digest() != fmt.Sprintf("%x", sha256.Sum256([]byte(initialConfig))) {
		t.Fatal("bad original version")
	}
	plan, err := live.PrepareRemediationFile(ctx, initial, dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(plan.BackupPath()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("preflight had side effects: %v", err)
	}
	audit := store.RemediationAudit{TaskID: "task", OperationID: "save", SessionID: live.SessionID(), Step: 1, Version: 1, Kind: "save",
		Path: config, BackupPath: plan.BackupPath(), BeforeDigest: initial.Digest(), AfterDigest: fmt.Sprintf("%x", sha256.Sum256([]byte(updatedConfig))),
		Mode: uint32(mode), UID: uid, GID: gid}
	if err := live.store.BeginRemediation(ctx, *live.host, audit); err != nil {
		t.Fatal(err)
	}
	published, err := plan.Publish(WithRemediationAudit(ctx, audit), []byte(updatedConfig), approvedFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := live.store.FinishRemediation(ctx, audit.OperationID, "success"); err != nil {
		t.Fatal(err)
	}
	if err := live.CheckRemediationFile(ctx, published); err != nil || published.Digest() != audit.AfterDigest {
		t.Fatalf("post-check: %v", err)
	}
	if mode2, uid2, gid2 := published.Metadata(); mode2 != mode || uid2 != uid || gid2 != gid {
		t.Fatal("owner or mode changed")
	}
	if _, err := plan.Publish(ctx, []byte(updatedConfig), approvedFile); !errors.Is(err, store.ErrRemediationInvalid) {
		t.Fatalf("double submission: %v", err)
	}
	if info, err := os.Lstat(plan.BackupPath()); err != nil || info.Mode() != 0600 {
		t.Fatalf("private backup: %v %v", info, err)
	}
	snapshot, err := live.ReadRemediationBackup(ctx, plan.BackupPath(), initial.Digest())
	if err != nil || string(snapshot) != initialConfig {
		t.Fatalf("backup: %v", err)
	}
	defer clear(snapshot)
	logs, err := live.store.ListAuditLogs(40)
	if err != nil {
		t.Fatal(err)
	}
	uploads := make(map[string]int)
	for _, entry := range logs {
		if strings.Contains(entry.Detail, initialConfig) || strings.Contains(entry.Detail, updatedConfig) {
			t.Fatal("content escaped into audit")
		}
		if entry.EventType == "SFTP_UPLOAD" {
			if entry.BatchID != audit.TaskID || entry.ItemID != "1" || !strings.HasPrefix(entry.OperationID, "save:sftp:") || entry.Result != "complete" {
				t.Fatalf("unlinked file audit: %+v", entry)
			}
			uploads[entry.RemotePath]++
		}
	}
	if uploads[config] != 1 || uploads[plan.BackupPath()] != 1 {
		t.Fatalf("unexpected uploads: %v", uploads)
	}
	rollback, err := live.PrepareRemediationRollback(ctx, published, dir, plan.BackupPath(), initial.Digest())
	if err != nil {
		t.Fatal(err)
	}
	restored, err := publishApproved(t, rollback, snapshot)
	if err != nil || restored.Digest() != initial.Digest() {
		t.Fatalf("restore failed: %v", err)
	}
	if data, err := live.ReadRemediationBackup(ctx, rollback.BackupPath(), published.Digest()); err != nil || string(data) != updatedConfig {
		t.Fatalf("missing pre-rollback backup: %v", err)
	}
	cleanup := store.RemediationAudit{TaskID: "task", OperationID: "cleanup", SessionID: live.SessionID(), Version: 2, Step: 1, Kind: "cleanup", BackupPath: plan.BackupPath(), BeforeDigest: initial.Digest()}
	if err := live.store.BeginRemediation(ctx, *live.host, cleanup); err != nil {
		t.Fatal(err)
	}
	cleanupCtx := WithRemediationAudit(ctx, cleanup)
	if err := live.DeleteRemediationBackup(cleanupCtx, plan.BackupPath(), published.Digest(), approvedFile); !errors.Is(err, store.ErrRemediationInvalid) {
		t.Fatalf("removed wrong version: %v", err)
	}
	if err := live.DeleteRemediationBackup(cleanupCtx, plan.BackupPath(), initial.Digest(), nil); err == nil {
		t.Fatal("unapproved deletion")
	}
	if err := live.DeleteRemediationBackup(cleanupCtx, plan.BackupPath(), initial.Digest(), approvedFile); err != nil {
		t.Fatal(err)
	}
	if err := live.store.FinishRemediation(ctx, cleanup.OperationID, "success"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(plan.BackupPath()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("backup still present: %v", err)
	}
	if err := live.DeleteRemediationBackup(ctx, config, initial.Digest(), approvedFile); err == nil {
		t.Fatal("deleted a non-backup file")
	}
}

func TestRemediationFileConflictAndPrivateDirectory(t *testing.T) {
	ctx := t.Context()
	config, dir := configFixture(t)
	live, _ := connectSFTPTest(t, sftpFixtureHandler(filepath.Dir(config)), false)
	_, revision, err := live.OpenRemoteText(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(filepath.Dir(config), "alias")
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
	include := filepath.Join(filepath.Dir(config), "nginx", "conf.d")
	if err := os.MkdirAll(include, 0700); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{alias, include, "relative", dir + "/..", filepath.Dir(config), "/"} {
		if _, err := live.PrepareRemediationFile(ctx, revision, invalid); err == nil {
			t.Fatalf("accepted %s", invalid)
		}
	}
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := live.PrepareRemediationFile(ctx, revision, dir); err == nil {
		t.Fatal("accepted a public backup directory")
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	prepare := func() *RemediationFile {
		t.Helper()
		p, err := live.PrepareRemediationFile(ctx, revision, dir)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if _, err := prepare().Publish(ctx, []byte(updatedConfig), approvedFile); !errors.Is(err, store.ErrRemediationInvalid) {
		t.Fatal("unapproved operation accepted")
	}
	if _, err := publishApproved(t, prepare(), make([]byte, MaxRemoteTextBytes+1)); !errors.Is(err, ErrRemoteTextUnsupported) {
		t.Fatal(err)
	}
	if _, err := publishApproved(t, prepare(), []byte("\x00")); !errors.Is(err, ErrRemoteTextUnsupported) {
		t.Fatal(err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatalf("premature backup: %v %v", files, err)
	}
	conflict := prepare()
	if err := os.WriteFile(conflict.BackupPath(), []byte("other"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := publishApproved(t, conflict, []byte(updatedConfig)); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("collision %v", err)
	}
	if data, err := os.ReadFile(conflict.BackupPath()); err != nil || string(data) != "other" {
		t.Fatalf("overwrote backup: %v", err)
	}
	p := prepare()
	if err := os.Chmod(config, 0440); err != nil {
		t.Fatal(err)
	}
	if _, err := publishApproved(t, p, []byte(updatedConfig)); err == nil {
		t.Fatal("ignored changed permissions")
	}
	if err := os.Chmod(config, 0640); err != nil {
		t.Fatal(err)
	}
	p = prepare()
	mtime := revision.info.ModTime()
	if err := os.WriteFile(config, []byte(updatedConfig), 0640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(config, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	if _, err := publishApproved(t, p, []byte("other")); !errors.Is(err, ErrRemoteTextChanged) {
		t.Fatalf("same-metadata change: %v", err)
	}
	if _, err := os.Stat(p.BackupPath()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("backed up the wrong version")
	}
	if err := os.Rename(config, config+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(config+".saved", config); err != nil {
		t.Fatal(err)
	}
	if _, _, err := live.OpenRemediationText(ctx, config); err == nil {
		t.Fatal("accepted linked file")
	}
}

func TestRemediationFileCoordinatesPanes(t *testing.T) {
	ctx := t.Context()
	config, dir := configFixture(t)
	live, _ := connectSFTPTest(t, sftpFixtureHandler(filepath.Dir(config)), false)
	_, revision, err := live.OpenRemoteText(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := live.PrepareRemediationFile(ctx, revision, dir)
	if err != nil {
		t.Fatal(err)
	}
	other := &LiveSession{serverFingerprint: live.serverFingerprint, host: live.host}
	if err := other.CheckRemediationFile(ctx, revision); !errors.Is(err, ErrRemoteTextChanged) {
		t.Fatal("revision crossed sessions")
	}
	ready, proceed := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	ctx, record := fileApproval(t, plan, []byte(updatedConfig))
	go func() {
		_, err := plan.Publish(ctx, []byte(updatedConfig), func() error {
			close(ready)
			<-proceed
			return context.Canceled
		})
		done <- err
	}()
	select {
	case <-ready:
	case <-time.After(2 * time.Second):
		t.Fatal("publish did not start")
	}
	manual := *revision
	manual.session = other
	manualErr := other.SaveRemoteText(ctx, &manual, []byte("operator"))
	uploadErr := other.UploadFile(ctx, "unused", config, true, nil)
	_, duplicateErr := plan.Publish(ctx, []byte(updatedConfig), approvedFile)
	close(proceed)
	if err := <-done; !errors.Is(err, context.Canceled) || !errors.Is(manualErr, ErrSFTPBusy) || !errors.Is(uploadErr, ErrSFTPBusy) || !errors.Is(duplicateErr, store.ErrRemediationInvalid) {
		t.Fatalf("conflict handling: %v %v %v %v", err, manualErr, uploadErr, duplicateErr)
	}
	if err := live.store.FinishRemediation(ctx, record.OperationID, "cancelled"); err != nil {
		t.Fatal(err)
	}
	if err := live.SaveRemoteText(t.Context(), revision, []byte("operator")); err != nil {
		t.Fatal(err)
	}
}

func TestRemediationFileServerFailures(t *testing.T) {
	for _, missing := range []bool{false, true} {
		t.Run(fmt.Sprintf("missing-extension=%t", missing), func(t *testing.T) {
			config, dir := configFixture(t)
			live, _ := connectSFTPTest(t, func(ch ssh.Channel) {
				fixture := &editReplyFixture{sftpTestResponder: sftpTestResponder{Channel: ch, withoutExtensions: missing}}
				if !missing {
					fixture.target = config
				}
				server, err := sftp.NewServer(fixture, sftp.WithServerWorkingDirectory(filepath.Dir(config)))
				if err == nil {
					_ = server.Serve()
				}
			}, false)
			_, revision, err := live.OpenRemoteText(t.Context(), config)
			if err != nil {
				t.Fatal(err)
			}
			plan, err := live.PrepareRemediationFile(t.Context(), revision, dir)
			if missing {
				if err == nil || !strings.Contains(err.Error(), "posix-rename@openssh.com") {
					t.Fatalf("missing preflight: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			_, err = publishApproved(t, plan, []byte("edited"))
			var unknown *UnknownPublicationError
			if !errors.As(err, &unknown) || unknown.Destination != config {
				t.Fatalf("unconfirmed publish: %v", err)
			}
			if _, err := plan.Publish(t.Context(), []byte(updatedConfig), approvedFile); !errors.Is(err, store.ErrRemediationInvalid) {
				t.Fatal("retried after lost reply")
			}
			logs, err := live.store.ListAuditLogs(30)
			if err != nil {
				t.Fatal(err)
			}
			var writes int
			for _, log := range logs {
				if log.RemotePath == config && log.EventType == "SFTP_UPLOAD" {
					writes++
					if log.Result != "unknown" {
						t.Fatalf("bad audit: %+v", log)
					}
				}
			}
			if writes != 1 {
				t.Fatalf("unexpected writes: %d", writes)
			}
		})
	}
}

func TestRemediationFileRechecksBeforeCommit(t *testing.T) {
	for _, scenario := range []string{"backup changed", "target changed", "cleanup refused", "approval revoked"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			config, dir := configFixture(t)
			var fired atomic.Bool
			live, _ := connectSFTPTest(t, observeStage(filepath.Dir(config), func(staged string) {
				if !fired.CompareAndSwap(false, true) {
					return
				}
				switch scenario {
				case "backup changed":
					matches, err := filepath.Glob(filepath.Join(dir, ".ssh-guard-*.bak"))
					if err != nil || len(matches) != 1 {
						t.Errorf("missing verified backup: %v %v", matches, err)
						return
					}
					if err := os.WriteFile(matches[0], []byte("damaged"), 0600); err != nil {
						t.Error(err)
					}
				case "target changed":
					if err := os.WriteFile(config, []byte("operator"), 0640); err != nil {
						t.Error(err)
					}
				case "cleanup refused":
					// Change the directory entry after exclusive open. The open
					// handle still points to the original, now displaced inode.
					if err := os.Rename(staged, staged+".moved"); err != nil {
						t.Error(err)
						return
					}
					if err := os.Mkdir(staged, 0700); err != nil {
						t.Error(err)
					}
				}
			}), false)
			_, revision, err := live.OpenRemediationText(ctx, config)
			if err != nil {
				t.Fatal(err)
			}
			plan, err := live.PrepareRemediationFile(ctx, revision, dir)
			if err != nil {
				t.Fatal(err)
			}
			confirmed, record := fileApproval(t, plan, []byte(updatedConfig))
			_, err = plan.Publish(confirmed, []byte(updatedConfig), func() error {
				if scenario == "approval revoked" && fired.Load() {
					return context.Canceled
				}
				return nil
			})
			if !fired.Load() || err == nil || errors.Is(err, ErrRemediationPublished) {
				t.Fatalf("missing interruption before commit: %v", err)
			}
			if finishErr := live.store.FinishRemediation(ctx, record.OperationID, "failed"); finishErr != nil {
				t.Fatal(finishErr)
			}
			var cleanup *StagingCleanupError
			if scenario == "cleanup refused" {
				if !errors.As(err, &cleanup) || cleanup.Published || cleanup.Path == "" {
					t.Fatalf("missing failed cleanup location: %v", err)
				}
				logs, err := live.store.ListAuditLogs(20)
				if err != nil {
					t.Fatal(err)
				}
				if !slices.ContainsFunc(logs, func(log store.AuditLog) bool {
					return log.EventType == "SFTP_UPLOAD" && log.RemotePath == config && log.Reason == "cleanup_failed" && log.Result == "failed"
				}) {
					t.Fatal("omitted cleanup failure from audit")
				}
			} else if staged, _ := filepath.Glob(filepath.Join(filepath.Dir(config), ".ssh-guard-*.part")); len(staged) != 0 {
				t.Fatalf("left staging: %v", staged)
			}
			want := initialConfig
			if scenario == "target changed" {
				want = "operator"
			}
			if data, err := os.ReadFile(config); err != nil || string(data) != want {
				t.Fatalf("overwrote target: %q, %v", data, err)
			}
		})
	}
}

type remediationChangedReply struct {
	ssh.Channel
	config string
}

func (c remediationChangedReply) Write(packet []byte) (int, error) {
	if data, err := os.ReadFile(c.config); err == nil && string(data) == updatedConfig {
		if err := os.Chmod(c.config, 0600); err != nil {
			return 0, err
		}
	}
	return c.Channel.Write(packet)
}

func TestRemediationFilePostCheckRejectsChangedMode(t *testing.T) {
	config, dir := configFixture(t)
	live, _ := connectSFTPTest(t, func(ch ssh.Channel) {
		server, err := sftp.NewServer(remediationChangedReply{ch, config}, sftp.WithServerWorkingDirectory(filepath.Dir(config)))
		if err == nil {
			_ = server.Serve()
		}
	}, false)
	_, revision, err := live.OpenRemoteText(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := live.PrepareRemediationFile(t.Context(), revision, dir)
	if err != nil {
		t.Fatal(err)
	}
	if next, err := publishApproved(t, plan, []byte(updatedConfig)); next != nil || !errors.Is(err, ErrRemediationPublished) {
		t.Fatalf("accepted modified publishing result: %v", err)
	}
	if data, err := os.ReadFile(config); err != nil || string(data) != updatedConfig {
		t.Fatalf("silently rolled back: %v", err)
	}
}

func TestRemediationFileRejectsUnboundAndTamperedRevisions(t *testing.T) {
	ctx := t.Context()
	config, dir := configFixture(t)
	live, _ := connectSFTPTest(t, sftpFixtureHandler(filepath.Dir(config)), false)
	_, revision, err := live.OpenRemediationText(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := live.PrepareRemediationFile(ctx, revision, dir)
	if err != nil {
		t.Fatal(err)
	}
	approved, record := fileApproval(t, plan, []byte(updatedConfig))
	if _, err := plan.Publish(approved, []byte("different publication"), approvedFile); !errors.Is(err, store.ErrRemediationInvalid) {
		t.Fatalf("changed approved data: %v", err)
	}
	if err := live.store.FinishRemediation(ctx, record.OperationID, "invalid"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(plan.BackupPath()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("unapproved backup")
	}
	plan, err = live.PrepareRemediationFile(ctx, revision, dir)
	if err != nil {
		t.Fatal(err)
	}
	next, err := publishApproved(t, plan, []byte(updatedConfig))
	if err != nil {
		t.Fatal(err)
	}
	rollback, err := live.PrepareRemediationRollback(ctx, next, dir, plan.BackupPath(), revision.Digest())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plan.BackupPath(), []byte(updatedConfig), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := publishApproved(t, rollback, []byte(initialConfig)); !errors.Is(err, ErrRemoteTextChanged) {
		t.Fatalf("accepted a changed recovery source: %v", err)
	}
	if err := live.CheckRemediationFile(ctx, next); err != nil {
		t.Fatal("changed live configuration after failed rollback", err)
	}
}

func TestRemediationFilesReserveMainAndTargetThroughServiceAction(t *testing.T) {
	ctx := t.Context()
	config, _ := configFixture(t)
	dir := filepath.Dir(config)
	mainPath := filepath.Join(dir, "nginx.conf")
	if err := os.WriteFile(mainPath, []byte("include upstream.conf;\n"), 0600); err != nil {
		t.Fatal(err)
	}
	live, _ := connectSFTPTest(t, sftpFixtureHandler(dir), false)
	_, target, err := live.OpenRemediationText(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	_, main, err := live.OpenRemediationText(ctx, mainPath)
	if err != nil {
		t.Fatal(err)
	}
	other := &LiveSession{serverFingerprint: live.serverFingerprint, host: live.host}
	foreign, invalid := *main, *target
	foreign.session = other
	invalid.path = dir + "/../file"
	for _, pair := range [][2]*RemoteTextRevision{{nil, main}, {&foreign, nil}, {target, &foreign}, {&invalid, nil}, {target, &invalid}} {
		err := live.WithRemediationFiles(pair[0], pair[1], func() error { t.Fatal("accepted unbound service action"); return nil })
		if !errors.Is(err, ErrRemoteTextChanged) {
			t.Fatalf("invalid target: %v", err)
		}
	}
	ready, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- live.WithRemediationFiles(target, main, func() error {
			if err := live.CheckRemediationFile(ctx, target); err != nil {
				return err
			}
			if err := live.CheckRemediationFile(ctx, main); err != nil {
				return err
			}
			close(ready)
			<-release
			return context.Canceled
		})
	}()
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("action stopped before checking files: %v", err)
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("version checks blocked by reservation")
	}
	for _, revision := range []*RemoteTextRevision{target, main} {
		manual := *revision
		manual.session = other
		if err := other.SaveRemoteText(ctx, &manual, []byte("manual")); !errors.Is(err, ErrSFTPBusy) {
			t.Errorf("manual edit admitted: %v", err)
		}
		if err := other.UploadFile(ctx, "unused", revision.Path(), true, nil); !errors.Is(err, ErrSFTPBusy) {
			t.Errorf("upload admitted: %v", err)
		}
		if err := live.WithRemediationFiles(revision, nil, approvedFile); !errors.Is(err, ErrSFTPBusy) {
			t.Errorf("second service action admitted: %v", err)
		}
	}
	close(release)
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("lost callback error: %v", err)
	}
	if err := live.WithRemediationFiles(target, main, approvedFile); err != nil {
		t.Fatal("reservation retained after cancellation", err)
	}
}
