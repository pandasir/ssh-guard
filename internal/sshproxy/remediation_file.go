package sshproxy

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"path"
	"sync/atomic"
	"time"

	"ssh-guard/internal/store"

	sshfx "github.com/pkg/sftp/v2/encoding/ssh/filexfer"
)

// A confirmed replacement and a failed post-check must not look like a
// retryable failure that left the original file intact.
var ErrRemediationPublished = errors.New("文件已替换，请重新核对远端版本和审计结果")

const remediationFileTimeout = 30 * time.Second

type remediationAuditKey struct{}

// WithRemediationAudit correlates the distinct file operations with a single
// approved change. This context conveys no authority to bypass validation.
func WithRemediationAudit(ctx context.Context, audit store.RemediationAudit) context.Context {
	return context.WithValue(ctx, remediationAuditKey{}, audit)
}

func (r *RemoteTextRevision) Digest() string {
	return hex.EncodeToString(r.digest[:])
}

func (r *RemoteTextRevision) Path() string { return r.path }

func (r *RemoteTextRevision) Metadata() (mode fs.FileMode, uid, gid uint32) {
	attrs, ok := r.info.Sys().(*sshfx.Attributes)
	if !ok || !attrs.HasUserGroup() {
		return 0, 0, 0
	}
	return r.info.Mode(), attrs.UID, attrs.GID
}

func (s *LiveSession) canReviewRemoteFile(name string) bool {
	return s != nil && s.host != nil && s.host.ID > 0 && !s.ptyJumpMode && s.client != nil && s.serverFingerprint != "" &&
		s.TransportOpen() && validAgentPath(name) && name != "/"
}

// Require explicit POSIX attributes. SFTP v3 does not offer a portable
// means of restoring extra access-control metadata supplied by the server.
func reviewedAttributes(info fs.FileInfo) (*sshfx.Attributes, error) {
	attrs, ok := info.Sys().(*sshfx.Attributes)
	if !ok || !attrs.HasUserGroup() || !attrs.HasPermissions() || !attrs.HasACModTime() ||
		len(attrs.Extended) != 0 || info.Mode()&(fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky) != 0 {
		return nil, ErrRemoteTextUnsupported
	}
	return attrs, nil
}

func sameReviewedPermissions(original, current fs.FileInfo) bool {
	before, err := reviewedAttributes(original)
	if err != nil {
		return false
	}
	after, err := reviewedAttributes(current)
	return err == nil && before.UID == after.UID && before.GID == after.GID && original.Mode() == current.Mode()
}

func checkReviewedFile(client *sftpProtocol, name string, original fs.FileInfo) error {
	if err := verifyRemoteDirPath(client, path.Dir(name)); err != nil {
		return err
	}
	return checkReviewedEntry(client, name, original)
}

func checkReviewedEntry(client *sftpProtocol, name string, original fs.FileInfo) error {
	attrs, err := reviewedAttributes(original)
	if err != nil || !attrs.HasSize() || !IsRegularTransferFile(original) || original.Size() < 0 || original.Size() > MaxRemoteTextBytes {
		return ErrRemoteTextUnsupported
	}
	current, err := client.lstat(name)
	if err != nil {
		return err
	}
	if !sameRemoteEntry(original, current) || !sameReviewedPermissions(original, current) {
		return ErrRemoteTextChanged
	}
	return nil
}

// OpenRemediationText reads only a confirmed regular file below non-link
// directories. The caller owns the returned bytes and must clear them.
func (s *LiveSession) OpenRemediationText(ctx context.Context, remote string) ([]byte, *RemoteTextRevision, error) {
	if !s.canReviewRemoteFile(remote) {
		return nil, nil, ErrRemoteTextChanged
	}
	ctx, cancel := context.WithTimeout(ctx, remediationFileTimeout)
	defer cancel()
	return s.openRemoteText(ctx, remote, checkReviewedFile)
}

func (r *RemoteTextRevision) matches(other *RemoteTextRevision) bool {
	return other != nil && r.session == other.session && r.path == other.path && r.digest == other.digest &&
		sameRemoteEntry(r.info, other.info) && sameReviewedPermissions(r.info, other.info)
}

func (s *LiveSession) CheckRemediationFile(ctx context.Context, revision *RemoteTextRevision) error {
	if revision == nil || revision.session != s {
		return ErrRemoteTextChanged
	}
	data, current, err := s.OpenRemediationText(ctx, revision.path)
	clear(data)
	if err != nil {
		return err
	}
	if !revision.matches(current) {
		return ErrRemoteTextChanged
	}
	return nil
}

// RemediationFile binds a read-only preflight to the exact original revision,
// the displayed backup path and (for a rollback) a verified recovery source.
type RemediationFile struct {
	original *RemoteTextRevision
	backup   string
	restore  *RemoteTextRevision
	used     atomic.Bool
}

