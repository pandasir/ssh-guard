package sshproxy

import (
	"context"
	"errors"
	"net"
	"strconv"

	"ssh-guard/internal/store"

	"golang.org/x/crypto/ssh"
)

type AuthChallenge struct {
	HostID      int64
	HostName    string
	Endpoint    string
	User        string
	Instruction string
	Questions   []string
	Echo        []bool
}

type ChallengeHandler func(context.Context, AuthChallenge) ([]string, error)

func interactiveAuthentication(ctx context.Context, host *store.Host, prompt ChallengeHandler) ssh.AuthMethod {
	return ssh.KeyboardInteractive(func(user, instruction string, questions []string, echo []bool) ([]string, error) {
		if len(questions) != len(echo) || len(questions) > 64 {
			return nil, errors.New("服务端发送了无效的 SSH 认证提示")
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		answers, err := prompt(ctx, AuthChallenge{
			HostID: host.ID, HostName: host.Name, Endpoint: net.JoinHostPort(host.Address, strconv.Itoa(host.Port)),
			User: user, Instruction: instruction, Questions: questions, Echo: echo,
		})
		if err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(answers) != len(questions) {
			return nil, errors.New("认证应答数量与提示不符")
		}
		return answers, nil
	})
}

// The SSH transport reads in the background while a challenge is displayed.
// Wake the prompt when that reader detects a broken connection.
type handshakeConn struct {
	net.Conn
	onReadError context.CancelFunc
}

func (c handshakeConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if err != nil {
		c.onReadError()
	}
	return n, err
}
