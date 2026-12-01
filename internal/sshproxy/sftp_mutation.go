package sshproxy

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"
	"time"

	sshfx "github.com/pkg/sftp/v2/encoding/ssh/filexfer"
)

type UnknownMutationError struct {
	Path  string
	Cause error
}

func (e *UnknownMutationError) Error() string {
	return fmt.Sprintf("无法确认对 %q 的操作结果，请重新连接并核对该路径：%v", e.Path, e.Cause)
}

func (e *UnknownMutationError) Unwrap() error { return e.Cause }

func ParseSFTPMode(raw string) (fs.FileMode, error) {
	if len(raw) == 4 && raw[0] == '0' {
		raw = raw[1:]
	}
	if len(raw) != 3 || strings.ContainsFunc(raw, func(r rune) bool { return r < '0' || r > '7' }) {
		return 0, errors.New("请输入三位八进制权限，例如 640 或 0640")
	}
	mode, _ := strconv.ParseUint(raw, 8, 9)
	return fs.FileMode(mode), nil
}

func (s *LiveSession) DeleteRemoteFile(ctx context.Context, dir string, entry fs.FileInfo) error {
	if entry == nil {
		return errors.New("无效的远程条目")
	}
	target, err := RemoteFilePath(dir, entry.Name())
	if err != nil {
		return err
	}
	return s.auditSFTP(ctx, "SFTP_DELETE", target, "", "", nil, func(TransferProgress) error { return s.mutateRemoteEntry(ctx, dir, entry, nil) })
}

func (s *LiveSession) ChmodRemoteEntry(ctx context.Context, dir string, entry fs.FileInfo, mode fs.FileMode) error {
	if mode != mode.Perm() {
		return errors.New("权限只允许普通读写执行位")
	}
	if entry == nil {
		return errors.New("无效的远程条目")
	}
	target, err := RemoteFilePath(dir, entry.Name())
	if err != nil {
		return err
	}
	return s.auditSFTP(ctx, "SFTP_CHMOD", target, "", fmt.Sprintf("%03o", mode.Perm()), nil, func(TransferProgress) error { return s.mutateRemoteEntry(ctx, dir, entry, &mode) })
}

func (s *LiveSession) mutateRemoteEntry(ctx context.Context, dir string, entry fs.FileInfo, mode *fs.FileMode) error {
	if entry == nil || (!IsRegularTransferFile(entry) && (mode == nil || !entry.IsDir())) {
		return errors.New("不支持修改此类型的远程条目")
	}
	if err := ValidateRemoteEntryName(entry.Name()); err != nil {
		return err
	}
	target, err := RemoteFilePath(dir, entry.Name())
	if err != nil {
		return err
	}
	operationCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return s.withSFTP(operationCtx, func(ctx context.Context, access *sftpAccess) error {
		if err := verifyRemoteDirPath(access.client, dir); err != nil {
			return err
		}
		if err := verifyRemoteEntry(access.client, target, entry); err != nil {
			return err
		}
		if mode == nil {
			return access.runMutation(ctx, target, func() error { return access.client.remove(target) })
		}
		return access.chmod(ctx, target, entry, *mode)
	})
}

func verifyRemoteDirPath(client *sftpProtocol, dir string) error {
	if !path.IsAbs(dir) || path.Clean(dir) != dir || strings.ContainsRune(dir, 0) {
		return errors.New("无效的远程目录路径")
	}
	current := "/"
	for _, part := range strings.Split(strings.TrimPrefix(dir, "/"), "/") {
		current = path.Join(current, part)
		entry, err := client.lstat(current)
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			return fmt.Errorf("远程目录 %q 含符号链接或非目录条目", current)
		}
	}
	return nil
}

func sameRemoteEntry(expected, observed fs.FileInfo) bool {
	return expected.Mode() == observed.Mode() && expected.Size() == observed.Size() &&
		expected.ModTime().Equal(observed.ModTime()) &&
		(observed.IsDir() || IsRegularTransferFile(observed))
}

func verifyRemoteEntry(client *sftpProtocol, target string, expected fs.FileInfo) error {
	current, err := client.lstat(target)
	if err != nil {
		return err
	}
	if !sameRemoteEntry(expected, current) {
		return fmt.Errorf("远程条目 %q 已变化，请刷新后重新确认", target)
	}
	return nil
}

func (a *sftpAccess) chmod(ctx context.Context, target string, entry fs.FileInfo, mode fs.FileMode) error {
	attrs := sshfx.Attributes{}
	attrs.SetPermissions(sshfx.FileMode(mode))
	if IsRegularTransferFile(entry) {
		file, err := a.client.open(target, false)
		if err == nil {
			// The operation owns its SFTP channel and closes all remaining
			// handles with it, even if the server stops responding.
			current, err := file.Stat()
			if err != nil {
				return err
			}
			if !sameRemoteEntry(entry, current) {
				return fmt.Errorf("远程条目 %q 已变化，请刷新后重新确认", target)
			}
			if err := verifyRemoteEntry(a.client, target, entry); err != nil {
				return err
			}
			return a.runMutation(ctx, target, func() error {
				return a.client.status(&sshfx.FSetStatPacket{Handle: file.id, Attrs: attrs})
			})
		}
		if !errors.Is(err, fs.ErrPermission) {
			return err
		}
	}
	// Directory handles do not support FSETSTAT on all servers. A file owner
	// can also have permission to chmod a file they cannot open for reading.
	if err := verifyRemoteEntry(a.client, target, entry); err != nil {
		return err
	}
	return a.runMutation(ctx, target, func() error {
		return a.client.status(&sshfx.SetStatPacket{Path: target, Attrs: attrs})
	})
}

func (a *sftpAccess) runMutation(ctx context.Context, target string, request func() error) error {
	op := a.operation
	op.mu.Lock()
	if err := ctx.Err(); err != nil {
		op.mu.Unlock()
		return err
	}
	op.mutation = target
	op.mu.Unlock()
	err := request()
	op.mu.Lock()
	op.mutation = ""
	op.mu.Unlock()
	var rejected *sshfx.StatusPacket
	if err != nil && (!errors.As(err, &rejected) || rejected.StatusCode == sshfx.StatusNoConnection || rejected.StatusCode == sshfx.StatusConnectionLost) {
		return &UnknownMutationError{Path: target, Cause: err}
	}
	return err
}
