package desktopui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

const (
	tabConnMaxBuf              = 64 * 1024
	tabConnShrinkThreshold     = 16 * 1024
	longCommandNotifyThreshold = 10 * time.Second
)

type tabKind uint8

const (
	tabKindSSH tabKind = iota
	tabKindLocal
)

// TabConn implements terminal.Options.Conn (io.ReadWriteCloser + Resize) as a
// lazy adapter around sshproxy.LiveSession. It allows creating the native
// Ghostty terminal immediately so layout measures real cols/rows and handshake
// progress renders inline, and supports in-tab reconnect after TOFU/MITM trust.
type TabConn struct {
	onActivity func()

	outMu     sync.Mutex
	outCond   *sync.Cond
	outBuf    bytes.Buffer
	outClosed bool
	// Under outMu. Keep status and older sessions in the visible scrollback,
	// but deliver them separately from the current session's output.
	outEpoch, readEpoch uint64
	outSkip             int
	outSource           *sshproxy.LiveSession
	liveOffset          uint64
	readCommand         uint64
	readCommandEnd      bool

	mu     sync.Mutex
	cols   int
	rows   int
	cellW  int
	cellH  int
	live   *sshproxy.LiveSession
	closed bool

	// Replaced under mu when pane membership or sync mode changes. The
	// terminal's input goroutine never reads the UI-owned SessionTab.
	syncTargets []*TabConn
}

func newTabConn(onActivity func()) *TabConn {
	tc := &TabConn{
		onActivity: onActivity,
		cols:       120,
		rows:       32,
	}
	tc.outCond = sync.NewCond(&tc.outMu)
	return tc
}

// WriteLocal injects status, error, or disconnect messages into the terminal stream.
func (tc *TabConn) WriteLocal(text string) {
	if text == "" {
		return
	}
	tc.outMu.Lock()
	if !tc.outClosed {
		tc.liveOffset += uint64(tc.outBuf.Len() - tc.outSkip)
		_, _ = tc.outBuf.WriteString(text)
		tc.outEpoch++
		tc.outSkip = tc.outBuf.Len()
		tc.outCond.Broadcast()
	}
	tc.outMu.Unlock()
}

// Size returns the latest terminal grid dimensions reported by terminal.View.
func (tc *TabConn) Size() (int, int) {
	tc.mu.Lock()
	defer tc.mu.Unlock()
	return tc.cols, tc.rows
}

// PixelSize returns the latest character and cell pixel dimensions reported by terminal.View.
func (tc *TabConn) PixelSize() (cols, rows, cellW, cellH int) {
	tc.mu.Lock()
	defer tc.mu.Unlock()
	return tc.cols, tc.rows, tc.cellW, tc.cellH
}

// Attach binds a newly established LiveSession to this TabConn and pumps its
// output until the remote session ends (without closing the tab's terminal so
// reconnect in-place stays possible).
func (tc *TabConn) Attach(ctx context.Context, live *sshproxy.LiveSession, onEnded func()) {
	tc.mu.Lock()
	if tc.closed || ctx.Err() != nil {
		tc.mu.Unlock()
		_ = live.Close()
		return
	}
	old := tc.live
	tc.outMu.Lock()
	tc.outSource = live
	tc.liveOffset = 0
	tc.outEpoch++
	tc.outSkip = tc.outBuf.Len()
	tc.outCond.Broadcast()
	tc.outMu.Unlock()
	tc.live = live
	cols, rows, cellW, cellH := tc.cols, tc.rows, tc.cellW, tc.cellH
	tc.mu.Unlock()

	if old != nil {
		_ = old.Close()
	}
	if cols > 0 && rows > 0 {
		_ = live.ResizePixels(cols, rows, cellW, cellH)
	}

	go func() {
		buf := make([]byte, 8192)
		for {
			n, err := live.Read(buf)
			if n > 0 {
				tc.outMu.Lock()
				for tc.outBuf.Len() >= tabConnMaxBuf && tc.outSource == live && !tc.outClosed && ctx.Err() == nil {
					tc.outCond.Wait()
				}
				if tc.outClosed || tc.outSource != live || ctx.Err() != nil {
					tc.outMu.Unlock()
					break
				}
				_, _ = tc.outBuf.Write(buf[:n])
				tc.outCond.Broadcast()
				tc.outMu.Unlock()
			}
			if err != nil {
				break
			}
		}

		// Keep the session discoverable until its recording and audit writes
		// finish so closing a pane during a remote exit can still drain it.
		_ = live.Close()
		tc.mu.Lock()
		isCurrent := tc.live == live
		if isCurrent {
			tc.live = nil
			tc.outMu.Lock()
			tc.outSource = nil
			tc.outMu.Unlock()
		}
		closed := tc.closed
		tc.mu.Unlock()

		if isCurrent && !closed && ctx.Err() == nil && onEnded != nil {
			onEnded()
		}
	}()
}

// Detach closes any currently attached LiveSession while keeping the terminal view open.
func (tc *TabConn) Detach() {
	if old := tc.detachLive(); old != nil {
		_ = old.Close()
	}
}

func (tc *TabConn) detachLive() *sshproxy.LiveSession {
	tc.mu.Lock()
	old := tc.live
	tc.live = nil
	tc.outMu.Lock()
	tc.outSource = nil
	tc.outCond.Broadcast()
	tc.outMu.Unlock()
	tc.mu.Unlock()
	return old
}

// TerminalOutputEpoch lets the terminal's single reader bind its last read
// to a connection. Zero denotes application messages or an inactive source.
func (tc *TabConn) TerminalOutputEpoch() (current, lastRead uint64) {
	tc.outMu.Lock()
	defer tc.outMu.Unlock()
	if tc.outSource == nil || tc.outClosed {
		return 0, 0
	}
	return tc.outEpoch, tc.readEpoch
}

// TerminalCommandMarker describes the end of the terminal's last read. The
// renderer resolves it against the cursor after processing those exact bytes.
func (tc *TabConn) TerminalCommandMarker() (id uint64, end bool) {
	tc.outMu.Lock()
	defer tc.outMu.Unlock()
	if tc.outSource == nil || tc.outClosed || tc.outEpoch != tc.readEpoch {
		return 0, false
	}
	return tc.readCommand, tc.readCommandEnd
}

