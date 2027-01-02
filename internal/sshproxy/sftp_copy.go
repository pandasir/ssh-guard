package sshproxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"time"
)

// PlanRemoteCopy snapshots both endpoints. RunSFTPBatch must be called on the
// original source session, including when copying within a single server.
func (s *LiveSession) PlanRemoteCopy(ctx context.Context, sourceDir string, names []string, destination *LiveSession, destinationDir string) (*SFTPBatchPlan, error) {
	for _, live := range []*LiveSession{s, destination} {
		if live == nil || live.IsPTYJump() || live.client == nil || live.host == nil || live.store == nil || live.TransfersClosed() {
			return nil, errors.New("原 SFTP 会话已失效，请重新选择")
		}
	}
	if len(names) == 0 || len(names) > batchEntryLimit {
		return nil, errors.New("请选择数量限制内的远程文件或目录")
	}
	if s == destination || s.serverFingerprint != "" && s.serverFingerprint == destination.serverFingerprint && s.host.Username == destination.host.Username {
		for _, name := range names {
			from, to := path.Join(sourceDir, name), path.Join(destinationDir, name)
			if from == to || strings.HasPrefix(to, from+"/") || strings.HasPrefix(from, to+"/") {
				return nil, fmt.Errorf("复制源与目标路径重叠：%q", from)
			}
		}
	}
	plan := &SFTPBatchPlan{session: s, destination: destination, RemoteDir: sourceDir, Upload: true}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	err := s.withSFTP(ctx, func(ctx context.Context, src *sftpAccess) error {
		if err := verifyRemoteDirPath(src.client, sourceDir); err != nil {
			return err
		}
		return plan.walkRemoteSources(ctx, src.client, names, func(relative string) SFTPBatchItem {
			return SFTPBatchItem{Relative: relative, Source: path.Join(sourceDir, relative), Target: path.Join(destinationDir, relative)}
		})
	})
	if err != nil {
		return nil, err
	}
	err = destination.withSFTP(ctx, func(ctx context.Context, dst *sftpAccess) error {
		if err := verifyRemoteDirPath(dst.client, destinationDir); err != nil {
			return err
		}
		return plan.checkTargets(ctx, dst.client, nil)
	})
	if err != nil {
		return nil, err
	}
	return plan, nil
}

func (s *LiveSession) copyRemoteItem(ctx context.Context, destination *LiveSession, item SFTPBatchItem, meter *transferMeter) error {
	if item.Directory {
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if err := s.withSFTP(ctx, func(_ context.Context, src *sftpAccess) error {
			return verifyRemoteDirPath(src.client, item.Source)
		}); err != nil {
			return err
		}
		return destination.createBatchRemoteDir(ctx, item.Target)
	}
	return destination.withSFTP(ctx, func(ctx context.Context, dst *sftpAccess) error {
		verify := func(client *sftpProtocol) error {
			if err := verifyRemoteDirPath(client, path.Dir(item.Target)); err != nil {
				return err
			}
			if item.Conflict {
				return verifyRemoteEntry(client, item.Target, item.targetMeta)
			}
			return nil
		}
		if err := verify(dst.client); err != nil {
			return err
		}
		if err := checkTarget(dst.client.lstat, item.Target, item.Conflict); err != nil {
			return err
		}
		if err := dst.requireSafePublication(item.Target, item.Conflict); err != nil {
			return err
		}
		// Two independent request windows stream through a bounded pipe. A
		// same-host copy owns its extra read channel under the destination's
		// existing operation and lifetime, on the same authenticated transport.
		source := s
		if source == destination {
			source = &LiveSession{client: s.client}
		}
		readCtx, cancel := context.WithCancel(ctx)
		reader, writer := io.Pipe()
		done := make(chan struct{})
		go func() {
			defer close(done)
			err := source.withSFTP(readCtx, func(ctx context.Context, src *sftpAccess) error {
				return src.writeRemoteSource(ctx, item, writer)
			})
			// A clean EOF authorizes publication only after the source has
			// been checked again and its handle has closed successfully.
			if errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			_ = writer.CloseWithError(err)
		}()
		err := dst.publishRemoteFile(ctx, item.Target, item.Conflict, verify, reader, item.sourceMeta.Size(), meter, 0o600, nil)
		cancel()
		_ = reader.Close()
		<-done
		return err
	})
}

func (src *sftpAccess) writeRemoteSource(ctx context.Context, item SFTPBatchItem, writer io.Writer) (result error) {
	if err := verifyRemoteDirPath(src.client, path.Dir(item.Source)); err != nil {
		return err
	}
	if err := verifyRemoteEntry(src.client, item.Source, item.sourceMeta); err != nil {
		return err
	}
	file, err := src.client.open(item.Source, false)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, file.Close()) }()
	opened, err := file.Stat()
	if err != nil {
		return err
	}
	if !IsRegularTransferFile(opened) || !sameRemoteEntry(item.sourceMeta, opened) {
		return ErrTransferChanged
	}
	if err := file.download(ctx, writer, opened.Size(), nil); err != nil {
		return err
	}
	if err := verifyRemoteDirPath(src.client, path.Dir(item.Source)); err != nil {
		return err
	}
	return verifyRemoteEntry(src.client, item.Source, item.sourceMeta)
}
