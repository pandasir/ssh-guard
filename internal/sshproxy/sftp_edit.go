package sshproxy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

const MaxRemoteTextBytes = 1024 * 1024

var ErrRemoteTextUnsupported = errors.New("只支持编辑不超过 1 MiB 的 UTF-8 普通文本文件")
var ErrRemoteTextChanged = errors.New("远程文件已变化，请重新打开后再保存")

// RemoteTextRevision identifies the exact file read for editing and its SSH session.
type RemoteTextRevision struct {
	session *LiveSession
	path    string
	info    fs.FileInfo
	digest  [sha256.Size]byte
}

func validRemoteText(data []byte) bool {
	if len(data) > MaxRemoteTextBytes || !utf8.Valid(data) {
		return false
	}
	for len(data) > 0 {
		r, n := utf8.DecodeRune(data)
		if unicode.IsControl(r) && r != '\t' && r != '\r' && r != '\n' {
			return false
		}
		data = data[n:]
	}
	return true
}

// OpenRemoteText returns owned bytes that the caller must clear on dismissal.
func (s *LiveSession) OpenRemoteText(ctx context.Context, remote string) ([]byte, *RemoteTextRevision, error) {
	return s.openRemoteText(ctx, remote, nil)
}

// A reviewed change can require stronger path and ownership checks than the
// manual editor. Keep the same byte bounds and cancellation lifecycle.
func (s *LiveSession) openRemoteText(ctx context.Context, remote string, check remoteReadCheck) ([]byte, *RemoteTextRevision, error) {
	if !path.IsAbs(remote) || path.Clean(remote) != remote || strings.IndexFunc(remote, unicode.IsControl) >= 0 {
		return nil, nil, ErrRemoteTextUnsupported
	}
	var (
		mu        sync.Mutex
		abandoned bool
		content   []byte
		revision  *RemoteTextRevision
	)
	err := s.auditSFTP(ctx, "SFTP_DOWNLOAD", remote, "", "", nil, func(progress *transferMeter) error {
		return s.withSFTP(ctx, func(ctx context.Context, access *sftpAccess) error {
			if check != nil {
				if err := verifyRemoteDirPath(access.client, path.Dir(remote)); err != nil {
					return err
				}
			}
			base, err := access.client.lstat(remote)
			if err != nil {
				return err
			}
			if !IsRegularTransferFile(base) || base.Size() < 0 || base.Size() > MaxRemoteTextBytes {
				return ErrRemoteTextUnsupported
			}
			// The tracked size bounds allocation even if the remote file grows.
			data := make([]byte, base.Size())
			read, err := readRemoteText(ctx, access.client, remote, base, bytes.NewBuffer(data[:0]), progress, check)
			if err == nil && (read != len(data) || !validRemoteText(data)) {
				err = ErrRemoteTextUnsupported
			}
			mu.Lock()
			defer mu.Unlock()
			if abandoned || err != nil {
				clear(data)
				return err
			}
			content = data
			revision = &RemoteTextRevision{session: s, path: remote, info: base, digest: sha256.Sum256(data)}
			return nil
		})
	})
	mu.Lock()
	defer mu.Unlock()
	abandoned = true
	if err != nil {
		clear(content)
		return nil, nil, err
	}
	return content, revision, nil
}

// SaveRemoteText replaces only the original file using the existing upload
// staging, publication, cancellation, and auditing paths.
func (s *LiveSession) SaveRemoteText(ctx context.Context, revision *RemoteTextRevision, data []byte) error {
	if revision == nil || revision.session != s {
		return ErrRemoteTextChanged
	}
	if !validRemoteText(data) {
		return ErrRemoteTextUnsupported
	}
	remote := revision.path
	return s.auditSFTP(ctx, "SFTP_UPLOAD", remote, "", "", nil, func(progress *transferMeter) error {
		// The caller may clear its editor buffer even when a cancelled SFTP
		// channel needs more time to shut down.
		owned := bytes.Clone(data)
		return s.withSFTPRelease(ctx, func(ctx context.Context, access *sftpAccess) error {
			verify := func(client *sftpProtocol) error {
				digest := sha256.New()
				if _, err := readRemoteText(ctx, client, remote, revision.info, digest, nil, nil); err != nil {
					return err
				}
				if !bytes.Equal(digest.Sum(nil), revision.digest[:]) {
					return ErrRemoteTextChanged
				}
				return nil
			}
			if err := access.requireSafePublication(remote, true); err != nil {
				return err
			}
			if err := verify(access.client); err != nil {
				return err
			}
			return access.publishRemoteFile(ctx, remote, true, verify, bytes.NewReader(owned), int64(len(owned)), progress, revision.info.Mode().Perm(), nil)
		}, func() { clear(owned) })
	})
}

type remoteReadCheck func(*sftpProtocol, string, fs.FileInfo) error

func readRemoteText(ctx context.Context, client *sftpProtocol, remote string, expected fs.FileInfo, dst io.Writer, progress *transferMeter, check remoteReadCheck) (_ int, result error) {
	strict := check != nil
	if check == nil {
		check = verifyRemoteEntry
	}
	if err := check(client, remote, expected); err != nil {
		return 0, errors.Join(ErrRemoteTextChanged, err)
	}
	src, err := client.open(remote, false)
	if err != nil {
		return 0, err
	}
	defer func() { result = errors.Join(result, src.Close()) }()
	info, err := src.Stat()
	if err != nil {
		return 0, err
	}
	if !sameRemoteEntry(expected, info) || strict && !sameReviewedPermissions(expected, info) {
		return 0, ErrRemoteTextChanged
	}
	size := info.Size()
	if err := src.download(ctx, dst, size, progress); err != nil {
		if errors.Is(err, errTransferSizeChanged) {
			return 0, ErrRemoteTextChanged
		}
		return 0, err
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if err := check(client, remote, expected); err != nil {
		return 0, fmt.Errorf("%w: %w", ErrRemoteTextChanged, err)
	}
	return int(size), nil
}
