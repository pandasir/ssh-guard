package sshproxy

import (
	"context"
	"errors"
	"fmt"
	"io"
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
	return agentAuthenticationWithStatus(ctx, host, nil)
}

func agentAuthenticationWithStatus(ctx context.Context, host *store.Host, status func(bool)) (ssh.AuthMethod, func()) {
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
		for i, signer := range signers {
			signers[i] = wrapHardwareSigner(signer, status)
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

// Preserve the optional algorithm interfaces exposed by the underlying agent.
type hardwareSigner struct {
	ssh.Signer
	status func(bool)
}

func (s hardwareSigner) Sign(r io.Reader, data []byte) (*ssh.Signature, error) {
	s.status(true)
	defer s.status(false)
	return s.Signer.Sign(r, data)
}

type hardwareAlgorithmSigner struct {
	hardwareSigner
	algorithm ssh.AlgorithmSigner
}

func (s hardwareAlgorithmSigner) SignWithAlgorithm(r io.Reader, data []byte, alg string) (*ssh.Signature, error) {
	s.status(true)
	defer s.status(false)
	return s.algorithm.SignWithAlgorithm(r, data, alg)
}

type hardwareMultiSigner struct {
	hardwareAlgorithmSigner
	multi ssh.MultiAlgorithmSigner
}

func (s hardwareMultiSigner) Algorithms() []string { return s.multi.Algorithms() }
func wrapHardwareSigner(s ssh.Signer, status func(bool)) ssh.Signer {
	if status == nil {
		return s
	}
	switch s.PublicKey().Type() {
	case ssh.KeyAlgoSKECDSA256, ssh.KeyAlgoSKED25519, ssh.CertAlgoSKECDSA256v01, ssh.CertAlgoSKED25519v01:
	default:
		return s
	}
	base := hardwareSigner{s, status}
	algorithm, ok := s.(ssh.AlgorithmSigner)
	if !ok {
		return base
	}
	wrapped := hardwareAlgorithmSigner{base, algorithm}
	if multi, ok := s.(ssh.MultiAlgorithmSigner); ok {
		return hardwareMultiSigner{wrapped, multi}
	}
	return wrapped
}

// attachAgentForwarding registers local SSH agent forwarding on an already
// TOFU/MITM-verified SSH client and session. Callers MUST invoke this only when
// host.ForwardAgent is explicitly enabled and after host key verification succeeds.
func attachAgentForwarding(ctx context.Context, client *ssh.Client, session *ssh.Session, host *store.Host) (func(), error) {
	provider := host.AgentProvider
	if provider == "" {
		provider = store.AgentOpenSSH
	}
	if err := ValidateAgentConfiguration(provider, host.AgentPipe); err != nil {
		return nil, err
	}
	conn, err := dialLocalAgent(ctx, provider, host.AgentPipe)
	if err != nil {
		return nil, fmt.Errorf("启用 Agent Forwarding 失败（无法连接本机 SSH Agent）：%w", err)
	}
	if err := agent.ForwardToAgent(client, agent.NewClient(conn)); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("注册 Agent Forwarding 通道失败：%w", err)
	}
	if err := agent.RequestAgentForwarding(session); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("远端拒绝 Agent Forwarding 请求：%w", err)
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			_ = conn.Close()
		})
	}, nil
}
