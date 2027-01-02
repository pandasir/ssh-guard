package sshproxy

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/sshcert"
	"ssh-guard/internal/store"

	"golang.org/x/crypto/ssh"
)

const (
	defaultCols           = 120
	defaultRows           = 32
	sshDialTimeout        = 12 * time.Second
	streamMaxBuffered     = 64 * 1024
	streamShrinkThreshold = 16 * 1024
)

// memStream is a bounded, concurrency-safe byte stream that allows multiple
// writers (stdout, stderr, inline guard warnings) and preserves unread tail
// bytes before returning io.EOF after Close.
type memStream struct {
	mu      sync.Mutex
	cond    *sync.Cond
	buf     bytes.Buffer
	closed  bool
	written uint64
	markers []commandMarker
}

func newMemStream() *memStream {
	s := &memStream{}
	s.cond = sync.NewCond(&s.mu)
	return s
}

func (s *memStream) Write(p []byte) (int, error) {
	return s.writeMarked(p, nil)
}

func (s *memStream) writeMarked(p []byte, markers []commandMarker) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for s.buf.Len() >= streamMaxBuffered && !s.closed {
		s.cond.Wait()
	}
	if s.closed {
		return 0, io.ErrClosedPipe
	}
	n, err := s.buf.Write(p)
	for _, mark := range markers {
		mark.offset += s.written
		if len(s.markers) == 2*commandRecordLimit {
			s.markers = s.markers[1:]
		}
		s.markers = append(s.markers, mark)
	}
	s.written += uint64(n)
	s.cond.Broadcast()
	return n, err
}

func (s *memStream) Read(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for s.buf.Len() == 0 && !s.closed {
		s.cond.Wait()
	}
	if s.buf.Len() == 0 && s.closed {
		return 0, io.EOF
	}
	n, err := s.buf.Read(p)
	if s.buf.Len() == 0 && s.buf.Cap() > streamShrinkThreshold {
		s.buf = bytes.Buffer{}
	}
	s.cond.Broadcast()
	return n, err
}

func (s *memStream) Close() error {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		if s.buf.Len() == 0 && s.buf.Cap() > streamShrinkThreshold {
			s.buf = bytes.Buffer{}
		}
		s.cond.Broadcast()
	}
	s.mu.Unlock()
	return nil
}

// BridgeConfig configures an in-process SSH PTY session opened by DialSession.
type BridgeConfig struct {
	Store         *store.Store
	Vault         *crypto.Vault
	Host          *store.Host
	ClientIP      string
	RecordingsDir string
	InitialCols   int
	InitialRows   int
	TmuxSession   string // Optional persistent session on the SSH target.

	// Optional callbacks consumed by native UI adapters.
	OnStatus            func(msg string)
	OnHardwareSign      func(host string, waiting bool)
	OnGuardBlock        func(ruleName, cmd string)
	OnChallenge         ChallengeHandler
	OnRecordingFinished func()
	OnGuardConfirm      func(GuardConfirmation)
	OnWorkingDirectory  func()
	OnCommandDone       func(CommandCompletion)
	OnHistoryChange     func(error)
	HistoryDisabled     bool
	verifiedTargetKey   *atomic.Value
	diagnosticRoute     []store.Host

	// The UI returns a zero-based index into the current JumpServer account list.
	OnChooseJumpServerAccount func(context.Context, []string) (int, error)

	// Optional in-memory jump host connection pool for 2FA jump reuse.
	JumpPool *JumpPool

	// Optional ephemeral ad-hoc quick-jump credentials (only for unsaved host.ID == 0).
	// EphemeralPassword is zeroized immediately after handshake completion.
	EphemeralPassword []byte
	EphemeralTrust    *store.KnownHost

	// Optional custom dialer (used by tests to run full SSH over net.Pipe without TCP sockets).
	DialConn func(ctx context.Context, addr string) (net.Conn, error)
}

// LiveSession represents an established, in-process SSH PTY session.
// It implements io.ReadWriteCloser and Resize(cols, rows int) error so the
// native terminal plugin can consume it directly.
type LiveSession struct {
	sessionID string
	serverFingerprint string
	host      *store.Host
	clientIP  string
	store     *store.Store

	client       *ssh.Client
	routeClients  []*ssh.Client
	routeHosts    []HostEndpoint
	routePoolKeys []JumpPoolKey
	releaseRoute  func()
	cleanupAgent func()
	jumpPool     *JumpPool
	session      *ssh.Session
	stdin        io.WriteCloser

	writeMu             sync.Mutex
	guard               *CommandGuard
	onGuardBlock        func(ruleName, cmd string)
	onStatus            func(string)
	onRecordingFinished func()
	onGuardConfirm      func(GuardConfirmation)
	guardPending        *guardConfirmationPending
	guardConfirmSeq     uint64
	snippetPolicyErr    error
	prompt              snippetPrompt
	snippet             *snippetInput
	commandDraft        atomic.Pointer[snippetInput]
	history             *shellHistory

	recorder           *CastRecorder
	recordingActive    atomic.Bool
	guardActive        atomic.Bool
	ptyJumpMode        bool
	ptyManualTakeover  atomic.Bool
	ptyTargetReady     atomic.Bool
	ptyTapMu           sync.Mutex
	ptyTap             chan []byte
	ptyAutoCancel      context.CancelFunc
	jumpMenu           *jumpServerScreen
	out                *memStream
	onWorkingDirectory func()
	workingDirectory   atomic.Pointer[WorkingDirectoryHint]
	onCommandDone      func(CommandCompletion)
	cmdTracker         oscCommandTracker
	monitorRead        atomic.Pointer[monitorRead]
	execBusy           atomic.Bool

	done             chan struct{}
	closeOnce        sync.Once
	transportOnce    sync.Once
	transportDone    chan struct{}
	cleanExit        atomic.Bool
	transportDropped atomic.Bool
	diagnosticTransport bool
	keepAliveOnce     sync.Once
	keepAliveMu       sync.Mutex
	keepAliveCleanups []func()
	sftpMu        sync.Mutex
	sftpActive    *sftpOperation
	sftpClosing   bool
	forwardMu     sync.Mutex
	forwardClosed bool
	forwards      map[int64]*activeForward
}

