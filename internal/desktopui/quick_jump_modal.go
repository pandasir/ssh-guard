package desktopui

import (
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

type quickJumpState struct {
	open         bool
	direct       bool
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
	a.openQuickConnection(bastionID, "")
}

// A stale jump selection must never silently become a direct connection.
func (a *App) openQuickConnection(bastionID int64, target string) {
	if !a.unlocked || a.hasOtherBlockingModal(a.activeSessionTab()) {
		return
	}
	a.touchActivity()
	a.closeSiblingModals()
	a.quickJump.clearSecrets()
	a.quickJump.direct = bastionID == 0
	a.quickJump.bastionID = bastionID
	a.quickJump.targetInput = target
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
	a.quickJump.targetInput = ""
	a.quickJump.clearSecrets()
	a.quickJump.errMsg = ""
}

// parseQuickJumpTarget parses "user@host" or "user@host:port" (including IPv6).
func parseQuickJumpTarget(raw string) (user, addr string, port int, err error) {
	s := strings.TrimSpace(raw)
	at := strings.LastIndex(s, "@")
	if at <= 0 || at >= len(s)-1 || len(s) > 512 || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return "", "", 0, fmt.Errorf("请输入 user@host 或 user@host:port")
	}
	user = s[:at]
	hostPort := s[at+1:]
	if strings.ContainsAny(user, ":/") || strings.IndexFunc(s, unicode.IsSpace) >= 0 {
		return "", "", 0, fmt.Errorf("用户名或目标地址格式无效")
	}
	port = 22
	switch {
	case strings.HasPrefix(hostPort, "[") && strings.HasSuffix(hostPort, "]"):
		addr = hostPort[1 : len(hostPort)-1]
	case strings.HasPrefix(hostPort, "[") || strings.Count(hostPort, ":") == 1:
		h, pStr, splitErr := net.SplitHostPort(hostPort)
		p, convErr := strconv.Atoi(pStr)
		if splitErr != nil || convErr != nil || p <= 0 || p > 65535 || strings.HasPrefix(pStr, "+") {
			return "", "", 0, fmt.Errorf("端口必须为 1 到 65535 之间的整数")
		}
		addr = h
		port = p
	default:
		addr = hostPort
	}
	if addr == "" || strings.ContainsAny(addr, "/\\[]@?#") || strings.HasPrefix(addr, "-") {
		return "", "", 0, fmt.Errorf("目标主机地址格式无效")
	}
	if strings.Contains(addr, ":") || strings.HasPrefix(hostPort, "[") {
		ip, parseErr := netip.ParseAddr(addr)
		if parseErr != nil || !ip.Is6() {
			return "", "", 0, fmt.Errorf("IPv6 地址格式无效")
		}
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
	var jumps []int64
	if !q.direct {
		bastion, err := a.store.GetHost(q.bastionID)
		tree := a.jumpServers[q.bastionID]
		if err != nil || !bastion.IsBastion || !canConnectHost(bastion) ||
			bastion.IsJumpServer != (tree != nil) || (tree != nil && !tree.sameHost(bastion)) {
			q.errMsg = a.tr("所选跳板机已不可用，请重新选择", "This bastion is unavailable. Select another host.")
			q.bastionID = 0
			q.clearSecrets()
			_ = a.loadHosts()
			return
		}
		if tree != nil {
			row, unique := tree.matchTarget(strings.TrimSpace(q.targetInput))
			if !unique {
				q.errMsg = a.tr("有多个匹配的资产，请从列表选择", "Multiple matches. Select an asset from the list.")
				return
			}
			if err := a.openJumpAsset(*bastion, row); err != nil {
				q.errMsg = err.Error()
				return
			}
			a.closeQuickJumpModal()
			return
		}
		jumps = []int64{bastion.ID}
	}
	user, addr, port, err := parseQuickJumpTarget(q.targetInput)
	if err != nil {
		q.errMsg = a.tr(err.Error(), "Enter user@host or user@host:port, using brackets for IPv6 with a port.")
		return
	}

	var tempPass []byte
	switch q.authType {
	case store.AuthPrivateKey:
		if q.sshKeyID == 0 {
			q.errMsg = a.tr("请选择保险库中的共享密钥", "Select a shared key.")
			return
		}
	case store.AuthAgent:
	case store.AuthPassword:
		if q.tempPassword == "" {
			q.errMsg = a.tr("请输入临时登录密码", "Enter a temporary password.")
			return
		}
		tempPass = []byte(q.tempPassword)
	default:
		q.errMsg = "请选择有效的临时认证方式"
		return
	}

	ephemeralHost := store.Host{
		ID:            0,
		Name:          a.trf("[临时] %s@%s", "[Temporary] %s@%s", user, addr),
		Address:       addr,
		Port:          port,
		Username:      user,
		AuthType:      q.authType,
		SSHKeyID:      q.sshKeyID,
		AgentProvider: store.AgentOpenSSH,
		JumpIDs:       jumps,
		RouteMode:     store.RouteTCPJump,
		GuardEnabled:  true,
	}
	if q.authType != store.AuthPrivateKey {
		ephemeralHost.SSHKeyID = 0
	}

	a.closeQuickJumpModal()
	if err := a.openEphemeralHostTab(ephemeralHost, tempPass); err != nil {
		crypto.Zeroize(tempPass)
		a.pushToast(a.tr("快速连接失败", "Quick Connect Failed"), err.Error(), "error")
	}
}

func (a *App) openSaveEphemeralHostModal(tab *SessionTab) {
	if tab == nil || !tab.ephemeral || tab.host.RouteMode == store.RoutePTYJump {
		return
	}
	a.openAddHostModal()
	a.hostModal.fromTemporary = tab.id
	a.hostModal.name = strings.TrimPrefix(strings.TrimPrefix(tab.host.Name, "[临时] "), "[Temporary] ")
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
	selectedValid := q.direct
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
		styleModalPanel(c, backdrop, panel, 500)

		modalHeader(c, a.tr("快速连接", "Quick Connect"), a.closeQuickJumpModal)
		if len(bastions) > 0 || !q.direct {
			ui.Field(c, a.tr("连接方式", "Route"), func() {
				ui.RadioGroup(c, func() {
					ui.Radio(c, &q.direct, true, a.tr("直接连接", "Direct"))
					ui.Radio(c, &q.direct, false, a.tr("通过跳板机", "Via Bastion"))
				}).Row().Gap(10)
			})
		}
		if !q.direct {
			ui.Field(c, a.tr("跳板机 *", "Bastion *"), func() {
				if len(bastions) == 0 {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, a.tr("暂无可用跳板机", "No available bastions")).FontSize(12).TextColor(colors(c).Warn).Grow(1)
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
								if b.IsJumpServer {
									q.clearSecrets()
								}
								q.bastionID = b.ID
								q.errMsg = ""
							}
						}
					}).Label(a.tr("选择跳板机", "Select Bastion")).FillWidth()
				}
			})
		}
		jumpServer := !q.direct && a.jumpServers[q.bastionID] != nil
		label := a.tr("连接目标", "Target")
		hint := a.tr("例如：ops@10.20.1.18 或 root@10.20.1.18:2222", "e.g. ops@10.20.1.18 or root@10.20.1.18:2222")
		if jumpServer {
			label = a.tr("资产名称或 IP", "Asset Name or IP")
			hint = "web-01"
		}
		ui.Field(c, label, func() {
			if ui.TextInput(c.Key("quick-jump-target"), &q.targetInput).Placeholder(hint).AutoFocus().Submitted() {
				a.submitQuickJump()
			}
		})

		if !jumpServer {
			a.renderQuickAuth(c, q)
		}

		errorBanner(c, q.errMsg)

		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if subtleButton(c, a.tr("取消", "Cancel"), 6, 14).Clicked() {
				a.closeQuickJumpModal()
			}
			if applyDisabledButton(glowPrimaryButton(c, a.tr("连接", "Connect"), 6, 16), !selectedValid).Clicked() {
				a.submitQuickJump()
			}
		})
	})

	if m.Dismissed() {
		a.closeQuickJumpModal()
	}
}

func (a *App) renderQuickAuth(c *ui.Context, q *quickJumpState) {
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
}
