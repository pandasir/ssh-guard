package desktopui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"sync/atomic"
	"time"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

type tunnelDialog struct {
	*forwardPanel
	adding bool
}

type backgroundTunnel struct {
	cancel   context.CancelFunc
	hostIDs  []int64
	status   atomic.Pointer[tunnelStatus]
	stopping bool // UI thread only. Keep the rule reserved through listener close.
}

func (t *backgroundTunnel) stop() {
	t.stopping = true
	t.cancel()
}

type tunnelStatus struct {
	address string
	retry   bool
	failure error
}

func supportsBackground(h store.Host) bool {
	return h.ID != 0 && canConnectHost(&h) && !h.IsJumpServer && h.RouteMode != store.RoutePTYJump
}

func (a *App) backgroundConfig(host *store.Host) sshproxy.BridgeConfig {
	return sshproxy.BridgeConfig{
		Host: host, Store: a.store, Vault: a.vault, ClientIP: "desktop-local", JumpPool: a.jumpPool, DialConn: a.dialConnFn,
		OnChallenge: func(ctx context.Context, challenge sshproxy.AuthChallenge) ([]string, error) {
			return a.waitForAuthDialog(ctx, 0, 0, &authChallengeDialog{background: true, challenge: challenge})
		},
	}
}

func (a *App) stopBackgroundWork() {
	a.closeFleet()
	a.closeAIFailure()
	a.forgetAllConversations()
	a.closeRecordingSummary()
	a.closeTerminalAI()
	a.closeAISettings()
	a.closeTmuxDialog()
	a.tunnelManager = nil
	for _, t := range a.tunnels {
		t.stop()
	}
	a.tunnels = nil
	a.jumpAuthQueue = slices.DeleteFunc(a.jumpAuthQueue, func(d *authChallengeDialog) bool {
		if !d.background {
			return false
		}
		clear(d.answers)
		close(d.result)
		return true
	})
}

func (a *App) stopHostTunnels(id int64) {
	for key, t := range a.tunnels {
		if !slices.Contains(t.hostIDs, id) {
			continue
		}
		if t.status.Load().failure != nil {
			delete(a.tunnels, key)
		} else {
			t.stop()
		}
	}
}

func (a *App) tunnelRunning(id int64) bool {
	t := a.tunnels[id]
	return t != nil && t.status.Load().failure == nil
}

func (a *App) sessionForward(id int64) (*sshproxy.LiveSession, string) {
	for _, tab := range a.tabs {
		if tab.conn != nil {
			if live := tab.conn.liveSession(); live != nil {
				if address, running := live.ActiveForward(id); running {
					return live, address
				}
			}
		}
	}
	return nil, ""
}

func (a *App) startConfiguredTunnels() {
	rules, err := a.store.AllForwardRules()
	if err != nil {
		a.pushToast(a.tr("后台隧道", "Background Tunnels"), err.Error(), "error")
		return
	}
	for _, rule := range rules {
		if rule.AutoStart {
			if err := a.startTunnel(rule); err != nil {
				a.pushToast(a.tr("后台隧道", "Background Tunnels"), err.Error(), "error")
			}
		}
	}
}

func (a *App) startTunnel(rule store.ForwardRule) error {
	session, _ := a.sessionForward(rule.ID)
	if !a.unlocked || a.tunnelRunning(rule.ID) || session != nil {
		return errors.New(a.tr("隧道不可用或已启动", "Tunnel unavailable or already active"))
	}
	if err := sshproxy.ValidateForwardRule(rule); err != nil {
		return err
	}
	host, err := a.store.GetHost(rule.HostID)
	if err != nil {
		return err
	}
	if !supportsBackground(*host) {
		return errors.New(a.tr("请先配置可独立连接的 SSH 主机", "Configure a direct SSH channel first."))
	}
	route, err := a.store.ResolveRoute(context.Background(), *host)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	t := &backgroundTunnel{cancel: cancel}
	for _, h := range route {
		t.hostIDs = append(t.hostIDs, h.ID)
	}
	t.status.Store(&tunnelStatus{})
	if a.tunnels == nil {
		a.tunnels = make(map[int64]*backgroundTunnel)
	}
	a.tunnels[rule.ID] = t
	cfg := a.backgroundConfig(host)
	epoch := a.unlockEpoch.Load()
	a.trackTeardown(func() {
		defer cancel()
		err := t.run(ctx, cfg, rule)
		// Vault teardown waits for this worker on the UI thread. Dispatch
		// cleanup without making the worker wait for that same thread.
		go a.runUIEpoch(epoch, func() {
			if a.tunnels[rule.ID] != t {
				return
			}
			if t.stopping || err == nil {
				delete(a.tunnels, rule.ID)
				return
			}
			t.status.Store(&tunnelStatus{failure: err})
			a.pushToast(a.tr("后台隧道已停止", "Background tunnel stopped"), host.Name+" · "+err.Error(), "error")
		})
	})
	return nil
}

