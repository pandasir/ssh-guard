package desktopui

import (
	"fmt"
	"strings"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

type forwardPanel struct {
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
		tab: tab, live: live, open: true, busy: make(map[int64]bool),
		kind: store.ForwardLocal, listen: "127.0.0.1:0",
		remoteOK: tab.remoteForwardOK,
	}
	a.forwardPanel = p
	a.refreshForwardPanel(p)
}

func (a *App) refreshForwardPanel(p *forwardPanel) {
	rules, err := a.store.ListForwardRules(p.tab.host.ID)
	if err != nil {
		p.err = err.Error()
		return
	}
	p.rules, p.err = rules, ""
}

func (a *App) saveForwardRule(p *forwardPanel) {
	a.touchActivity()
	rule := store.ForwardRule{HostID: p.tab.host.ID, Kind: p.kind, Listen: strings.TrimSpace(p.listen)}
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

func describeForward(rule store.ForwardRule) string {
	switch rule.Kind {
	case store.ForwardLocal:
		return "本机 " + rule.Listen + " → SSH 端访问 " + rule.Target
	case store.ForwardRemote:
		return "SSH 端 " + rule.Listen + " → 本机访问 " + rule.Target
	default:
		return "本机 " + rule.Listen + " → SSH 端访问 SOCKS5 目标"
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
	dialog := ui.DialogBase(c, &p.open, func(backdrop, panel ui.Element) {
		styleModalPanel(backdrop, panel, 620)
		panel.MaxHeight(640)
		modalHeader(c, "端口转发 · "+p.tab.promptTarget(p.tab.host.Name), func() { p.open = false })
		hasRemote := p.kind == store.ForwardRemote
		for _, rule := range p.rules {
			if rule.Kind == store.ForwardRemote {
				hasRemote = true
				break
			}
		}
		if hasRemote {
			if ui.Checkbox(c.Key("forward-remote-scope"), &p.remoteOK, "我已确认远端 SSH 服务允许并遵守回环绑定").Changed() {
				p.tab.remoteForwardOK = p.remoteOK
			}
		}
		errorBanner(c, p.err)
		ui.Scroll(c.Key("forward-rules")).MaxHeight(280).Gap(8).Children(func() {
			if len(p.rules) == 0 {
				ui.Box(c).Padding(14, 12).Radius(8).Background(colInputBg).Border(1, colBorder).Children(func() {
					ui.Text(c, "暂无转发规则，可在下方添加本地、远程或动态转发。").FontSize(12).TextColor(colTextDim)
				})
				return
			}
			for _, rule := range p.rules {
				address, active := p.live.ActiveForward(rule.ID)
				busy := p.busy[rule.ID]
				rowBg, rowBorder := colInputBg, colBorder
				if active {
					rowBg = ui.RGBA(16, 185, 129, 0.08)
					rowBorder = ui.RGBA(52, 211, 153, 0.35)
				}
				ui.Row(c.Key(rule.ID)).Gap(8).Padding(8, 10).Radius(8).Background(rowBg).Border(1, rowBorder).AlignItems(ui.Center).Children(func() {
					dotColor := colTextDim
					if active {
						dotColor = colSuccess
					}
					ui.Box(c).Size(7, 7).Radius(999).Background(dotColor).Shrink(0)
					ui.Column(c).Grow(1).Gap(3).Children(func() {
						ui.Text(c, describeForward(rule)).SingleLine().TextColor(colTextPrimary)
						status := "已停止"
						statusColor := colTextMuted
						switch {
						case busy || (active && address == ""):
							status = "正在处理…"
						case active:
							status = fmt.Sprintf("运行中 · %s", address)
							statusColor = colSuccess
						case rule.Kind == store.ForwardRemote && !p.remoteOK:
							status = "已停止 · 请先勾选上方远端回环绑定确认"
							statusColor = colWarn
						}
						ui.Text(c, status).FontSize(11).TextColor(statusColor)
					})
					if active {
						if address != "" && subtleButton(c, "复制地址", 4, 8).Clicked() {
							c.Services().WriteClipboard(address)
							a.pushToast("已复制监听地址", address, "info")
						}
						if applyDisabledButton(subtleButton(c, "停止", 4, 9), busy).Clicked() {
							a.runForwardAction(p, rule, false)
						}
					} else {
						if applyDisabledButton(glowPrimaryButton(c, "启动", 4, 9), busy || (rule.Kind == store.ForwardRemote && !p.remoteOK)).Clicked() {
							a.runForwardAction(p, rule, true)
						}
						if p.deleteRuleID == rule.ID {
							if applyDisabledButton(dangerActionButton(c, "确认移除", 4, 9), busy).Clicked() {
								p.deleteRuleID = 0
								if err := a.store.DeleteForwardRule(rule.HostID, rule.ID); err != nil {
									p.err = err.Error()
								} else {
									a.refreshForwardPanel(p)
								}
							}
							if applyDisabledButton(subtleButton(c, "取消", 4, 8), busy).Clicked() {
								p.deleteRuleID = 0
							}
						} else if applyDisabledButton(dangerActionButton(c, "移除规则", 4, 9), busy).Clicked() {
							p.deleteRuleID = rule.ID
						}
					}
				})
			}
		})
		ui.Divider(c).Background(colDivider)
		ui.Text(c, "新建规则").FontSize(12).Bold().TextColor(colTextSecondary)
		ui.RadioGroup(c, func() {
			ui.Radio(c, &p.kind, store.ForwardLocal, "本地 (-L)")
			ui.Radio(c, &p.kind, store.ForwardRemote, "远程 (-R)")
			ui.Radio(c, &p.kind, store.ForwardDynamic, "动态 (-D)")
		}).Row().Gap(9)
		listenLabel := "本机回环监听地址"
		listenTip := "本机其他进程也能访问本机回环监听"
		targetLabel := "远端目标主机:端口"
		if p.kind == store.ForwardRemote {
			listenLabel = "远端回环监听地址"
			listenTip = "在 SSH 服务端打开回环监听端口并转发回本机目标"
			targetLabel = "本机目标主机:端口"
		}
		ui.Field(c, listenLabel, func() {
			if ui.TextInput(c.Key("forward-listen"), &p.listen).Placeholder("127.0.0.1:0（0 自动分配）").Tooltip(listenTip).Submitted() {
				a.saveForwardRule(p)
			}
		})
		if p.kind != store.ForwardDynamic {
			ui.Field(c, targetLabel, func() {
				if ui.TextInput(c.Key("forward-target"), &p.target).Placeholder("主机:端口").Submitted() {
					a.saveForwardRule(p)
				}
			})
		}
		ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
			if glowPrimaryButton(c, "保存规则", 5, 12).Clicked() {
				a.saveForwardRule(p)
			}
		})
	})
	if dialog.Dismissed() || !p.open {
		a.forwardPanel = nil
	}
}