func (tc *TabConn) Read(p []byte) (int, error) {
	tc.outMu.Lock()
	defer tc.outMu.Unlock()
	for tc.outBuf.Len() == 0 && !tc.outClosed {
		tc.outCond.Wait()
	}
	if tc.outBuf.Len() == 0 && tc.outClosed {
		return 0, io.EOF
	}
	tc.readEpoch = tc.outEpoch
	tc.readCommand, tc.readCommandEnd = 0, false
	if tc.outSkip > 0 {
		tc.readEpoch = 0
		p = p[:min(len(p), tc.outSkip)]
	} else if tc.outSource != nil {
		var count int
		count, tc.readCommand, tc.readCommandEnd = tc.outSource.CommandBoundary(tc.liveOffset, min(len(p), tc.outBuf.Len()))
		p = p[:count]
		tc.liveOffset += uint64(count)
	}
	n, err := tc.outBuf.Read(p)
	tc.outSkip = max(0, tc.outSkip-n)
	if tc.outBuf.Len() == 0 && tc.outBuf.Cap() > tabConnShrinkThreshold {
		tc.outBuf = bytes.Buffer{}
	}
	tc.outCond.Broadcast()
	return n, err
}

func (tc *TabConn) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	tc.mu.Lock()
	if tc.closed {
		tc.mu.Unlock()
		return 0, io.ErrClosedPipe
	}
	if tc.onActivity != nil {
		tc.onActivity()
	}
	live, targets := tc.live, tc.syncTargets
	tc.mu.Unlock()

	// Each session runs its own guard. Keep the input queue alive across
	// disconnects and never hold a connection lock during a network write.
	if len(targets) > 0 {
		for _, target := range targets {
			if session := target.liveSession(); session != nil {
				_, _ = session.Write(p)
			}
		}
	} else if live != nil {
		_, _ = live.Write(p)
	}
	return len(p), nil
}

func (tc *TabConn) Resize(cols, rows int) error {
	return tc.ResizePixels(cols, rows, 0, 0)
}

// ResizePixels implements the optional pixel-aware resize hook consumed by
// mygo's terminal plugin so remote PTYs receive accurate cell pixel geometry.
func (tc *TabConn) ResizePixels(cols, rows, cellWidth, cellHeight int) error {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	tc.mu.Lock()
	tc.cols = cols
	tc.rows = rows
	if cellWidth > 0 && cellHeight > 0 {
		tc.cellW = cellWidth
		tc.cellH = cellHeight
	}
	live := tc.live
	tc.mu.Unlock()
	if live != nil {
		return live.ResizePixels(cols, rows, cellWidth, cellHeight)
	}
	return nil
}

func (tc *TabConn) liveSession() *sshproxy.LiveSession {
	tc.mu.Lock()
	defer tc.mu.Unlock()
	return tc.live
}

// beginClose stops terminal I/O immediately. The caller owns closing the
// detached SSH session, which can block on recording or database writes.
func (tc *TabConn) beginClose() *sshproxy.LiveSession {
	tc.mu.Lock()
	if tc.closed {
		tc.mu.Unlock()
		return nil
	}
	tc.closed = true
	live := tc.live
	tc.live = nil
	tc.syncTargets = nil
	tc.mu.Unlock()

	tc.outMu.Lock()
	tc.outClosed = true
	tc.outSource = nil
	if tc.outBuf.Len() == 0 && tc.outBuf.Cap() > tabConnShrinkThreshold {
		tc.outBuf = bytes.Buffer{}
	}
	tc.outCond.Broadcast()
	tc.outMu.Unlock()
	return live
}

func (tc *TabConn) Close() error {
	if live := tc.beginClose(); live != nil {
		return live.Close()
	}
	return nil
}

// SessionTab owns one terminal pane and its connection. Panes grouped in a
// workspace tab keep distinct IDs, dial generations and terminal resources.
type SessionTab struct {
	id              int
	sequence        int
	workspace       *terminalWorkspaceTab
	kind            tabKind
	title           string
	shellTitle      string
	tmuxSession     string
	host            store.Host
	conn            *TabConn
	term            *terminal.Terminal
	status          string // "connecting", "connected", "error", "idle"
	statusText      string
	notifyState     string // "", "ok", "err", "info"
	failedCommand   *failedCommandHint
	hardwareWaiting bool

	dialCancel       context.CancelFunc
	dialDone         <-chan struct{}
	dialAttempt      uint64
	autoReconnecting bool
	reconnectAttempt int
	reconnectCancel  context.CancelFunc
	authPrompt       *authChallengeDialog
	guardPrompt    *guardConfirmationDialog
	closing         bool
	remoteFiles     *remoteFilePanel
	returnedDrafts  []returnedMemoryDraft
	transfers       []*queuedTransfer
	remoteForwardOK bool
	snippet         *paneSnippetOperation
	conversation    *paneConversation
	agent           *agentTask
	repair          *remediationSession
	agentExcerpt    *agentExcerpt
	failureClass    string
	snippetDone    <-chan struct{}
	ephemeral      bool
	savedAsID      int64
	ephemeralPass  []byte
	ephemeralTrust *store.KnownHost
	restoreFiles   string
	restoreDir     string

	localGen          uint64
	localClosed       *atomic.Bool
	highlightOverride string
	highlighter       *paneHighlighter
}

// JumpServer opens a shell on the selected asset, but additional SSH
// channels on that same transport would still address the bastion.
func (tab *SessionTab) supportsSSHChannels() bool {
	return tab != nil && tab.kind == tabKindSSH && !(tab.ephemeral && tab.host.RouteMode == store.RoutePTYJump)
}

func (tab *SessionTab) displayName() string {
	if tab == nil {
		return ""
	}
	if tab.kind == tabKindLocal {
		if tab.title != "" {
			return tab.title
		}
		return "本地终端"
	}
	return tab.host.Name
}

func sanitizeTerminalTitle(raw string) string {
	if raw == "" {
		return ""
	}
	var b strings.Builder
	prevSpace := false
	for _, r := range raw {
		switch {
		case r == '\r' || r == '\n' || r == '\t' || r == ' ':
			if !prevSpace && b.Len() > 0 {
				b.WriteByte(' ')
				prevSpace = true
			}
		case r < 0x20 || r == 0x7f:
			continue
		default:
			b.WriteRune(r)
			prevSpace = false
		}
	}
	cleaned := strings.TrimSpace(b.String())
	runes := []rune(cleaned)
	const maxTitleRunes = 56
	if len(runes) > maxTitleRunes {
		cleaned = string(runes[:maxTitleRunes-1]) + "…"
	}
	return cleaned
}

func canConnectHost(host *store.Host) bool {
	return !host.RoutePending && host.AuthType != store.AuthPending
}

func (a *App) connectHost(hostID int64) {
	a.touchActivity()
	host, err := a.store.GetHost(hostID)
	if err != nil {
		a.pushToast(a.tr("连接失败", "Connection failed"), a.tr("读取主机配置失败: ", "Could not load host: ")+err.Error(), "error")
		return
	}
	tab, err := a.newSSHPane(*host)
	if err != nil {
		a.pushToast(a.tr("连接失败", "Connection failed"), err.Error(), "error")
		return
	}
	a.addWorkspaceTab(tab)
	a.startTabDial(tab)
}

