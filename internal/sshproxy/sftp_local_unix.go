//go:build !windows

package sshproxy

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func openLocalRegular(path string) (*os.File, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("本地源不是普通文件")
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		_ = f.Close()
		return nil, errors.New("无法确认本地源文件类型，或文件已更改")
	}
	return f, nil
}

func createPrivateLocal(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
}

func publishLocal(staging, destination string, overwrite bool) error {
	if overwrite {
		return os.Rename(staging, destination)
	}
	return os.Link(staging, destination)
}
