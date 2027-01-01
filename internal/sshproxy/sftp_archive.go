package sshproxy

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"

	sshfx "github.com/pkg/sftp/v2/encoding/ssh/filexfer"
)

func archiveSuffix(name string) string {
	lower := strings.ToLower(name)
	for _, suffix := range []string{".tar.gz", ".tgz", ".tar", ".zip"} {
		if strings.HasSuffix(lower, suffix) {
			return suffix
		}
	}
	return ""
}

func RemoteArchiveBase(name string) (string, bool) {
	suffix := archiveSuffix(name)
	if suffix == "" {
		return "", false
	}
	base := name[:len(name)-len(suffix)]
	if ValidateRemoteEntryName(base) != nil {
		base = "archive"
	}
	return base, true
}

// Alternate bounded reads and writes on the same SFTP channel. In particular
// a ZIP seek must finish all of its reads before the next WRITE is sent.
type archiveSource struct {
	ctx            context.Context
	handle         *sftpHandle
	size           int64
	metadataBudget int64
}

func (r *archiveSource) ReadAt(dst []byte, offset int64) (int, error) {
	if offset < 0 || offset >= r.size {
		return 0, io.EOF
	}
	n := min(int64(len(dst)), r.size-offset)
	if r.metadataBudget >= 0 {
		if n > r.metadataBudget {
			return 0, errors.New("ZIP 目录数据过大")
		}
		r.metadataBudget -= n
	}
	buf := bytes.NewBuffer(dst[:0])
	if err := r.handle.readRange(r.ctx, buf, offset, offset+n, nil); err != nil {
		return buf.Len(), err
	}
	if buf.Len() != len(dst) {
		return buf.Len(), io.EOF
	}
	return buf.Len(), nil
}

func (p *sftpProtocol) readArchiveSource(ctx context.Context, name string, info fs.FileInfo, read func(*archiveSource) error) (result error) {
	if err := verifyRemoteDirPath(p, path.Dir(name)); err != nil {
		return err
	}
	if err := verifyRemoteEntry(p, name, info); err != nil {
		return err
	}
	src, err := p.open(name, false)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, src.Close()) }()
	current, err := src.Stat()
	if err != nil {
		return err
	}
	if !sameRemoteEntry(info, current) || !IsRegularTransferFile(current) || current.Size() < 0 {
		return errTransferSizeChanged
	}
	source := &archiveSource{ctx: ctx, handle: src, size: current.Size(), metadataBudget: -1}
	if err := read(source); err != nil {
		return err
	}
	return verifyRemoteEntry(p, name, info)
}

type archiveDestination struct {
	ctx    context.Context
	handle *sftpHandle
	meter  *transferMeter
	offset int64
}

func (w *archiveDestination) Write(data []byte) (int, error) {
	written := 0
	for len(data) > 0 {
		if err := w.ctx.Err(); err != nil {
			return written, err
		}
		chunk := data[:min(len(data), sftpBlockSize)]
		req := &sshfx.WritePacket{Handle: w.handle.id, Offset: uint64(w.offset), Data: chunk}
		if err := w.handle.protocol.status(req); err != nil {
			return written, err
		}
		w.offset += int64(len(chunk))
		written += len(chunk)
		w.meter.add(w.ctx, len(chunk), -1)
		data = data[len(chunk):]
	}
	return written, nil
}

func (p *sftpProtocol) writeArchiveFile(ctx context.Context, name string, meter *transferMeter, write func(io.Writer) error) (result error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := verifyRemoteDirPath(p, path.Dir(name)); err != nil {
		return err
	}
	dst, err := p.open(name, true)
	if err != nil {
		return err
	}
	defer func() {
		result = errors.Join(result, dst.Close())
		if result != nil {
			result = cleanupStaging(result, name, p.remove)
		}
	}()
	meta, err := dst.Stat()
	if err != nil {
		return err
	}
	if !privateRemoteStage(meta) {
		return errors.New("服务器未按要求创建私有临时文件")
	}
	output := bufio.NewWriterSize(&archiveDestination{ctx: ctx, handle: dst, meter: meter}, sftpBlockSize)
	if err := write(output); err != nil {
		return err
	}
	return output.Flush()
}

func (s *LiveSession) CompressRemoteEntry(ctx context.Context, dir string, entry fs.FileInfo, name string) error {
	if s.IsPTYJump() {
		return errSFTPInteractiveJump
	}
	if entry == nil || !entry.IsDir() && !IsRegularTransferFile(entry) {
		return errors.New("仅支持压缩普通文件和目录")
	}
	suffix := archiveSuffix(name)
	if suffix == "" {
		return errors.New("压缩包名称应以 .zip、.tar、.tar.gz 或 .tgz 结尾")
	}
	source, err := remoteChildPath(dir, entry.Name())
	if err != nil {
		return err
	}
	target, err := remoteChildPath(dir, name)
	if err != nil {
		return err
	}
	return s.auditSFTP(ctx, "SFTP_COMPRESS", source, target, "", nil, func(meter *transferMeter) error {
		return s.withSFTP(ctx, func(ctx context.Context, a *sftpAccess) (result error) {
			if err := a.requireSafePublication(target, false); err != nil {
				return err
			}
			if err := a.client.requireMissing(target); err != nil {
				return err
			}
			items, err := a.client.remoteTree(ctx, dir, entry)
			if err != nil {
				return err
			}
			staging := path.Join(dir, newStagingName())
			a.operation.setStaging(staging)
			err = a.client.writeArchiveFile(ctx, staging, meter, func(dst io.Writer) error {
				return a.client.compressTree(ctx, dst, suffix, items)
			})
			if err != nil {
				return err
			}
			defer func() { result = cleanupStaging(result, staging, a.client.remove) }()
			if err := verifyRemoteDirPath(a.client, dir); err != nil {
				return err
			}
			return a.commitUpload(ctx, staging, target, false)
		})
	})
}

func (p *sftpProtocol) compressTree(ctx context.Context, dst io.Writer, suffix string, items []SFTPBatchItem) (result error) {
	var zw *zip.Writer
	var tw *tar.Writer
	if suffix == ".zip" {
		zw = zip.NewWriter(dst)
		defer func() { result = errors.Join(result, zw.Close()) }()
	} else {
		if suffix != ".tar" {
			gz := gzip.NewWriter(dst)
			defer func() { result = errors.Join(result, gz.Close()) }()
			dst = gz
		}
		tw = tar.NewWriter(dst)
		defer func() { result = errors.Join(result, tw.Close()) }()
	}
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := validateArchivePath(item.Relative); err != nil {
			return err
		}
		name := item.Relative
		if item.Directory {
			name += "/"
		}
		var output io.Writer
		if zw != nil {
			header, err := zip.FileInfoHeader(item.sourceMeta)
			if err != nil {
				return err
			}
			header.Name = name
			if !item.Directory {
				header.Method = zip.Deflate
			}
			output, err = zw.CreateHeader(header)
			if err != nil {
				return err
			}
		} else {
			header, err := tar.FileInfoHeader(item.sourceMeta, "")
			if err != nil {
				return err
			}
			header.Name = name
			if err := tw.WriteHeader(header); err != nil {
				return err
			}
			output = tw
		}
		if !item.Directory {
			err := p.readArchiveSource(ctx, item.Source, item.sourceMeta, func(r *archiveSource) error {
				n, err := io.Copy(output, io.NewSectionReader(r, 0, r.size))
				if err == nil && n != item.sourceMeta.Size() {
					return errTransferSizeChanged
				}
				return err
			})
			if err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
		}
	}
	return nil
}
