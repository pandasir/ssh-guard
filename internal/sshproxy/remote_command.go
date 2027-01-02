package sshproxy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/store"
)

// DialTransport opens a verified route without starting a shell or requesting
// agent forwarding. Its lifetime belongs to the background operation, not a tab.
func DialTransport(ctx context.Context, cfg BridgeConfig) (*LiveSession, error) {
	if cfg.Vault == nil || !cfg.Vault.IsUnlocked() {
		return nil, crypto.ErrVaultLocked
	}
	if cfg.Host == nil || cfg.Store == nil || cfg.Host.ID == 0 || cfg.Host.RoutePending || cfg.Host.IsJumpServer || cfg.Host.RouteMode == store.RoutePTYJump {
		return nil, errors.New("此主机无法独立建立 SSH 通道")
	}
	cfg.verifiedTargetKey = new(atomic.Value)
	route, clients, keys, release, err := connectSSHRoute(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if ctx.Err() != nil || !cfg.Vault.IsUnlocked() {
		release()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return nil, crypto.ErrVaultLocked
	}
	client := clients[len(clients)-1]
	s := &LiveSession{
		sessionID: randomSessionID(), host: cfg.Host, store: cfg.Store, clientIP: cfg.ClientIP,
		client: client, routeClients: clients, routeHosts: route, routePoolKeys: keys,
		releaseRoute: release, jumpPool: cfg.JumpPool, done: make(chan struct{}), transportDone: make(chan struct{}),
	}
	s.serverFingerprint, _ = cfg.verifiedTargetKey.Load().(string)
	s.diagnosticTransport = cfg.diagnosticRoute != nil
	if err := cfg.auditTransport(ctx, *cfg.Host, "CONNECT", "INFO", "建立后台 SSH 连接 (session="+s.sessionID+")"); err != nil {
		release()
		return nil, err
	}
	s.startKeepAlive(time.Duration(cfg.Host.KeepAliveSeconds)*time.Second, cfg.OnStatus)
	go func() { _ = client.Wait(); _ = s.Close() }()
	return s, nil
}

// Drain both streams even when the result is truncated, otherwise a verbose
// command can fill the SSH window and never deliver its exit status.
type commandOutput struct {
	mu        sync.Mutex
	data      bytes.Buffer
	truncated bool
}

func (w *commandOutput) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	remaining := (64 << 10) - w.data.Len()
	if len(p) > remaining {
		w.truncated = true
	}
	w.data.Write(p[:min(len(p), remaining)])
	return len(p), nil
}

type CommandResult struct {
	Output    string
	Truncated bool
	Err       error
}

// runCommand uses a separate SSH exec channel. It must never send a script
// into the input stream of an interactive shell, editor or password prompt.
func (s *LiveSession) runCommand(ctx context.Context, command string) CommandResult {
	result, _ := s.runCheckedCommand(ctx, command, nil, nil)
	return result
}

// runCheckedCommand gates submission after the asynchronous channel open.
// A peer can delay that open beyond cancellation or the approval deadline.
// The second result reports whether the exec request could have reached it.
func (s *LiveSession) runCheckedCommand(ctx context.Context, command string, approval context.Context, beforeExec func() error) (CommandResult, bool) {
	if s.ptyJumpMode || s.client == nil {
		return CommandResult{Err: errors.New("目标不支持 SSH 执行通道")}, false
	}
	if err := ctx.Err(); err != nil {
		return CommandResult{Err: err}, false
	}
	// OpenChannel cannot be cancelled independently from the shared client.
	// Keep at most one outstanding request if a peer stops responding.
	if !s.execBusy.CompareAndSwap(false, true) {
		return CommandResult{Err: errors.New("上一条 SSH 命令仍在处理中")}, false
	}
	const pending, submitting, cancelled = 0, 1, 2
	var state atomic.Uint32
	run := func() CommandResult {
		channel, err := s.client.NewSession()
		if err != nil {
			return CommandResult{Err: err}
		}
		defer channel.Close()
		stop := context.AfterFunc(ctx, func() { _ = channel.Close() })
		defer stop()
		if ctx.Err() != nil || state.Load() != pending {
			return CommandResult{Err: context.Canceled}
		}
		var output commandOutput
		channel.Stdout = &output
		channel.Stderr = &output
		if beforeExec != nil {
			if err := beforeExec(); err != nil {
				return CommandResult{Err: err}
			}
		}
		if ctx.Err() != nil || approval != nil && approval.Err() != nil || !state.CompareAndSwap(pending, submitting) {
			return CommandResult{Err: context.Canceled}
		}
		err = channel.Run(command)
		return CommandResult{Output: strings.ToValidUTF8(output.data.String(), "�"), Truncated: output.truncated, Err: err}
	}
	result := make(chan CommandResult, 1)
	go func() {
		r := run()
		s.execBusy.Store(false)
		result <- r
	}()
	var approvalDone <-chan struct{}
	if approval != nil {
		approvalDone = approval.Done()
	}
	for {
		select {
		case r := <-result:
			return r, state.Load() == submitting
		case <-approvalDone:
			if state.CompareAndSwap(pending, cancelled) {
				return CommandResult{Err: approval.Err()}, false
			}
			// Expiration limits submission, not an already running check.
			approvalDone = nil
		case <-ctx.Done():
			return CommandResult{Err: ctx.Err()}, !state.CompareAndSwap(pending, cancelled)
		case <-s.transportDone:
			return CommandResult{Err: io.ErrClosedPipe}, !state.CompareAndSwap(pending, cancelled)
		}
	}
}

func ValidTmuxName(name string) bool {
	if name == "" || len(name) > 128 || strings.HasPrefix(name, "-") {
		return false
	}
	for _, r := range name {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '-' {
			return false
		}
	}
	return true
}

type TmuxSession struct {
	Name     string
	Windows  int
	Attached int
}

func (s *LiveSession) ListTmuxSessions(ctx context.Context) ([]TmuxSession, error) {
	// No tmux server yet is a normal empty list. Distinguish a missing binary.
	result := s.runCommand(ctx, "command -v tmux >/dev/null || exit 127; tmux list-sessions -F '#{session_name} #{session_windows} #{session_attached}' 2>/dev/null || :")
	if result.Err != nil {
		return nil, result.Err
	}
	var sessions []TmuxSession
	for line := range strings.SplitSeq(result.Output, "\n") {
		var item TmuxSession
		if n, err := fmt.Sscanf(line, "%s %d %d", &item.Name, &item.Windows, &item.Attached); err == nil && n == 3 && ValidTmuxName(item.Name) {
			sessions = append(sessions, item)
		}
	}
	return sessions, nil
}
