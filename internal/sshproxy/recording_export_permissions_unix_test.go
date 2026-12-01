//go:build !windows

package sshproxy

import (
	"os"
	"testing"
)

func assertRecordingExportPrivate(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("export permissions = %04o, want 0600", info.Mode().Perm())
	}
}
