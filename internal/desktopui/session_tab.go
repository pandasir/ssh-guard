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
	broadcast  func(p []byte) bool

	outMu     sync.Mutex
	outCond   *sync.Cond
	outBuf    bytes.Buffer
	outClosed bool

	mu     sync.Mutex
	cols   int
	rows   int
	cellW  int
	cellH  int
	live   *sshproxy.LiveSession
	closed bool

	closeOnce sync.Once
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
		_, _ = tc.outBuf.WriteString(text)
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
				for tc.outBuf.Len() >= tabConnMaxBuf && !tc.outClosed {
					tc.outCond.Wait()
				}
				if tc.outClosed {
					tc.outMu.Unlock()
					_ = live.Close()
					return
				}
				_, _ = tc.outBuf.Write(buf[:n])
				tc.outCond.Broadcast()
				tc.outMu.Unlock()
			}
			if err != nil {
				break
			}
		}

		tc.mu.Lock()
		isCurrent := tc.live == live
		if isCurrent {
			tc.live = nil
		}
		closed := tc.closed
		tc.mu.Unlock()

		_ = live.Close()
		if isCurrent && !closed && onEnded != nil {
			onEnded()
		}
	}()
}

// Detach closes any currently attached LiveSession while keeping the terminal view open.
func (tc *TabConn) Detach() {
	tc.mu.Lock()
	old := tc.live
	tc.live = nil
	tc.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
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
	n, err := tc.outBuf.Read(p)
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
	if tc.broadcast != nil && tc.broadcast(p) {
		return len(p), nil
	}
	return tc.writeDirect(p)
}

