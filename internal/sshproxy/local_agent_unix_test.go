//go:build !windows

package sshproxy

import (
	"net"
	"os"
	"path/filepath"
	"testing"

	"ssh-guard/internal/store"
)

func configureAgentFixture(t *testing.T, host *store.Host) net.Listener {
	t.Helper()
	dir, err := os.MkdirTemp("", "sg-agent-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	t.Setenv("SSH_AUTH_SOCK", path)
	host.AuthType, host.AgentProvider = store.AuthAgent, store.AgentOpenSSH
	return listener
}
