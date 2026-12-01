package sshproxy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"ssh-guard/internal/store"

	"golang.org/x/crypto/ssh"
)

// HopDiagStep captures per-hop diagnostic telemetry for jump chain verification.
type HopDiagStep struct {
	HopIndex            int
	HostID              int64
	HostName            string
	Endpoint            string
	DNSStatus           string // ok | skipped | error
	TCPStatus           string // ok | error
	HandshakeStatus     string // ok | error
	TOFUStatus          string // trusted | untrusted | mismatch | error
	ForwardStatus       string // ok | denied | skipped | error
	TCPForwardingDenied bool
	Error               string
}

// RouteDiagResult summarizes a full hop-by-hop jump chain diagnostic run.
type RouteDiagResult struct {
	Hops                []HopDiagStep
	TCPForwardingDenied bool
	DeniedHopName       string
	Summary             string
	Err                 error
}

// DiagnoseRoute performs a side-effect-free hop-by-hop diagnostic across the
// resolved route (DNS, TCP/Proxy/ProxyCommand transport, SSH handshake,
// read-only TOFU verification, and direct-tcpip forwarding check).
func DiagnoseRoute(ctx context.Context, cfg BridgeConfig, onUpdate func(RouteDiagResult)) RouteDiagResult {
	var res RouteDiagResult
	if cfg.Host == nil || cfg.Store == nil || cfg.Vault == nil {
		res.Err = errors.New("诊断配置不完整")
		res.Summary = res.Err.Error()
		return res
	}
	hosts, err := cfg.Store.ResolveRoute(ctx, *cfg.Host)
	if err != nil {
		res.Err = err
		res.Summary = fmt.Sprintf("路由解析失败：%v", err)
		return res
	}

	var clients []*ssh.Client
	defer closeSSHRoute(clients)

	var nextConn net.Conn
	defer func() {
		if nextConn != nil {
			_ = nextConn.Close()
		}
	}()

	var firstDial transportDialer
	if len(hosts) > 0 && hosts[0].RouteMode == store.RouteProxyCommand {
		first := hosts[0]
		firstDial = func(dialCtx context.Context, _ string) (net.Conn, error) {
			return dialProxyCommand(dialCtx, first)
		}
	} else {
		firstDial, err = upstreamTransport(cfg.Host.ProxyKind, cfg.Host.ProxyAddress, cfg.DialConn)
		if err != nil {
			res.Err = err
			res.Summary = fmt.Sprintf("上游代理配置无效：%v", err)
			return res
		}
	}

	emit := func() {
		if onUpdate != nil {
			cp := res
			cp.Hops = append([]HopDiagStep(nil), res.Hops...)
			onUpdate(cp)
		}
	}

	for i, host := range hosts {
		if err := ctx.Err(); err != nil {
			res.Err = err
			res.Summary = "诊断已取消"
			emit()
			return res
		}
		ep := hostEndpoint(host)
		step := HopDiagStep{
			HopIndex:      i,
			HostID:        host.ID,
			HostName:      host.Name,
			Endpoint:      ep.String(),
			DNSStatus:     "skipped",
			ForwardStatus: "skipped",
		}

		// 1. DNS check for direct first hop hostnames.
		if i == 0 && host.RouteMode != store.RouteProxyCommand && cfg.Host.ProxyKind == store.ProxyDirect && cfg.DialConn == nil {
			if net.ParseIP(host.Address) == nil {
				dnsCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
				_, dnsErr := net.DefaultResolver.LookupHost(dnsCtx, host.Address)
				cancel()
				if dnsErr != nil {
					step.DNSStatus = "error"
					step.Error = fmt.Sprintf("DNS 解析失败：%v", dnsErr)
					res.Hops = append(res.Hops, step)
					res.Err = dnsErr
					res.Summary = fmt.Sprintf("第 %d 跳 %s DNS 解析失败", i+1, host.Name)
					emit()
					return res
				}
				step.DNSStatus = "ok"
			}
		}

		// 2. Establish transport to this hop.
		var rawConn net.Conn
		if i == 0 {
			dialCtx, cancel := context.WithTimeout(ctx, sshDialTimeout)
			if firstDial != nil {
				rawConn, err = firstDial(dialCtx, ep.String())
			} else {
				rawConn, err = (&net.Dialer{}).DialContext(dialCtx, "tcp", ep.String())
			}
			cancel()
			if err != nil {
				step.TCPStatus = "error"
				step.Error = fmt.Sprintf("传输连通失败：%v", err)
				res.Hops = append(res.Hops, step)
				res.Err = err
				res.Summary = fmt.Sprintf("第 %d 跳 %s 无法连通", i+1, host.Name)
				emit()
				return res
			}
		} else {
			rawConn = nextConn
			nextConn = nil
		}
		step.TCPStatus = "ok"

		// 3. SSH handshake + read-only TOFU verification.
		hsCtx, cancelHS := context.WithTimeout(ctx, sshDialTimeout)
		methods, cleanupAuth, authErr := buildAuthMethods(hsCtx, cfg.Store, cfg.Vault, &host, cfg.OnChallenge)
		if authErr != nil {
			cancelHS()
			_ = rawConn.Close()
			step.HandshakeStatus = "error"
			step.TOFUStatus = "error"
			step.Error = fmt.Sprintf("准备认证失败：%v", authErr)
			res.Hops = append(res.Hops, step)
			res.Err = authErr
			res.Summary = fmt.Sprintf("第 %d 跳 %s 认证配置异常", i+1, host.Name)
			emit()
			return res
		}

		tofuStatus := "trusted"
		strictCB := NewStrictHostKeyCallback(cfg.Store, host)
		sshCfg := &ssh.ClientConfig{
			User: host.Username,
			Auth: methods,
			HostKeyCallback: func(hostname string, remote net.Addr, key ssh.PublicKey) error {
				cbErr := strictCB(hostname, remote, key)
				if cbErr != nil {
					var untrusted *HostKeyUntrustedError
					var mismatch *HostKeyMismatchError
					switch {
					case errors.As(cbErr, &untrusted):
						tofuStatus = "untrusted"
					case errors.As(cbErr, &mismatch):
						tofuStatus = "mismatch"
					default:
						tofuStatus = "error"
					}
				}
				return cbErr
			},
			Timeout: sshDialTimeout,
		}

		client, hsErr := dialSSHContext(hsCtx, cancelHS, ep.String(), sshCfg, func(context.Context, string) (net.Conn, error) {
			return rawConn, nil
		})
		cleanupAuth()
		cancelHS()
		if hsErr != nil {
			step.HandshakeStatus = "error"
			step.TOFUStatus = tofuStatus
			step.Error = fmt.Sprintf("SSH 握手失败：%v", hsErr)
			res.Hops = append(res.Hops, step)
			res.Err = hsErr
			res.Summary = fmt.Sprintf("第 %d 跳 %s SSH 握手/TOFU 未通过", i+1, host.Name)
			emit()
			return res
		}
		clients = append(clients, client)
		step.HandshakeStatus = "ok"
		step.TOFUStatus = "trusted"

		// 4. If there is a subsequent hop, probe direct-tcpip forwarding capability.
		if i < len(hosts)-1 {
			nextEP := hostEndpoint(hosts[i+1]).String()
			fwdCtx, cancelFwd := context.WithTimeout(ctx, sshDialTimeout)
			c, fwdErr := client.DialContext(fwdCtx, "tcp", nextEP)
			cancelFwd()
			if fwdErr != nil {
				if isTCPForwardingDenied(fwdErr) {
					step.ForwardStatus = "denied"
					step.TCPForwardingDenied = true
					step.Error = fmt.Sprintf("跳板机禁用 TCP 转发（%v），建议切换为交互式 PTY 跳板模式", fwdErr)
					res.Hops = append(res.Hops, step)
					res.TCPForwardingDenied = true
					res.DeniedHopName = host.Name
					res.Err = fwdErr
					res.Summary = fmt.Sprintf("第 %d 跳 %s 禁用 direct-tcpip 转发，建议切换至交互式 PTY 跳板模式", i+1, host.Name)
					emit()
					return res
				}
				step.ForwardStatus = "error"
				step.Error = fmt.Sprintf("转发至下一跳 %s 失败：%v", nextEP, fwdErr)
				res.Hops = append(res.Hops, step)
				res.Err = fwdErr
				res.Summary = fmt.Sprintf("第 %d 跳 %s 无法转发至 %s", i+1, host.Name, nextEP)
				emit()
				return res
			}
			step.ForwardStatus = "ok"
			nextConn = c
		}

		res.Hops = append(res.Hops, step)
		emit()
	}

	res.Summary = fmt.Sprintf("链路诊断通过（共 %d 跳）", len(res.Hops))
	emit()
	return res
}

func isTCPForwardingDenied(err error) bool {
	if err == nil {
		return false
	}
	var openErr *ssh.OpenChannelError
	if errors.As(err, &openErr) && openErr.Reason == ssh.Prohibited {
		return true
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "administratively prohibited") || strings.Contains(lower, "prohibited")
}
