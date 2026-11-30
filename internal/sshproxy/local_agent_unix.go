//go:build !windows

package sshproxy

import (
	"context"
	"errors"
	"net"
	"os"

	"ssh-guard/internal/store"
)

func dialLocalAgent(ctx context.Context, _ store.AgentProvider, _ string) (net.Conn, error) {
	socket := os.Getenv("SSH_AUTH_SOCK")
	if socket == "" {
		return nil, errors.New("SSH_AUTH_SOCK 未设置")
	}
	return (&net.Dialer{}).DialContext(ctx, "unix", socket)
}
