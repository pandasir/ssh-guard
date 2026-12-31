package sshproxy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"time"

	sshfx "github.com/pkg/sftp/v2/encoding/ssh/filexfer"
)

var ErrTransferPaused = errors.New("传输已暂停")
var ErrTransferChanged = errors.New("源文件、目标或断点已变化，请重新选择")

// The transport can be gone while the UI still displays the last terminal
// output. Stop the queue before the shell's final disconnect notification.
func (s *LiveSession) TransfersClosed() bool {
	s.sftpMu.Lock()
	defer s.sftpMu.Unlock()
	return s.sftpClosing
}

// A cancelled copy can finish before the server acknowledges channel close.
// Wait for that acknowledgement before starting the next queued operation.
func (s *LiveSession) waitTransferSlot(ctx context.Context) error {
	s.sftpMu.Lock()
	op := s.sftpActive
	s.sftpMu.Unlock()
	if op == nil {
		return ctx.Err()
	}
	select {
	case <-op.released:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-s.transportDone:
		return io.ErrClosedPipe
	case <-time.After(SFTPCleanupBudget):
		return ErrSFTPBusy
	}
}

// A ticket is scoped to a verified destination, not the currently focused
// tab. A different fingerprint, user, or endpoint cannot reuse its staging.
type TransferOrigin struct {
	hostID                     int64
	address, user, fingerprint string
	port                       int
	session                    string
}

func (s *LiveSession) TransferOrigin() TransferOrigin {
	if s.host == nil {
		return TransferOrigin{session: s.sessionID}
	}
	h := s.host
	o := TransferOrigin{hostID: h.ID, address: h.Address, user: h.Username, port: h.Port, fingerprint: s.serverFingerprint}
	if o.fingerprint == "" || s.ptyJumpMode {
		o.session = s.sessionID
	}
	return o
}

// Only the active worker mutates the file identities. Atomic flags remain
// safe to inspect if a channel takes longer than the cleanup deadline.
type SFTPTransfer struct {
	origin                 TransferOrigin
	local, remote, part    string
	upload                 bool
	source, target, staged fs.FileInfo
	busy, partial, sealed  atomic.Bool
}

func (t *SFTPTransfer) NeedsOverwrite() bool { return t.target != nil }
func (t *SFTPTransfer) HasPartial() bool     { return t.partial.Load() }
func (t *SFTPTransfer) CanRetry() bool       { return !t.sealed.Load() && !t.busy.Load() }
func (t *SFTPTransfer) PartPath() string     { return t.part }

func transferTarget(stat func(string) (fs.FileInfo, error), name string) (fs.FileInfo, error) {
	info, err := stat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !IsRegularTransferFile(info) {
		return nil, fmt.Errorf("目标 %q 不是普通文件", name)
	}
	return info, nil
}

func (s *LiveSession) PrepareSFTPTransfer(ctx context.Context, upload bool, local, remote string) (*SFTPTransfer, error) {
	if !filepath.IsAbs(local) || !path.IsAbs(remote) || path.Clean(remote) != remote || !validRemoteName(path.Base(remote)) {
		return nil, errors.New("无效的传输路径")
	}
	t := &SFTPTransfer{origin: s.TransferOrigin(), local: local, remote: remote, upload: upload}
	var err error
	if upload {
		if err := s.waitTransferSlot(ctx); err != nil {
			return nil, err
		}
		t.part = path.Join(path.Dir(remote), newStagingName())
		t.source, err = os.Lstat(local)
		if err != nil {
			return nil, err
		}
		if !t.source.Mode().IsRegular() {
			return nil, errors.New("本地源不是普通文件")
		}
		err = s.withSFTP(ctx, func(ctx context.Context, a *sftpAccess) error {
			var e error
			t.target, e = transferTarget(a.client.lstat, remote)
			return e
		})
	} else {
		t.part = filepath.Join(filepath.Dir(local), newStagingName())
		t.target, err = transferTarget(os.Lstat, local)
	}
	if err != nil {
		return nil, err
	}
	return t, ctx.Err()
}

func (t *SFTPTransfer) checkTarget(client *sftpProtocol) error {
	var info fs.FileInfo
	var err error
	if t.upload {
		info, err = transferTarget(client.lstat, t.remote)
	} else {
		info, err = transferTarget(os.Lstat, t.local)
	}
	if err != nil {
		return err
	}
	if info == nil && t.target == nil {
		return nil
	}
	if info == nil || t.target == nil || !sameRemoteEntry(t.target, info) || !t.upload && !os.SameFile(t.target, info) {
		return ErrTransferChanged
	}
	return nil
}

