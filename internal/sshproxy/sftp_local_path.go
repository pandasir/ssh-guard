package sshproxy

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// A batch always uses a pinned local directory. Single-file operations retain
// their existing path-based behavior.
type localSFTPPath struct {
	root     *os.Root
	name     string
	expected fs.FileInfo
}

func (p localSFTPPath) display(name string) string {
	if p.root != nil {
		return filepath.Join(p.root.Name(), name)
	}
	return name
}

func (p localSFTPPath) lstat(name string) (fs.FileInfo, error) {
	if p.root != nil {
		return p.root.Lstat(name)
	}
	return os.Lstat(name)
}

func (p localSFTPPath) openRegular() (*os.File, error) {
	if p.root == nil {
		return openLocalRegular(p.name)
	}
	info, err := p.root.Lstat(p.name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("本地源不是普通文件")
	}
	if p.expected != nil && (!os.SameFile(info, p.expected) || !sameRemoteEntry(p.expected, info)) {
		return nil, errors.New("本地源已变化，请重新选择")
	}
	file, err := openBatchLocal(p.root, p.name)
	if err != nil {
		return nil, err
	}
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(opened, info) {
		file.Close()
		return nil, errors.New("本地源文件已变化")
	}
	return file, nil
}

func (p localSFTPPath) createPrivate(name string) (*os.File, error) {
	if p.root != nil {
		return createBatchPrivateLocal(p.root, name)
	}
	return createPrivateLocal(name)
}

func (p localSFTPPath) remove(name string) error {
	if p.root != nil {
		return p.root.Remove(name)
	}
	return os.Remove(name)
}

func (p localSFTPPath) publish(staging string, overwrite bool) error {
	if p.root == nil {
		return publishLocal(staging, p.name, overwrite)
	}
	if overwrite {
		return p.root.Rename(staging, p.name)
	}
	return p.root.Link(staging, p.name)
}