func (a *App) openEphemeralHostTab(host store.Host, tempPass []byte) error {
	a.touchActivity()
	tab, err := a.newSSHPane(host)
	if err != nil {
		return err
	}
	tab.ephemeral = true
	tab.ephemeralPass = tempPass
	a.addWorkspaceTab(tab)
	a.startTabDial(tab)
	return nil
}

func (a *App) newSSHPane(host store.Host) (*SessionTab, error) {
	// Recheck the saved host in case it changed after the user opened a menu.
	if !canConnectHost(&host) {
		return nil, errors.New(a.tr("请先在主机设置中完成路由和认证配置", "Complete the host's route and authentication settings first."))
	}
	if err := a.ensureTerminalRuntime(); err != nil {
		return nil, err
	}
	a.nextTabSeq++
	tabID := a.nextTabSeq
	// IdleGuard serializes Touch with Start and Stop. The input queue must
	// not read the UI's unlocked flag while a vault lock is in progress.
	var onActivity func()
	if a.idle != nil {
		onActivity = a.idle.Touch
	}
	tc := newTabConn(onActivity)
	termTheme := a.terminalTheme()
	opts := terminal.Options{
		Conn:            tc,
		Scrollback:      a.effectiveScrollbackBytes(),
		ImageLimit:      -1,
		Cursor:          a.terminalCursorStyle(),
		NoBlink:         true,
		NoExitMessage:   true,
		CopyOnSelect:    a.terminalCopyOnSelect(),
		RightClick:      a.terminalRightClickAction(),
		Font:            a.terminalFont(),
		Theme:           termTheme,
		DarkTheme:       termTheme,
		PaddingColor:    terminal.PaddingExtend,
		MinimumContrast: a.terminalMinimumContrast(),
		OnPaste: func(d transfer.Data) bool {
			return a.handleTerminalPaste(tabID, 0, d)
		},
		OnKey: func(mods ui.Modifiers, key ui.Key) bool {
			if mods == 0 && key == ui.KeyEnter && a.queueDraftInput(a.findSessionTabByID(tabID), "", true) {
				return true
			}
			return mods == 0 && key == ui.KeyRight && a.acceptCompletion(tabID)
		},
		OpenLink: func(link string) bool {
			return a.handleTerminalOpenLink(tabID, link)
		},
		OnBell: func() {
			a.runUI(func() {
				a.handleTerminalBellOrNotify(tabID, "", "")
			})
		},
		OnNotify: func(title, body string) {
			a.runUI(func() {
				a.handleTerminalBellOrNotify(tabID, title, body)
			})
		},
	}
	a.addTerminalAIMenu(&opts, tabID, 0)
	term, err := terminal.New(opts)
	if err != nil {
		_ = tc.Close()
		return nil, err
	}
	tab := &SessionTab{
		id:         tabID,
		kind:       tabKindSSH,
		host:       host,
		conn:       tc,
		term:       term,
		status:     "connecting",
		statusText: a.trf("正在连接 %s", "Connecting to %s", formatHostEndpoint(host)),
	}
	a.attachTabHighlighter(tab)
	return tab, nil
}

func (a *App) newLocalTerminalInstance(tabID int, gen uint64, closed *atomic.Bool, dir string) (*terminal.Terminal, error) {
	if dir == "" {
		dir, _ = os.UserHomeDir()
	}
	termTheme := a.terminalTheme()
	opts := terminal.Options{
		Dir:              dir,
		ShellIntegration: true,
		Scrollback:       a.effectiveScrollbackBytes(),
		ImageLimit:       -1,
		Cursor:           a.terminalCursorStyle(),
		NoBlink:          true,
		NoExitMessage:    true,
		CopyOnSelect:     a.terminalCopyOnSelect(),
		RightClick:       a.terminalRightClickAction(),
		Font:             a.terminalFont(),
		Theme:            termTheme,
		DarkTheme:        termTheme,
		PaddingColor:     terminal.PaddingExtend,
		MinimumContrast:  a.terminalMinimumContrast(),
		OnPaste: func(d transfer.Data) bool {
			return a.handleTerminalPaste(tabID, gen, d)
		},
		OpenLink: func(link string) bool {
			return a.handleTerminalOpenLink(tabID, link)
		},
		OnBell: func() {
			if closed.Load() {
				return
			}
			a.runUI(func() {
				a.handleTerminalBellOrNotify(tabID, "", "")
			})
		},
		OnNotify: func(title, body string) {
			if closed.Load() {
				return
			}
			a.runUI(func() {
				a.handleTerminalBellOrNotify(tabID, title, body)
			})
		},
		OnTitle: func(title string) {
			if closed.Load() {
				return
			}
			clean := sanitizeTerminalTitle(title)
			a.runUI(func() {
				a.localTerminalTitleChanged(tabID, gen, clean)
			})
		},
		OnExit: func(code int) {
			if closed.Load() {
				return
			}
			a.runUI(func() {
				a.localTerminalExited(tabID, gen, code)
			})
		},
	}
	a.addTerminalAIMenu(&opts, tabID, gen)
	return terminal.New(opts)
}

// openLocalTerminal opens a local login shell in the same native Ghostty tab
// workspace. It deliberately bypasses the SSH session core, recordings, audit
// logs, TOFU checks, and command guard.
func (a *App) openLocalTerminal() {
	a.touchActivity()
	if !a.unlocked {
		return
	}
	tab, err := a.newLocalPane("")
	if err != nil {
		a.pushToast(a.tr("本地终端初始化失败", "Failed to Open Local Terminal"), err.Error(), "error")
		return
	}
	a.addWorkspaceTab(tab)
}

func (a *App) newLocalPane(dir string) (*SessionTab, error) {
	if err := a.ensureTerminalRuntime(); err != nil {
		return nil, err
	}
	tabID := a.nextTabSeq + 1
	localSeq := a.nextLocalSeq + 1
	gen := uint64(1)
	closed := &atomic.Bool{}

	term, err := a.newLocalTerminalInstance(tabID, gen, closed, dir)
	if err != nil {
		return nil, err
	}

	a.nextTabSeq = tabID
	a.nextLocalSeq = localSeq
	title := "本地终端"
	if localSeq > 1 {
		title = fmt.Sprintf("本地终端 #%d", localSeq)
	}
	tab := &SessionTab{
		id:          tabID,
		kind:        tabKindLocal,
		title:       title,
		term:        term,
		status:      "connected",
		statusText:  a.tr("已就绪", "Ready"),
		localGen:    gen,
		localClosed: closed,
	}
	a.attachTabHighlighter(tab)
	return tab, nil
}