func (p *RemediationFile) BackupPath() string { return p.backup }

func (s *LiveSession) PrepareRemediationFile(ctx context.Context, revision *RemoteTextRevision, backupDir string) (*RemediationFile, error) {
	if revision == nil || revision.session != s || !s.canReviewRemoteFile(revision.path) || !validAgentPath(backupDir) ||
		backupDir == "/" || backupDir == path.Dir(revision.path) {
		return nil, store.ErrRemediationInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, remediationFileTimeout)
	defer cancel()
	backup := path.Join(backupDir, ".ssh-guard-"+rand.Text()+".bak")
	if err := s.CheckRemediationFile(ctx, revision); err != nil {
		return nil, err
	}
	plan := &RemediationFile{original: revision, backup: backup}
	err := s.withSFTP(ctx, func(ctx context.Context, access *sftpAccess) error {
		return plan.preflight(access)
	})
	if err != nil {
		return nil, err
	}
	return plan, nil
}

func (p *RemediationFile) preflight(a *sftpAccess) error {
	if err := a.requireSafePublication(p.original.path, true); err != nil {
		return err
	}
	if err := checkReviewedFile(a.client, p.original.path, p.original.info); err != nil {
		return err
	}
	parent, err := a.client.lstat(path.Dir(p.original.path))
	if err != nil {
		return err
	}
	mode, uid, gid := p.original.Metadata()
	owner, err := reviewedAttributes(parent)
	if err != nil || mode.Perm()&0600 != 0600 || !parent.IsDir() {
		return fs.ErrPermission
	}
	// SFTP v3 provides no access(2) check. Reject directories with no
	// matching write/search bits and check the actual staged owner below.
	need := fs.FileMode(0003)
	if owner.UID == uid {
		need = 0300
	} else if owner.GID == gid {
		need = 0030
	}
	if parent.Mode().Perm()&need != need {
		return fs.ErrPermission
	}
	if err := checkBackupDirectory(a.client, p.backup, uid); err != nil {
		return err
	}
	return a.client.requireMissing(p.backup)
}

func (s *LiveSession) PrepareRemediationRollback(ctx context.Context, revision *RemoteTextRevision, backupDir, sourceBackup, sourceDigest string) (*RemediationFile, error) {
	plan, err := s.PrepareRemediationFile(ctx, revision, backupDir)
	if err != nil {
		return nil, err
	}
	data, source, err := s.readRemediationBackup(ctx, sourceBackup, sourceDigest)
	clear(data)
	if err != nil {
		return nil, err
	}
	_, uid, _ := revision.Metadata()
	_, backupUID, _ := source.Metadata()
	if uid != backupUID || sourceBackup == revision.path {
		return nil, store.ErrRemediationInvalid
	}
	plan.restore = source
	return plan, nil
}

// Publish consumes the plan once. Sharing the reservation with manual edits
// and transfers prevents a second pane from replacing either file in flight.
func (p *RemediationFile) Publish(ctx context.Context, data []byte, validate func() error) (*RemoteTextRevision, error) {
	if p == nil || p.original == nil || validate == nil || !p.used.CompareAndSwap(false, true) {
		return nil, store.ErrRemediationInvalid
	}
	if !validRemoteText(data) {
		return nil, ErrRemoteTextUnsupported
	}
	digest := sha256.Sum256(data)
	if digest == p.original.digest || p.restore != nil && digest != p.restore.digest {
		return nil, ErrRemoteTextChanged
	}
	s := p.original.session
	if !s.canReviewRemoteFile(p.original.path) {
		return nil, ErrRemoteTextChanged
	}
	ctx, cancel := context.WithTimeout(ctx, remediationFileTimeout)
	defer cancel()
	names := []string{p.original.path, p.backup}
	if p.restore != nil {
		names = append(names, p.restore.path)
	}
	var published *RemoteTextRevision
	err := s.withRemoteWrites(names, func() error {
		if err := validate(); err != nil {
			return err
		}
		if err := p.claim(ctx, digest); err != nil {
			return err
		}
		if err := p.createBackup(ctx, validate); err != nil {
			return err
		}
		if err := p.replace(ctx, data, digest, validate); err != nil {
			return err
		}
		written, current, err := s.OpenRemediationText(ctx, p.original.path)
		clear(written)
		if err != nil {
			return errors.Join(ErrRemediationPublished, err)
		}
		if current.digest != digest || !sameReviewedPermissions(p.original.info, current.info) {
			return errors.Join(ErrRemediationPublished, ErrRemoteTextChanged)
		}
		published = current
		return nil
	})
	return published, err
}

