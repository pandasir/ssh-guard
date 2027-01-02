package desktopui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

type routeDiagState struct {
	form    *hostFormState
	target  store.Host
	open    bool
	running bool
	cancel  context.CancelFunc
	result  sshproxy.RouteDiagResult
}

func (a *App) renderJumpChain(c *ui.Context, form *hostFormState) {
	var choices []store.HostLabel
	names := make(map[int64]string, len(a.hosts))
	for _, host := range a.hosts {
		name := fmt.Sprintf("%s · %s", host.Name, formatHostEndpoint(host))
		names[host.ID] = name
		if host.ID != form.editingID && !slices.Contains(form.jumpIDs, host.ID) {
			choices = append(choices, store.HostLabel{ID: host.ID, Name: fmt.Sprintf("#%d %s", host.ID, name)})
		}
	}
	if len(choices) == 0 && len(form.jumpIDs) == 0 {
		return
	}
	ui.Field(c, a.tr("跳板机（按连接顺序）", "Jump Hosts in Connection Order"), func() {
		ui.Column(c).Gap(5).Children(func() {
			swapA, swapB, removeIdx := -1, -1, -1
			for i, id := range form.jumpIDs {
				idx := i
				ui.Row(c.Key(id)).Gap(5).AlignItems(ui.Center).Children(func() {
					ui.Text(c, names[id]).Grow(1).Shrink(1).SingleLine().TruncateMiddle().Tooltip(names[id])
					if applyDisabledButton(subtleButton(c, a.tr("上移", "Up"), 3, 8), idx == 0).Clicked() {
						swapA, swapB = idx, idx-1
					}
					if applyDisabledButton(subtleButton(c, a.tr("下移", "Down"), 3, 8), idx == len(form.jumpIDs)-1).Clicked() {
						swapA, swapB = idx, idx+1
					}
					if subtleButton(c, a.tr("移除", "Remove"), 3, 8).Clicked() {
						removeIdx = idx
					}
				})
			}
			if swapA >= 0 && swapB >= 0 && swapA < len(form.jumpIDs) && swapB < len(form.jumpIDs) {
				form.jumpIDs[swapA], form.jumpIDs[swapB] = form.jumpIDs[swapB], form.jumpIDs[swapA]
			}
			if removeIdx >= 0 && removeIdx < len(form.jumpIDs) {
				form.jumpIDs = slices.Delete(form.jumpIDs, removeIdx, removeIdx+1)
			}
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				if len(choices) > 0 {
					ui.Box(c).Grow(1).Children(func() {
						if labelPicker(c.Key("host-add-jump"), &form.addJumpID, []store.HostLabel{{Name: a.tr("添加已保存的跳板", "Add a Saved Jump Host")}}, choices) && form.addJumpID != 0 {
							form.jumpIDs = append(form.jumpIDs, form.addJumpID)
							form.addJumpID = 0
							form.confirmDirect = false
						}
					})
				}
				if len(form.jumpIDs) > 0 {
					if subtleButton(c.Key("btn-diag-route"), a.tr("测试跳板链路", "Test Route"), 4, 10).Clicked() {
						a.startRouteDiagnostics(form)
					}
				}
			})
		})
	})
}

func (a *App) buildDiagCandidateHost(f *hostFormState) (*store.Host, error) {
	addr := strings.TrimSpace(f.address)
	user := strings.TrimSpace(f.username)
	name := strings.TrimSpace(f.name)
	if name == "" {
		name = addr
	}
	if addr == "" || user == "" {
		return nil, errors.New(a.tr("请先在「连接与认证」中填写主机地址和用户名", "Enter a host and username under Connection & Auth first."))
	}
	port, err := f.portNumber()
	if err != nil || port <= 0 || port > 65535 {
		return nil, errors.New(a.tr("端口必须为 1 到 65535 之间的整数", "Port must be an integer between 1 and 65535"))
	}
	var h store.Host
	if f.editingID != 0 {
		if existing, err := a.store.GetHost(f.editingID); err == nil && existing != nil {
			h = *existing
		}
	}
	h.Name = name
	if h.ID == 0 {
		h.GroupID = f.groupID
	}
	h.Address = addr
	h.Port = port
	h.Username = user
	h.AuthType = f.authType
	h.SSHKeyID = f.sshKeyID
	h.AgentProvider = f.agentProvider
	h.AgentPipe = strings.TrimSpace(f.agentPipe)
	h.JumpIDs = append([]int64(nil), f.jumpIDs...)
	h.ProxyKind = f.proxyKind
	h.ProxyAddress = strings.TrimSpace(f.proxyAddress)
	h.RouteMode = f.routeMode
	if h.RouteMode == "" {
		h.RouteMode = store.RouteTCPJump
	}
	h.ProxyCmdBin = strings.TrimSpace(f.proxyCmdBin)
	h.ProxyCmdArgs = parseProxyArgsLines(f.proxyCmdArgsText)
	h.RoutePending = false
	return &h, nil
}