// restartLocalTerminal starts a fresh local login shell in-place inside an
// existing local terminal tab (for example after the previous shell exited).
func (a *App) restartLocalTerminal(tab *SessionTab) {
	if tab == nil || tab.closing || tab.kind != tabKindLocal || !a.unlocked {
		return
	}
	a.touchActivity()
	if err := a.ensureTerminalRuntime(); err != nil {
		a.pushToast("终端运行库初始化失败", err.Error(), "error")
		return
	}

	newGen := tab.localGen + 1
	newClosed := &atomic.Bool{}
	newTerm, err := a.newLocalTerminalInstance(tab.id, newGen, newClosed, "")
	if err != nil {
		a.pushToast("本地终端重启失败", err.Error(), "error")
		return
	}

	if tab.localClosed != nil {
		tab.localClosed.Store(true)
	}
	a.closePaneAI(tab)
	a.closeFindForTab(tab)
	if tab.term != nil {
		_ = tab.term.Close()
	}

	tab.localGen = newGen
	tab.localClosed = newClosed
	tab.term = newTerm
	tab.shellTitle = ""
	tab.status = "connected"
	tab.statusText = a.tr("已就绪", "Ready")
	a.attachTabHighlighter(tab)
	if a.activeSessionTab() == tab {
		a.terminalFocus = newTerm
	}
	debug.FreeOSMemory()
}

// Keep shell title updates in the session details so the tree label stays stable.
func (a *App) localTerminalTitleChanged(tabID int, gen uint64, title string) {
	tab := a.findTabByID(tabID)
	if tab == nil || tab.closing || tab.kind != tabKindLocal || tab.localGen != gen {
		return
	}
	tab.shellTitle = title
	if tab.status != "connected" {
		return
	}
	if title != "" {
		tab.statusText = title
	} else {
		tab.statusText = a.tr("已就绪", "Ready")
	}
}

// localTerminalExited updates a surviving local tab after its shell exits. It
// ignores callbacks that race with tab close, restart, or vault teardown.
func (a *App) localTerminalExited(tabID int, gen uint64, code int) {
	tab := a.findTabByID(tabID)
	if tab == nil || tab.closing || tab.kind != tabKindLocal || tab.localGen != gen {
		return
	}
	a.closePaneAI(tab)
	tab.status = "idle"
	switch {
	case code < 0:
		tab.statusText = a.tr("启动失败", "Failed to start")
	case code == 0:
		tab.statusText = a.tr("本地会话已结束", "Local session ended")
	default:
		tab.statusText = a.trf("本地会话已结束 (退出码 %d)", "Local session ended (exit %d)", code)
	}
	debug.FreeOSMemory()
}

var defaultAutoReconnectDelays = []time.Duration{
	2 * time.Second,
	4 * time.Second,
	8 * time.Second,
	16 * time.Second,
	30 * time.Second,
}

func (a *App) effectiveAutoReconnectDelays() []time.Duration {
	if len(a.autoReconnectDelays) > 0 {
		return a.autoReconnectDelays
	}
	return defaultAutoReconnectDelays
}

func (a *App) cancelAutoReconnect(tab *SessionTab) {
	if tab == nil {
		return
	}
	if tab.reconnectCancel != nil {
		tab.reconnectCancel()
		tab.reconnectCancel = nil
	}
	tab.autoReconnecting = false
	tab.reconnectAttempt = 0
}

func (a *App) cancelAutoReconnectByUser(tab *SessionTab) {
	if tab == nil || !tab.autoReconnecting {
		return
	}
	a.touchActivity()
	a.cancelConnectingTab(tab)
	tab.statusText = a.tr("已取消自动重连", "Auto-reconnect canceled")
	if tab.conn != nil {
		tab.conn.WriteLocal(a.tr("\x1b[36m[SSH-Guard]\x1b[0m 已取消自动重连\r\n", "\x1b[36m[SSH-Guard]\x1b[0m Auto-reconnect canceled\r\n"))
	}
}

func (a *App) cancelConnectingTab(tab *SessionTab) {
	// A retry may already be attached while its success callback waits
	// for the UI. Cancel before detaching so a late Attach is rejected.
	a.cancelAutoReconnect(tab)
	a.stopTabDial(tab)
	a.clearPastePreviewForTab(tab.id)
	if tab.conn != nil {
		a.closeSessionAsync(tab.conn.detachLive())
	}
	tab.status = "idle"
}

func (a *App) stopTabDial(tab *SessionTab) {
	a.stopPaneMonitor(tab)
	a.suspendTransfers(tab)
	if tab.dialCancel != nil {
		tab.dialCancel()
		tab.dialCancel = nil
	}
	if done := tab.dialDone; done != nil && !chanReady(done) {
		a.trackTeardown(func() { <-done })
	}
	tab.dialDone = nil
	tab.hardwareWaiting = false
	tab.clearAuthPrompt()
	tab.clearGuardPrompt()
}

func (a *App) closeSessionAsync(live *sshproxy.LiveSession) {
	if live != nil {
		a.trackTeardown(func() { _ = live.Close() })
	}
}

func isNonRetryableDialError(err error) bool {
	if err == nil {
		return true
	}
	var untrusted *sshproxy.HostKeyUntrustedError
	var mismatch *sshproxy.HostKeyMismatchError
	if errors.As(err, &untrusted) || errors.As(err, &mismatch) {
		return true
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, store.ErrNotFound) || errors.Is(err, crypto.ErrVaultLocked) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unable to authenticate") ||
		strings.Contains(msg, "authentication failed") ||
		strings.Contains(msg, "handshake failed")
}