// RunSFTPTransfer starts a fresh audited attempt and resumes at the verified
// position, if any. Cancelling removes the part. Only pause or a broken
// transport preserves it. The final destination is always published atomically.
func (s *LiveSession) RunSFTPTransfer(ctx context.Context, t *SFTPTransfer, overwrite bool, progress TransferProgress) error {
	if t == nil || s.TransferOrigin() != t.origin || overwrite != t.NeedsOverwrite() || t.sealed.Load() {
		return ErrTransferChanged
	}
	if !t.busy.CompareAndSwap(false, true) {
		return ErrSFTPBusy
	}
	// Do not reuse the ticket if a timed-out channel is still applying its
	// last writes. The worker owns release once it has acquired the slot.
	started := false
	defer func() {
		if !started {
			t.busy.Store(false)
		}
	}()
	if err := s.waitTransferSlot(ctx); err != nil {
		return err
	}
	event := "SFTP_DOWNLOAD"
	if t.upload {
		event = "SFTP_UPLOAD"
	}
	return s.auditSFTP(ctx, event, t.remote, "", "", progress, func(meter *transferMeter) error {
		started = true
		return s.withSFTPRelease(ctx, func(attempt context.Context, a *sftpAccess) error {
			if t.sealed.Load() {
				return ErrTransferChanged
			}
			return t.copy(attempt, ctx, a, meter)
		}, func() { t.busy.Store(false) })
	})
}

