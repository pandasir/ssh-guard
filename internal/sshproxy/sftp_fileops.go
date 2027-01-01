package sshproxy

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"

	sshfx "github.com/pkg/sftp/v2/encoding/ssh/filexfer"
)

var errSFTPInteractiveJump = errors.New("交互式 PTY 跳板无法在目标主机上执行此文件操作")

// SFTPEndpoint identifies the SSH transport that owns the file channel. For
// a PTY jump the shell has moved on, but this channel still ends at the bastion.
func (s *LiveSession) SFTPEndpoint() HostEndpoint {
	if n := len(s.routeHosts); n > 0 {
		return s.routeHosts[n-1]
	}
	return HostEndpoint{}
}

func remoteChildPath(dir, name string) (string, error) {
	if path.Clean(dir) != dir || strings.ContainsRune(dir, 0) {
		return "", errors.New("无效的远程目录")
	}
	if err := ValidateRemoteEntryName(name); err != nil {
		return "", err
	}
	return RemoteFilePath(dir, name)
}

func (p *sftpProtocol) requireMissing(target string) error {
	if _, err := p.lstat(target); err == nil {
		return fmt.Errorf("目标 %q 已存在: %w", target, fs.ErrExist)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (s *LiveSession) CreateRemoteFile(ctx context.Context, dir, name string) (string, error) {
	if s.IsPTYJump() {
		return "", errSFTPInteractiveJump
	}
	target, err := remoteChildPath(dir, name)
	if err != nil {
		return "", err
	}
	err = s.auditSFTP(ctx, "SFTP_CREATE", target, "", "", nil, func(*transferMeter) error {
		return s.withSFTP(ctx, func(ctx context.Context, a *sftpAccess) error {
			if err := verifyRemoteDirPath(a.client, dir); err != nil {
				return err
			}
			if err := a.client.requireMissing(target); err != nil {
				return err
			}
			return a.runMutation(ctx, target, func() error {
				handle, err := a.client.open(target, true) // CREATE | EXCL, even if the target appeared since LSTAT.
				if err != nil {
					return err
				}
				if err := handle.Close(); err != nil {
					return &UnknownMutationError{Path: target, Cause: err}
				}
				return nil
			})
		})
	})
	if err != nil {
		return "", err
	}
	return target, nil
}

// MoveRemoteEntry uses a single non-overwriting SFTP rename. A failed move
// across filesystems must never fall back to deleting the original.
func (s *LiveSession) MoveRemoteEntry(ctx context.Context, dir string, entry fs.FileInfo, destinationDir string) error {
	if s.IsPTYJump() {
		return errSFTPInteractiveJump
	}
	if entry == nil || !entry.IsDir() && !IsRegularTransferFile(entry) {
		return errors.New("仅支持移动普通文件和目录")
	}
	source, err := remoteChildPath(dir, entry.Name())
	if err != nil {
		return err
	}
	target, err := remoteChildPath(destinationDir, entry.Name())
	if err != nil {
		return err
	}
	if source == target || strings.HasPrefix(target, source+"/") {
		return errors.New("不能移动到原位置或自身子目录")
	}
	return s.auditSFTP(ctx, "SFTP_MOVE", source, target, "", nil, func(*transferMeter) error {
		return s.withSFTP(ctx, func(ctx context.Context, a *sftpAccess) error {
			if err := verifyRemoteDirPath(a.client, dir); err != nil {
				return err
			}
			if err := verifyRemoteDirPath(a.client, destinationDir); err != nil {
				return err
			}
			if err := verifyRemoteEntry(a.client, source, entry); err != nil {
				return err
			}
			if err := a.client.requireMissing(target); err != nil {
				return err
			}
			return a.runMutation(ctx, target, func() error { return a.client.rename(source, target) })
		})
	})
}

// Require an intact tree before the first delete or archive write. Reuse
// batch transfer limits, link checks and the same bounded directory walker.
func (p *sftpProtocol) remoteTree(ctx context.Context, dir string, entry fs.FileInfo) ([]SFTPBatchItem, error) {
	if err := verifyRemoteDirPath(p, dir); err != nil {
		return nil, err
	}
	plan := SFTPBatchPlan{RemoteDir: dir}
	err := plan.walkRemoteSources(ctx, p, []string{entry.Name()}, func(relative string) SFTPBatchItem {
		return SFTPBatchItem{Source: path.Join(dir, relative), Relative: relative}
	})
	if err != nil {
		return nil, err
	}
	if plan.Notice != "" {
		return nil, errors.New(plan.Notice)
	}
	for _, item := range plan.Items {
		if item.Issue != "" {
			return nil, fmt.Errorf("%s: %s", item.Relative, item.Issue)
		}
	}
	if len(plan.Items) == 0 || !sameRemoteEntry(entry, plan.Items[0].sourceMeta) {
		return nil, errors.New("远程条目已变化，请刷新后重新确认")
	}
	return plan.Items, nil
}

func (p *sftpProtocol) rmdir(name string) error {
	return p.status(&sshfx.RmdirPacket{Path: name})
}

func (s *LiveSession) DeleteRemoteTree(ctx context.Context, dir string, entry fs.FileInfo) error {
	if s.IsPTYJump() {
		return errSFTPInteractiveJump
	}
	if entry == nil || !entry.IsDir() {
		return errors.New("请选择要删除的目录")
	}
	root, err := remoteChildPath(dir, entry.Name())
	if err != nil {
		return err
	}
	return s.auditSFTP(ctx, "SFTP_DELETE_TREE", root, "", "", nil, func(*transferMeter) error {
		return s.withSFTP(ctx, func(ctx context.Context, a *sftpAccess) error {
			items, err := a.client.remoteTree(ctx, dir, entry)
			if err != nil {
				return err
			}
			for i := len(items) - 1; i >= 0; i-- {
				item := items[i]
				if err := a.removePlannedEntry(ctx, item); err != nil {
					return fmt.Errorf("已删除 %d/%d 项，在 %q 处停止: %w", len(items)-1-i, len(items), item.Source, err)
				}
			}
			return nil
		})
	})
}

func (a *sftpAccess) removePlannedEntry(ctx context.Context, item SFTPBatchItem) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if item.Directory {
		// Deleting a child changes the parent's size and modification time.
		// Recheck every component and let RMDIR reject any unplanned children.
		if err := verifyRemoteDirPath(a.client, item.Source); err != nil {
			return err
		}
		return a.runMutation(ctx, item.Source, func() error { return a.client.rmdir(item.Source) })
	}
	if err := verifyRemoteDirPath(a.client, path.Dir(item.Source)); err != nil {
		return err
	}
	if err := verifyRemoteEntry(a.client, item.Source, item.sourceMeta); err != nil {
		return err
	}
	return a.runMutation(ctx, item.Source, func() error { return a.client.remove(item.Source) })
}