func (a *App) scheduleAutoReconnect(tab *SessionTab, nextAttempt int) {
	if tab == nil || tab.closing || tab.kind != tabKindSSH || !a.unlocked {
		return
	}
	delays := a.effectiveAutoReconnectDelays()
	if nextAttempt > len(delays) {
		a.cancelAutoReconnect(tab)
		tab.status = "error"
		tab.statusText = a.tr("自动重连失败（已达上限）", "Auto-reconnect failed (limit reached)")
		if tab.conn != nil {
			tab.conn.WriteLocal(a.tr("\x1b[33m[SSH-Guard]\x1b[0m 自动重连已达上限，请手动重连。\r\n", "\x1b[33m[SSH-Guard]\x1b[0m Auto-reconnect limit reached. Please reconnect manually.\r\n"))
		}
		return
	}
	if tab.reconnectCancel != nil {
		tab.reconnectCancel()
		tab.reconnectCancel = nil
	}
	delay := delays[nextAttempt-1]
	ctx, cancel := context.WithCancel(context.Background())
	tab.reconnectCancel = cancel
	tab.autoReconnecting = true
	tab.reconnectAttempt = nextAttempt
	tab.status = "connecting"
	tab.statusText = a.trf("自动重连中 (%d/%d · %s)…", "Reconnecting (%d/%d · %s)...", nextAttempt, len(delays), delay)
	if tab.conn != nil {
		tab.conn.WriteLocal(a.trf(
			"\x1b[36m[SSH-Guard]\x1b[0m 连接异常断开，%s 后自动重连 (%d/%d)…\r\n",
			"\x1b[36m[SSH-Guard]\x1b[0m Connection dropped. Reconnecting in %s (%d/%d)...\r\n",
			delay, nextAttempt, len(delays),
		))
	}

	epoch := a.unlockEpoch.Load()
	tabID := tab.id
	attempt := tab.dialAttempt
	go func() {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		a.runUIEpoch(epoch, func() {
			if ctx.Err() != nil || !a.unlocked {
				return
			}
			cur := a.findTabByID(tabID)
			if cur == nil || cur.closing || !cur.autoReconnecting || cur.reconnectAttempt != nextAttempt || cur.dialAttempt != attempt {
				return
			}
			cur.reconnectCancel = nil
			if !cur.ephemeral {
				fresh, err := a.store.GetHost(cur.host.ID)
				if err != nil {
					a.cancelAutoReconnect(cur)
					cur.status = "error"
					cur.statusText = a.tr("主机配置不存在", "Host not found")
					return
				}
				if cur.tmuxSession != "" && !fresh.SameSSHRoute(cur.host) {
					a.cancelAutoReconnect(cur)
					cur.status = "error"
					cur.statusText = a.tr("主机或路由已变更", "Host or route changed")
					return
				}
				cur.host = *fresh
			}
			cur.status = "connecting"
			cur.statusText = a.trf("正在重连 %s (%d/%d)", "Reconnecting to %s (%d/%d)", formatHostEndpoint(cur.host), nextAttempt, len(delays))
			a.startTabDial(cur)
		})
	}()
}

func (a *App) reconnectTab(tab *SessionTab) {
	if tab == nil || tab.closing || tab.kind != tabKindSSH {
		return
	}
	a.touchActivity()
	a.cancelAutoReconnect(tab)
	if !tab.ephemeral {
		// Refresh latest host credentials & metadata from SQLite before redialing.
		fresh, err := a.store.GetHost(tab.host.ID)
		if err != nil {
			a.pushToast(a.tr("无法重连", "Cannot Reconnect"), a.tr("找不到当前主机配置。", "Host configuration not found."), "error")
			return
		}
		if tab.tmuxSession != "" && !fresh.SameSSHRoute(tab.host) {
			a.pushToast(a.tr("无法接回 tmux 会话", "Unable to reattach tmux"), a.tr("主机或路由已变更", "Host or route changed"), "error")
			return
		}
		tab.host = *fresh
	}
	a.stopTabDial(tab)
	a.closePaneAI(tab)
	a.closeFindForTab(tab)
	a.cancelPaneSnippet(tab)
	a.closeRemoteTextEditor(tab.remoteFiles)
	tab.discardMemoryDrafts()
	a.leaveFilePane(tab.remoteFiles)
	a.cancelSFTPFollow(tab.remoteFiles)
	a.removeTofuForTab(tab.id)
	tab.remoteFiles = nil
	tab.conn.Detach()
	tab.status = "connecting"
	tab.statusText = a.trf("正在重连 %s", "Reconnecting to %s", formatHostEndpoint(tab.host))
	tab.conn.WriteLocal("\r\n")
	if a.activeSessionTab() == tab {
		a.fileWorkspace = false
		a.terminalFocus = tab.term
	}
	a.startTabDial(tab)
}

