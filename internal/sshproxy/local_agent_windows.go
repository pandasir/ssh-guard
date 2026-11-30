package sshproxy

import (
	"context"
	"net"

	"ssh-guard/internal/store"

	"github.com/Microsoft/go-winio"
)

const openSSHAgentPipe = "\\\\.\\pipe\\openssh-ssh-agent"

func dialLocalAgent(ctx context.Context, provider store.AgentProvider, pipe string) (net.Conn, error) {
	if provider == store.AgentOpenSSH {
		pipe = openSSHAgentPipe
	}
	// Both Windows OpenSSH and modern Pageant speak the SSH agent protocol on
	// local named pipes. DialPipeContext opens the pipe with anonymous SQOS.
	return winio.DialPipeContext(ctx, pipe)
}
