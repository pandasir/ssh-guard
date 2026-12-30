package desktopui

import (
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

type quickJumpState struct {
	open         bool
	bastionID    int64
	targetInput  string
	authType     store.AuthType
	sshKeyID     int64
	tempPassword string
	errMsg       string
	secretGen    int
}

func (q *quickJumpState) clearSecrets() {
	q.tempPassword = ""
	q.secretGen++
}

func (a *App) bastionHosts() []store.Host {
	var out []store.Host
	for _, h := range a.hosts {
		if h.IsBastion {
			out = append(out, h)
		}
	}
	return out
}

func (a *App) connectableBastions() []store.Host {
	return slices.DeleteFunc(a.bastionHosts(), func(host store.Host) bool { return !canConnectHost(&host) })
}

func (a *App) openQuickJumpModal(bastionID int64) {
	bastions := a.connectableBastions()
	if !a.unlocked || len(bastions) == 0 {
		return
	}
	if bastionID == 0 {
		bastionID = bastions[0].ID
	} else if !slices.ContainsFunc(bastions, func(host store.Host) bool { return host.ID == bastionID }) {
		return
	}
	a.touchActivity()
	a.closeSiblingModals()
	a.quickJump.clearSecrets()
	a.quickJump.bastionID = bastionID
	a.quickJump.targetInput = ""
	if len(a.sshKeys) > 0 {
		a.quickJump.authType = store.AuthPrivateKey
		a.quickJump.sshKeyID = a.sshKeys[0].ID
	} else {
		a.quickJump.authType = store.AuthAgent
		a.quickJump.sshKeyID = 0
	}
	a.quickJump.errMsg = ""
	a.quickJump.open = true
}

func (a *App) closeQuickJumpModal() {
	a.quickJump.open = false
	a.quickJump.clearSecrets()
	a.quickJump.errMsg = ""
}

// parseQuickJumpTarget parses "user@host" or "user@host:port" (including IPv6).
func parseQuickJumpTarget(raw string) (user, addr string, port int, err error) {
	s := strings.TrimSpace(raw)
	at := strings.LastIndex(s, "@")
	if at <= 0 || at >= len(s)-1 {
		return "", "", 0, fmt.Errorf("请输入有效格式：user@内网IP[:port]")
	}
	user = strings.TrimSpace(s[:at])
	hostPort := strings.TrimSpace(s[at+1:])
	if user == "" || hostPort == "" {
		return "", "", 0, fmt.Errorf("用户名与目标地址不能为空")
	}
	port = 22
	if h, pStr, splitErr := net.SplitHostPort(hostPort); splitErr == nil {
		p, convErr := strconv.Atoi(pStr)
		if convErr != nil || p <= 0 || p > 65535 {
			return "", "", 0, fmt.Errorf("端口必须为 1 到 65535 之间的整数")
		}
		addr = strings.TrimSpace(h)
		port = p
	} else {
		addr = strings.Trim(hostPort, "[]")
	}
	if addr == "" || strings.ContainsAny(addr, " \t\r\n/") {
		return "", "", 0, fmt.Errorf("目标主机地址格式无效")
	}
	return user, addr, port, nil
}

func (a *App) submitQuickJump() {
	if !a.unlocked || !a.quickJump.open {
		return
	}
	a.touchActivity()
	q := &a.quickJump
	q.errMsg = ""
	if q.bastionID == 0 {
		q.errMsg = "请先选择一台跳板机"
		return
	}
	bastion, err := a.store.GetHost(q.bastionID)
	if err != nil || !bastion.IsBastion || !canConnectHost(bastion) {
		q.errMsg = a.tr("所选跳板机已不可用，请重新选择", "This bastion is unavailable. Select another host.")
		q.bastionID = 0
		q.clearSecrets()
		_ = a.loadHosts()
		return
	}
	user, addr, port, err := parseQuickJumpTarget(q.targetInput)
	if err != nil {
		q.errMsg = err.Error()
		return
	}

	var tempPass []byte
	switch q.authType {
	case store.AuthPrivateKey:
		if q.sshKeyID == 0 {
			q.errMsg = "请选择保险库中的共享密钥"
			return
		}
	case store.AuthAgent:
	case store.AuthPassword:
		if q.tempPassword == "" {
			q.errMsg = "请输入临时登录密码"
			return
		}
		tempPass = []byte(q.tempPassword)
	default:
		q.errMsg = "请选择有效的临时认证方式"
		return
	}

	ephemeralHost := store.Host{
		ID:            0,
		Name:          fmt.Sprintf("[临时] %s@%s", user, addr),
		Address:       addr,
		Port:          port,
		Username:      user,
		AuthType:      q.authType,
		SSHKeyID:      q.sshKeyID,
		AgentProvider: store.AgentOpenSSH,
		JumpIDs:       []int64{bastion.ID},
		RouteMode:     store.RouteTCPJump,
		GuardEnabled:  true,
	}
	if q.authType != store.AuthPrivateKey {
		ephemeralHost.SSHKeyID = 0
	}

	a.closeQuickJumpModal()
	if err := a.openEphemeralHostTab(ephemeralHost, tempPass); err != nil {
		crypto.Zeroize(tempPass)
		a.pushToast("临时直连启动失败", err.Error(), "error")
	}
}

func (a *App) openSaveEphemeralHostModal(tab *SessionTab) {
	if tab == nil || !tab.ephemeral {
		return
	}
	a.openAddHostModal()
	a.hostModal.name = strings.TrimPrefix(tab.host.Name, "[临时] ")
	a.hostModal.username = tab.host.Username
	a.hostModal.address = tab.host.Address
	a.hostModal.port = strconv.Itoa(tab.host.Port)
	a.hostModal.authType = tab.host.AuthType
	a.hostModal.sshKeyID = tab.host.SSHKeyID
	a.hostModal.jumpIDs = append([]int64(nil), tab.host.JumpIDs...)
	a.hostModal.guardEnabled = tab.host.GuardEnabled
	a.hostModal.routeMode = store.RouteTCPJump
}

func (a *App) renderQuickJumpModal(c *ui.Context) {
	if !a.quickJump.open {
		return
	}
	q := &a.quickJump
	bastions := a.connectableBastions()
	labels := a.inventoryLabels()
	selected := a.tr("选择跳板机", "Select Bastion")
	var selectedValid bool
	for _, b := range bastions {
		if labels[b.ID] == b.Name {
			labels[b.ID] += " · " + formatHostEndpoint(b)
		}
		if b.ID == q.bastionID {
			selected = labels[b.ID]
			selectedValid = true
		}
	}

	m := ui.DialogBase(c, &q.open, func(backdrop, panel ui.Element) {
		styleModalPanel(backdrop, panel, 500)

		modalHeader(c, a.tr("通过跳板机临时直连", "Quick Jump"), a.closeQuickJumpModal)

		ui.Text(c, a.tr("不写入主机列表，关闭标签后自动清除临时凭据。", "Credentials are cleared when the tab closes and never saved.")).
			FontSize(11).TextColor(colTextMuted)

		ui.Field(c, a.tr("跳板机 *", "Bastion *"), func() {
			if len(bastions) == 0 {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, a.tr("暂无可用跳板机", "No available bastions")).FontSize(12).TextColor(colWarn).Grow(1)
					if subtleButton(c, a.tr("去添加跳板机", "Add Bastion"), 3, 9).Clicked() {
						a.openAddHostModal()
						a.hostModal.isBastion = true
						a.hostModal.activeTab = 1
					}
				})
			} else {
				ui.MenuButton(c.Key("quick-jump-bastion"), selected, func(m *ui.Menu) {
					for _, b := range bastions {
						if m.Item(labels[b.ID]).ID(strconv.FormatInt(b.ID, 10)).Radio(b.ID == q.bastionID).Chosen() {
							q.bastionID = b.ID
							q.errMsg = ""
						}
					}
				}).Label(a.tr("选择跳板机", "Select Bastion")).FillWidth()
			}
		})

		ui.Field(c, a.tr("临时目标 (user@内网IP[:port]) *", "Target (user@host[:port]) *"), func() {
			if ui.TextInput(c.Key("quick-jump-target"), &q.targetInput).Placeholder(a.tr("例如：ops@10.20.1.18 或 root@10.20.1.18:2222", "e.g. ops@10.20.1.18 or root@10.20.1.18:2222")).AutoFocus().Submitted() {
				a.submitQuickJump()
			}
		})

		ui.Field(c, a.tr("认证方式", "Authentication"), func() {
			ui.RadioGroup(c, func() {
				if len(a.sshKeys) > 0 {
					ui.Radio(c, &q.authType, store.AuthPrivateKey, a.tr("复用共享密钥", "Shared Key"))
				}
				ui.Radio(c, &q.authType, store.AuthAgent, a.tr("本机 SSH Agent", "SSH Agent"))
				ui.Radio(c, &q.authType, store.AuthPassword, a.tr("临时密码", "Password"))
			}).Row().Gap(10)
		})

		if q.authType == store.AuthPrivateKey && len(a.sshKeys) > 0 {
			ui.Field(c, a.tr("共享密钥", "Shared Key"), func() {
				labelPicker(c.Key("quick-jump-sshkey"), &q.sshKeyID, nil, a.sshKeys)
			})
		}
		if q.authType == store.AuthPassword {
			ui.Field(c, a.tr("临时密码", "Temporary Password"), func() {
				if ui.TextInput(c.Key(fmt.Sprintf("quick-jump-pw-%d", q.secretGen)), &q.tempPassword).Password().Placeholder(a.tr("输入临时密码（关闭标签即销毁）", "Cleared when tab closes")).Submitted() {
					a.submitQuickJump()
				}
			})
		}

		errorBanner(c, q.errMsg)

		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if subtleButton(c, a.tr("取消", "Cancel"), 6, 14).Clicked() {
				a.closeQuickJumpModal()
			}
			if applyDisabledButton(glowPrimaryButton(c, a.tr("立即直连", "Connect"), 6, 16), !selectedValid).Clicked() {
				a.submitQuickJump()
			}
		})
	})

	if m.Dismissed() {
		a.closeQuickJumpModal()
	}
}
