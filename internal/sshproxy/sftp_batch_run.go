package sshproxy

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"ssh-guard/internal/store"
)

type BatchItemState string

const (
	BatchComplete BatchItemState = "完成"
	BatchSkipped  BatchItemState = "跳过"
	BatchFailed   BatchItemState = "失败"
	BatchCanceled BatchItemState = "取消"
	BatchUnknown  BatchItemState = "结果未知"
)

type SFTPBatchResult struct {
	Item   SFTPBatchItem
	State  BatchItemState
	Detail string
}

type BatchProgress func(processed, itemCount int, item SFTPBatchItem, copied, total int64)

func (s *LiveSession) RunSFTPBatch(ctx context.Context, plan *SFTPBatchPlan, approved map[string]bool, progress BatchProgress) ([]SFTPBatchResult, error) {
	if plan == nil || s != plan.session {
		return nil, errors.New("原 SSH 会话已失效，请重新选择批次")
	}
	plan.runMu.Lock()
	defer plan.runMu.Unlock()
	if plan.completed {
		return append([]SFTPBatchResult(nil), plan.results...), plan.runErr
	}
	if s.store == nil || s.host == nil {
		return nil, errors.New("无法保存 SFTP 审计")
	}
	batchID := rand.Text()
	intents := make([]store.SFTPAuditIntent, 0, len(plan.Items))
	var incoming []store.SFTPAuditIntent
	for index, item := range plan.Items {
		event, remote := "SFTP_DOWNLOAD", item.Source
		target := ""
		if plan.destination != nil {
			event, target = "SFTP_COPY", item.Target
			if plan.destination != s {
				receive := plan.destination.auditIntent("SFTP_COPY_IN", item.Target, item.Source, "")
				receive.BatchID, receive.ItemID = batchID, strconv.Itoa(index)
				incoming = append(incoming, receive)
			}
		} else if plan.Upload {
			event, remote = "SFTP_UPLOAD", item.Target
			if item.Directory {
				event = "SFTP_MKDIR"
			}
		}
		intent := s.auditIntent(event, remote, target, "")
		intent.BatchID = batchID
		intent.ItemID = strconv.Itoa(index)
		intents = append(intents, intent)
	}
	if err := s.store.BeginSFTPAudits(ctx, intents); err != nil {
		return nil, fmt.Errorf("无法保存批量 SFTP 审计: %w", err)
	}
	if len(incoming) > 0 {
		if err := plan.destination.store.BeginSFTPAudits(ctx, incoming); err != nil {
			for _, intent := range intents {
				err = errors.Join(err, s.store.FinishSFTPAudit(intent.OperationID, "skipped", "audit_failure", 0))
			}
			return nil, fmt.Errorf("无法保存目标主机 SFTP 审计: %w", err)
		}
	}
	results := make([]SFTPBatchResult, 0, len(plan.Items))
	blocked := make(map[string]bool)
	var auditErr error
	cleanupPending := false
	for index, item := range plan.Items {
		var meter transferMeter
		result := SFTPBatchResult{Item: item, State: BatchComplete}
		auditResult, auditReason := "complete", ""
		operationStarted := false
		switch {
		case auditErr != nil:
			result.State, result.Detail = BatchSkipped, "审计结果未保存，未执行"
			auditResult, auditReason = "skipped", "audit_failure"
		case cleanupPending:
			result.State, result.Detail = BatchSkipped, "前一项仍在清理，未执行"
			auditResult, auditReason = "skipped", "cleanup_pending"
		case ctx.Err() != nil:
			result.State, result.Detail = BatchCanceled, ctx.Err().Error()
			auditResult, auditReason = "cancelled", "cancelled"
		case item.Issue != "":
			result.State, result.Detail = BatchFailed, item.Issue
			auditResult, auditReason = "failed", "planning_failed"
		case ancestorBlocked(blocked, item.Relative):
			result.State, result.Detail = BatchSkipped, "目标上级目录未准备完成"
			auditResult, auditReason = "skipped", "parent_failed"
		case item.Conflict && !approved[item.Target]:
			result.State, result.Detail = BatchSkipped, "未确认覆盖"
			auditResult, auditReason = "skipped", "not_confirmed"
		default:
			operationStarted = true
			if progress != nil {
				meter.notify = func(copied, total int64) {
					progress(index, len(plan.Items), item, copied, total)
				}
				meter.notify(0, -1)
			}
			var err error
			if plan.destination != nil {
				err = plan.destination.withRemoteWrites([]string{item.Target}, func() error {
					return s.copyRemoteItem(ctx, plan.destination, item, &meter)
				})
			} else if plan.Upload {
				err = s.withRemoteWrites([]string{item.Target}, func() error {
					return s.applyBatchItem(ctx, true, item, &meter)
				})
			} else {
				err = s.applyBatchItem(ctx, false, item, &meter)
			}
			if err != nil {
				result.Detail, result.State = err.Error(), classifyBatchFailure(ctx, err)
				auditResult, auditReason = sftpAuditResult(ctx, err)
			}
		}
		var cleanup <-chan struct{}
		if operationStarted {
			cleanup = s.activeSFTPCleanup()
			if cleanup != nil {
				select {
				case <-cleanup:
					cleanup = nil
				default:
					cleanupPending = true
				}
			}
		}
		if err := s.store.FinishSFTPAudit(intents[index].OperationID, auditResult, auditReason, meter.copied.Load(), cleanup); err != nil {
			auditErr = errors.Join(auditErr, fmt.Errorf("批量 SFTP 审计结果未保存: %w", err))
		}
		if len(incoming) > 0 {
			var pending <-chan struct{}
			if operationStarted {
				pending = plan.destination.activeSFTPCleanup()
				cleanupPending = cleanupPending || pending != nil
			}
			if err := plan.destination.store.FinishSFTPAudit(incoming[index].OperationID, auditResult, auditReason, meter.copied.Load(), pending); err != nil {
				auditErr = errors.Join(auditErr, fmt.Errorf("目标主机 SFTP 审计结果未保存: %w", err))
			}
		}
		if item.Directory && result.State != BatchComplete {
			blocked[item.Relative] = true
		}
		results = append(results, result)
	}
	if progress != nil && len(plan.Items) != 0 {
		progress(len(plan.Items), len(plan.Items), plan.Items[len(plan.Items)-1], 0, -1)
	}
	plan.results = append([]SFTPBatchResult(nil), results...)
	plan.completed = true
	plan.runErr = auditErr
	return results, auditErr
}

