package sshproxy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/sshcert"
	"ssh-guard/internal/store"

	"golang.org/x/crypto/ssh"
)

type transportDialer func(context.Context, string) (net.Conn, error)

// ErrAuthenticationSetup marks a local credential problem. Retrying the
// network connection cannot fix a missing or invalid authentication method.
var ErrAuthenticationSetup = errors.New("准备认证失败")

func connectSSHRoute(ctx context.Context, cfg BridgeConfig) ([]HostEndpoint, []*ssh.Client, []JumpPoolKey, func(), error) {
	hosts, err := cfg.Store.ResolveRoute(ctx, *cfg.Host)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	return connectSSHHosts(ctx, cfg, hosts, true, false)
}

func connectPTYJumpRoute(ctx context.Context, cfg BridgeConfig, pty PTYJumpConfig) ([]HostEndpoint, []*ssh.Client, []JumpPoolKey, func(), error) {
	hosts, err := cfg.Store.ResolveRoute(ctx, *cfg.Host)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	if len(hosts) < 2 {
		return nil, nil, nil, nil, fmt.Errorf("%s：交互式 PTY 跳板模式至少需要配置一台跳板机", cfg.Host.Name)
	}
	if pty.Template == PTYTemplateJumpServerAsset {
		bastion := hosts[len(hosts)-2]
		if len(cfg.Host.JumpIDs) != 1 || cfg.Host.JumpIDs[0] != bastion.ID || !pty.JumpServer.matches(bastion) {
			return nil, nil, nil, nil, errors.New("JumpServer 已变更，请重新选择资产")
		}
		cfg.Host = &bastion
	}
	return connectSSHHosts(ctx, cfg, hosts[:len(hosts)-1], true, true)
}

func connectSSHHosts(ctx context.Context, cfg BridgeConfig, hosts []store.Host, poolIntermediate, poolLast bool) ([]HostEndpoint, []*ssh.Client, []JumpPoolKey, func(), error) {
	var clients []*ssh.Client
	var endpoints []HostEndpoint
	var poolKeys []JumpPoolKey
	var releases []func()
	releaseAll := func() {
		for i := len(releases) - 1; i >= 0; i-- {
			if releases[i] != nil {
				releases[i]()
			}
		}
	}
	var dial transportDialer
	var err error
	if len(hosts) > 0 && hosts[0].RouteMode == store.RouteProxyCommand {
		first := hosts[0]
		dial = func(dialCtx context.Context, _ string) (net.Conn, error) {
			return dialProxyCommand(dialCtx, first)
		}
	} else {
		dial, err = upstreamTransport(cfg.Host.ProxyKind, cfg.Host.ProxyAddress, cfg.DialConn)
		if err != nil {
			return nil, nil, nil, nil, err
		}
	}
	for i, host := range hosts {
		isJump := i < len(hosts)-1
		shouldPool := (isJump && poolIntermediate) || (!isJump && poolLast)
		var (
			client  *ssh.Client
			release func()
			reused  bool
			poolKey JumpPoolKey
		)
		if shouldPool && cfg.JumpPool != nil && host.ID != 0 {
			poolKey = JumpPoolKey{
				HostID:    host.ID,
				RouteHash: BuildJumpRouteHashWithProxy(hosts[:i+1], cfg.Host.ProxyKind, cfg.Host.ProxyAddress),
			}
			curHost := host
			curDial := dial
			client, release, reused, err = cfg.JumpPool.Acquire(ctx, poolKey, func(dialCtx context.Context) (*ssh.Client, error) {
				return connectSSHEndpoint(dialCtx, cfg, curHost, curDial)
			})
			if err == nil && reused && cfg.OnStatus != nil {
				cfg.OnStatus(fmt.Sprintf("已复用跳板连接 %s (%s)", curHost.Name, hostEndpoint(curHost)))
			}
		} else {
			client, err = connectSSHEndpoint(ctx, cfg, host, dial)
			if err == nil {
				c := client
				release = func() { _ = c.Close() }
			}
		}
		if err != nil {
			releaseAll()
			return nil, nil, nil, nil, err
		}
		clients = append(clients, client)
		endpoints = append(endpoints, hostEndpoint(host))
		poolKeys = append(poolKeys, poolKey)
		releases = append(releases, release)
		hopClient := client
		dial = func(ctx context.Context, addr string) (net.Conn, error) {
			return hopClient.DialContext(ctx, "tcp", addr)
		}
	}
	return endpoints, clients, poolKeys, releaseAll, nil
}

func connectSSHEndpoint(ctx context.Context, cfg BridgeConfig, host store.Host, dial transportDialer) (*ssh.Client, error) {
	endpoint := hostEndpoint(host)
	if !cfg.Vault.IsUnlocked() {
		return nil, crypto.ErrVaultLocked
	}
	if host.AuthType == store.AuthPending {
		return nil, fmt.Errorf("%s (%s)：%w：请在主机设置中配置认证方式", endpoint.Name, endpoint, ErrAuthenticationSetup)
	}
	timeout := sshDialTimeout
	if host.AuthType == store.AuthAgent || (cfg.OnChallenge != nil && (host.KeyboardInteractive || host.AuthType == store.AuthInteractive)) {
		timeout = 2 * time.Minute
	}
	handshakeCtx, stopHandshake := context.WithTimeout(ctx, timeout)
	defer stopHandshake()
	var err error
	var methods []ssh.AuthMethod
	var cleanup func()
	if host.AuthType == store.AuthAgent && cfg.OnHardwareSign != nil {
		method, release := agentAuthenticationWithStatus(handshakeCtx, &host, func(waiting bool) { cfg.OnHardwareSign(host.Name, waiting) })
		methods, cleanup = []ssh.AuthMethod{method}, release
		if host.KeyboardInteractive && cfg.OnChallenge != nil {
			methods = append(methods, interactiveAuthentication(handshakeCtx, &host, cfg.OnChallenge))
		}
	} else {
		methods, cleanup, err = buildAuthMethodsWithEphemeral(handshakeCtx, cfg.Store, cfg.Vault, &host, cfg.OnChallenge, cfg.EphemeralPassword)
	}
	if err != nil {
		return nil, fmt.Errorf("%s (%s)：%w：%w", endpoint.Name, endpoint, ErrAuthenticationSetup, err)
	}
	defer cleanup()
	sshConfig := &ssh.ClientConfig{
		User:            host.Username,
		Auth:            methods,
		HostKeyCallback: newStrictHostKeyCallbackWithEphemeral(cfg.Store, host, cfg.EphemeralTrust),
		Timeout:         sshDialTimeout,
	}
	if targetKey := cfg.verifiedTargetKey; targetKey != nil && host.ID == cfg.Host.ID {
		verify := sshConfig.HostKeyCallback
		sshConfig.HostKeyCallback = func(name string, addr net.Addr, key ssh.PublicKey) error {
			if err := verify(name, addr, key); err != nil {
				return err
			}
			targetKey.Store(ssh.FingerprintSHA256(key))
			return nil
		}
	}
	if cfg.OnStatus != nil {
		cfg.OnStatus(fmt.Sprintf("正在连接 %s@%s ...", host.Username, endpoint))
		if host.AuthType == store.AuthPrivateKey && host.SSHKeyID != 0 {
			if key, err := cfg.Store.GetSSHKey(host.SSHKeyID); err == nil && key.Certificate != "" {
				if cert, _, err := sshcert.Parse(key.Certificate); err == nil {
					cfg.OnStatus("证书 · " + host.Name + " · " + sshcert.Status(cert, time.Now()))
				}
			}
		}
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
