package sshproxy

import (
	"archive/tar"
	"archive/zip"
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

const maxExtractBytes = 8 << 30

func validateArchivePath(name string) error {
	if name == "." || len(name) > 4096 || !fs.ValidPath(name) || strings.ContainsAny(name, "\\:") || strings.Count(name, "/") > batchDepthLimit {
		return fmt.Errorf("压缩包路径无效: %q", name)
	}
	for part := range strings.SplitSeq(name, "/") {
		if err := ValidateRemoteEntryName(part); err != nil {
			return err
		}
	}
	return nil
}

// Extract into a new private sibling. Only paths created by this operation
// are eligible for rollback. Never merge into a pre-existing directory.
type archiveExtraction struct {
	client   *sftpProtocol
	root     string
	meter    *transferMeter
	dirs     map[string]bool
	created  []string
	expanded int64
}

func (s *LiveSession) ExtractRemoteArchive(ctx context.Context, dir string, entry fs.FileInfo, name string) error {
	if s.IsPTYJump() {
		return errSFTPInteractiveJump
	}
	if entry == nil || !IsRegularTransferFile(entry) || archiveSuffix(entry.Name()) == "" {
		return errors.New("请选择 ZIP、TAR、TAR.GZ 或 TGZ 文件")
	}
	source, err := remoteChildPath(dir, entry.Name())
	if err != nil {
		return err
	}
	target, err := remoteChildPath(dir, name)
	if err != nil {
		return err
	}
	return s.auditSFTP(ctx, "SFTP_EXTRACT", source, target, "", nil, func(meter *transferMeter) error {
		return s.withSFTP(ctx, func(ctx context.Context, a *sftpAccess) (result error) {
			if err := verifyRemoteDirPath(a.client, dir); err != nil {
				return err
			}
			if err := a.client.requireMissing(target); err != nil {
				return err
			}
			ex := archiveExtraction{client: a.client, root: path.Join(dir, newStagingName()), meter: meter, dirs: make(map[string]bool)}
			a.operation.setStaging(ex.root)
			defer func() {
				if result != nil {
					result = errors.Join(result, ex.rollback())
				}
			}()
			if err := ex.mkdir(ctx, ex.root); err != nil {
				return err
			}
			err := a.client.readArchiveSource(ctx, source, entry, func(r *archiveSource) error {
				suffix := archiveSuffix(entry.Name())
				if suffix == ".zip" {
					return ex.unzip(ctx, r)
				}
				return ex.untar(ctx, io.NewSectionReader(r, 0, r.size), suffix != ".tar")
			})
			if err != nil {
				return err
			}
			if err := verifyRemoteDirPath(a.client, ex.root); err != nil {
				return err
			}
			if err := a.client.requireMissing(target); err != nil {
				return err
			}
			return a.runMutation(ctx, target, func() error { return a.client.rename(ex.root, target) })
		})
	})
}

func (ex *archiveExtraction) mkdir(ctx context.Context, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if ex.dirs[name] {
		return nil
	}
	if len(ex.created) > batchEntryLimit {
		return errors.New("解压条目超过上限")
	}
	if err := verifyRemoteDirPath(ex.client, path.Dir(name)); err != nil {
		return err
	}
	req := &sshfx.MkdirPacket{Path: name}
	req.Attrs.SetPermissions(0o700)
	if err := ex.client.status(req); err != nil {
		return err
	}
	ex.created = append(ex.created, name)
	ex.dirs[name] = true
	meta, err := ex.client.lstat(name)
	if err != nil {
		return err
	}
	// Some SFTP servers ignore MKDIR attributes. Restrict the empty
	// directory and recheck permissions before adding any contents.
	if meta.IsDir() && meta.Mode().Perm() != 0o700 {
		if err := ex.client.status(&sshfx.SetStatPacket{Path: name, Attrs: req.Attrs}); err != nil {
			return err
		}
		meta, err = ex.client.lstat(name)
		if err != nil {
			return err
		}
	}
	if !meta.IsDir() || meta.Mode().Perm() != 0o700 {
		return errors.New("服务器未按要求创建私有临时目录")
	}
	return nil
}

func (ex *archiveExtraction) rollback() error {
	for i := len(ex.created) - 1; i >= 0; i-- {
		name := ex.created[i]
		if err := verifyRemoteDirPath(ex.client, path.Dir(name)); err != nil {
			return &StagingCleanupError{Path: ex.root, Cause: err}
		}
		remove := ex.client.remove
		if ex.dirs[name] {
			remove = ex.client.rmdir
		}
		if err := remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return &StagingCleanupError{Path: ex.root, Cause: err}
		}
	}
	return nil
}

