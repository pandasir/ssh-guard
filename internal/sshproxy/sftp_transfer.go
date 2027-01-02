package sshproxy

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"time"

	sshfx "github.com/pkg/sftp/v2/encoding/ssh/filexfer"
)

type UnknownPublicationError struct {
	Destination string
	Staging     string
	Cause       error
}

func (e *UnknownPublicationError) Error() string {
	if e.Staging != "" {
		return fmt.Sprintf("写入结果未知。请重新连接并检查目标 %q，临时文件 %q 可能仍存在", e.Destination, e.Staging)
	}
	return fmt.Sprintf("写入结果未知。请重新连接并检查目标 %q", e.Destination)
}

func (e *UnknownPublicationError) Unwrap() error { return e.Cause }

const sftpPublishReplyTimeout = 15 * time.Second

type TransferProgress func(copied, total int64)

func RemoteFilePath(dir, name string) (string, error) {
	if !path.IsAbs(dir) || !validRemoteName(name) {
		return "", errors.New("无效的远程文件名或目录")
	}
	return path.Join(dir, name), nil
}

func (s *LiveSession) RemoteTargetExists(ctx context.Context, target string) (bool, error) {
	var exists bool
	err := s.withSFTP(ctx, func(ctx context.Context, access *sftpAccess) error {
		var err error
		exists, err = regularTarget(access.client.lstat, target)
		return err
	})
	if err != nil {
		return false, err
	}
	return exists, nil
}

func LocalTargetExists(target string) (bool, error) {
	return regularTarget(os.Lstat, target)
}

func regularTarget(stat func(string) (fs.FileInfo, error), target string) (bool, error) {
	meta, err := transferTarget(stat, target)
	return meta != nil, err
}

// IsRegularTransferFile rejects remote metadata without a confirmed type.
func IsRegularTransferFile(info fs.FileInfo) bool {
	if attrs, ok := info.Sys().(*sshfx.Attributes); ok {
		return attrs.HasPermissions() && attrs.Permissions.IsRegular()
	}
	return info.Mode().IsRegular()
}

func checkTarget(stat func(string) (fs.FileInfo, error), target string, overwrite bool) error {
	exists, err := regularTarget(stat, target)
	if err != nil {
		return err
	}
	if exists != overwrite {
		return fmt.Errorf("目标 %q 的状态已变化，请刷新后重试: %w", target, fs.ErrExist)
	}
	return nil
}

func (s *LiveSession) UploadFile(ctx context.Context, local, remote string, overwrite bool, progress TransferProgress) error {
	return s.auditSFTP(ctx, "SFTP_UPLOAD", remote, "", "", progress, func(record *transferMeter) error {
		return s.uploadFile(ctx, localSFTPPath{name: local}, remote, overwrite, nil, record)
	})
}

type remoteTransferCheck func(*sftpProtocol) error

func (s *LiveSession) uploadFile(ctx context.Context, local localSFTPPath, remote string, overwrite bool, verify remoteTransferCheck, progress *transferMeter) error {
	return s.withSFTP(ctx, func(ctx context.Context, a *sftpAccess) (result error) {
		if verify != nil {
			if err := verify(a.client); err != nil {
				return err
			}
		}
		if err := checkTarget(a.client.lstat, remote, overwrite); err != nil {
			return err
		}
		if err := a.requireSafePublication(remote, overwrite); err != nil {
			return err
		}
		src, err := local.openRegular()
		if err != nil {
			return err
		}
		defer src.Close()
		info, err := src.Stat()
		if err != nil {
			return err
		}
		return a.publishRemoteFile(ctx, remote, overwrite, verify, src, info.Size(), progress, 0o600, nil)
	})
}

func (a *sftpAccess) requireSafePublication(remote string, overwrite bool) error {
	extension := "hardlink@openssh.com"
	if overwrite {
		extension = "posix-rename@openssh.com"
	}
	if a.extensions[extension] != "1" {
		return fmt.Errorf("服务器缺少 %s v1，无法安全写入 %q", extension, remote)
	}
	return nil
}