func (a *App) startTabDial(tab *SessionTab) {
	if a.aiFailure!=nil && a.aiFailure.pane==tab {a.closeAIFailure()}
	tab.failureClass=""
	tab.hardwareWaiting = false
	ctx, cancel := context.WithCancel(context.Background())
	tab.dialCancel = cancel
	dialDone := make(chan struct{})
	tab.dialDone = dialDone
	tab.dialAttempt++
	tab.failedCommand = nil
	attempt := tab.dialAttempt
	epoch := a.unlockEpoch.Load()
	hostCopy := tab.host
	tmuxSession := tab.tmuxSession
	tabID := tab.id
	tc := tab.conn
	sweepSignal := a.recordingSweepSignal
	var hardwareStatusSequence atomic.Uint64
	var directoryUpdateQueued atomic.Bool
	historyDisabled := a.termPrefs.DisableHistory
	var ephemPassCopy []byte
	if len(tab.ephemeralPass) > 0 {
		ephemPassCopy = make([]byte, len(tab.ephemeralPass))
		copy(ephemPassCopy, tab.ephemeralPass)
	}
	var ephemTrustCopy *store.KnownHost
	if tab.ephemeralTrust != nil {
		cp := *tab.ephemeralTrust
		ephemTrustCopy = &cp
	}
	// Recording opt-out is enforced at the session core: an empty recordings
	// directory means no recorder is created for this session.
	recordingsDir := a.recordingsDir
	if hostCopy.RecordingDisabled {
		recordingsDir = ""
	}

	go func() {
		finished := false
		finish := func() {
			if !finished {
				crypto.Zeroize(ephemPassCopy)
				close(dialDone)
				finished = true
			}
		}
		defer finish()
		// Brief yield so terminal.View can report initial layout cols/rows if mounted.
		time.Sleep(15 * time.Millisecond)
		if ctx.Err() != nil {
			return
		}
		cols, rows := tc.Size()
		live, err := sshproxy.DialSession(ctx, sshproxy.BridgeConfig{
			Store:             a.store,
			Vault:             a.vault,
			Host:              &hostCopy,
			ClientIP:          "desktop-local",
			RecordingsDir:     recordingsDir,
			InitialCols:       cols,
			InitialRows:       rows,
			TmuxSession:       tmuxSession,
			JumpPool:          a.jumpPool,
			EphemeralPassword: ephemPassCopy,
			EphemeralTrust:    ephemTrustCopy,
			DialConn:          a.dialConnFn,
			OnChallenge: func(promptCtx context.Context, challenge sshproxy.AuthChallenge) ([]string, error) {
				return a.promptSSHAuthentication(promptCtx, tabID, attempt, challenge)
			},
			OnChooseJumpServerAccount: func(promptCtx context.Context, accounts []string) (int, error) {
				dialog := &authChallengeDialog{accounts: accounts, chosen: -1}
				if _, err := a.waitForAuthDialog(promptCtx, tabID, attempt, dialog); err != nil {
					return -1, err
				}
				return dialog.chosen, nil
			},
			OnStatus: func(status string) {
				if ctx.Err() != nil {
					return
				}
				tc.WriteLocal(fmt.Sprintf("\x1b[36m[SSH-Guard]\x1b[0m %s\r\n", status))
			},
			OnHardwareSign: func(host string, waiting bool) {
				sequence := hardwareStatusSequence.Add(1)
				go a.runUI(func() {
					cur := a.findTabByID(tabID)
					if cur == nil || cur.closing || cur.dialAttempt != attempt || cur.status != "connecting" || hardwareStatusSequence.Load() != sequence || ctx.Err() != nil {
						return
					}
					cur.hardwareWaiting = waiting
					if waiting {
						cur.statusText = a.tr("等待硬件签名，请按设备要求操作", "Waiting for security key")
					} else {
						cur.statusText = a.tr("正在验证 SSH 认证", "Checking SSH authentication")
					}
				})
			},
			OnRecordingFinished: func() { signalRecordingSweep(sweepSignal) },
			HistoryDisabled: historyDisabled,
			OnHistoryChange: func(err error) {
				// Never make the disk writer wait for a UI lock during teardown.
				go a.runUIEpoch(epoch, func() {
					if err != nil {
						a.pushToast(a.tr("命令历史保存失败", "Could Not Save History"), err.Error(), "error")
						return
					}
					if pane := a.activeSessionTab(); pane != nil && pane.host.ID == hostCopy.ID {
						a.refreshHistory(pane)
					}
				})
			},
			OnWorkingDirectory: func() {
				if !directoryUpdateQueued.CompareAndSwap(false, true) {
					return
				}
				go a.runUI(func() {
					directoryUpdateQueued.Store(false)
					pane := a.findTabByID(tabID)
					if pane != nil && pane.dialAttempt == attempt && ctx.Err() == nil {
						a.followSFTPDirectory(pane, pane.remoteFiles)
					}
				})
			},
			OnCommandDone: func(ev sshproxy.CommandCompletion) {
				if ev.Duration < longCommandNotifyThreshold && (!ev.HasCode || ev.ExitCode == 0) {
					return
				}
				go a.runUIEpoch(epoch, func() {
					pane := a.findTabByID(tabID)
					if pane != nil && pane.dialAttempt == attempt && ctx.Err() == nil {
						a.handleCommandCompletion(pane, ev)
					}
				})
			},
			OnGuardConfirm: func(request sshproxy.GuardConfirmation) {
				go a.runUI(func() { a.presentGuardConfirmation(tabID, attempt, tc, request) })
			},
			OnGuardBlock: func(ruleName, cmd string) {
				go a.runUIEpoch(epoch, func() {
					if ctx.Err() != nil {
						return
					}
					a.pushToast("已拦截高危命令", fmt.Sprintf("规则: %s (%s)", ruleName, hostCopy.Name), "error")
				})
			},
		})
		if ctx.Err() != nil {
			if live != nil {
				_ = live.Close()
			}
			return
		}
		if err != nil {
			finish()
			if item := tofuForError(err); item != nil {
				a.runUI(func() {
					cur := a.findTabByID(tabID)
					if cur == nil || cur.closing || cur.dialAttempt != attempt || ctx.Err() != nil {
						return
					}
					cur.hardwareWaiting = false
					a.cancelAutoReconnect(cur)
					cur.failureClass = dialFailureClass(err)
					cur.status = "error"
					a.clearPastePreviewForTab(cur.id)
					if item.isMismatch {
						tc.WriteLocal("\x1b[1;31m[SSH-Guard 安全阻断]\x1b[0m 检测到主机公钥指纹变更 (疑似 MITM)！\r\n")
						cur.statusText = a.tr("安全阻断：检测到主机公钥变更 (疑似 MITM)", "Blocked: host key changed (possible MITM)")
					} else {
						tc.WriteLocal("\x1b[33m[SSH-Guard]\x1b[0m 首次连接该主机，等待确认公钥指纹 (TOFU)...\r\n")
						cur.statusText = a.tr("等待首次指纹信任 (TOFU)", "Waiting for host key verification (TOFU)")
					}
					item.tabID, item.attempt = tabID, attempt
					a.enqueueTofu(item)
				})
				return
			}
			a.runUI(func() {
				cur := a.findTabByID(tabID)
				if cur == nil || cur.closing || cur.dialAttempt != attempt || ctx.Err() != nil {
					return
				}
				cur.hardwareWaiting = false
				cur.failureClass = dialFailureClass(err)
				tc.WriteLocal(fmt.Sprintf("\r\n\x1b[1;31m[%s]\x1b[0m %s\r\n", a.tr("错误", "Error"), err.Error()))
				cur.dialCancel = nil
				a.clearPastePreviewForTab(cur.id)
				if cur.autoReconnecting && a.termPrefs.AutoReconnect && !isNonRetryableDialError(err) {
					a.scheduleAutoReconnect(cur, cur.reconnectAttempt+1)
					return
				}
				a.cancelAutoReconnect(cur)
				cur.status = "error"
				cur.statusText = a.tr("连接失败", "Connection failed")
			})
			return
		}

		if hostCopy.RecordingDisabled {
			// The session core never created a recorder for this host; make the
			// opt-out explicit in the audit trail.
			a.store.AddAuditLog(hostCopy.ID, hostCopy.Name, "RECORDING_OFF", "WARN", "desktop-local",
				fmt.Sprintf("该主机会话录制已关闭 (session=%s)", live.SessionID()))
		}

		tc.Attach(ctx, live, func() {
			unexpected := live.UnexpectedDisconnect()
			a.runUIEpoch(epoch, func() {
				cur := a.findTabByID(tabID)
				if cur == nil || cur.closing || cur.dialAttempt != attempt || ctx.Err() != nil {
					return
				}
				cur.clearGuardPrompt()
				a.stopPaneMonitor(cur)
				a.suspendTransfers(cur)
				a.clearPaneHistory(cur)
				a.cancelAutoReconnect(cur)
				a.closePaneAI(cur)
				a.cancelPaneSnippet(cur)
				a.closeRemoteTextEditor(cur.remoteFiles)
				cur.discardMemoryDrafts()
				a.leaveFilePane(cur.remoteFiles)
				a.cancelSFTPFollow(cur.remoteFiles)
				cur.dialCancel = nil
				a.clearPastePreviewForTab(cur.id)
				if unexpected && a.termPrefs.AutoReconnect && cur.kind == tabKindSSH && a.unlocked {
					tc.WriteLocal("\r\n")
					a.scheduleAutoReconnect(cur, 1)
					return
				}
				reconnectKey := "Ctrl+Shift+R"
				if a.isDarwin() {
					reconnectKey = "⌘R"
				}
				tc.WriteLocal(a.trf(
					"\r\n\x1b[36m[SSH-Guard]\x1b[0m 会话已断开\r\n\x1b[90m提示：按 %s 或点击顶部「重连」重新连接\r\n\x1b[0m",
					"\r\n\x1b[36m[SSH-Guard]\x1b[0m Session disconnected\r\n\x1b[90mPress %s or click Reconnect to reconnect\r\n\x1b[0m",
					reconnectKey,
				))
				if cur.status != "error" {
					cur.status = "idle"
					cur.statusText = a.tr("会话已断开", "Disconnected")
				}
			})
			debug.FreeOSMemory()
		})
		finish()

		a.runUI(func() {
			cur := a.findTabByID(tabID)
			if cur == nil || cur.closing || cur.dialAttempt != attempt || ctx.Err() != nil || tc.liveSession() != live {
				return
			}
			if old := cur.remoteFiles; old != nil && old.live != live {
				// The previous connection may have finished a batch during backoff.
				if old.batch != nil {
					for _, result := range old.batch.results {
						if result.State == sshproxy.BatchUnknown {
							a.pushToast(a.tr("SFTP 批量传输", "SFTP Batch Transfer"), result.Detail, "error")
						}
					}
				}
				if old.cancel != nil {
					old.cancel()
				}
				cur.remoteFiles = nil
				if a.overlayReturn == old {
					a.overlayReturn = nil
				}
				if a.activeSessionTab() == cur {
					a.fileFocus = false
					a.fileWorkspace = false
				}
			}
			cur.hardwareWaiting = false
			a.cancelAutoReconnect(cur)
			cur.status = "connected"
			cur.statusText = formatHostEndpoint(hostCopy)
			live.SetHistoryEnabled(!a.termPrefs.DisableHistory)
			if cur == a.activeSessionTab() {
				a.refreshHistory(cur)
			}
			if cur.restoreFiles != "" && !live.IsPTYJump() {
				cur.remoteFiles = &remoteFilePanel{live: live}
				a.loadRemoteFiles(cur, cur.remoteFiles, cur.restoreFiles)
				cur.restoreFiles, cur.restoreDir = "", ""
			}
		})
	}()
}