// DialSession decrypts host credentials just-in-time for the SSH handshake,
// immediately zeroizes plaintext buffers after dial, enforces strict TOFU/MITM
// host key verification, opens the PTY shell, and starts recording and auditing.
func DialSession(ctx context.Context, cfg BridgeConfig) (*LiveSession, error) {
	if cfg.Host == nil {
		return nil, errors.New("host configuration is nil")
	}
	if cfg.Vault == nil || !cfg.Vault.IsUnlocked() {
		return nil, crypto.ErrVaultLocked
	}
	if cfg.Store == nil {
		return nil, errors.New("store is nil")
	}
	if cfg.Host.AuthType == store.AuthPending {
		return nil, errors.New("请在主机设置中配置认证方式")
	}
	if cfg.Host.KeepAliveSeconds < 0 || cfg.Host.KeepAliveSeconds > 3600 {
		return nil, errors.New("SSH 心跳间隔必须介于 0 和 3600 秒之间")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	policy, policyErr := loadGuardPolicy(ctx, cfg.Store, cfg.Vault, cfg.Host.ID)
	if policyErr != nil && cfg.Host.GuardEnabled {
		return nil, fmt.Errorf("加载命令守卫规则失败: %w", policyErr)
	}

	cols := cfg.InitialCols
	rows := cfg.InitialRows
	if cols <= 0 {
		cols = defaultCols
	}
	if rows <= 0 {
		rows = defaultRows
	}

	isPTYJump := cfg.Host.RouteMode == store.RoutePTYJump
	if cfg.TmuxSession != "" && (isPTYJump || !ValidTmuxName(cfg.TmuxSession)) {
		return nil, errors.New("无效的 tmux 会话名称或连接类型")
	}
	var ptyCfg PTYJumpConfig
	if isPTYJump {
		var err error
		ptyCfg, err = ParsePTYJumpConfig(cfg.Host.PTYJumpConfig)
		if err != nil {
			return nil, err
		}
	}

	targetAddr := hostEndpoint(*cfg.Host).String()
	var (
		route        []HostEndpoint
		clients      []*ssh.Client
		poolKeys     []JumpPoolKey
		releaseRoute func()
		err          error
	)
	if isPTYJump {
		route, clients, poolKeys, releaseRoute, err = connectPTYJumpRoute(ctx, cfg, ptyCfg)
	} else {
		cfg.verifiedTargetKey = new(atomic.Value)
		route, clients, poolKeys, releaseRoute, err = connectSSHRoute(ctx, cfg)
	}
	if err != nil {
		return nil, err
	}
	client := clients[len(clients)-1]
	ptyCols, ptyRows := cols, rows
	if ptyCfg.Template == PTYTemplateJumpServerAsset {
		ptyCols, ptyRows = jumpMenuColumns, jumpMenuRows
	}
	shell, err := openPTYShell(ctx, client, cfg.Host, ptyCols, ptyRows, cfg.TmuxSession)
	if err != nil {
		releaseRoute()
		return nil, err
	}

	// 4. Start asciinema (.cast) recording & audit log.
	sessionID := randomSessionID()
	var recorder *CastRecorder
	if cfg.RecordingsDir != "" {
		key := make([]byte, 32)
		_, recErr := rand.Read(key)
		var rec *CastRecorder
		if recErr == nil {
			rec, recErr = NewEncryptedCastRecorder(cfg.RecordingsDir, sessionID, fmt.Sprintf("%s (%s)", cfg.Host.Name, targetAddr), cols, rows, key)
		}
		if recErr == nil {
			recErr = cfg.Store.CreateEncryptedRecording(ctx, cfg.Vault, &store.Recording{
				ID:        sessionID,
				HostID:    cfg.Host.ID,
				HostName:  cfg.Host.Name,
				ClientIP:  cfg.ClientIP,
				FilePath:  filepath.Clean(rec.FilePath()),
				StartedAt: time.Now(),
				SourceTag: recordingSourceTag(key, sessionID, route, *cfg.Host),
			}, key)
			if recErr == nil {
				recorder = rec
			} else {
				rec.abort()
			}
		}
		crypto.Zeroize(key)
		if recErr != nil && cfg.OnStatus != nil {
			cfg.OnStatus(fmt.Sprintf("录像启动失败: %v", recErr))
		}
	}
	cfg.Store.AddAuditLog(cfg.Host.ID, cfg.Host.Name, "CONNECT", "INFO", cfg.ClientIP, fmt.Sprintf("建立 SSH 会话 (session=%s)", sessionID))
	if cfg.Host.ForwardAgent {
		cfg.Store.AddAuditLog(cfg.Host.ID, cfg.Host.Name, "AGENT_FWD", "WARN", cfg.ClientIP, fmt.Sprintf("已启用显式 SSH Agent Forwarding (session=%s)", sessionID))
	}

	ls := &LiveSession{
		sessionID:           sessionID,
		host:                cfg.Host,
		clientIP:            cfg.ClientIP,
		store:               cfg.Store,
		client:              client,
		routeClients:        clients,
		routeHosts:          route,
		routePoolKeys:       poolKeys,
		releaseRoute:        releaseRoute,
		cleanupAgent:        shell.cleanupAgent,
		jumpPool:            cfg.JumpPool,
		session:             shell.session,
		stdin:               shell.stdin,
		guard:               NewCommandGuard(cfg.Host.GuardEnabled),
		history:             newShellHistory(cfg),
		snippetPolicyErr:    policyErr,
		onGuardBlock:        cfg.OnGuardBlock,
		onStatus:            cfg.OnStatus,
		onRecordingFinished: cfg.OnRecordingFinished,
		onGuardConfirm:      cfg.OnGuardConfirm,
		onWorkingDirectory:  cfg.OnWorkingDirectory,
		onCommandDone:       cfg.OnCommandDone,
		recorder:            recorder,
		ptyJumpMode:         isPTYJump,
		out:                 newMemStream(),
		done:                make(chan struct{}),
		transportDone:       make(chan struct{}),
	}
	var tap chan []byte
	if !isPTYJump {
		ls.serverFingerprint, _ = cfg.verifiedTargetKey.Load().(string)
		ls.recordingActive.Store(true)
		ls.guardActive.Store(true)
	} else {
		tap = make(chan []byte, 64)
		if ptyCfg.Template == PTYTemplateJumpServerAsset {
			ls.jumpMenu = &jumpServerScreen{tap: tap, out: ls.out, viewport: ptyWindowChangePayload(cols, rows, 0, 0)}
		} else {
			ls.ptyTap = tap
		}
	}
	ls.guard.policy = policy

	// 5. Pump both stdout and stderr into the unified output stream + recorder.
	var pumpWG sync.WaitGroup
	pumpOutput := func(r io.Reader, stream castStream) {
		defer pumpWG.Done()
		if stream == castStdout && ls.jumpMenu != nil {
			defer ls.jumpMenu.reveal()
		}
		buf := make([]byte, 4096)
		var osc terminalOSC
		var markers []commandMarker
		for {
			n, rerr := r.Read(buf)
			if n > 0 {
				slice := buf[:n]
				markers = markers[:0]
				// The tap can complete PTY login and enable recording. Decide
				// whether this chunk is eligible before delivering it to the tap.
				record := ls.recordingLive()
				if stream == castStdout {
					if ls.jumpMenu != nil && ls.jumpMenu.capture(slice) {
						if rerr != nil {
							return
						}
						continue
					}
					observe := ls.guardActive.Load()
					ls.feedPTYTappedOutput(slice)
					if observe {
						// tmux owns the outer alternate screen for its entire lifetime,
						// including ordinary shell prompts. Keep command checks active there.
						if cfg.TmuxSession == "" {
							ls.guard.ObserveOutput(slice)
						}
						osc.feed(slice, func(payload []byte) {
							if mark := ls.observeCommandMarker(payload); mark.id != 0 {
								mark.offset = uint64(osc.offset)
								markers = append(markers, mark)
							}
						})
						if ls.history != nil {
							ls.guard.mu.Lock()
							alt := ls.guard.altScreen
							ls.guard.mu.Unlock()
							ls.history.observeOutput(slice, alt)
						}
					} else {
						osc = terminalOSC{}
					}
				}
				if record {
					ls.recorder.recordOutput(stream, slice)
				}
				if _, werr := ls.out.writeMarked(slice, markers); werr != nil {
					return
				}
			}
			if rerr != nil {
				return
			}
		}
	}
	pumpWG.Add(2)
	go pumpOutput(shell.stdout, castStdout)
	go pumpOutput(shell.stderr, castStderr)

	if isPTYJump {
		autoCtx, autoCancel := context.WithCancel(context.Background())
		ls.ptyAutoCancel = autoCancel
		go func() {
			defer autoCancel()
			if cfg.OnStatus != nil {
				cfg.OnStatus("正在执行 PTY 堡垒机自动登录（已暂停录像以保护凭据）...")
			}
			writeLogin := func(data []byte) (int, error) {
				ls.writeMu.Lock()
				defer ls.writeMu.Unlock()
				if err := autoCtx.Err(); err != nil {
					return 0, err
				}
				if ls.jumpMenu != nil {
					if err := ls.jumpMenu.advance(); err != nil {
						return 0, err
					}
				}
				return ls.stdin.Write(data)
			}
			autoErr := runPTYJumpAutoLogin(autoCtx, ptyCfg, cfg.Host, cfg.Vault, writeLogin, tap, nil, cfg.OnChooseJumpServerAccount)
			if ls.jumpMenu != nil {
				ls.jumpMenu.reveal()
				ls.restoreJumpServerViewport()
			}
			ls.detachPTYTappedOutput()
			if autoCtx.Err() != nil && !ls.ptyManualTakeover.Load() {
				return
			}
			if autoErr == nil && ptyCfg.TargetPromptRegex != "" && !ls.ptyManualTakeover.Load() {
				ls.ptyTargetReady.Store(true)
			}
			ls.guardActive.Store(true)
			ls.recordingActive.Store(true)
			if ls.ptyManualTakeover.Load() {
				if cfg.OnStatus != nil {
					cfg.OnStatus("已切换为人工操作")
				}
			} else if autoErr != nil {
				notice := fmt.Sprintf("\r\n\x1b[1;33m[SSH-Guard] PTY 自动登录未完成（%v），已安全回退为人工接管\x1b[0m\r\n", autoErr)
				_, _ = ls.out.Write([]byte(notice))
				if cfg.OnStatus != nil {
					cfg.OnStatus("PTY 自动登录未完成，已安全回退为人工接管")
				}
			} else if cfg.OnStatus != nil {
				cfg.OnStatus("PTY 跳板自动登录完成")
			}
		}()
	}

	ls.startKeepAlive(time.Duration(cfg.Host.KeepAliveSeconds)*time.Second, cfg.OnStatus)
	// Session.Wait also wakes on transport loss and reports a missing exit
	// status. Waiting on the client would outlive this shell on a pooled jump.
	go func() {
		waitErr := ls.session.Wait()
		var exitErr *ssh.ExitError
		if waitErr == nil || (errors.As(waitErr, &exitErr) && !ls.transportDropped.Load()) {
			ls.cleanExit.Store(true)
		}
		// Release transport resources promptly, then drain buffered output
		// before signaling EOF to the terminal and finishing the recording.
		ls.closeTransport()
		pumpWG.Wait()
		_ = ls.Close()
	}()

	return ls, nil
}

type ptyShell struct {
	session      *ssh.Session
	stdin        io.WriteCloser
	stdout       io.Reader
	stderr       io.Reader
	cleanupAgent func()
}

func openPTYShell(parent context.Context, client *ssh.Client, host *store.Host, cols, rows int, tmuxName string) (*ptyShell, error) {
	ctx, cancel := context.WithTimeout(parent, sshDialTimeout)
	defer cancel()
	shell := &ptyShell{}
	// SSH channel opens and requests have no context. A pooled client may
	// outlive the caller, so only transfer ownership to a waiting receiver.
	ready := make(chan error)
	go func() {
		err := shell.start(ctx, client, host, cols, rows, tmuxName)
		select {
		case ready <- err:
		case <-ctx.Done():
			shell.close()
		}
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case err := <-ready:
		if ctx.Err() != nil {
			go shell.close()
			return nil, ctx.Err()
		}
		if err != nil {
			shell.close()
			return nil, err
		}
		return shell, nil
	}
}

func (s *ptyShell) close() {
	if s.cleanupAgent != nil {
		s.cleanupAgent()
	}
	if s.session != nil {
		_ = s.session.Close()
	}
}

func (s *ptyShell) start(ctx context.Context, client *ssh.Client, host *store.Host, cols, rows int, tmuxName string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	session, err := client.NewSession()
	if err != nil {
		return fmt.Errorf("创建 SSH 会话失败: %w", err)
	}
	s.session = session
	if err := ctx.Err(); err != nil {
		return err
	}
	// Interrupt outstanding requests without closing other sessions on the jump.
	stopClose := context.AfterFunc(ctx, func() { _ = session.Close() })
	defer stopClose()
	modes := ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}
	if err := session.RequestPty("xterm-256color", rows, cols, modes); err != nil {
		return fmt.Errorf("申请 PTY 失败: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.stdin, err = session.StdinPipe(); err != nil {
		return fmt.Errorf("绑定 Stdin 失败: %w", err)
	}
	if s.stdout, err = session.StdoutPipe(); err != nil {
		return fmt.Errorf("绑定 Stdout 失败: %w", err)
	}
	if s.stderr, err = session.StderrPipe(); err != nil {
		return fmt.Errorf("绑定 Stderr 失败: %w", err)
	}
	if host.ForwardAgent {
		s.cleanupAgent, err = attachAgentForwarding(ctx, client, session, host)
		if err != nil {
			return err
		}
		stopAgent := context.AfterFunc(ctx, s.cleanupAgent)
		defer stopAgent()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if tmuxName != "" {
		// Use an SSH exec request on a fresh PTY, never type into a running shell.
		return session.Start("tmux new-session -A -s '" + tmuxName + "'")
	}
	if err := session.Shell(); err != nil {
		return fmt.Errorf("启动远程 Shell 失败: %w", err)
	}
	return nil
}

func dialSSHContext(ctx context.Context, stopHandshake context.CancelFunc, addr string, cfg *ssh.ClientConfig, dialFn func(context.Context, string) (net.Conn, error)) (*ssh.Client, error) {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = sshDialTimeout
	}
	dialCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var (
		rawConn net.Conn
		err     error
	)
	if dialFn != nil {
		rawConn, err = dialFn(dialCtx, addr)
	} else {
		var d net.Dialer
		rawConn, err = d.DialContext(dialCtx, "tcp", addr)
	}
	if err != nil {
		return nil, err
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = rawConn.SetDeadline(deadline)
	}

	stopCancel := context.AfterFunc(ctx, func() {
		_ = rawConn.Close()
	})
	cc, chans, reqs, err := ssh.NewClientConn(handshakeConn{Conn: rawConn, onReadError: stopHandshake}, addr, cfg)
	stopCancel()
	if err != nil {
		_ = rawConn.Close()
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		_ = cc.Close()
		return nil, err
	}
	// Clear handshake deadline once SSH connection is established.
	_ = rawConn.SetDeadline(time.Time{})
	return ssh.NewClient(cc, chans, reqs), nil
}

// SessionID returns the unique recording/audit identifier for this live session.
func (s *LiveSession) SessionID() string {
	return s.sessionID
}

// Done is closed once the session has finished closing and cleaning up.
func (s *LiveSession) Done() <-chan struct{} {
	return s.done
}

// UnexpectedDisconnect reports whether the session ended due to a transport drop
// or keepalive failure rather than a clean remote shell exit.
func (s *LiveSession) UnexpectedDisconnect() bool {
	return !s.cleanExit.Load()
}

func (s *LiveSession) UsesHost(hostID int64) bool {
	for _, endpoint := range s.routeHosts {
		if endpoint.ID == hostID {
			return true
		}
	}
	return false
}

// Read reads merged stdout, stderr, and inline guard warnings from the session.
func (s *LiveSession) Read(p []byte) (int, error) {
	return s.out.Read(p)
}

// IsPTYJump reports whether this session uses interactive PTY bastion routing.
func (s *LiveSession) IsPTYJump() bool {
	return s.ptyJumpMode
}

// recordingLive reports whether PTY output should currently reach the recorder.
// The recorder exists for the whole session; pausing only stops capture so the
// recording stays one continuous file.
func (s *LiveSession) recordingLive() bool {
	// Output already buffered in SSH may still be draining after transport close.
	return s != nil && s.recorder != nil && s.recordingActive.Load() && !s.recorder.paused.Load()
}

// RecordingAvailable reports whether this session has a recorder that can be
// paused. PTY bastion sessions become available once auto-login completes.
func (s *LiveSession) RecordingAvailable() bool {
	if s == nil || s.recorder == nil || !s.recordingActive.Load() {
		return false
	}
	select {
	case <-s.transportDone:
		return false
	default:
		return true
	}
}

// RecordingPaused reports whether output capture is currently paused.
func (s *LiveSession) RecordingPaused() bool {
	return s != nil && s.recorder != nil && s.recorder.paused.Load()
}

// SetRecordingPaused pauses or resumes output capture for this session and
// audits the transition. It returns false when the session has no active
// recorder, so callers can keep the control disabled.
func (s *LiveSession) SetRecordingPaused(paused bool) bool {
	if !s.RecordingAvailable() {
		return false
	}
	changed, err := s.recorder.setPaused(paused)
	if err != nil {
		return false
	}
	if !changed {
		return true
	}
	if s.store != nil && s.host != nil {
		event, detail := "RECORDING_RESUME", "已恢复会话录制"
		severity := "INFO"
		if paused {
			event, detail, severity = "RECORDING_PAUSE", "已暂停会话录制", "WARN"
		}
		s.store.AddAuditLog(s.host.ID, s.host.Name, event, severity, s.clientIP,
			fmt.Sprintf("%s (session=%s)", detail, s.sessionID))
	}
	return true
}

func (s *LiveSession) feedPTYTappedOutput(slice []byte) {
	s.ptyTapMu.Lock()
	tap := s.ptyTap
	s.ptyTapMu.Unlock()
	if tap == nil {
		return
	}
	cp := make([]byte, len(slice))
	copy(cp, slice)
	select {
	case tap <- cp:
	default:
		// Drop oldest chunk if auto-login consumer is temporarily behind.
		select {
		case <-tap:
		default:
		}
		select {
		case tap <- cp:
		default:
		}
	}
}

func (s *LiveSession) detachPTYTappedOutput() {
	s.ptyTapMu.Lock()
	s.ptyTap = nil
	s.ptyTapMu.Unlock()
}

// Write inspects interactive input through CommandGuard before forwarding to remote stdin.
func (s *LiveSession) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	s.writeMu.Lock()
	var notify *GuardConfirmation
	var blockedRule, blockedCommand string
	defer func() {
		s.writeMu.Unlock()
		if blockedRule != "" {
			s.reportBlockedCommand(blockedRule, blockedCommand)
			if s.onGuardBlock != nil {
				s.onGuardBlock(blockedRule, blockedCommand)
			}
		}
		if notify != nil && s.onGuardConfirm != nil {
			s.onGuardConfirm(*notify)
		}
	}()

	select {
	case <-s.done:
		return 0, io.ErrClosedPipe
	case <-s.transportDone:
		return 0, io.ErrClosedPipe
	default:
	}
	if s.guardPending != nil {
		if bytes.Contains(p, []byte{0x03}) {
			s.cancelGuardPendingLocked()
		}
		return len(p), nil
	}
	if s.activeSnippetLocked() != nil {
		// Committed IME text and paste encodings can contain line breaks.
		// Only the queued Enter event may submit a command draft.
		if s.commandDraft.Load() != nil && bytes.ContainsAny(p, "\r\n") {
			return len(p), nil
		}
		notify = s.writeSnippetEditLocked(p)
		return len(p), nil
	}
	s.prompt.markInput()

	if s.ptyJumpMode && !s.guardActive.Load() {
		s.ptyManualTakeover.Store(true)
		if s.ptyAutoCancel != nil {
			s.ptyAutoCancel()
		}
		s.detachPTYTappedOutput()
		s.guardActive.Store(true)
		s.recordingActive.Store(true)
	}

	if s.guardActive.Load() {
		if res := s.guard.Feed(p); res.Blocked {
			s.history.input(p, true)
			ruleName, cmd := res.Rule, res.Command
			// Forward any complete, safe commands that preceded the blocked one in
			// this chunk (e.g. multi-line paste), then cancel the pending line.
			if res.Forward > 0 {
				if _, err := s.stdin.Write(p[:res.Forward]); err != nil {
					return 0, err
				}
			}
			if res.Confirm && s.onGuardConfirm != nil {
				notify = s.queueGuardConfirmationLocked(res, nil, nil)
				return len(p), nil
			}
			_, _ = s.stdin.Write([]byte{0x03})
			blockedRule, blockedCommand = ruleName, cmd
			return len(p), nil
		}
	}
	s.history.input(p, false)
	return s.stdin.Write(p)
}