func (ex *archiveExtraction) extract(ctx context.Context, name string, info fs.FileInfo, src io.Reader) error {
	if info.Mode().Type() != fs.ModeDir && !info.Mode().IsRegular() {
		return fmt.Errorf("压缩包含链接或特殊文件: %q", name)
	}
	if info.IsDir() {
		name = strings.TrimSuffix(name, "/")
		if name == "." {
			return nil
		}
	}
	name = strings.TrimPrefix(name, "./")
	if err := validateArchivePath(name); err != nil {
		return err
	}
	target := path.Join(ex.root, name)
	parent := path.Dir(name)
	if info.IsDir() {
		parent = name
	}
	if parent != "." {
		current := ex.root
		for part := range strings.SplitSeq(parent, "/") {
			current = path.Join(current, part)
			if err := ex.mkdir(ctx, current); err != nil {
				return err
			}
		}
	}
	if info.IsDir() {
		return nil
	}
	if len(ex.created) > batchEntryLimit || info.Size() < 0 || info.Size() > maxExtractBytes-ex.expanded {
		return errors.New("解压内容超过 10000 项或 8 GiB")
	}
	err := ex.client.writeArchiveFile(ctx, target, ex.meter, func(dst io.Writer) error {
		n, err := io.Copy(dst, io.LimitReader(src, info.Size()+1))
		if err == nil && n != info.Size() {
			return errTransferSizeChanged
		}
		return err
	})
	if err != nil {
		return err
	}
	ex.expanded += info.Size()
	ex.created = append(ex.created, target)
	return nil
}

func (ex *archiveExtraction) unzip(ctx context.Context, source *archiveSource) error {
	// Bound central-directory parsing independently of the compressed payload.
	source.metadataBudget = 8 << 20
	zr, err := zip.NewReader(source, source.size)
	source.metadataBudget = -1
	if err != nil {
		return err
	}
	if len(zr.File) > batchEntryLimit {
		return errors.New("解压条目超过上限")
	}
	for _, file := range zr.File {
		content, err := file.Open()
		if err != nil {
			return err
		}
		err = ex.extract(ctx, file.Name, file.FileInfo(), content)
		if err := errors.Join(err, content.Close()); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (ex *archiveExtraction) untar(ctx context.Context, source io.Reader, compressed bool) error {
	if compressed {
		gz, err := gzip.NewReader(source)
		if err != nil {
			return err
		}
		defer gz.Close()
		source = gz
	}
	tr := tar.NewReader(source)
	for count := 0; ; count++ {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			// Read through the gzip checksum, allowing bounded TAR padding.
			if _, err := io.CopyN(io.Discard, source, 1<<20); !errors.Is(err, io.EOF) {
				return errors.New("压缩包校验失败或尾部数据过多")
			}
			return ctx.Err()
		}
		if err != nil {
			return err
		}
		if count >= batchEntryLimit {
			return errors.New("解压条目超过上限")
		}
		if header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeDir {
			return fmt.Errorf("压缩包含链接或特殊文件: %q", header.Name)
		}
		if err := ex.extract(ctx, header.Name, header.FileInfo(), tr); err != nil {
			return err
		}
	}
}
