package sshproxy

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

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
	case errors.Is(err, ErrTransferPaused):
		return "paused", "paused"
	case ctx.Err() != nil || errors.Is(err, context.Canceled):
		return "cancelled", "cancelled"
	default:
		return "failed", "operation_failed"
	}
}

// Only the operation goroutine sends progress. The audit caller may sample
// the counter while a cancelled operation is still draining replies.
type transferMeter struct {
	copied atomic.Int64
	start  int64 // Already verified before this attempt. Excluded from audit bytes.
	notify TransferProgress
	last   time.Time
}

func (m *transferMeter) add(ctx context.Context, n int, total int64) {
	if m == nil {
		return
	}
	current := m.start + m.copied.Add(int64(n))
	if m.notify == nil || ctx.Err() != nil {
		return
	}
	if current == total || time.Since(m.last) >= 100*time.Millisecond {
		m.last = time.Now()
		m.notify(current, total)
	}
}

func (s *LiveSession) auditSFTP(ctx context.Context, event, remote, target, mode string, progress TransferProgress, action func(*transferMeter) error) error {
	if s.store == nil || s.host == nil {
		return errors.New("无法保存 SFTP 审计")
	}
	intent := s.auditIntent(event, remote, target, mode)
	if err := s.store.BeginSFTPAudits(ctx, []store.SFTPAuditIntent{intent}); err != nil {
		return fmt.Errorf("无法保存 SFTP 审计: %w", err)
	}
	meter := &transferMeter{notify: progress}
	err := action(meter)
	result, reason := sftpAuditResult(ctx, err)
	var cleanup <-chan struct{}
	if !errors.Is(err, ErrSFTPBusy) {
		cleanup = s.activeSFTPCleanup()
	}
	if auditErr := s.store.FinishSFTPAudit(intent.OperationID, result, reason, meter.copied.Load(), cleanup); auditErr != nil {
		return errors.Join(err, fmt.Errorf("SFTP 审计结果未保存: %w", auditErr))
	}
	return err
}
