package sshproxy

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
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
	results := make([]SFTPBatchResult, 0, len(plan.Items))
	blocked := make(map[string]bool)
	for index, item := range plan.Items {
		update := func(copied, total int64) {
			if progress != nil {
				progress(index, len(plan.Items), item, copied, total)
			}
		}
		result := SFTPBatchResult{Item: item, State: BatchComplete}
		switch {
		case ctx.Err() != nil:
			result.State, result.Detail = BatchCanceled, ctx.Err().Error()
		case item.Issue != "":
			result.State, result.Detail = BatchFailed, item.Issue
		case ancestorBlocked(blocked, item.Relative):
			result.State, result.Detail = BatchSkipped, "目标上级目录未准备完成"
		case item.Conflict && !approved[item.Target]:
			result.State, result.Detail = BatchSkipped, "未确认覆盖"
		default:
			update(0, -1)
			if err := s.applyBatchItem(ctx, plan.Upload, item, update); err != nil {
				result.Detail, result.State = err.Error(), classifyBatchFailure(ctx, err)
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
	return results, nil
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

func (s *LiveSession) applyBatchItem(ctx context.Context, upload bool, item SFTPBatchItem, progress TransferProgress) error {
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