func (a *App) startRouteDiagnostics(f *hostFormState) {
	a.touchActivity()
	candidate, err := a.buildDiagCandidateHost(f)
	if err != nil {
		f.errMsg = err.Error()
		return
	}
	a.cancelRouteDiagnostics()
	ctx, cancel := context.WithCancel(context.Background())
	state := &routeDiagState{
		form: f, target: *candidate,
		open:    true,
		running: true,
		cancel:  cancel,
		result: sshproxy.RouteDiagResult{
			Summary: a.tr("正在逐跳检测 DNS / TCP / SSH 握手 / TOFU / direct-tcpip 转发能力...", "Checking DNS, TCP, SSH, host keys and forwarding for each hop…"),
		},
	}
	a.routeDiag = state

	go func() {
		res := sshproxy.DiagnoseRoute(ctx, sshproxy.BridgeConfig{
			Store:    a.store,
			Vault:    a.vault,
			Host:     candidate,
			DialConn: a.dialConnFn,
		}, func(partial sshproxy.RouteDiagResult) {
			a.runUI(func() {
				if a.routeDiag == state {
					state.result = partial
				}
			})
		})
		a.runUI(func() {
			if a.routeDiag == state {
				state.running = false
				state.result = res
			}
		})
	}()
}

func (a *App) cancelRouteDiagnostics() {
	if a.routeDiag != nil {
		if a.aiFailure != nil && a.aiFailure.diag == a.routeDiag {
			a.closeAIFailure()
		}
		if a.routeDiag.cancel != nil {
			a.routeDiag.cancel()
		}
		a.routeDiag = nil
	}
}

func (a *App) renderRouteDiagModal(c *ui.Context) {
	if a.routeDiag == nil || !a.routeDiag.open {
		return
	}
	st := a.routeDiag
	palette := colors(c)
	m := ui.DialogBase(c, &st.open, func(backdrop, panel ui.Element) {
		styleModalPanel(c, backdrop, panel, 560)
		panel.MaxHeight(560)

		a.modalHeader(c, a.tr("逐跳链路诊断", "Route Diagnostics"), a.cancelRouteDiagnostics)
		summary := st.result.Summary
		if a.isEnglish() {
			switch {
			case st.running:
				summary = "Checking route…"
			case st.result.Err != nil:
				summary = "Route test failed: " + st.result.Err.Error()
			default:
				summary = fmt.Sprintf("Route verified (%d hops)", len(st.result.Hops))
			}
		}
		ui.Text(c, summary).FontSize(12).TextColor(palette.TextSecondary)

		ui.Scroll(c.Key("route-diag-scroll")).Shrink(1).Gap(8).Children(func() {
			for _, hop := range st.result.Hops {
				border := palette.Border
				if hop.Error != "" {
					border = palette.DangerBorder
				}
				ui.Column(c.Key(hop.HopIndex)).Padding(10).Radius(8).Background(palette.CardBg).Border(1, border).Gap(4).Children(func() {
					ui.Text(c, a.trf("第 %d 跳 · %s (%s)", "Hop %d · %s (%s)", hop.HopIndex+1, hop.HostName, hop.Endpoint)).
						FontSize(12).Bold().TextColor(palette.TextPrimary)
					ui.Text(c, a.trf("DNS: %s  |  TCP: %s  |  握手: %s  |  TOFU: %s  |  转发: %s", "DNS: %s  |  TCP: %s  |  SSH: %s  |  TOFU: %s  |  Forwarding: %s",
						hop.DNSStatus, hop.TCPStatus, hop.HandshakeStatus, hop.TOFUStatus, hop.ForwardStatus)).
						FontSize(11).TextColor(palette.TextMuted)
					if hop.Error != "" {
						ui.Text(c, hop.Error).FontSize(11).TextColor(palette.Danger)
					}
				})
			}
		})

		if st.result.TCPForwardingDenied && !a.hostModal.isJumpServer && a.hostModal.routeMode != store.RoutePTYJump {
			ui.Box(c).Padding(10).Radius(8).Background(palette.WarnBg).Border(1, palette.WarnBorder).Children(func() {
				ui.Column(c).Gap(6).Children(func() {
					ui.Text(c, a.trf("检测到跳板机「%s」禁用了 TCP 转发（administratively prohibited）。", "Jump host %s disabled TCP forwarding (administratively prohibited).", st.result.DeniedHopName)).
						FontSize(12).TextColor(palette.Warn)
					if glowPrimaryButton(c.Key("btn-switch-pty-jump"), a.tr("一键切换至交互式 PTY 跳板模式", "Switch to Interactive PTY Jump"), 5, 12).Clicked() {
						a.hostModal.routeMode = store.RoutePTYJump
						if strings.TrimSpace(a.hostModal.ptyStepsJSON) == "" {
							a.hostModal.applyPTYTemplate(sshproxy.PTYTemplateJumpServerDirect)
						}
						a.hostModal.activeTab = 1
						a.cancelRouteDiagnostics()
						a.pushToast(a.tr("已切换至交互式 PTY 跳板模式", "Switched to Interactive PTY Jump"), a.tr("请确认模板或 Expect/Send 步骤后保存", "Review the template or Expect/Send steps before saving."), "info")
					}
				})
			})
		}

		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if a.aiEnabled && !st.running && st.form != nil && (len(st.result.Hops) > 0 || st.result.Err != nil) {
				if subtleButton(c, a.tr("AI 分析", "Analyze with AI"), 6, 14).Clicked() {
					a.explainConnectionFailure(nil, st)
				}
			}
			closeLabel := a.tr("关闭", "Close")
			if st.running {
				closeLabel = a.tr("取消诊断", "Cancel Test")
			}
			if subtleButton(c, closeLabel, 6, 14).Clicked() {
				a.cancelRouteDiagnostics()
			}
		})
	})

	if m.Dismissed() {
		a.cancelRouteDiagnostics()
	}
}
