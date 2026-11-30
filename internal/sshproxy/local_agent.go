package sshproxy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"runtime"
	"strings"
	"sync"

	"ssh-guard/internal/store"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

func ValidateAgentConfiguration(provider store.AgentProvider, pipe string) error {
	switch provider {
	case store.AgentOpenSSH:
		return nil
	case store.AgentPageant:
		if runtime.GOOS != "windows" {
			return errors.New("Pageant 仅在 Windows 上可用")
		}
		const prefix = "\\\\.\\pipe\\"
		if !strings.HasPrefix(strings.ToLower(pipe), prefix) || len(pipe) <= len(prefix) ||
			strings.ContainsAny(pipe[len(prefix):], "/\\\x00\r\n") {
			return errors.New("请输入 Pageant 提供的本机 IdentityAgent 命名管道")
		}
		return nil
	default:
		return errors.New("请选择本机 SSH Agent")
	}
}

func agentAuthentication(ctx context.Context, host *store.Host) (ssh.AuthMethod, func()) {
	var connection net.Conn
	var stop func() bool
	signers := sync.OnceValues(func() ([]ssh.Signer, error) {
		// The SSH client invokes the public-key callback after checking the
		// server host key. Keep the agent private to this handshake.
		if err := ValidateAgentConfiguration(host.AgentProvider, host.AgentPipe); err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		conn, err := dialLocalAgent(ctx, host.AgentProvider, host.AgentPipe)
		if err != nil {
			return nil, fmt.Errorf("无法连接本机 SSH Agent，请确认其已运行并检查配置：%w", err)
		}
		connection = conn
		stop = context.AfterFunc(ctx, func() { conn.Close() })
		signers, err := agent.NewClient(conn).Signers()
		if err != nil {
			return nil, fmt.Errorf("读取本机 SSH Agent 失败：%w", err)
		}
		if len(signers) == 0 {
			return nil, errors.New("本机 SSH Agent 没有可用身份，请先在 Agent 中加载密钥")
		}
		return signers, nil
	})
	cleanup := func() {
		if stop != nil {
			stop()
		}
		if connection != nil {
			connection.Close()
		}
	}
	return ssh.PublicKeysCallback(signers), cleanup
}