func (t *SFTPTransfer) copy(ctx, parent context.Context, a *sftpAccess, meter *transferMeter) (result error) {
	if err := t.checkTarget(a.client); err != nil {
		return err
	}
	if t.upload {
		if err := a.requireSafePublication(t.remote, t.NeedsOverwrite()); err != nil {
			return err
		}
	}
	continuing := t.partial.Load()
	local, remote, err := t.openPair(a)
	if err != nil {
		return err
	}
	a.operation.setStaging(t.part)
	// Keep an existing checkpoint untouched on a validation failure. Never
	// clean up a replacement placed at the same path by another process.
	verified := !continuing
	defer func() {
		if !verified || !t.partial.Load() {
			return
		}
		if result != nil && !t.sealed.Load() && parent.Err() == nil && (ctx.Err() != nil || a.client.err != nil) {
			return
		}
		if result != nil && !t.sealed.Load() && errors.Is(context.Cause(parent), ErrTransferPaused) {
			result = ErrTransferPaused
			return
		}
		if t.staged != nil {
			if err := t.verifyStage(a.client); err != nil && !errors.Is(err, fs.ErrNotExist) {
				result = errors.Join(result, &StagingCleanupError{Path: t.part, Published: result == nil, Cause: err})
				return
			}
		}
		result = cleanupStaging(result, t.part, t.removePart(a.client))
		t.partial.Store(false)
	}()
	copyErr := func() error {
		offset, err := t.validatePair(ctx, local, remote, continuing)
		if err != nil {
			return err
		}
		verified = true
		meter.start = offset
		if offset > 0 {
			meter.add(ctx, 0, t.source.Size())
		}
		if _, err = local.Seek(offset, io.SeekStart); err != nil {
			return err
		}
		if t.upload {
			return remote.uploadFrom(ctx, local, offset, t.source.Size(), meter)
		}
		return remote.downloadFrom(ctx, local, offset, t.source.Size(), meter)
	}()
	if verified {
		// A failed remote stat on a dropped upload leaves an unconfirmed
		// tail. That prefix must be fully compared when the user reconnects.
		if t.upload {
			t.staged, err = remote.Stat()
		} else {
			t.staged, err = local.Stat()
		}
	}
	err = errors.Join(copyErr, err, remote.Close(), local.Close())
	// Windows may finalize the last-write time when the writer closes.
	// Refresh only for the same file and size, including paused downloads.
	if runtime.GOOS == "windows" && verified && !t.upload && t.staged != nil {
		current, statErr := os.Lstat(t.part)
		if statErr != nil || !os.SameFile(t.staged, current) || current.Size() != t.staged.Size() || current.Mode() != t.staged.Mode() {
			return ErrTransferChanged
		}
		t.staged = current
	}
	if err != nil {
		return transferError(ctx, err)
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if t.staged.Size() != t.source.Size() {
		return errTransferSizeChanged
	}
	if err = t.verifyPaths(a.client); err != nil {
		return err
	}
	if err = t.checkTarget(a.client); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	// Once publication has started no lost acknowledgement may produce an
	// automatic second write, including when the audit finalizer fails.
	t.sealed.Store(true)
	if t.upload {
		err = a.commitUpload(ctx, t.part, t.remote, t.NeedsOverwrite())
	} else {
		err = publishLocal(t.part, t.local, t.NeedsOverwrite())
	}
	if err == nil && t.NeedsOverwrite() {
		t.partial.Store(false)
	}
	return err
}

func (t *SFTPTransfer) openPair(a *sftpAccess) (*os.File, *sftpHandle, error) {
	if t.upload {
		local, err := openLocalRegular(t.local)
		if err != nil {
			return nil, nil, err
		}
		var remote *sftpHandle
		if t.partial.Load() {
			if err = t.verifyStage(a.client); err == nil {
				remote, err = a.client.openHandle(&sshfx.OpenPacket{Filename: t.part, PFlags: sshfx.FlagWrite | sshfx.FlagRead})
			}
		} else {
			a.operation.setStaging(t.part)
			remote, err = a.client.open(t.part, true)
			var status *sshfx.StatusPacket
			if err != nil && !errors.As(err, &status) {
				err = &StagingCleanupError{Path: t.part, Cause: err}
			}
		}
		if err != nil {
			local.Close()
			return nil, nil, err
		}
		t.partial.Store(true)
		return local, remote, nil
	}
	info, err := a.client.lstat(t.remote)
	if err != nil {
		return nil, nil, err
	}
	if !IsRegularTransferFile(info) || t.source != nil && !sameRemoteEntry(t.source, info) {
		return nil, nil, ErrTransferChanged
	}
	t.source = info
	remote, err := a.client.open(t.remote, false)
	if err != nil {
		return nil, nil, err
	}
	var local *os.File
	if t.partial.Load() {
		if err = t.verifyStage(a.client); err == nil {
			local, err = reopenPrivatePart(t.part)
		}
	} else {
		local, err = createPrivateLocal(t.part)
	}
	if err != nil {
		remote.Close()
		return nil, nil, err
	}
	t.partial.Store(true)
	return local, remote, nil
}

func privateRemoteStage(meta fs.FileInfo) bool {
	return IsRegularTransferFile(meta) && meta.Mode().Perm()&0o177 == 0 && meta.Mode()&(fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky) == 0
}

func (t *SFTPTransfer) validatePair(ctx context.Context, local *os.File, remote *sftpHandle, continuing bool) (int64, error) {
	localInfo, err := local.Stat()
	if err != nil {
		return 0, err
	}
	remoteInfo, err := remote.Stat()
	if err != nil {
		return 0, err
	}
	source, part := remoteInfo, localInfo
	if t.upload {
		source, part = localInfo, remoteInfo
		if !privateRemoteStage(part) || !os.SameFile(t.source, localInfo) {
			return 0, ErrTransferChanged
		}
	}
	if !sameRemoteEntry(t.source, source) || !IsRegularTransferFile(part) || part.Size() < 0 || part.Size() > source.Size() {
		return 0, ErrTransferChanged
	}
	if t.staged != nil && (!sameRemoteEntry(t.staged, part) || !t.upload && !os.SameFile(t.staged, localInfo)) {
		return 0, ErrTransferChanged
	}
	if !continuing && part.Size() != 0 {
		return 0, ErrTransferChanged
	}
	if continuing && part.Size() > 0 {
		check := prefixVerifier{local: local, buf: make([]byte, min(part.Size(), sftpBlockSize))}
		defer clear(check.buf)
		if err := remote.readRange(ctx, check, 0, part.Size(), nil); err != nil {
			return 0, err
		}
	}
	return part.Size(), nil
}

func (t *SFTPTransfer) verifyPaths(client *sftpProtocol) error {
	if err := t.verifyStage(client); err != nil {
		return err
	}
	if !t.upload {
		return verifyRemoteEntry(client, t.remote, t.source)
	}
	current, err := os.Lstat(t.local)
	if err != nil {
		return err
	}
	if !os.SameFile(t.source, current) || !sameRemoteEntry(t.source, current) {
		return ErrTransferChanged
	}
	return nil
}

func (t *SFTPTransfer) verifyStage(client *sftpProtocol) error {
	var current fs.FileInfo
	var err error
	if t.upload {
		current, err = client.lstat(t.part)
	} else {
		current, err = os.Lstat(t.part)
	}
	if err != nil {
		return err
	}
	if t.upload && !privateRemoteStage(current) || !t.upload && (t.staged == nil || !os.SameFile(t.staged, current)) {
		return ErrTransferChanged
	}
	if t.staged != nil && !sameRemoteEntry(t.staged, current) {
		return ErrTransferChanged
	}
	return nil
}

// SFTP v3 timestamps have second resolution. Compare every staged block
// against its source before appending, even when the metadata matches.
type prefixVerifier struct {
	local io.Reader
	buf   []byte
}

func (v prefixVerifier) Write(chunk []byte) (int, error) {
	buf := v.buf[:len(chunk)]
	if _, err := io.ReadFull(v.local, buf); err != nil || !bytes.Equal(buf, chunk) {
		return 0, ErrTransferChanged
	}
	return len(chunk), nil
}

func (t *SFTPTransfer) removePart(client *sftpProtocol) func(string) error {
	if t.upload {
		return client.remove
	}
	return os.Remove
}

func (s *LiveSession) DiscardTransfer(ctx context.Context, t *SFTPTransfer) error {
	if t == nil || !t.busy.CompareAndSwap(false, true) {
		return ErrSFTPBusy
	}
	remove := func(client *sftpProtocol) error {
		if !t.partial.Load() {
			t.sealed.Store(true)
			return nil
		}
		err := t.verifyStage(client)
		if err == nil {
			err = t.removePart(client)(t.part)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		t.sealed.Store(true)
		t.partial.Store(false)
		return nil
	}
	release := func() { t.busy.Store(false) }
	if !t.upload {
		defer release()
		return remove(nil)
	}
	if s == nil || s.TransferOrigin() != t.origin {
		release()
		return ErrTransferChanged
	}
	if err := s.waitTransferSlot(ctx); err != nil {
		release()
		return err
	}
	return s.withSFTPRelease(ctx, func(ctx context.Context, a *sftpAccess) error { return remove(a.client) }, release)
}
