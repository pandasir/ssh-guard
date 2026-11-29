package sshproxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

const SFTPCleanupBudget = 2 * time.Second

var ErrSFTPBusy = errors.New("当前 SSH 会话还有文件操作尚未结束")

type sftpOperation struct {
	mu        sync.Mutex
	channel   ssh.Channel
	aborted   bool
	cancel    context.CancelFunc
	done      chan struct{}
	result    error
	staging   string
	commit    string
	published bool
}

func (o *sftpOperation) abort() {
	o.mu.Lock()
	if o.aborted {
		o.mu.Unlock()
		return
	}
	o.aborted = true
	channel := o.channel
	o.mu.Unlock()
	if channel != nil {
		go func() { _ = channel.Close() }()
	}
}

func (o *sftpOperation) setChannel(ch ssh.Channel) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.aborted {
		return false
	}
	o.channel = ch
	return true
}

type sftpAccess struct {
	client     *sftpProtocol
	extensions map[string]string
	operation  *sftpOperation
}

func (s *LiveSession) withSFTP(ctx context.Context, action func(context.Context, *sftpAccess) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	op := &sftpOperation{cancel: cancel, done: make(chan struct{})}
	s.sftpMu.Lock()
	if s.sftpClosing {
		s.sftpMu.Unlock()
		return io.ErrClosedPipe
	}
	if s.sftpActive != nil {
		s.sftpMu.Unlock()
		return ErrSFTPBusy
	}
	s.sftpActive = op
	s.sftpMu.Unlock()

	go func() {
		op.result = s.runSFTP(ctx, op, action)
		// Retain the slot for a server that has not acknowledged channel close.
		// This bounds the number of outstanding channels after a stalled request.
		close(op.done)
	}()

	select {
	case <-op.done:
		return op.result
	case <-ctx.Done():
	}
	timer := time.NewTimer(SFTPCleanupBudget)
	defer timer.Stop()
	select {
	case <-op.done:
		return op.result
	case <-timer.C:
		op.abort()
		op.mu.Lock()
		defer op.mu.Unlock()
		if op.commit != "" {
			return &UnknownPublicationError{Destination: op.commit, Staging: op.staging, Cause: ctx.Err()}
		}
		if op.published {
			return &StagingCleanupError{Path: op.staging, Cause: ctx.Err(), Published: true}
		}
		if op.staging != "" {
			return fmt.Errorf("取消或清理尚未确认，临时文件可能保留在 %q: %w", op.staging, ctx.Err())
		}
		return fmt.Errorf("取消尚未得到服务器确认: %w", ctx.Err())
	}
}

func (s *LiveSession) runSFTP(ctx context.Context, op *sftpOperation, action func(context.Context, *sftpAccess) error) error {
	release := func() {
		s.sftpMu.Lock()
		s.sftpActive = nil
		s.sftpMu.Unlock()
	}
	if err := ctx.Err(); err != nil {
		release()
		return err
	}
	ch, requests, err := s.client.OpenChannel("session", nil)
	if err != nil {
		release()
		return fmt.Errorf("无法打开 SFTP 通道: %w", err)
	}
	drained := make(chan struct{})
	go func() {
		ssh.DiscardRequests(requests)
		close(drained)
	}()
	go func() { _, _ = io.Copy(io.Discard, ch.Stderr()) }()
	defer func() {
		op.abort()
		timer := time.NewTimer(SFTPCleanupBudget)
		defer timer.Stop()
		select {
		case <-drained:
			release()
		case <-ctx.Done():
			go func() { <-drained; release() }()
		case <-timer.C:
			go func() { <-drained; release() }()
		}
	}()
	if !op.setChannel(ch) {
		_ = ch.Close()
		return ctx.Err()
	}
	accepted, err := ch.SendRequest("subsystem", true, ssh.Marshal(struct{ Name string }{"sftp"}))
	if err != nil {
		return fmt.Errorf("无法启动 SFTP: %w", err)
	}
	if !accepted {
		return errors.New("服务器拒绝 SFTP 子系统，请检查服务器的 SFTP 配置")
	}
	client := &sftpProtocol{stream: ch}
	extensions, err := client.handshake()
	if err != nil {
		return fmt.Errorf("SFTP 协商失败: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return action(ctx, &sftpAccess{client, extensions, op})
}

// CancelSFTP initiates shutdown without waiting, allowing all tabs to share
// one cleanup window. Close is responsible for closing the SSH transport.
func (s *LiveSession) CancelSFTP() <-chan struct{} {
	s.sftpMu.Lock()
	defer s.sftpMu.Unlock()
	s.sftpClosing = true
	if s.sftpActive == nil {
		return nil
	}
	s.sftpActive.cancel()
	return s.sftpActive.done
}

type RemoteDirectory struct {
	Path      string
	Entries   []fs.FileInfo
	Truncated bool
}

func (s *LiveSession) ListRemoteFiles(ctx context.Context, dir string) (result RemoteDirectory, err error) {
	var listing RemoteDirectory
	err = s.withSFTP(ctx, func(ctx context.Context, access *sftpAccess) error {
		if dir == "" {
			var err error
			dir, err = access.client.realPath(".")
			if err != nil {
				return err
			}
		}
		if !path.IsAbs(dir) {
			return errors.New("服务器未返回绝对路径")
		}
		dir = path.Clean(dir)
		meta, err := access.client.lstat(dir)
		if err != nil {
			return err
		}
		if !meta.IsDir() {
			return errors.New("路径不是可浏览的目录")
		}
		const limit = 2000
		entries, truncated, err := access.client.list(ctx, dir, limit)
		if err != nil {
			return err
		}
		listing = RemoteDirectory{Path: dir, Truncated: truncated, Entries: entries}
		slices.SortFunc(listing.Entries, func(a, b fs.FileInfo) int {
			if a.IsDir() != b.IsDir() {
				if a.IsDir() {
					return -1
				}
				return 1
			}
			return strings.Compare(a.Name(), b.Name())
		})
		return nil
	})
	if err != nil {
		return RemoteDirectory{}, err
	}
	return listing, nil
}

func validRemoteName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\x00")
}