func (tc *TabConn) writeDirect(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if tc.onActivity != nil {
		tc.onActivity()
	}
	tc.mu.Lock()
	live := tc.live
	closed := tc.closed
	tc.mu.Unlock()
	if closed {
		return 0, io.ErrClosedPipe
	}
	if live == nil {
		// Discard keystrokes while connecting or disconnected without killing terminal's inputQueue.
		return len(p), nil
	}
	if _, err := live.Write(p); err != nil {
		// Ignore transient write errors on disconnect so inputQueue stays alive for in-tab reconnect.
		return len(p), nil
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

func (tc *TabConn) Close() error {
	tc.closeOnce.Do(func() {
		tc.mu.Lock()
		tc.closed = true
		live := tc.live
		tc.live = nil
		tc.mu.Unlock()

		if live != nil {
			_ = live.Close()
		}

		tc.outMu.Lock()
		tc.outClosed = true
		if tc.outBuf.Len() == 0 && tc.outBuf.Cap() > tabConnShrinkThreshold {
			tc.outBuf = bytes.Buffer{}
		}
		tc.outCond.Broadcast()
		tc.outMu.Unlock()
	})
	return nil
}

// SessionTab owns one terminal pane and its connection. Panes grouped in a
// workspace tab keep distinct IDs, dial generations and terminal resources.
type SessionTab struct {
	id              int
	workspace       *terminalWorkspaceTab
	kind            tabKind
	title           string
	shellTitle      string
	host            store.Host
	conn            *TabConn
	term            *terminal.Terminal
	status          string // "connecting", "connected", "error", "idle"
	statusText      string
	notifyState     string // "", "ok", "err", "info"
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
	remoteForwardOK bool
	snippet         *paneSnippetOperation
	snippetDone    <-chan struct{}
	ephemeral      bool
	ephemeralPass  []byte
	ephemeralTrust *store.KnownHost

	localGen          uint64
	localClosed       *atomic.Bool
	highlightOverride string
	highlighter       *paneHighlighter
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

func (tab *SessionTab) countKey() string {
	if tab.kind == tabKindLocal {
		return "local:" + tab.displayName()
	}
	return fmt.Sprintf("ssh:%d", tab.host.ID)
}

func (tab *SessionTab) stripLabel(seen int) string {
	label := tab.displayName()
	if seen > 1 {
		label = fmt.Sprintf("%s #%d", label, seen)
	}
	return label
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

func (a *App) connectHost(hostID int64) {
	a.touchActivity()
	host, err := a.store.GetHost(hostID)
	if err != nil {
		a.pushToast("连接失败", "读取主机配置失败: "+err.Error(), "error")
		return
	}
	tab, err := a.newSSHPane(*host)
	if err != nil {
		a.pushToast("终端初始化失败", err.Error(), "error")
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
	tab.statusText = fmt.Sprintf("正在连接 %s", formatHostEndpoint(host))
	tab.ephemeral = true
	tab.ephemeralPass = tempPass
	a.addWorkspaceTab(tab)
	a.startTabDial(tab)
	return nil
}

func (a *App) newSSHPane(host store.Host) (*SessionTab, error) {
	if err := a.ensureTerminalRuntime(); err != nil {
		return nil, err
	}
	a.nextTabSeq++
	tabID := a.nextTabSeq
	tc := newTabConn(a.touchActivity)
	termTheme := a.terminalTheme()
	term, err := terminal.New(terminal.Options{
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
	})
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
	tc.broadcast = func(p []byte) bool {
		ws := tab.workspace
		if ws == nil || !ws.syncInput.Load() {
			return false
		}
		panes := ws.snapshotSyncPanes()
		if len(panes) < 2 {
			return false
		}
		for _, target := range panes {
			if target == nil || target.conn == nil {
				continue
			}
			cp := make([]byte, len(p))
			copy(cp, p)
			_, _ = target.conn.writeDirect(cp)
		}
		return true
	}
	a.attachTabHighlighter(tab)
	return tab, nil
}

func (a *App) newLocalTerminalInstance(tabID int, gen uint64, closed *atomic.Bool) (*terminal.Terminal, error) {
	home, _ := os.UserHomeDir()
	termTheme := a.terminalTheme()
	return terminal.New(terminal.Options{
		Dir:              home,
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
	})
}

// openLocalTerminal opens a local login shell in the same native Ghostty tab
// workspace. It deliberately bypasses the SSH session core, recordings, audit
// logs, TOFU checks, and command guard.
func (a *App) openLocalTerminal() {
	a.touchActivity()
	if !a.unlocked {
		return
	}
	if err := a.ensureTerminalRuntime(); err != nil {
		a.pushToast("终端运行库初始化失败", err.Error(), "error")
		return
	}

	tabID := a.nextTabSeq + 1
	localSeq := a.nextLocalSeq + 1
	gen := uint64(1)
	closed := &atomic.Bool{}

	term, err := a.newLocalTerminalInstance(tabID, gen, closed)
	if err != nil {
		a.pushToast("本地终端初始化失败", err.Error(), "error")
		return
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
		statusText:  "已就绪",
		localGen:    gen,
		localClosed: closed,
	}
	a.attachTabHighlighter(tab)
	a.addWorkspaceTab(tab)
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
	newTerm, err := a.newLocalTerminalInstance(tab.id, newGen, newClosed)
	if err != nil {
		a.pushToast("本地终端重启失败", err.Error(), "error")
		return
	}

	if tab.localClosed != nil {
		tab.localClosed.Store(true)
	}
	a.closeFindForTab(tab)
	if tab.term != nil {
		_ = tab.term.Close()
	}

	tab.localGen = newGen
	tab.localClosed = newClosed
	tab.term = newTerm
	tab.shellTitle = ""
	tab.status = "connected"
	tab.statusText = "已就绪"
	a.attachTabHighlighter(tab)
	if a.activeSessionTab() == tab {
		a.terminalFocus = newTerm
	}
	debug.FreeOSMemory()
}

// localTerminalTitleChanged updates the status bar title of an active local tab
// when its shell emits an OSC title update, ignoring stale callbacks.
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
		tab.statusText = "已就绪"
	}
}

// localTerminalExited updates a surviving local tab after its shell exits. It
// ignores callbacks that race with tab close, restart, or vault teardown.
func (a *App) localTerminalExited(tabID int, gen uint64, code int) {
	tab := a.findTabByID(tabID)
	if tab == nil || tab.closing || tab.kind != tabKindLocal || tab.localGen != gen {
		return
	}
	tab.status = "idle"
	switch {
	case code < 0:
		tab.statusText = "启动失败"
	case code == 0:
		tab.statusText = "本地会话已结束"
	default:
		tab.statusText = fmt.Sprintf("本地会话已结束 (退出码 %d)", code)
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
	a.cancelAutoReconnect(tab)
	if tab.status == "connecting" && tab.dialCancel == nil {
		tab.status = "idle"
		tab.statusText = a.tr("已取消自动重连", "Auto-reconnect canceled")
		if tab.conn != nil {
			tab.conn.WriteLocal(a.tr("\x1b[36m[SSH-Guard]\x1b[0m 已取消自动重连\r\n", "\x1b[36m[SSH-Guard]\x1b[0m Auto-reconnect canceled\r\n"))
		}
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
		tab.host = *fresh
	}
	if tab.dialCancel != nil {
		tab.dialCancel()
		tab.dialCancel = nil
	}
	a.closeFindForTab(tab)
	a.cancelPaneSnippet(tab)
	a.closeRemoteTextEditor(tab.remoteFiles)
	a.cancelSFTPFollow(tab.remoteFiles)
	tab.clearAuthPrompt()
	tab.clearGuardPrompt()
	a.removeTofuForTab(tab.id)
	tab.remoteFiles = nil
	tab.conn.Detach()
	if tab.dialDone != nil {
		oldDone := tab.dialDone
		tab.dialDone = nil
		a.trackTeardown(func() {
			<-oldDone
		})
	}
	tab.status = "connecting"
	tab.statusText = a.trf("正在重连 %s", "Reconnecting to %s", formatHostEndpoint(tab.host))
	tab.conn.WriteLocal("\r\n")
	if a.activeSessionTab() == tab {
		a.terminalFocus = tab.term
	}
	a.startTabDial(tab)
}

func (a *App) startTabDial(tab *SessionTab) {
	tab.hardwareWaiting = false
	ctx, cancel := context.WithCancel(context.Background())
	tab.dialCancel = cancel
	dialDone := make(chan struct{})
	tab.dialDone = dialDone
	tab.dialAttempt++
	attempt := tab.dialAttempt
	epoch := a.unlockEpoch.Load()
	hostCopy := tab.host
	tabID := tab.id
	tc := tab.conn
	sweepSignal := a.recordingSweepSignal
	var hardwareStatusSequence atomic.Uint64
	var directoryUpdateQueued atomic.Bool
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
			JumpPool:          a.jumpPool,
			EphemeralPassword: ephemPassCopy,
			EphemeralTrust:    ephemTrustCopy,
			DialConn:          a.dialConnFn,
			OnChallenge: func(promptCtx context.Context, challenge sshproxy.AuthChallenge) ([]string, error) {
				return a.promptSSHAuthentication(promptCtx, tabID, attempt, challenge)
			},
			OnStatus: func(status string) {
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
						cur.statusText = "等待硬件签名，请按设备要求操作"
					} else {
						cur.statusText = "正在验证 SSH 认证"
					}
				})
			},
			OnRecordingFinished: func() { signalRecordingSweep(sweepSignal) },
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
				if ev.Duration < longCommandNotifyThreshold {
					return
				}
				go a.runUI(func() {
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
			var untrusted *sshproxy.HostKeyUntrustedError
			if errors.As(err, &untrusted) {
				tc.WriteLocal("\x1b[33m[SSH-Guard]\x1b[0m 首次连接该主机，等待确认公钥指纹 (TOFU)...\r\n")
				a.runUI(func() {
					cur := a.findTabByID(tabID)
					if cur == nil || cur.closing || cur.dialAttempt != attempt || ctx.Err() != nil {
						return
					}
					cur.hardwareWaiting = false
					a.cancelAutoReconnect(cur)
					cur.status = "error"
					a.clearPastePreviewForTab(cur.id)
					cur.statusText = a.tr("等待首次指纹信任 (TOFU)", "Waiting for host key verification (TOFU)")
					a.enqueueTofu(&tofuItem{
						tabID:        tabID,
						attempt:      attempt,
						endpoint:     untrusted.Endpoint,
						keyType:      untrusted.KeyType,
						fingerprint:  untrusted.Fingerprint,
						publicKeyB64: untrusted.PublicKeyBase64,
						message:      "首次连接该主机，请核对公钥指纹（TOFU 验证）。",
						isMismatch:   false,
					})
				})
				return
			}
			var mismatch *sshproxy.HostKeyMismatchError
			if errors.As(err, &mismatch) {
				tc.WriteLocal("\x1b[1;31m[SSH-Guard 安全阻断]\x1b[0m 检测到主机公钥指纹变更 (疑似 MITM)！\r\n")
				a.runUI(func() {
					cur := a.findTabByID(tabID)
					if cur == nil || cur.closing || cur.dialAttempt != attempt || ctx.Err() != nil {
						return
					}
					cur.hardwareWaiting = false
					a.cancelAutoReconnect(cur)
					cur.status = "error"
					a.clearPastePreviewForTab(cur.id)
					cur.statusText = a.tr("安全阻断：检测到主机公钥变更 (疑似 MITM)", "Blocked: host key changed (possible MITM)")
					a.enqueueTofu(&tofuItem{
						tabID:        tabID,
						attempt:      attempt,
						endpoint:     mismatch.Endpoint,
						keyType:      mismatch.ActualKeyType,
						fingerprint:  mismatch.ActualFP,
						publicKeyB64: mismatch.ActualPubKeyB64,
						expectedFP:   mismatch.ExpectedFP,
						message:      "警告：目标主机公钥指纹与已信任记录不一致，可能遭遇中间人攻击 (MITM)！连接已阻断。若确认是服务器重装系统导致，可点击下方按钮覆盖信任新指纹。",
						isMismatch:   true,
					})
				})
				return
			}
			tc.WriteLocal(fmt.Sprintf("\r\n\x1b[1;31m[%s]\x1b[0m %s\r\n", a.tr("错误", "Error"), err.Error()))
			a.runUI(func() {
				cur := a.findTabByID(tabID)
				if cur == nil || cur.closing || cur.dialAttempt != attempt || ctx.Err() != nil {
					return
				}
				cur.hardwareWaiting = false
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
				a.cancelPaneSnippet(cur)
				a.closeRemoteTextEditor(cur.remoteFiles)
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
			if cur == nil || cur.closing || cur.dialAttempt != attempt || ctx.Err() != nil {
				return
			}
			cur.hardwareWaiting = false
			a.cancelAutoReconnect(cur)
			cur.status = "connected"
			cur.statusText = formatHostEndpoint(hostCopy)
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
		if previous := a.activeSessionTab(); previous != nil {
			a.cancelPaneSnippet(previous)
			a.closeRemoteTextEditor(previous.remoteFiles)
			a.cancelSFTPFollow(previous.remoteFiles)
		}
		a.closeTerminalFind()
		a.terminalFocus = nil
		a.activeTab = index
	}
	if pane := a.activeSessionTab(); pane != nil {
		pane.notifyState = ""
		if pane.workspace != nil {
			pane.workspace.active = pane
		}
	}
}

func (a *App) isTabInActiveWorkspace(tab *SessionTab) bool {
	active := a.activeSessionTab()
	if tab == nil || active == nil {
		return false
	}
	if tab == active {
		return true
	}
	return tab.workspace != nil && tab.workspace == active.workspace
}

func (a *App) handleCommandCompletion(tab *SessionTab, ev sshproxy.CommandCompletion) {
	if !a.unlocked || tab == nil || tab.closing || ev.Duration < longCommandNotifyThreshold {
		return
	}
	if a.isTabInActiveWorkspace(tab) {
		return
	}
	state := "ok"
	level := "success"
	detail := fmt.Sprintf("耗时 %s", ev.Duration.Round(time.Second))
	if ev.HasCode && ev.ExitCode != 0 {
		state = "err"
		level = "error"
		detail = fmt.Sprintf("退出码 %d · 耗时 %s", ev.ExitCode, ev.Duration.Round(time.Second))
	}
	if tab.notifyState != "err" || state == "err" {
		tab.notifyState = state
	}
	if a.termPrefs.NotifyLongCmd {
		a.pushToast(tab.displayName()+" 命令已完成", detail, level)
	}
}

func (a *App) handleTerminalBellOrNotify(tabID int, title, body string) {
	if !a.unlocked {
		return
	}
	tab := a.findTabByID(tabID)
	if tab == nil || tab.closing || a.isTabInActiveWorkspace(tab) {
		return
	}
	if tab.notifyState == "" {
		tab.notifyState = "info"
	}
	if a.termPrefs.NotifyLongCmd && (strings.TrimSpace(title) != "" || strings.TrimSpace(body) != "") {
		a.pushToast(tab.displayName()+" 终端提醒", "后台标签有新通知", "info")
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
		a.cancelAutoReconnect(pane)
		a.cancelPaneSnippet(pane)
		a.closeRemoteTextEditor(pane.remoteFiles)
		a.cancelSFTPFollow(pane.remoteFiles)
		a.closeFindForTab(pane)
		a.clearPastePreviewForTab(pane.id)
		if a.terminalFocus == pane.term {
			a.terminalFocus = nil
		}
		if a.forwardPanel != nil && a.forwardPanel.tab == pane {
			a.forwardPanel = nil
		}
		pane.clearAuthPrompt()
		pane.clearGuardPrompt()
		if pane.kind == tabKindLocal && pane.localClosed != nil {
			pane.localClosed.Store(true)
		}
		if pane.dialCancel != nil {
			pane.dialCancel()
			pane.dialCancel = nil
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
	}
	if a.openLocalTabCount() == 0 {
		a.nextLocalSeq = 0
	}

	pendingSFTP := startSFTPCleanup(panes)
	var asyncPanes []*SessionTab
	for _, pane := range panes {
		if pane.conn != nil {
			_ = pane.conn.Close()
		}
		if pane.snippetDone != nil && !chanReady(pane.snippetDone) ||
			pane.dialDone != nil && !chanReady(pane.dialDone) ||
			len(pendingSFTP) > 0 {
			asyncPanes = append(asyncPanes, pane)
			continue
		}
		pane.snippetDone = nil
		pane.dialDone = nil
		if pane.term != nil {
			_ = pane.term.Close()
			pane.term = nil
		}
	}
	if len(asyncPanes) > 0 || len(pendingSFTP) > 0 {
		a.trackTeardown(func() {
			waitSFTPCleanup(pendingSFTP)
			for _, pane := range asyncPanes {
				if pane.snippetDone != nil {
					<-pane.snippetDone
					pane.snippetDone = nil
				}
				if pane.dialDone != nil {
					<-pane.dialDone
					pane.dialDone = nil
				}
				if pane.term != nil {
					_ = pane.term.Close()
					pane.term = nil
				}
			}
			debug.FreeOSMemory()
		})
		return
	}
	debug.FreeOSMemory()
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
		if pane.host.ID == hostID || (live != nil && live.UsesHost(hostID)) {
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
