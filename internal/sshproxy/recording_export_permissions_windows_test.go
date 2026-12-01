//go:build windows

package sshproxy

import (
	"os"
	"testing"

	"golang.org/x/sys/windows"
	"ssh-guard/internal/privatefile"
)

func assertRecordingExportPrivate(t *testing.T, path string) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	if err := privatefile.VerifyDACL(windows.Handle(f.Fd()), user.User.Sid); err != nil {
		t.Fatalf("export DACL is not private: %v", err)
	}
}
