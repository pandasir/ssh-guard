package desktopui

import (
	"context"
	"errors"
	"strings"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

type tofuItem struct {
	tabID        int
	attempt      uint64
	load         *jumpServerLoad
	endpoint     sshproxy.HostEndpoint
	keyType      string
	fingerprint  string
	publicKeyB64 string
	expectedFP   string
	message      string
	isMismatch   bool
}

func tofuForError(err error) *tofuItem {
	var untrusted *sshproxy.HostKeyUntrustedError
	var mismatch *sshproxy.HostKeyMismatchError
	switch {
	case errors.As(err, &untrusted):
		return &tofuItem{
			endpoint: untrusted.Endpoint, keyType: untrusted.KeyType,
			fingerprint: untrusted.Fingerprint, publicKeyB64: untrusted.PublicKeyBase64,
			message: "首次连接该主机，请核对公钥指纹（TOFU 验证）。",
		}
	case errors.As(err, &mismatch):
		return &tofuItem{
			endpoint: mismatch.Endpoint, keyType: mismatch.ActualKeyType,
			fingerprint: mismatch.ActualFP, publicKeyB64: mismatch.ActualPubKeyB64,
			expectedFP: mismatch.ExpectedFP, isMismatch: true,
			message: "警告：目标主机公钥指纹与已信任记录不一致，可能遭遇中间人攻击 (MITM)！连接已阻断。若确认是服务器重装系统导致，可点击下方按钮覆盖信任新指纹。",
		}
	default:
		return nil
	}
}

func (a *App) currentTofuSource(item *tofuItem) bool {
	if item.load != nil {
		return a.currentJumpServerLoad(item.load)
	}
	tab := a.findTabByID(item.tabID)
	return tab != nil && !tab.closing && tab.dialAttempt == item.attempt
}

func (a *App) enqueueTofu(item *tofuItem) {
	if item == nil {
		return
	}
	if a.tofuPending == nil {
		a.tofuPending = item
		a.tofuOpen = true
		a.tofuErr = ""
		a.tofuBusy = false
		return
	}
	a.tofuQueue = append(a.tofuQueue, item)
}

func (a *App) removeTofuForTab(tabID int) {
	a.removeTofu(func(item *tofuItem) bool { return item.load == nil && item.tabID == tabID })
}

func (a *App) removeTofuForLoad(load *jumpServerLoad) {
	a.removeTofu(func(item *tofuItem) bool { return item.load == load })
}

func (a *App) removeTofu(matches func(*tofuItem) bool) {
	filtered := a.tofuQueue[:0]
	for _, item := range a.tofuQueue {
		if !matches(item) {
			filtered = append(filtered, item)
		}
	}
	clear(a.tofuQueue[len(filtered):])
	a.tofuQueue = filtered

	if a.tofuPending != nil && matches(a.tofuPending) {
		a.dismissActiveTofu()
	}
}

func (a *App) advanceTofuQueue() {
	if a.tofuPending != nil {
		return
	}
	for len(a.tofuQueue) > 0 {
		next := a.tofuQueue[0]
		a.tofuQueue = a.tofuQueue[1:]
		if a.currentTofuSource(next) {
			a.tofuPending = next
			a.tofuOpen = true
			a.tofuErr = ""
			a.tofuBusy = false
			return
		}
	}
}

func (a *App) dismissActiveTofu() {
	if item := a.tofuPending; item != nil && item.load != nil && a.currentJumpServerLoad(item.load) {
		tree := a.jumpServers[item.load.hostID]
		tree.load = nil
		tree.loadError = a.tr("已取消指纹验证", "Host key verification canceled")
	}
	a.tofuPending = nil
	a.tofuOpen = false
	a.tofuErr = ""
	a.tofuBusy = false
	a.advanceTofuQueue()
}

func (a *App) confirmActiveTofu() {
	if !a.unlocked || a.tofuPending == nil || a.tofuBusy {
		return
	}
	a.touchActivity()
	item := a.tofuPending
	tab := a.findTabByID(item.tabID)
	if !a.currentTofuSource(item) || !a.currentTrustEndpoint(item) {
		a.dismissActiveTofu()
		a.pushToast("指纹确认已失效", "请使用当前主机设置重新连接。", "error")
		return
	}
	a.tofuBusy = true
	a.tofuErr = ""

	if item.load == nil && item.endpoint.ID == 0 && tab.ephemeral {
		tab.ephemeralTrust = &store.KnownHost{
			HostID:          0,
			Address:         item.endpoint.Address,
			Port:            item.endpoint.Port,
			KeyType:         item.keyType,
			Fingerprint:     item.fingerprint,
			PublicKeyBase64: item.publicKeyB64,
		}
		a.store.AddAuditLog(0, item.endpoint.Name, "TOFU_TRUST", "INFO", "desktop-local", "临时信任主机公钥指纹: "+item.fingerprint)
	} else {
		if err := a.store.UpsertKnownHost(&store.KnownHost{
			HostID:          item.endpoint.ID,
			Address:         item.endpoint.Address,
			Port:            item.endpoint.Port,
			KeyType:         item.keyType,
			Fingerprint:     item.fingerprint,
			PublicKeyBase64: item.publicKeyB64,
		}); err != nil {
			a.tofuBusy = false
			a.tofuErr = "保存信任指纹失败: " + err.Error()
			return
		}
		a.store.AddAuditLog(item.endpoint.ID, item.endpoint.Name, "TOFU_TRUST", "INFO", "desktop-local", "已信任主机公钥指纹: "+item.fingerprint)
		_ = a.loadHosts()
	}

	if item.load != nil {
		tree := a.jumpServers[item.load.hostID]
		if tree != nil && tree.load == item.load {
			tree.load = nil
			a.refreshJumpServer(tree)
		}
		a.dismissActiveTofu()
		return
	}
	a.dismissActiveTofu()
	if tab != nil && !tab.closing {
		a.reconnectTab(tab)
	}
}

func (a *App) currentTrustEndpoint(item *tofuItem) bool {
	endpoint := item.endpoint
	tab := a.findTabByID(item.tabID)
	var target store.Host
	if item.load != nil {
		bastion, err := a.currentJumpServer(a.jumpServers[item.load.hostID])
		if err != nil {
			return false
		}
		target = *bastion
	} else if tab.ephemeral {
		target = tab.host
	} else {
		saved, err := a.store.GetHost(tab.host.ID)
		if err != nil {
			return false
		}
		target = *saved
	}
	route, err := a.store.ResolveRoute(context.Background(), target)
	if err != nil {
		return false
	}
	for _, h := range route {
		if h.ID == endpoint.ID && h.Address == endpoint.Address && h.Port == endpoint.Port {
			return true
		}
	}
	return false
}

func (a *App) renderTofuModal(c *ui.Context) {
	if a.tofuPending == nil {
		a.tofuOpen = false
		return
	}
	item := a.tofuPending

	title := a.tr("首次连接主机公钥验证 (TOFU)", "Verify Host Key (TOFU)")
	trustLabel := a.tr("确认指纹无误并信任", "Trust & Connect")
	if item.isMismatch {
		title = a.tr("警告：主机公钥指纹变更 (疑似 MITM)", "Warning: Host Key Changed (Possible MITM)")
		trustLabel = a.tr("我已核实风险，覆盖信任新指纹", "Override & Trust New Key")
	}

	palette := colors(c)
	m := ui.DialogBase(c, &a.tofuOpen, func(backdrop, panel ui.Element) {
		styleModalPanel(c, backdrop, panel, 540)

		titleColor := palette.TextPrimary
		if item.isMismatch {
			titleColor = palette.Danger
		}
		ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, title).FontSize(16).Bold().TextColor(titleColor).SingleLine().Shrink(1)
			ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
				if len(a.tofuQueue) > 0 {
					ui.Box(c).Padding(2, 8).Radius(999).Background(palette.WarnBg).Border(1, palette.WarnBorder).Children(func() {
						ui.Text(c, a.trf("另有 %d 项待验证", "%d more pending", len(a.tofuQueue))).FontSize(11).TextColor(palette.Warn).SingleLine()
					})
				}
				if subtleButton(c, "×", 2, 8).Label(a.tr("关闭", "Close")).Tooltip(a.tr("关闭", "Close")).Clicked() {
					a.dismissActiveTofu()
				}
			})
		})
		ui.Text(c, item.message).FontSize(13).LineHeight(1.5).TextColor(palette.TextSecondary)
		if item.isMismatch && *ui.Local(panel, item, func() bool { return a.hasStoredHostMemory(item.endpoint.ID) }) {
			ui.Text(c, a.tr("更换信任指纹将清除此主机的记忆和流程。", "Replacing this key will clear the host’s memory and runbooks.")).FontSize(13).TextColor(palette.Warn)
		}

		cardBg, cardBorder := palette.InputBg, palette.Border
		if item.isMismatch {
			cardBg, cardBorder = palette.DangerBg, palette.DangerBorder
		}
		ui.Column(c).Padding(12).Gap(6).Radius(8).
			Background(cardBg).Border(1, cardBorder).Children(func() {
			label := a.tr("目标主机", "Target host")
			if item.load != nil {
				label = a.tr("跳板主机", "Jump host")
			} else if tab := a.findTabByID(item.tabID); tab != nil {
				if tab.host.ID != item.endpoint.ID {
					label = a.tr("跳板主机", "Jump host")
				}
				label = tab.promptTarget(label)
			}
			ui.Text(c, label+" · "+item.endpoint.Name+" ("+item.endpoint.String()+")").FontSize(12).TextColor(palette.TextMuted)
			ui.Text(c, a.tr("密钥类型: ", "Key type: ")+item.keyType).FontSize(12).TextColor(palette.TextSecondary)
			if item.isMismatch {
				ui.Text(c, a.tr("历史已信任指纹: ", "Previously trusted: ")+item.expectedFP).FontSize(12).TextColor(palette.Warn)
			}
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, a.tr("当前收到指纹: ", "Received fingerprint: ")+item.fingerprint).FontSize(12).TextColor(palette.AccentText).Grow(1).Shrink(1)
				if iconToolButton(c.Key("copy-tofu-fp"), iconCopySVG, a.tr("复制指纹", "Copy fingerprint"), false).Clicked() {
					c.Services().WriteClipboard(item.fingerprint)
					a.pushToast(a.tr("已复制公钥指纹", "Fingerprint copied"), item.fingerprint, "info")
				}
			})
		})

		ui.Text(c, a.trf("可在目标服务器执行 %s 核对指纹是否一致。", "Verify on the server with: %s", tofuVerifyCommand(item.keyType))).
			FontSize(11).TextColor(palette.TextDim)

		errorBanner(c, a.tofuErr)

		ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
			if subtleButton(c, a.tr("取消连接", "Cancel"), 6, 14).Clicked() {
				a.dismissActiveTofu()
			}
			if item.isMismatch {
				if applyDisabledButton(dangerActionButton(c, trustLabel, 6, 14), a.tofuBusy).Clicked() {
					a.confirmActiveTofu()
				}
			} else {
				if applyDisabledButton(glowPrimaryButton(c, trustLabel, 6, 16), a.tofuBusy).Clicked() {
					a.confirmActiveTofu()
				}
			}
		})
	})

	if m.Dismissed() {
		a.dismissActiveTofu()
	}
}

func tofuVerifyCommand(keyType string) string {
	lower := strings.ToLower(keyType)
	switch {
	case strings.Contains(lower, "ed25519"):
		return "ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub"
	case strings.Contains(lower, "ecdsa"):
		return "ssh-keygen -lf /etc/ssh/ssh_host_ecdsa_key.pub"
	case strings.Contains(lower, "rsa"):
		return "ssh-keygen -lf /etc/ssh/ssh_host_rsa_key.pub"
	default:
		return "ssh-keygen -lf /etc/ssh/ssh_host_*_key.pub"
	}
}
