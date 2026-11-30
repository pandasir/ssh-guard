package sshproxy

import (
	"crypto/rand"
	"net"
	"testing"

	"ssh-guard/internal/store"

	"github.com/Microsoft/go-winio"
)

func configureAgentFixture(t *testing.T, host *store.Host) net.Listener {
	t.Helper()
	pipe := "\\\\.\\pipe\\ssh-guard-fixture-" + rand.Text()
	listener, err := winio.ListenPipe(pipe, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	host.AuthType, host.AgentProvider, host.AgentPipe = store.AuthAgent, store.AgentPageant, pipe
	return listener
}