type GuardConfirmation struct {
	ID, SessionID, Command, RuleName string
	RuleIDs                          []string
	Deadline                         time.Time
	Snippet                          bool
}

type guardConfirmationPending struct {
	request       GuardConfirmation
	submission    byte
	timer         *time.Timer
	snippet       *snippetInput
	payload       []byte // a direct snippet that has yet to reach the PTY
	resolving     bool
	resolveCancel context.CancelFunc
}

func (s *LiveSession) queueGuardConfirmationLocked(res GuardResult, snippet *snippetInput, payload []byte) *GuardConfirmation {
	s.guardConfirmSeq++
	request := GuardConfirmation{
		ID: fmt.Sprintf("%s-%d", s.sessionID, s.guardConfirmSeq), SessionID: s.sessionID,
		Command: res.Command, RuleName: res.Rule, RuleIDs: append([]string(nil), res.RuleIDs...),
		Deadline: time.Now().Add(60 * time.Second), Snippet: snippet != nil,
	}
	pending := &guardConfirmationPending{request: request, submission: res.Submission, snippet: snippet, payload: payload}
	s.guardPending = pending
	pending.timer = time.AfterFunc(time.Until(request.Deadline), func() { _ = s.ResolveGuardConfirmation(request.ID, false) })
	return &request
}

