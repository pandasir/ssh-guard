package sshproxy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/store"

	"golang.org/x/crypto/ssh"
)

type transportDialer func(context.Context, string) (net.Conn, error)

func connectSSHRoute(ctx context.Context, cfg BridgeConfig) ([]HostEndpoint, []*ssh.Client, error) {
	hosts, err := cfg.Store.ResolveRoute(ctx, *cfg.Host)
	if err != nil {
		return nil, nil, err
	}
	var clients []*ssh.Client
	var endpoints []HostEndpoint
	dial, err := upstreamTransport(cfg.Host.ProxyKind, cfg.Host.ProxyAddress, cfg.DialConn)
	if err != nil {
		return nil, nil, err
	}
	for _, host := range hosts {
		client, err := connectSSHEndpoint(ctx, cfg, host, dial)
		if err != nil {
			closeSSHRoute(clients)
			return nil, nil, err
		}
		clients = append(clients, client)
		endpoints = append(endpoints, hostEndpoint(host))
		dial = func(ctx context.Context, addr string) (net.Conn, error) {
			return client.DialContext(ctx, "tcp", addr)
		}
	}
	return endpoints, clients, nil
}

func connectSSHEndpoint(ctx context.Context, cfg BridgeConfig, host store.Host, dial transportDialer) (*ssh.Client, error) {
	endpoint := hostEndpoint(host)
	if !cfg.Vault.IsUnlocked() {
		return nil, crypto.ErrVaultLocked
	}
	if host.AuthType == store.AuthPending {
		return nil, fmt.Errorf("%s (%s)：请在主机设置中配置认证方式", endpoint.Name, endpoint)
	}
	timeout := sshDialTimeout
	if cfg.OnChallenge != nil && (host.KeyboardInteractive || host.AuthType == store.AuthInteractive) {
		timeout = 2 * time.Minute
	}
	handshakeCtx, stopHandshake := context.WithTimeout(ctx, timeout)
	defer stopHandshake()
	methods, cleanup, err := buildAuthMethods(handshakeCtx, cfg.Store, cfg.Vault, &host, cfg.OnChallenge)
	if err != nil {
		return nil, fmt.Errorf("%s (%s)：准备认证失败：%w", endpoint.Name, endpoint, err)
	}
	defer cleanup()
	sshConfig := &ssh.ClientConfig{
		User:            host.Username,
		Auth:            methods,
		HostKeyCallback: NewStrictHostKeyCallback(cfg.Store, host),
		Timeout:         sshDialTimeout,
	}
	if cfg.OnStatus != nil {
		cfg.OnStatus(fmt.Sprintf("正在连接 %s@%s ...", host.Username, endpoint))
	}
	client, err := dialSSHContext(handshakeCtx, stopHandshake, endpoint.String(), sshConfig, dial)
	if err != nil {
		var mismatch *HostKeyMismatchError
		if errors.As(err, &mismatch) {
			cfg.Store.AddAuditLog(host.ID, host.Name, "MITM_ALERT", "CRITICAL", cfg.ClientIP,
				fmt.Sprintf("主机指纹变更！预期: %s，实际: %s", mismatch.ExpectedFP, mismatch.ActualFP))
		}
		return nil, fmt.Errorf("%s (%s)：SSH 握手失败：%w", endpoint.Name, endpoint, err)
	}
	return client, nil
}

func closeSSHRoute(clients []*ssh.Client) {
	for i := len(clients) - 1; i >= 0; i-- {
		_ = clients[i].Close()
	}
}
