package desktopui

import (
	"strings"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

type forwardPanel struct {
	hostID       int64
	tab          *SessionTab
	live         *sshproxy.LiveSession
	open         bool
	rules        []store.ForwardRule
	busy         map[int64]bool
	deleteRuleID int64
	err          string
	kind         store.ForwardKind
	listen       string
	target       string
	remoteOK     bool
}

func (a *App) openForwardPanel(tab *SessionTab) {
	live := tab.conn.liveSession()
	if live == nil {
		return
	}
	a.touchActivity()
	a.closeSiblingModals()
	p := &forwardPanel{
		tab: tab, hostID: tab.host.ID, live: live, open: true, busy: make(map[int64]bool),
		kind: store.ForwardLocal, listen: "127.0.0.1:0",
		remoteOK: tab.remoteForwardOK,
	}
	a.forwardPanel = p
	a.refreshForwardPanel(p)
}

func (a *App) refreshForwardPanel(p *forwardPanel) {
	var rules []store.ForwardRule
	var err error
	if p.tab == nil {
		rules, err = a.store.AllForwardRules()
	} else {
		rules, err = a.store.ListForwardRules(p.hostID)
	}
	if err != nil {
		p.err = err.Error()
		return
	}
	p.rules, p.err = rules, ""
}

func (a *App) saveForwardRule(p *forwardPanel) {
	a.touchActivity()
	if p.hostID == 0 {
		p.err = a.tr("请先选择已保存的主机", "Select a saved host first.")
		return
	}
	rule := store.ForwardRule{HostID: p.hostID, Kind: p.kind, Listen: strings.TrimSpace(p.listen)}
	if p.kind != store.ForwardDynamic {
		rule.Target = strings.TrimSpace(p.target)
	}
	if err := sshproxy.ValidateForwardRule(rule); err != nil {
		p.err = err.Error()
		return
	}
	if err := a.store.SaveForwardRule(rule); err != nil {
		p.err = err.Error()
		return
	}
	p.target = ""
	p.listen = "127.0.0.1:0"
	a.refreshForwardPanel(p)
	if a.tunnelManager != nil && a.tunnelManager.forwardPanel == p && p.err == "" {
		a.tunnelManager.adding = false
	}
}

func (a *App) runForwardAction(p *forwardPanel, rule store.ForwardRule, start bool) {
	if p.busy[rule.ID] {
		return
	}
	a.touchActivity()
	p.err = ""
	p.deleteRuleID = 0
	p.busy[rule.ID] = true
	go func() {
		var err error
		if start {
			_, err = p.live.StartForward(rule)
		} else {
			p.live.StopForward(rule.ID)
		}
		a.runUI(func() {
			delete(p.busy, rule.ID)
			if a.forwardPanel == p && err != nil {
				p.err = err.Error()
			}
		})
	}()
}

func (a *App) describeForward(rule store.ForwardRule) string {
	switch rule.Kind {
	case store.ForwardLocal:
		return a.trf("本机 %s → 远端 %s", "Local %s → Remote %s", rule.Listen, rule.Target)
	case store.ForwardRemote:
		return a.trf("远端 %s → 本机 %s", "Remote %s → Local %s", rule.Listen, rule.Target)
	default:
		return a.trf("本机 %s → SOCKS5", "Local %s → SOCKS5", rule.Listen)
	}
}

func (a *App) renderForwardPanel(c *ui.Context) {
	p := a.forwardPanel
	if p == nil {
		return
	}
	if !a.unlocked || p.tab != a.activeSessionTab() || p.tab.conn.liveSession() != p.live {
		a.forwardPanel = nil
		return
	}
	palette := colors(c)
	dialog := ui.DialogBase(c, &p.open, func(backdrop, panel ui.Element) {
		styleModalPanel(c, backdrop, panel, 620)
		panel.MaxHeight(640)
		modalHeader(c, a.tr("端口转发 · ", "Port Forwarding · ")+p.tab.promptTarget(p.tab.host.Name), func() { p.open = false })
		hasRemote := p.kind == store.ForwardRemote
		for _, rule := range p.rules {
			if rule.Kind == store.ForwardRemote {
				hasRemote = true
				break
			}
		}
		if hasRemote {
			if ui.Checkbox(c.Key("forward-remote-scope"), &p.remoteOK, a.tr("我已确认远端 SSH 服务允许并遵守回环绑定", "I confirm the remote SSH server allows loopback binding")).Changed() {
				p.tab.remoteForwardOK = p.remoteOK
			}
		}
		errorBanner(c, p.err)
		ui.Scroll(c.Key("forward-rules")).MaxHeight(280).Gap(8).Children(func() {
			if len(p.rules) == 0 {
				ui.Box(c).Padding(14, 12).Radius(8).Background(palette.InputBg).Border(1, palette.Border).Children(func() {
					ui.Text(c, a.tr("暂无转发规则，可在下方添加本地、远程或动态转发。", "No forwarding rules yet. Add a local, remote, or dynamic rule below.")).FontSize(12).TextColor(palette.TextDim)
				})
				return
			}
			for _, rule := range p.rules {
				address, active := p.live.ActiveForward(rule.ID)
				owner, _ := a.sessionForward(rule.ID)
				if a.tunnelRunning(rule.ID) || owner != nil && owner != p.live {
					if subtleButton(c.Key(rule.ID), a.describeForward(rule)+a.tr(" · 管理隧道", " · Manage Tunnel"), 5, 8).Clicked() {
						a.openTunnelManager()
					}
					continue
				}
				busy := p.busy[rule.ID]
				rowBg, rowBorder := palette.InputBg, palette.Border
				if active {
					rowBg = palette.SuccessBg
					rowBorder = palette.SuccessBorder
				}
				ui.Row(c.Key(rule.ID)).Gap(8).Padding(8, 10).Radius(8).Background(rowBg).Border(1, rowBorder).AlignItems(ui.Center).Children(func() {
					dotColor := palette.TextDim
					if active {
						dotColor = palette.Success
					}
					ui.Box(c).Size(7, 7).Radius(999).Background(dotColor).Shrink(0)
					ui.Column(c).Grow(1).Gap(3).Children(func() {
						ui.Text(c, a.describeForward(rule)).SingleLine().TextColor(palette.TextPrimary)
						status := a.tr("已停止", "Stopped")
						statusColor := palette.TextMuted
						switch {
						case busy || (active && address == ""):
							status = a.tr("正在处理…", "Working...")
						case active:
							status = a.trf("运行中 · %s", "Active · %s", address)
							statusColor = palette.Success
						case rule.Kind == store.ForwardRemote && !p.remoteOK:
							status = a.tr("已停止 · 请先勾选上方远端回环绑定确认", "Stopped · Confirm remote loopback binding above")
							statusColor = palette.Warn
						}
						ui.Text(c, status).FontSize(11).TextColor(statusColor)
					})
					if active {
						if address != "" && subtleButton(c, a.tr("复制地址", "Copy"), 4, 8).Clicked() {
							c.Services().WriteClipboard(address)
							a.pushToast(a.tr("已复制监听地址", "Address copied"), address, "info")
						}
						if applyDisabledButton(subtleButton(c, a.tr("停止", "Stop"), 4, 9), busy).Clicked() {
							a.runForwardAction(p, rule, false)
						}
					} else {
						if applyDisabledButton(glowPrimaryButton(c, a.tr("启动", "Start"), 4, 9), busy || (rule.Kind == store.ForwardRemote && !p.remoteOK)).Clicked() {
							a.runForwardAction(p, rule, true)
						}
						if p.deleteRuleID == rule.ID {
							if applyDisabledButton(dangerActionButton(c, a.tr("确认移除", "Remove"), 4, 9), busy).Clicked() {
								p.deleteRuleID = 0
								if err := a.store.DeleteForwardRule(rule.HostID, rule.ID); err != nil {
									p.err = err.Error()
								} else {
									a.refreshForwardPanel(p)
								}
							}
							if applyDisabledButton(subtleButton(c, a.tr("取消", "Cancel"), 4, 8), busy).Clicked() {
								p.deleteRuleID = 0
							}
						} else if applyDisabledButton(dangerActionButton(c, a.tr("移除规则", "Remove"), 4, 9), busy).Clicked() {
							p.deleteRuleID = rule.ID
						}
					}
				})
			}
		})
		ui.Divider(c).Background(palette.Divider)
		ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
			ui.Text(c, a.tr("新建规则", "New Rule")).FontSize(12).Bold().TextColor(palette.TextSecondary)
			if subtleButton(c, a.tr("后台隧道…", "Background Tunnels..."), 4, 8).Clicked() {
				a.openTunnelManager()
			}
		})
		a.renderForwardFields(c, p)
	})
	if dialog.Dismissed() || !p.open {
		a.forwardPanel = nil
	}
}