func (s *LiveSession) reportBlockedCommand(rule, command string) {
	if s.store != nil && s.host != nil {
		s.store.AddAuditLog(s.host.ID, s.host.Name, "BLOCKED_CMD", "WARN", s.clientIP,
			fmt.Sprintf("已拦截高危命令 [%s]: %s", rule, command))
	}
	banner := []byte(fmt.Sprintf("\r\n\x1b[1;31m[SSH-Guard 已拦截高危命令]\x1b[0m 规则: %s | 命令: %s\r\n", rule, command))
	if s.recordingLive() {
		s.recorder.recordOutput(castNotice, banner)
	}
	_, _ = s.out.Write(banner)
}

func (s *LiveSession) clearGuardPendingLocked() {
	if s.guardPending == nil {
		return
	}
	if s.guardPending.resolveCancel != nil {
		s.guardPending.resolveCancel()
		s.guardPending.resolveCancel = nil
	}
	if s.guardPending.timer != nil {
		s.guardPending.timer.Stop()
	}
	clear(s.guardPending.payload)
	s.guardPending = nil
}

func (s *LiveSession) cancelGuardPendingLocked() {
	if s.guardPending == nil {
		return
	}
	item := s.guardPending.snippet
	s.clearGuardPendingLocked()
	if item != nil {
		s.finishSnippetLocked(item, true)
		return
	}
	_, _ = s.stdin.Write([]byte{0x03})
}