func (p *RemediationFile) claim(ctx context.Context, digest [sha256.Size]byte) error {
	r, ok := ctx.Value(remediationAuditKey{}).(store.RemediationAudit)
	if !ok || r.ConfigPath != "" && path.Dir(r.ConfigPath) == path.Dir(p.backup) {
		return store.ErrRemediationInvalid
	}
	kind := "save"
	if p.restore != nil {
		kind = "rollback"
	}
	mode, uid, gid := p.original.Metadata()
	s := p.original.session
	if r.Kind != kind || r.Path != p.original.path || r.BackupPath != p.backup || r.SessionID != s.sessionID ||
		r.BeforeDigest != p.original.Digest() || r.AfterDigest != hex.EncodeToString(digest[:]) ||
		r.Mode != uint32(mode) || r.UID != uid || r.GID != gid {
		return store.ErrRemediationInvalid
	}
	return s.store.ClaimRemediationFile(ctx, *s.host, r)
}

// Compare all bytes, including when a concurrent edit preserves mtime and
// size. Only the digest is retained for this check.
func (r *RemoteTextRevision) verify(ctx context.Context, client *sftpProtocol, check remoteReadCheck) error {
	hash := sha256.New()
	if _, err := readRemoteText(ctx, client, r.path, r.info, hash, nil, check); err != nil {
		return err
	}
	if !bytes.Equal(hash.Sum(nil), r.digest[:]) {
		return ErrRemoteTextChanged
	}
	return nil
}

type reviewedUpload struct {
	original *RemoteTextRevision
	digest   [sha256.Size]byte
	data     []byte
	validate func() error
}

// The server might have replaced a private staging path before cleanup.
// Remove only a regular file containing our own complete or partial bytes.
func reviewedStageRemoval(client *sftpProtocol, opened fs.FileInfo, data []byte) func(string) error {
	return func(name string) error {
		if opened == nil {
			return ErrRemoteTextChanged
		}
		info, err := client.lstat(name)
		if err != nil {
			return err
		}
		attrs, err := reviewedAttributes(info)
		owner, ownerErr := reviewedAttributes(opened)
		if err != nil || ownerErr != nil || attrs.UID != owner.UID || attrs.GID != owner.GID ||
			!IsRegularTransferFile(info) || info.Size() < 0 || info.Size() > int64(len(data)) {
			return ErrRemoteTextChanged
		}
		ctx, cancel := context.WithTimeout(context.Background(), SFTPCleanupBudget)
		defer cancel()
		stage := &RemoteTextRevision{path: name, info: info, digest: sha256.Sum256(data[:info.Size()])}
		if err := stage.verify(ctx, client, checkReviewedFile); err != nil {
			return err
		}
		return client.remove(name)
	}
}

func (r *reviewedUpload) checkOwner(info fs.FileInfo) error {
	attrs, err := reviewedAttributes(info)
	_, uid, gid := r.original.Metadata()
	if err != nil || uid != attrs.UID || gid != attrs.GID {
		return fs.ErrPermission
	}
	return r.validate()
}

func (r *reviewedUpload) checkStaging(ctx context.Context, client *sftpProtocol, stage string) error {
	info, err := client.lstat(stage)
	if err != nil {
		return err
	}
	if !sameReviewedPermissions(r.original.info, info) {
		return ErrRemoteTextChanged
	}
	file := &RemoteTextRevision{path: stage, info: info, digest: r.digest}
	return file.verify(ctx, client, checkReviewedFile)
}

func (p *RemediationFile) replace(ctx context.Context, data []byte, digest [sha256.Size]byte, validate func() error) error {
	s := p.original.session
	var committed atomic.Bool
	err := s.auditSFTPOperation(ctx, "SFTP_UPLOAD", p.original.path, "", "", nil, func(meter *transferMeter) error {
		owned := bytes.Clone(data)
		return s.withSFTPRelease(ctx, func(ctx context.Context, a *sftpAccess) error {
			if err := a.requireSafePublication(p.original.path, true); err != nil {
				return err
			}
			if err := p.original.verify(ctx, a.client, checkReviewedFile); err != nil {
				return err
			}
			if err := validate(); err != nil {
				return err
			}
			verify := func(client *sftpProtocol) error {
				if err := p.verifyBackups(ctx, client); err != nil {
					return err
				}
				return p.original.verify(ctx, client, checkReviewedFile)
			}
			review := &reviewedUpload{original: p.original, digest: digest, data: owned, validate: validate}
			if err := a.publishRemoteFile(ctx, p.original.path, true, verify, bytes.NewReader(owned), int64(len(owned)), meter, p.original.info.Mode(), review); err != nil {
				return err
			}
			committed.Store(true)
			return nil
		}, func() { clear(owned) })
	})
	if err != nil && committed.Load() {
		return errors.Join(ErrRemediationPublished, err)
	}
	return err
}
