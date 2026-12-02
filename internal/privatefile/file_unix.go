//go:build !windows

package privatefile

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func Create(path string, readable bool) (*os.File, error) {
	access := os.O_WRONLY
	if readable {
		access = os.O_RDWR
	}
	return os.OpenFile(path, access|os.O_CREATE|os.O_EXCL, 0o600)
}

func CreateWithReadSharing(path string) (*os.File, error) {
	return Create(path, false)
}

func Publish(staging, destination string, overwrite bool) error {
	if overwrite {
		return os.Rename(staging, destination)
	}
	return os.Link(staging, destination)
}

func OpenRegular(path string) (*os.File, error) {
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