// ResolveGuardConfirmation permits only the original, still-pending submission.
func (s *LiveSession) ResolveGuardConfirmation(id string, allow bool) (result error) {
	s.writeMu.Lock()
	pending := s.guardPending
	if pending == nil || pending.request.ID != id {
		s.writeMu.Unlock()
		return errors.New("命令确认已失效")
	}
	if pending.resolving {
		if !allow {
			s.cancelGuardPendingLocked()
			s.writeMu.Unlock()
			return nil
		}
		s.writeMu.Unlock()
		return errors.New("命令确认已失效")
	}
	select {
	case <-s.transportDone:
		s.clearGuardPendingLocked()
		s.finishSnippetLocked(pending.snippet, false)
		s.writeMu.Unlock()
		return io.ErrClosedPipe
	default:
	}
	if !allow || !time.Now().Before(pending.request.Deadline) {
		s.cancelGuardPendingLocked()
		s.writeMu.Unlock()
		return nil
	}
	if pending.snippet != nil && !s.snippetCurrent(pending.snippet) {
		s.cancelGuardPendingLocked()
		s.writeMu.Unlock()
		return ErrSnippetPrompt
	}
	if s.store == nil || s.host == nil {
		s.cancelGuardPendingLocked()
		s.writeMu.Unlock()
		return errors.New("无法保存命令放行审计")
	}
	parent := context.Background()
	command := pending.request.Command
	if pending.snippet != nil {
		parent = pending.snippet.ctx
		command = "命令片段"
	}
	ctx, cancel := context.WithDeadline(parent, pending.request.Deadline)
	pending.resolving = true
	pending.resolveCancel = cancel
	hostID := s.host.ID
	hostName := s.host.Name
	sessionID := s.sessionID
	clientIP := s.clientIP
	ruleIDs := append([]string(nil), pending.request.RuleIDs...)
	storeRef := s.store
	s.writeMu.Unlock()

	defer cancel()
	go func() {
		select {
		case <-s.transportDone:
			cancel()
		case <-ctx.Done():
		}
	}()
	err := storeRef.RecordGuardOverride(ctx, hostID, hostName, sessionID, id, clientIP, command, ruleIDs)
	audited := err == nil

	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	defer func() {
		if audited && result != nil && s.store != nil {
			// Keep close ordered after the audit outcome, even if the
			// confirmation deadline or the transport has already expired.
			auditCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if auditErr := s.store.RecordGuardOverrideSendFailure(auditCtx, id); auditErr != nil {
				result = errors.Join(result, fmt.Errorf("无法保存命令发送失败的审计结果: %w", auditErr))
			}
		}
	}()
	select {
	case <-s.transportDone:
		if s.guardPending == pending {
			s.clearGuardPendingLocked()
			s.finishSnippetLocked(pending.snippet, false)
		}
		return io.ErrClosedPipe
	default:
	}
	if s.guardPending != pending {
		return errors.New("命令确认已失效")
	}
	if err != nil {
		s.cancelGuardPendingLocked()
		return err
	}
	if !time.Now().Before(pending.request.Deadline) {
		s.cancelGuardPendingLocked()
		return context.DeadlineExceeded
	}
	if pending.snippet != nil && !s.snippetCurrent(pending.snippet) {
		s.cancelGuardPendingLocked()
		return ErrSnippetPrompt
	}
	payload := pending.payload
	pending.payload = nil
	s.clearGuardPendingLocked()
	s.finishSnippetLocked(pending.snippet, false)
	if payload == nil {
		payload = []byte{pending.submission}
	}
	defer clear(payload)
	n, writeErr := s.stdin.Write(payload)
	if writeErr == nil && n != len(payload) {
		writeErr = io.ErrShortWrite
	}
	return writeErr
}