func retryTunnelDial(err error) bool {
	if errors.Is(err, sshproxy.ErrAuthenticationSetup) || errors.Is(err, context.Canceled) {
		return false
	}
	// SSH also wraps a lost connection during version exchange in
	// "handshake failed". Inspect the underlying transport error first.
	var network net.Error
	if errors.As(err, &network) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.ErrClosedPipe) {
		return true
	}
	return !isNonRetryableDialError(err)
}

// Closing a terminal never tears down this transport. Loss of the independent
// transport retries with backoff. Authentication, trust and bind errors stop it.
func (t *backgroundTunnel) run(ctx context.Context, cfg sshproxy.BridgeConfig, rule store.ForwardRule) error {
	delay := time.Second
	for ctx.Err() == nil {
		rules, err := cfg.Store.ListForwardRules(rule.HostID)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(rules, func(r store.ForwardRule) bool {
			return r.ID == rule.ID && r.Kind == rule.Kind && r.Listen == rule.Listen && r.Target == rule.Target
		}) {
			return store.ErrNotFound
		}
		current, err := cfg.Store.GetHost(rule.HostID)
		if err != nil {
			return err
		}
		if !current.SameSSHRoute(*cfg.Host) || !supportsBackground(*current) {
			return store.ErrNotFound
		}
		cfg.Host = current
		live, err := sshproxy.DialTransport(ctx, cfg)
		if err == nil {
			stop := context.AfterFunc(ctx, func() { _ = live.Close() })
			addr, startErr := live.StartForward(rule)
			if startErr == nil {
				t.status.Store(&tunnelStatus{address: addr})
				currentName := current.Name
				detail := fmt.Sprintf("rule=%d session=%s", rule.ID, live.SessionID())
				cfg.Store.AddAuditLog(rule.HostID, currentName, "TUNNEL_START", "INFO", cfg.ClientIP, detail)
				select {
				case <-ctx.Done():
				case <-live.Done():
				case <-live.ForwardDone(rule.ID):
				}
				cfg.Store.AddAuditLog(rule.HostID, currentName, "TUNNEL_STOP", "INFO", cfg.ClientIP, detail)
				delay = time.Second
			}
			stop()
			_ = live.Close()
			if startErr != nil {
				return startErr
			}
		} else if !retryTunnelDial(err) {
			return err
		}
		t.status.Store(&tunnelStatus{retry: true})
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
		delay = min(30*time.Second, delay*2)
	}
	return ctx.Err()
}

func (a *App) openTunnelManager() {
	if !a.unlocked || a.hasSecurityPromptOpen(a.activeSessionTab()) {
		return
	}
	a.touchActivity()
	a.closeSiblingModals()
	p := &forwardPanel{open: true, kind: store.ForwardLocal, listen: "127.0.0.1:0", busy: make(map[int64]bool)}
	if tab := a.activeSessionTab(); tab != nil && supportsBackground(tab.host) {
		p.hostID = tab.host.ID
	}
	a.refreshForwardPanel(p)
	a.tunnelManager = &tunnelDialog{forwardPanel: p, adding: len(p.rules) == 0}
}

func (a *App) renderTunnelManager(c *ui.Context) {
	d := a.tunnelManager
	if d == nil {
		return
	}
	palette := colors(c)
	modal := ui.DialogBase(c.Key(d), &d.open, func(backdrop, panel ui.Element) {
		styleModalPanel(c, backdrop, panel, 720)
		modalHeader(c, a.tr("后台隧道", "Background Tunnels"), func() { d.open = false })
		errorBanner(c, d.err)
		hosts := make(map[int64]string)
		var choices []store.HostLabel
		for _, h := range a.hosts {
			hosts[h.ID] = h.Name
			if supportsBackground(h) {
				choices = append(choices, store.HostLabel{ID: h.ID, Name: h.Name + " · " + formatHostEndpoint(h)})
			}
		}
		if d.adding {
			labelPicker(c.Key("tunnel-host"), &d.hostID, []store.HostLabel{{Name: a.tr("选择主机", "Select Host")}}, choices)
			a.renderForwardFields(c, d.forwardPanel)
			if subtleButton(c, a.tr("返回", "Back"), 4, 9).Clicked() {
				d.adding = false
				d.err = ""
			}
			return
		}
		if slices.ContainsFunc(d.rules, func(r store.ForwardRule) bool { return r.Kind == store.ForwardRemote }) {
			ui.Checkbox(c.Key("tunnel-remote"), &d.remoteOK, a.tr("我已确认远端 SSH 服务允许并遵守回环绑定", "I confirm the remote SSH server allows loopback binding"))
		}
		ui.Scroll(c.Key("tunnel-list")).MaxHeight(390).Gap(6).Children(func() {
			for _, rule := range d.rules {
				ui.Row(c.Key(rule.ID)).FillWidth().Padding(8, 10).Radius(7).Background(palette.InputBg).Gap(8).AlignItems(ui.Center).Children(func() {
					a.renderTunnelRow(c.Key(rule.ID), d, rule, hosts[rule.HostID])
				})
			}
		})
		if glowPrimaryButton(c, a.tr("新建隧道", "New Tunnel"), 5, 10).Clicked() {
			d.err = ""
			d.adding = true
			d.deleteRuleID = 0
		}
	})
	if modal.Dismissed() || !d.open {
		a.tunnelManager = nil
	}
}

