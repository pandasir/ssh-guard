//go:build !windows

package sshproxy

import (
	"errors"
	"os"
	"syscall"

	"ssh-guard/internal/privatefile"

	"golang.org/x/sys/unix"
)

func openLocalRegular(path string) (*os.File, error) {
	return privatefile.OpenRegular(path)
}

func createPrivateLocal(path string) (*os.File, error) {
	return privatefile.Create(path, false)
}

func reopenPrivatePart(name string) (*os.File, error) {
	f, err := os.OpenFile(name, os.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil {
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || stat.Nlink != 1 || int(stat.Uid) != os.Geteuid() {
			err = errors.New("无法确认临时文件的所有者、权限或链接数")
		}
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func openBatchLocal(root *os.Root, name string) (*os.File, error) {
	return root.OpenFile(name, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
}

func createBatchPrivateLocal(root *os.Root, name string) (*os.File, error) {
	return root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
}

func publishLocal(staging, destination string, overwrite bool) error {
	return privatefile.Publish(staging, destination, overwrite)
}