type ptyWindowChangeMsg struct {
	Columns  uint32
	Rows     uint32
	WidthPx  uint32
	HeightPx uint32
}

func ptyWindowChangePayload(cols, rows, cellWidth, cellHeight int) []byte {
	var widthPx, heightPx uint32
	if cellWidth > 0 && cellHeight > 0 {
		widthPx = uint32(cols * cellWidth)
		heightPx = uint32(rows * cellHeight)
	}
	return ssh.Marshal(ptyWindowChangeMsg{
		Columns:  uint32(cols),
		Rows:     uint32(rows),
		WidthPx:  widthPx,
		HeightPx: heightPx,
	})
}

// Resize forwards PTY dimension updates to the remote SSH session.
func (s *LiveSession) Resize(cols, rows int) error {
	return s.ResizePixels(cols, rows, 0, 0)
}

// ResizePixels forwards PTY character and pixel dimension updates to the remote
// SSH session via RFC 4254 window-change requests.
func (s *LiveSession) ResizePixels(cols, rows, cellWidth, cellHeight int) error {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	select {
	case <-s.done:
		return io.ErrClosedPipe
	default:
	}
	if s.jumpMenu != nil && s.jumpMenu.deferResize(cols, rows, cellWidth, cellHeight) {
		return nil
	}
	if cellWidth > 0 && cellHeight > 0 {
		_, err := s.session.SendRequest("window-change", false, ptyWindowChangePayload(cols, rows, cellWidth, cellHeight))
		return err
	}
	return s.session.WindowChange(rows, cols)
}