func (a *sftpAccess) publishRemoteFile(ctx context.Context, remote string, overwrite bool, verify remoteTransferCheck, src io.Reader, size int64, progress *transferMeter, mode fs.FileMode, review *reviewedUpload) (result error) {
	staging := path.Join(path.Dir(remote), newStagingName())
	if err := ctx.Err(); err != nil {
		return err
	}
	a.operation.setStaging(staging)
	dst, err := a.client.open(staging, true)
	if err != nil {
		var status *sshfx.StatusPacket
		if !errors.As(err, &status) {
			return fmt.Errorf("临时文件创建未确认，可能保留在 %q: %w", staging, err)
		}
		return err
	}
	removeStaging := true
	meta, err := dst.Stat()
	defer func() {
		if removeStaging {
			remove := a.client.remove
			if review != nil {
				remove = reviewedStageRemoval(a.client, meta, review.data)
			}
			result = cleanupStaging(result, staging, remove)
		}
	}()
	if err == nil && !privateRemoteStage(meta) {
		err = errors.New("服务器未按要求创建私有临时文件")
	}
	if err == nil && review != nil {
		err = review.checkOwner(meta)
	}
	if err == nil {
		err = dst.upload(ctx, src, size, progress)
	}
	// Keep incomplete uploads private and set only ordinary permission bits on
	// the verified handle. A failed chmod must leave the original file intact.
	if err == nil && meta.Mode().Perm() != mode && ctx.Err() == nil {
		err = dst.setPermissions(mode)
	}
	if err := errors.Join(err, dst.Close()); err != nil {
		return transferError(ctx, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if review != nil {
		if err := review.checkStaging(ctx, a.client, staging); err != nil {
			return err
		}
	}
	if verify != nil {
		if err := verify(a.client); err != nil {
			return err
		}
	}
	if err := checkTarget(a.client.lstat, remote, overwrite); err != nil {
		return transferError(ctx, err)
	}
	if review != nil {
		if err := review.validate(); err != nil {
			return err
		}
	}
	if err := a.commitUpload(ctx, staging, remote, overwrite); err != nil {
		return err
	}
	removeStaging = !overwrite
	return nil
}

func (f *sftpHandle) setPermissions(mode fs.FileMode) error {
	var attrs sshfx.Attributes
	attrs.SetPermissions(sshfx.FileMode(mode.Perm()))
	if err := f.protocol.status(&sshfx.FSetStatPacket{Handle: f.id, Attrs: attrs}); err != nil {
		return err
	}
	meta, err := f.Stat()
	if err != nil {
		return err
	}
	if !IsRegularTransferFile(meta) || meta.Mode() != mode.Perm() {
		return errors.New("服务器未保留文件权限")
	}
	return nil
}

func (a *sftpAccess) commitUpload(ctx context.Context, staging, remote string, overwrite bool) error {
	if err := a.operation.beginPublish(ctx, remote); err != nil {
		return err
	}
	replyDeadline := time.AfterFunc(sftpPublishReplyTimeout, a.operation.cancel)
	err := a.client.publish(staging, remote, overwrite)
	replyDeadline.Stop()
	if err != nil {
		var status *sshfx.StatusPacket
		if !errors.As(err, &status) || status.StatusCode == sshfx.StatusConnectionLost || status.StatusCode == sshfx.StatusNoConnection {
			return &UnknownPublicationError{Destination: remote, Staging: staging, Cause: err}
		}
		a.operation.finishPublish(false)
		if !overwrite && ctx.Err() == nil {
			if _, targetErr := a.client.lstat(remote); targetErr == nil {
				return fmt.Errorf("同名远程目标已存在，请刷新后重试: %w", fs.ErrExist)
			}
		}
		return fmt.Errorf("服务器拒绝写入目标 %q: %w", remote, err)
	}
	a.operation.finishPublish(true)
	return nil
}

func (s *LiveSession) DownloadFile(ctx context.Context, remote, local string, overwrite bool, progress TransferProgress) error {
	return s.auditSFTP(ctx, "SFTP_DOWNLOAD", remote, "", "", progress, func(record *transferMeter) error {
		return s.downloadFile(ctx, remote, localSFTPPath{name: local}, overwrite, nil, record)
	})
}

func (s *LiveSession) downloadFile(ctx context.Context, remote string, local localSFTPPath, overwrite bool, verify remoteTransferCheck, progress *transferMeter) error {
	return s.withSFTP(ctx, func(ctx context.Context, a *sftpAccess) (result error) {
		if verify != nil {
			if err := verify(a.client); err != nil {
				return err
			}
		}
		if err := checkTarget(local.lstat, local.name, overwrite); err != nil {
			return err
		}
		info, err := a.client.lstat(remote)
		if err != nil {
			return err
		}
		if !IsRegularTransferFile(info) {
			return fmt.Errorf("远程源 %q 不是普通文件", remote)
		}
		src, err := a.client.open(remote, false)
		if err != nil {
			return err
		}
		staging := filepath.Join(filepath.Dir(local.name), newStagingName())
		err = func() (result error) {
			defer func() { result = errors.Join(result, src.Close()) }()
			opened, err := src.Stat()
			if err != nil {
				return err
			}
			if !IsRegularTransferFile(opened) {
				return fmt.Errorf("远程源 %q 不是普通文件", remote)
			}
			if verify != nil && !sameRemoteEntry(info, opened) {
				return fmt.Errorf("远程源 %q 已变化，请重新选择", remote)
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			dst, err := local.createPrivate(staging)
			if err != nil {
				return err
			}
			a.operation.setStaging(local.display(staging))
			err = src.download(ctx, dst, opened.Size(), progress)
			return errors.Join(err, dst.Close())
		}()
		a.operation.mu.Lock()
		hasStaged := a.operation.staging != ""
		a.operation.mu.Unlock()
		if hasStaged {
			defer func() {
				result = cleanupStaging(result, local.display(staging), func(string) error { return local.remove(staging) })
			}()
		}
		if err != nil {
			return transferError(ctx, err)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if verify != nil {
			if err := verify(a.client); err != nil {
				return err
			}
		}
		if err := checkTarget(local.lstat, local.name, overwrite); err != nil {
			return err
		}
		// Batch verification can take several round trips after the copy finishes.
		if err := ctx.Err(); err != nil {
			return err
		}
		return local.publish(staging, overwrite)
	})
}

func newStagingName() string { return ".ssh-guard-" + rand.Text() + ".part" }

func (o *sftpOperation) setStaging(path string) {
	o.mu.Lock()
	o.staging = path
	o.mu.Unlock()
}

func (o *sftpOperation) beginPublish(ctx context.Context, target string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	o.commit = target
	return nil
}

func (o *sftpOperation) finishPublish(published bool) {
	o.mu.Lock()
	o.commit = ""
	o.published = published
	o.mu.Unlock()
}

type StagingCleanupError struct {
	Path      string
	Cause     error
	Published bool
}

func (e *StagingCleanupError) Error() string {
	if e.Published {
		return fmt.Sprintf("传输已完成，但未能清理临时文件 %q: %v", e.Path, e.Cause)
	}
	return fmt.Sprintf("未能清理临时文件 %q: %v", e.Path, e.Cause)
}
func (e *StagingCleanupError) Unwrap() error { return e.Cause }

func cleanupStaging(result error, staging string, remove func(string) error) error {
	if err := remove(staging); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return errors.Join(result, &StagingCleanupError{Path: staging, Cause: err, Published: result == nil})
	}
	return result
}

func transferError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return fmt.Errorf("传输已取消: %w", ctx.Err())
	}
	return err
}