func (a *App) renderTunnelRow(c *ui.Context, d *tunnelDialog, r store.ForwardRule, name string) {
	palette := colors(c)
	label := a.tr("已停止", "Stopped")
	fg := palette.TextMuted
	t := a.tunnels[r.ID]
	active := a.tunnelRunning(r.ID)
	address := ""
	session, sessionAddr := a.sessionForward(r.ID)
	stopping := d.busy[r.ID] || active && t.stopping
	switch {
	case stopping:
		label = a.tr("正在停止…", "Stopping…")
	case active:
		status := t.status.Load()
		address = status.address
		switch {
		case status.retry:
			label = a.tr("正在重连…", "Reconnecting…")
			fg = palette.Warn
		case address != "":
			label = address
			fg = palette.Success
		default:
			label = a.tr("正在连接…", "Connecting…")
		}
	case session != nil:
		// A successful foreground start supersedes a previous background
		// failure for this same rule, including after the foreground stop.
		delete(a.tunnels, r.ID)
		address = sessionAddr
		label = a.tr("正在连接…", "Connecting…")
		if address != "" {
			label = a.tr("会话内运行 · ", "In session · ") + address
			fg = palette.Success
		}
	case t != nil:
		label = t.status.Load().failure.Error()
		fg = palette.Danger
	}
	if active || session != nil {
		c.After(400 * time.Millisecond)
	}
	ui.Column(c).Grow(1).Shrink(1).Gap(3).Children(func() {
		ui.Text(c, name+" · "+a.describeForward(r)).SingleLine().TruncateMiddle().FontSize(12)
		ui.Text(c, label).SingleLine().TruncateMiddle().FontSize(11.5).TextColor(fg).Tooltip(label)
	})
	needsConsent := r.Kind == store.ForwardRemote && !d.remoteOK
	auto := r.AutoStart
	if ui.Checkbox(c.Key("auto"), &auto, a.tr("解锁自启", "On unlock")).Disabled(needsConsent && !auto).Changed() {
		if err := a.store.SetForwardAutoStart(r, auto); err != nil {
			d.err = err.Error()
		} else {
			a.refreshForwardPanel(d.forwardPanel)
		}
	}
	if address != "" && subtleButton(c, a.tr("复制地址", "Copy"), 4, 7).Clicked() {
		c.Services().WriteClipboard(address)
	}
	if active || session != nil || stopping {
		if applyDisabledButton(subtleButton(c, a.tr("停止", "Stop"), 4, 8), stopping).Clicked() {
			if active {
				t.stop()
			} else {
				d.busy[r.ID] = true
				epoch := a.unlockEpoch.Load()
				go func() {
					session.StopForward(r.ID)
					a.runUIEpoch(epoch, func() { delete(d.busy, r.ID) })
				}()
			}
		}
		return
	}
	if d.deleteRuleID == r.ID {
		if dangerActionButton(c, a.tr("确认移除", "Remove"), 4, 8).Clicked() {
			if err := a.store.DeleteForwardRule(r.HostID, r.ID); err != nil {
				d.err = err.Error()
			} else {
				delete(a.tunnels, r.ID)
				a.refreshForwardPanel(d.forwardPanel)
			}
			d.deleteRuleID = 0
		}
		if subtleButton(c, a.tr("取消", "Cancel"), 4, 7).Clicked() {
			d.deleteRuleID = 0
		}
		return
	}
	if applyDisabledButton(glowPrimaryButton(c, a.tr("启动", "Start"), 4, 9), needsConsent).Clicked() {
		d.err = ""
		if err := a.startTunnel(r); err != nil {
			d.err = err.Error()
		}
	}
	if subtleButton(c, a.tr("移除", "Remove"), 4, 7).Clicked() {
		d.deleteRuleID = r.ID
	}
}