// Close releases all network, PTY, recording, and audit resources exactly once.
func (s *LiveSession) Close() error {
	s.closeOnce.Do(func() {
		if s.ptyAutoCancel != nil {
			s.ptyAutoCancel()
		}
		s.detachPTYTappedOutput()
		s.closeTransport()
		if s.out != nil {
			_ = s.out.Close()
		}
		// A shared jump stays connected. Close this channel before taking
		// writeMu so a writer blocked on the peer's SSH window can exit.
		if s.session != nil {
			_ = s.session.Close()
		}
		s.writeMu.Lock()
		s.clearGuardPendingLocked()
		s.finishSnippetLocked(s.snippet, false)
		s.writeMu.Unlock()
		s.history.close()
		if s.session == nil && s.stdin != nil {
			_ = s.stdin.Close()
		}

		if s.recorder != nil {
			size, err := s.recorder.Close()
			if s.store != nil {
				if saveErr := s.store.FinishEncryptedRecording(s.sessionID, time.Now(), size, err == nil); err == nil {
					err = saveErr
				}
			}
			if err != nil && s.onStatus != nil {
				s.onStatus(fmt.Sprintf("录像保存失败: %v", err))
			}
			s.recorder.releaseLock()
			if s.onRecordingFinished != nil {
				s.onRecordingFinished()
			}
		}
		// A dedicated diagnostic owns its disconnect audit and records it
		// within the same bounded grace period as its final result.
		if s.store != nil && s.host != nil && !s.diagnosticTransport {
			_ = s.auditDisconnect(context.Background())
		}
		close(s.done)
	})
	return nil
}

func (s *LiveSession) auditDisconnect(ctx context.Context) error {
	return s.store.AddAuditLogContext(ctx, s.host.ID, s.host.Name, "DISCONNECT", "INFO", s.clientIP,
		fmt.Sprintf("关闭 SSH 会话 (session=%s)", s.sessionID))
}

