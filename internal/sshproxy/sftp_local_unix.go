//go:build !windows

package sshproxy

import (
	"os"

	"ssh-guard/internal/privatefile"

	"golang.org/x/sys/unix"
)

func openLocalRegular(path string) (*os.File, error) {
	return privatefile.OpenRegular(path)
}

func createPrivateLocal(path string) (*os.File, error) {
	return privatefile.Create(path, false)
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
