package sshproxy

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"sync/atomic"

	"ssh-guard/internal/store"
)

func (s *LiveSession) auditIntent(event, remote, target, mode string) store.SFTPAuditIntent {
	return store.SFTPAuditIntent{OperationID: rand.Text(), SessionID: s.sessionID, HostID: s.host.ID, HostName: s.host.Name, ClientIP: s.clientIP, Event: event, RemotePath: remote, TargetPath: target, RequestedMode: mode}
}

func (s *LiveSession) activeSFTPCleanup() <-chan struct{} {
	s.sftpMu.Lock()
	defer s.sftpMu.Unlock()
	if s.sftpActive == nil {
		return nil
	}
	return s.sftpActive.done
}

func sftpAuditResult(ctx context.Context, err error) (string, string) {
	if err == nil {
		return "complete", ""
	}
	var unknownPublication *UnknownPublicationError
	var unknownMutation *UnknownMutationError
	var cleanup *StagingCleanupError
	switch {
	case errors.As(err, &unknownPublication), errors.As(err, &unknownMutation):
		return "unknown", "remote_result_unknown"
	case errors.As(err, &cleanup) && cleanup.Published:
		return "complete", "cleanup_failed"
	case errors.As(err, &cleanup):
		return "failed", "cleanup_failed"
	case ctx.Err() != nil || errors.Is(err, context.Canceled):
		return "cancelled", "cancelled"
	default:
		return "failed", "operation_failed"
	}
}

func (s *LiveSession) auditSFTP(ctx context.Context, event, remote, target, mode string, progress TransferProgress, action func(TransferProgress) error) error {
	if s.store == nil || s.host == nil {
		return errors.New("无法保存 SFTP 审计")
	}
	intent := s.auditIntent(event, remote, target, mode)
	if err := s.store.BeginSFTPAudits(ctx, []store.SFTPAuditIntent{intent}); err != nil {
		return fmt.Errorf("无法保存 SFTP 审计: %w", err)
	}
	var copied atomic.Int64
	err := action(func(current, total int64) {
		copied.Store(current)
		if progress != nil {
			progress(current, total)
		}
	})
	result, reason := sftpAuditResult(ctx, err)
	var cleanup <-chan struct{}
	if !errors.Is(err, ErrSFTPBusy) {
		cleanup = s.activeSFTPCleanup()
	}
	if auditErr := s.store.FinishSFTPAudit(intent.OperationID, result, reason, copied.Load(), cleanup); auditErr != nil {
		return errors.Join(err, fmt.Errorf("SFTP 审计结果未保存: %w", auditErr))
	}
	return err
}
