package sshproxy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"path"
	"regexp"
	"strings"

	"ssh-guard/internal/store"
)

var remediationBackupName = regexp.MustCompile(`^\.ssh-guard-[A-Z2-7]{26}\.bak$`)

func checkBackupDirectory(client *sftpProtocol, name string, uid uint32) error {
	if !validAgentPath(name) || !remediationBackupName.MatchString(path.Base(name)) || path.Dir(name) == "/" {
		return store.ErrRemediationInvalid
	}
	dir := path.Dir(name)
	for _, loaded := range []string{"/nginx/conf.d", "/nginx/sites-enabled", "/nginx/modules-enabled", "/nginx/conf/conf.d"} {
		if strings.HasSuffix(dir, loaded) {
			return store.ErrRemediationInvalid
		}
	}
	if err := verifyRemoteDirPath(client, dir); err != nil {
		return err
	}
	info, err := client.lstat(dir)
	if err != nil {
		return err
	}
	attrs, err := reviewedAttributes(info)
	if err != nil || info.Mode() != fs.ModeDir|0700 || uid != attrs.UID {
		return fs.ErrPermission
	}
	return nil
}

func checkBackupFile(client *sftpProtocol, name string, info fs.FileInfo) error {
	attrs, err := reviewedAttributes(info)
	if err != nil || info.Mode() != 0600 {
		return fs.ErrPermission
	}
	if err := checkBackupDirectory(client, name, attrs.UID); err != nil {
		return err
	}
	return checkReviewedEntry(client, name, info)
}

// Backups use exclusive creation in the approved private directory. Their
// name never aliases the replaced inode or the configuration include glob.
func (p *RemediationFile) createBackup(ctx context.Context, validate func() error) error {
	s := p.original.session
	return s.auditSFTPOperation(ctx, "SFTP_UPLOAD", p.backup, "", "", nil, func(meter *transferMeter) error {
		return s.withSFTP(ctx, func(ctx context.Context, a *sftpAccess) error {
			if err := p.preflight(a); err != nil {
				return err
			}
			if p.restore != nil {
				if err := p.restore.verify(ctx, a.client, checkBackupFile); err != nil {
					return err
				}
			}
			original := make([]byte, p.original.info.Size())
			defer clear(original)
			if _, err := readRemoteText(ctx, a.client, p.original.path, p.original.info, bytes.NewBuffer(original[:0]), nil, checkReviewedFile); err != nil {
				return err
			}
			if sha256.Sum256(original) != p.original.digest {
				return ErrRemoteTextChanged
			}
			if err := validate(); err != nil {
				return err
			}
			_, uid, _ := p.original.Metadata()
			if err := checkBackupDirectory(a.client, p.backup, uid); err != nil {
				return err
			}
			var handle *sftpHandle
			if err := a.runMutation(ctx, p.backup, func() error {
				var err error
				handle, err = a.client.open(p.backup, true)
				return err
			}); err != nil {
				return err
			}
			a.operation.setStaging(p.backup)
			info, err := handle.Stat()
			if err == nil {
				attrs, checkErr := reviewedAttributes(info)
				if checkErr != nil || attrs.UID != uid || info.Mode() != 0600 || !IsRegularTransferFile(info) {
					err = fs.ErrPermission
				}
			}
			if err == nil {
				err = validate()
			}
			if err == nil {
				err = handle.upload(ctx, bytes.NewReader(original), int64(len(original)), meter)
			}
			if err = errors.Join(err, handle.Close()); err != nil {
				return cleanupStaging(err, p.backup, reviewedStageRemoval(a.client, info, original))
			}
			if err := p.verifyBackups(ctx, a.client); err != nil {
				return err
			}
			a.operation.setStaging("")
			return ctx.Err()
		})
	})
}

func (p *RemediationFile) verifyBackups(ctx context.Context, client *sftpProtocol) error {
	info, err := client.lstat(p.backup)
	if err != nil {
		return err
	}
	backup := &RemoteTextRevision{path: p.backup, info: info, digest: p.original.digest}
	_, uid, _ := p.original.Metadata()
	_, backupUID, _ := backup.Metadata()
	if uid != backupUID {
		return ErrRemoteTextChanged
	}
	if err := backup.verify(ctx, client, checkBackupFile); err != nil {
		return err
	}
	if p.restore != nil {
		return p.restore.verify(ctx, client, checkBackupFile)
	}
	return nil
}

// ReadRemediationBackup checks the exact recovery artifact selected by the
// user. A fresh connection must verify it again before offering a reverse diff.
func (s *LiveSession) ReadRemediationBackup(ctx context.Context, name, digest string) ([]byte, error) {
	data, _, err := s.readRemediationBackup(ctx, name, digest)
	return data, err
}

func (s *LiveSession) readRemediationBackup(ctx context.Context, name, digest string) ([]byte, *RemoteTextRevision, error) {
	if !s.canReviewRemoteFile(name) || !remediationBackupName.MatchString(path.Base(name)) || len(digest) != sha256.Size*2 {
		return nil, nil, store.ErrRemediationInvalid
	}
	if _, err := hex.DecodeString(digest); err != nil {
		return nil, nil, store.ErrRemediationInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, remediationFileTimeout)
	defer cancel()
	data, revision, err := s.openRemoteText(ctx, name, checkBackupFile)
	if err != nil {
		return nil, nil, err
	}
	if revision.Digest() != digest {
		clear(data)
		return nil, nil, ErrRemoteTextChanged
	}
	return data, revision, nil
}

func (s *LiveSession) DeleteRemediationBackup(ctx context.Context, name, digest string, validate func() error) error {
	r, ok := ctx.Value(remediationAuditKey{}).(store.RemediationAudit)
	if !ok || validate == nil || r.Kind != "cleanup" || r.BackupPath != name || r.SessionID != s.sessionID || r.BeforeDigest != digest {
		return store.ErrRemediationInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, sftpPublishReplyTimeout)
	defer cancel()
	if err := validate(); err != nil {
		return err
	}
	data, revision, err := s.readRemediationBackup(ctx, name, digest)
	clear(data)
	if err != nil {
		return err
	}
	if err := s.store.ClaimRemediationFile(ctx, *s.host, r); err != nil {
		return err
	}
	err = s.auditSFTP(ctx, "SFTP_DELETE", name, "", "", nil, func(*transferMeter) error {
		return s.withSFTP(ctx, func(ctx context.Context, a *sftpAccess) error {
			if err := revision.verify(ctx, a.client, checkBackupFile); err != nil {
				return err
			}
			if err := validate(); err != nil {
				return err
			}
			return a.runMutation(ctx, name, func() error { return a.client.remove(name) })
		})
	})
	if errors.Is(err, errFinishSFTPAudit) {
		return &UnknownMutationError{Path: name, Cause: err}
	}
	return err
}