func (a *App) renderForwardFields(c *ui.Context, p *forwardPanel) {
	ui.RadioGroup(c, func() {
		ui.Radio(c, &p.kind, store.ForwardLocal, a.tr("本地 (-L)", "Local (-L)"))
		ui.Radio(c, &p.kind, store.ForwardRemote, a.tr("远程 (-R)", "Remote (-R)"))
		ui.Radio(c, &p.kind, store.ForwardDynamic, a.tr("动态 (-D)", "Dynamic (-D)"))
	}).Row().Gap(9)
	listenLabel := a.tr("本机回环监听地址", "Local Listen Address")
	listenTip := a.tr("本机其他进程也能访问本机回环监听", "Accessible to local processes on loopback")
	targetLabel := a.tr("远端目标主机:端口", "Remote Target host:port")
	if p.kind == store.ForwardRemote {
		listenLabel = a.tr("远端回环监听地址", "Remote Listen Address")
		listenTip = a.tr("在 SSH 服务端打开回环监听端口并转发回本机目标", "Opens a loopback listener on the SSH server")
		targetLabel = a.tr("本机目标主机:端口", "Local Target host:port")
	}
	ui.Field(c, listenLabel, func() {
		if ui.TextInput(c.Key("forward-listen"), &p.listen).Placeholder(a.tr("127.0.0.1:0（0 自动分配）", "127.0.0.1:0 (auto port)")).Tooltip(listenTip).Submitted() {
			a.saveForwardRule(p)
		}
	})
	if p.kind != store.ForwardDynamic {
		ui.Field(c, targetLabel, func() {
			if ui.TextInput(c.Key("forward-target"), &p.target).Placeholder(a.tr("主机:端口", "host:port")).Submitted() {
				a.saveForwardRule(p)
			}
		})
	}
	ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
		if glowPrimaryButton(c, a.tr("保存规则", "Save Rule"), 5, 12).Clicked() {
			a.saveForwardRule(p)
		}
	})
}