func (a *App) findTabByID(id int) *SessionTab {
	for _, t := range a.tabs {
		if t.id == id {
			return t
		}
	}
	return nil
}

func (a *App) activeSessionTab() *SessionTab {
	if a.activeTab < 0 || a.activeTab >= len(a.tabs) {
		return nil
	}
	return a.tabs[a.activeTab]
}

func (a *App) selectSessionTab(index int) {
	if a.activeTab != index {
		chatVisible := a.aiChat != nil
		a.sidebar.selectedHost = 0
		a.sidebar.selectedAsset = jumpAssetKey{}
		a.stopMonitor()
		a.history.clear()
		a.fileFocus = false
		if previous := a.activeSessionTab(); previous != nil {
			a.leaveAIPane(previous)
			a.cancelPaneSnippet(previous)
			a.closeRemoteTextEditor(previous.remoteFiles)
			previous.discardMemoryDrafts()
			a.leaveFilePane(previous.remoteFiles)
			a.cancelSFTPFollow(previous.remoteFiles)
		}
		a.closeTerminalFind()
		a.terminalFocus = nil
		a.activeTab = index
		a.refreshHistory(a.activeSessionTab())
		if chatVisible {
			a.openAIChat(false)
		}
	}
	if pane := a.activeSessionTab(); pane != nil {
		pane.notifyState = ""
		if pane.workspace != nil {
			pane.workspace.active = pane
			if pane.workspace.zoomed != nil {
				pane.workspace.zoomed = pane
			}
		}
	}
}

func (a *App) handleCommandCompletion(tab *SessionTab, ev sshproxy.CommandCompletion) {
	if !a.unlocked || tab == nil || tab.closing {
		return
	}
	a.rememberFailedCommand(tab, ev)
	if ev.Duration < longCommandNotifyThreshold || tab == a.activeSessionTab() {
		return
	}
	state := "ok"
	level := "success"
	detail := a.trf("耗时 %s", "Duration %s", ev.Duration.Round(time.Second))
	if ev.HasCode && ev.ExitCode != 0 {
		state = "err"
		level = "error"
		detail = a.trf("退出码 %d · 耗时 %s", "Exit %d · Duration %s", ev.ExitCode, ev.Duration.Round(time.Second))
	}
	if tab.notifyState != "err" || state == "err" {
		tab.notifyState = state
	}
	if a.termPrefs.NotifyLongCmd {
		a.pushToast(a.trf("%s 命令已完成", "%s command completed", a.paneLabel(tab)), detail, level)
	}
}

func (a *App) handleTerminalBellOrNotify(tabID int, title, body string) {
	if !a.unlocked {
		return
	}
	tab := a.findTabByID(tabID)
	if tab == nil || tab.closing || tab == a.activeSessionTab() {
		return
	}
	if tab.notifyState == "" {
		tab.notifyState = "info"
	}
	if a.termPrefs.NotifyLongCmd && (strings.TrimSpace(title) != "" || strings.TrimSpace(body) != "") {
		a.pushToast(a.trf("%s 终端提醒", "%s terminal notification", a.paneLabel(tab)), a.tr("后台会话有新通知", "New notification in a background session"), "info")
	}
}

func (a *App) closeTabByID(id int) {
	if pane := a.findTabByID(id); pane != nil {
		a.closePanes([]*SessionTab{pane})
	}
}