func (s *LiveSession) closeTransport() {
	s.transportOnce.Do(func() {
		s.CancelSFTP()
		close(s.transportDone)
		s.stopKeepAliveWatchers()
		active := s.cancelForwards()
		if s.cleanupAgent != nil {
			s.cleanupAgent()
		}
		if s.releaseRoute != nil {
			s.releaseRoute()
		} else {
			closeSSHRoute(s.routeClients)
		}
		for _, forward := range active {
			forward.closeListener()
		}
	})
}

func randomSessionID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%s-%s", time.Now().Format("20060102-150405"), hex.EncodeToString(b))
}

func buildAuthMethods(ctx context.Context, st *store.Store, vault *crypto.Vault, host *store.Host, prompt ChallengeHandler) ([]ssh.AuthMethod, func(), error) {
	return buildAuthMethodsWithEphemeral(ctx, st, vault, host, prompt, nil)
}

func buildAuthMethodsWithEphemeral(ctx context.Context, st *store.Store, vault *crypto.Vault, host *store.Host, prompt ChallengeHandler, ephemeralPass []byte) ([]ssh.AuthMethod, func(), error) {
	if host.AuthType == store.AuthInteractive {
		if prompt == nil {
			return nil, nil, errors.New("此主机需要交互认证提示")
		}
		return []ssh.AuthMethod{interactiveAuthentication(ctx, host, prompt)}, func() {}, nil
	}
	methods, cleanup, err := buildPrimaryAuth(ctx, st, vault, host, ephemeralPass)
	if err == nil && host.KeyboardInteractive && prompt != nil {
		methods = append(methods, interactiveAuthentication(ctx, host, prompt))
	}
	return methods, cleanup, err
}

func buildPrimaryAuth(ctx context.Context, st *store.Store, vault *crypto.Vault, host *store.Host, ephemeralPass []byte) ([]ssh.AuthMethod, func(), error) {
	if host.AuthType == store.AuthAgent {
		method, cleanup := agentAuthentication(ctx, host)
		return []ssh.AuthMethod{method}, cleanup, nil
	}
	var sensitiveBuffers [][]byte
	cleanup := func() {
		for _, b := range sensitiveBuffers {
			crypto.Zeroize(b)
		}
	}

	if host.ID == 0 && host.AuthType == store.AuthPassword && len(ephemeralPass) > 0 {
		buf := make([]byte, len(ephemeralPass))
		copy(buf, ephemeralPass)
		sensitiveBuffers = append(sensitiveBuffers, buf)
		return []ssh.AuthMethod{ssh.PasswordCallback(func() (string, error) {
			return string(buf), nil
		})}, cleanup, nil
	}

	var certificate string
	secret := crypto.Envelope{
		EncDEK:    host.EncSecretDEK,
		EncSecret: host.EncSecretData,
	}
	phrase := crypto.Envelope{EncDEK: host.EncPassDEK, EncSecret: host.EncPassData}
	if host.AuthType == store.AuthPrivateKey && host.SSHKeyID != 0 {
		key, err := st.GetSSHKeyContext(ctx, host.SSHKeyID)
		if err != nil {
			return nil, cleanup, fmt.Errorf("读取共享密钥失败: %w", err)
		}
		secret, phrase = key.Secret, key.Pass
		certificate = key.Certificate
	}
	secretBytes, err := vault.DecryptSecret(&secret)
	if err != nil {
		return nil, cleanup, err
	}
	if len(secretBytes) == 0 {
		return nil, cleanup, errors.New("主机未配置认证凭据")
	}
	sensitiveBuffers = append(sensitiveBuffers, secretBytes)

	switch host.AuthType {
	case store.AuthPassword:
		return []ssh.AuthMethod{ssh.PasswordCallback(func() (string, error) {
			return string(secretBytes), nil
		})}, cleanup, nil

	case store.AuthPrivateKey:
		var signer ssh.Signer
		if phrase.EncSecret != "" {
			passBytes, err := vault.DecryptSecret(&phrase)
			if err != nil {
				cleanup()
				return nil, func() {}, fmt.Errorf("解密私钥口令失败: %w", err)
			}
			sensitiveBuffers = append(sensitiveBuffers, passBytes)
			signer, err = ssh.ParsePrivateKeyWithPassphrase(secretBytes, passBytes)
			if err != nil {
				cleanup()
				return nil, func() {}, fmt.Errorf("解析加密私钥失败（请检查口令是否正确）: %w", err)
			}
		} else {
			signer, err = ssh.ParsePrivateKey(secretBytes)
			if err != nil {
				cleanup()
				return nil, func() {}, fmt.Errorf("解析私钥失败（若私钥带口令请填写口令）: %w", err)
			}
		}
		if certificate != "" {
			cert, _, certErr := sshcert.Parse(certificate)
			if certErr == nil {
				certErr = sshcert.ValidateTime(cert, time.Now())
			}
			if certErr == nil {
				signer, certErr = sshcert.Pair(cert, signer)
			}
			if certErr != nil {
				cleanup()
				return nil, func() {}, fmt.Errorf("证书认证失败：%w", certErr)
			}
		}
		return []ssh.AuthMethod{ssh.PublicKeys(signer)}, cleanup, nil

	default:
		cleanup()
		return nil, func() {}, fmt.Errorf("不支持的认证类型: %s", host.AuthType)
	}
}