func classifyBatchFailure(ctx context.Context, err error) BatchItemState {
	var publication *UnknownPublicationError
	var mutation *UnknownMutationError
	var cleanup *StagingCleanupError
	switch {
	case errors.As(err, &publication), errors.As(err, &mutation):
		return BatchUnknown
	case errors.As(err, &cleanup):
		if cleanup.Published {
			return BatchComplete
		}
		return BatchFailed
	case ctx.Err() != nil, errors.Is(err, context.Canceled):
		return BatchCanceled
	default:
		return BatchFailed
	}
}

func (s *LiveSession) applyBatchItem(ctx context.Context, upload bool, item SFTPBatchItem, progress *transferMeter) error {
	root, err := item.localRoot.open()
	if err != nil {
		return err
	}
	defer root.Close()
	local := localSFTPPath{root: root, name: item.localPath}
	if upload {
		local.expected = item.sourceMeta
		if err := verifyBatchLocalDir(root, filepath.Dir(local.name)); err != nil {
			return err
		}
		if item.Directory {
			if err := verifyBatchLocalDir(root, local.name); err != nil {
				return err
			}
			return s.createBatchRemoteDir(ctx, item.Target)
		}
		return s.uploadFile(ctx, local, item.Target, item.Conflict, func(remote *sftpProtocol) error {
			if err := verifyRemoteDirPath(remote, path.Dir(item.Target)); err != nil {
				return err
			}
			if item.Conflict {
				return verifyRemoteEntry(remote, item.Target, item.targetMeta)
			}
			return nil
		}, progress)
	}
	if item.Directory {
		operation, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		return s.withSFTP(operation, func(ctx context.Context, access *sftpAccess) error {
			if err := verifyRemoteDirPath(access.client, item.Source); err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			return createBatchLocalDir(root, local.name)
		})
	}
	return s.downloadFile(ctx, item.Source, local, item.Conflict, func(remote *sftpProtocol) error {
		if err := verifyRemoteDirPath(remote, path.Dir(item.Source)); err != nil {
			return err
		}
		if err := verifyRemoteEntry(remote, item.Source, item.sourceMeta); err != nil {
			return err
		}
		if err := verifyBatchLocalDir(root, filepath.Dir(local.name)); err != nil {
			return err
		}
		if item.Conflict {
			checked, err := local.lstat(local.name)
			if err != nil {
				return err
			}
			if !os.SameFile(checked, item.targetMeta) || !sameRemoteEntry(item.targetMeta, checked) {
				return fmt.Errorf("本地目标 %q 已变化，请重新确认", item.Target)
			}
		}
		return nil
	}, progress)
}

func verifyBatchLocalDir(root *os.Root, name string) error {
	if name == "." {
		return nil
	}
	current := "."
	for _, segment := range strings.Split(name, string(filepath.Separator)) {
		current = filepath.Join(current, segment)
		info, err := root.Lstat(current)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("本地路径 %q 含链接或非目录条目", current)
		}
	}
	return nil
}

func createBatchLocalDir(root *os.Root, name string) error {
	if err := verifyBatchLocalDir(root, filepath.Dir(name)); err != nil {
		return err
	}
	info, err := root.Lstat(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return root.Mkdir(name, 0o700)
	case err != nil:
		return err
	case !info.IsDir():
		return fmt.Errorf("本地目标 %q 不是目录", name)
	default:
		return nil
	}
}

func (s *LiveSession) createBatchRemoteDir(ctx context.Context, target string) error {
	operation, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return s.withSFTP(operation, func(ctx context.Context, access *sftpAccess) error {
		if err := verifyRemoteDirPath(access.client, path.Dir(target)); err != nil {
			return err
		}
		info, err := access.client.lstat(target)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return access.runMutation(ctx, target, func() error { return access.client.mkdir(target) })
		case err != nil:
			return err
		case !info.IsDir():
			return fmt.Errorf("远程目标 %q 不是目录", target)
		default:
			return nil
		}
	})
}