func (a *App) closePanes(panes []*SessionTab) {
	if len(panes) == 0 {
		return
	}
	active, index := a.activeSessionTab(), a.activeTab
	var group *terminalWorkspaceTab
	if active != nil {
		group = active.workspace
	}

	affectedWS := make(map[*terminalWorkspaceTab]struct{})
	for _, pane := range panes {
		pane.closing = true
		a.clearPaneHistory(pane)
		a.cancelAutoReconnect(pane)
		a.closePaneAI(pane)
		a.cancelPaneSnippet(pane)
		a.closeRemoteTextEditor(pane.remoteFiles)
		pane.discardMemoryDrafts()
		a.leaveFilePane(pane.remoteFiles)
		a.cancelSFTPFollow(pane.remoteFiles)
		a.closeFindForTab(pane)
		a.clearPastePreviewForTab(pane.id)
		if a.terminalFocus == pane.term {
			a.terminalFocus = nil
		}
		if a.forwardPanel != nil && a.forwardPanel.tab == pane {
			a.forwardPanel = nil
		}
		a.stopTabDial(pane)
		a.closeTransfers(pane)
		if pane.kind == tabKindLocal && pane.localClosed != nil {
			pane.localClosed.Store(true)
		}
		crypto.Zeroize(pane.ephemeralPass)
		pane.ephemeralPass = nil
		pane.ephemeralTrust = nil
		a.removeTofuForTab(pane.id)
		if tab := pane.workspace; tab != nil {
			affectedWS[tab] = struct{}{}
			tab.root = tab.root.without(pane)
			if tab.zoomed == pane || tab.root.count() < 2 {
				tab.zoomed = nil
			}
			if tab.active == pane {
				tab.active = tab.root.firstPane()
			}
			pane.workspace = nil
		}
	}

	a.tabs = slices.DeleteFunc(a.tabs, func(pane *SessionTab) bool { return pane.closing })
	for ws := range affectedWS {
		ws.refreshSyncPanes(a.tabs)
	}
	a.activeTab = -1
	switch {
	case active != nil && !active.closing:
		a.activeTab = slices.Index(a.tabs, active)
	case group != nil && group.active != nil:
		a.focusTerminalPane(group.active)
	case len(a.tabs) > 0:
		a.focusTerminalPane(a.tabs[min(index, len(a.tabs)-1)])
	default:
		a.fileFocus = false
		a.fileWorkspace = false
		a.revealActiveSession()
	}
	if a.openLocalTabCount() == 0 {
		a.nextLocalSeq = 0
	}

	pendingSFTP := startSFTPCleanup(panes)
	for _, pane := range panes {
		if pane.conn != nil {
			a.closeSessionAsync(pane.conn.beginClose())
		}
		if done := pane.snippetDone; done != nil && !chanReady(done) {
			a.trackTeardown(func() { <-done })
		}
		pane.snippetDone = nil
		if pane.term != nil {
			_ = pane.term.Close()
			pane.term = nil
		}
	}
	if len(pendingSFTP) > 0 {
		a.trackTeardown(func() { waitSFTPCleanup(pendingSFTP) })
	}
}

func (a *App) trackTeardown(fn func()) {
	a.teardownWG.Add(1)
	go func() {
		defer a.teardownWG.Done()
		fn()
	}()
}

func (a *App) awaitTeardowns(timeout time.Duration) {
	done := make(chan struct{})
	go func() {
		a.teardownWG.Wait()
		close(done)
	}()
	if timeout <= 0 {
		<-done
		return
	}
	select {
	case <-done:
	case <-time.After(timeout):
	}
}

func chanReady(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func (a *App) closeTabsForHost(hostID int64) {
	var affected []*SessionTab
	for _, pane := range a.tabs {
		if pane.kind != tabKindSSH {
			continue
		}
		var live *sshproxy.LiveSession
		if pane.conn != nil {
			live = pane.conn.liveSession()
		}
		if pane.host.ID == hostID || slices.Contains(pane.host.JumpIDs, hostID) || (live != nil && live.UsesHost(hostID)) {
			affected = append(affected, pane)
		}
	}
	a.closePanes(affected)
}

func (a *App) requestCloseAllTabs() {
	if !a.unlocked || len(a.tabs) == 0 {
		return
	}
	a.touchActivity()
	a.closeSiblingModals()
	a.closeAllAsk = true
}

func (a *App) renderCloseAllTabsDialog(c *ui.Context) {
	if !a.closeAllAsk {
		return
	}
	res := ui.AlertDialog(c, &a.closeAllAsk,
		a.tr("关闭所有会话？", "Close All Sessions?"),
		a.trf("当前共有 %d 个活跃窗格，关闭后将断开所有 SSH 与本地终端会话。", "%d active panes will be closed and disconnected.", len(a.tabs)),
		a.tr("取消", "Cancel"), a.tr("确认关闭", "Close All"))
	if res == 1 {
		a.touchActivity()
		a.closeAllTabs()
		a.closeAllAsk = false
	} else if res == 0 || res == ui.AlertDismissed {
		a.closeAllAsk = false
	}
}

func (a *App) closeAllTabs() {
	a.closeTerminalFind()
	a.terminalFocus = nil
	a.forwardPanel = nil
	a.closePanes(slices.Clone(a.tabs))
}

func (a *App) terminalFontSize() float32 {
	if a.termFontSize <= 0 {
		return DefaultTerminalFontSize
	}
	return a.termFontSize
}

func (a *App) applyTerminalFontSize() {
	font := a.terminalFont()
	for _, tab := range a.tabs {
		if tab != nil && tab.term != nil {
			tab.term.SetFont(font)
		}
	}
}

func (a *App) zoomTerminalFont(delta float32) {
	if !a.unlocked || delta == 0 {
		return
	}
	cur := a.terminalFontSize()
	next := cur + delta
	if next < MinTerminalFontSize {
		next = MinTerminalFontSize
	}
	if next > MaxTerminalFontSize {
		next = MaxTerminalFontSize
	}
	if next == cur {
		return
	}
	a.touchActivity()
	a.termFontSize = next
	a.applyTerminalFontSize()
	a.saveUIPrefs()
}

func (a *App) resetTerminalFont() {
	if !a.unlocked {
		return
	}
	if a.terminalFontSize() == DefaultTerminalFontSize {
		return
	}
	a.touchActivity()
	a.termFontSize = DefaultTerminalFontSize
	a.applyTerminalFontSize()
	a.saveUIPrefs()
}

func (a *App) clearActiveTerminalScreen() {
	if !a.unlocked {
		return
	}
	active := a.activeSessionTab()
	if active == nil || active.term == nil {
		return
	}
	a.touchActivity()
	active.term.ClearScreen()
}

func (a *App) clearActiveTerminalScrollback() {
	if !a.unlocked {
		return
	}
	active := a.activeSessionTab()
	if active == nil || active.term == nil {
		return
	}
	a.touchActivity()
	active.term.ClearScrollback()
}

func (a *App) reconnectOrRestartActiveTab() {
	if !a.unlocked {
		return
	}
	active := a.activeSessionTab()
	if active == nil || active.closing || (active.status != "idle" && active.status != "error") {
		return
	}
	if active.kind == tabKindLocal {
		a.restartLocalTerminal(active)
		return
	}
	a.reconnectTab(active)
}

func (a *App) closeActivePane() {
	if !a.unlocked {
		return
	}
	active := a.activeSessionTab()
	if active == nil {
		return
	}
	a.touchActivity()
	a.closeTabByID(active.id)
}

func (a *App) closeActiveTab() {
	if !a.unlocked {
		return
	}
	active := a.activeSessionTab()
	if active == nil {
		return
	}
	a.touchActivity()
	a.closeWorkspaceTab(active)
}
