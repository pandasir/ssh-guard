package desktopui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const appFallbackVersion = "2.1.0"

func appDisplayVersion() string {
	if v := strings.TrimSpace(mygo.App.Version()); v != "" {
		return v
	}
	return appFallbackVersion
}

func (a *App) openAboutModal() {
	if a.unlocked {
		a.closeSiblingModals()
	}
	a.aboutOpen = true
}

func (a *App) renderAboutModal(c *ui.Context) {
	if !a.aboutOpen {
		return
	}

	palette := colors(c)
	m := ui.DialogBase(c, &a.aboutOpen, func(backdrop, panel ui.Element) {
		styleModalPanel(c, backdrop, panel, 460)

		ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
			ui.Text(c, a.tr("关于 SSH-Guard", "About SSH-Guard")).FontSize(16).Bold().TextColor(palette.TextPrimary)
			ui.Box(c).Padding(2, 8).Radius(999).
				Background(palette.Selection).Border(1, palette.Accent.Alpha(0.34)).
				Children(func() {
					ui.Text(c, "v"+appDisplayVersion()).FontSize(11).Bold().TextColor(palette.AccentText)
				})
		})

		ui.Text(c, a.tr("零信任离线 SSH 原生桌面客户端", "Local-first zero-trust SSH desktop client")).FontSize(12).TextColor(palette.TextMuted)

		ui.Column(c).Padding(10, 12).Gap(5).Radius(8).
			Background(palette.InputBg).Border(1, palette.Border).Children(func() {
			ui.Text(c, a.trf("环境: %s · %s", "Runtime: %s · %s", renderBackendLabel(), a.platform)).FontSize(12).TextColor(palette.TextSecondary)
			ui.Text(c, a.trf("数据目录: %s", "Data Dir: %s", a.dataDir)).FontSize(12).TextColor(palette.TextMuted)
		})

		a.renderAboutUpdatePanel(c)
		a.renderAboutFooter(c)
	})

	if m.Dismissed() {
		a.closeAboutModal()
	}
}

func (a *App) renderAboutUpdatePanel(c *ui.Context) {
	palette := colors(c)
	switch a.update.phase {
	case updateChecking:
		ui.Row(c).Padding(10, 12).Gap(8).AlignItems(ui.Center).Radius(8).
			Background(palette.InputBg).Border(1, palette.Border).Children(func() {
			ui.Spinner(c).Label(a.tr("正在检查更新", "Checking for updates"))
			ui.Text(c, a.tr("正在检查最新版本...", "Checking for updates...")).FontSize(12).TextColor(palette.TextSecondary)
		})

	case updateUpToDate:
		ui.Box(c).Padding(10, 12).Radius(8).
			Background(palette.SuccessBg).Border(1, palette.SuccessBorder).
			Children(func() {
				ui.Text(c, a.trf("当前已是最新版本 (v%s)", "You're up to date (v%s)", appDisplayVersion())).
					FontSize(12).TextColor(palette.Success)
			})

	case updateAvailable:
		offer := a.update.offer
		if offer == nil {
			return
		}
		ui.Column(c).Padding(10, 12).Gap(8).Radius(8).
			Background(palette.InputBg).Border(1, palette.Border).Children(func() {
			ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
				ui.Text(c, a.tr("发现新版本 v", "Update available: v")+offer.Version).FontSize(13).Bold().TextColor(palette.AccentText)
				if !offer.Date.IsZero() {
					ui.Text(c, offer.Date.Format("2006-01-02")).FontSize(11).TextColor(palette.TextMuted)
				}
			})
			if offer.Notes != "" {
				ui.Scroll(c).MaxHeight(120).Padding(8, 10).Radius(6).
					Background(palette.CardBg).Border(1, palette.Border).Children(func() {
					ui.Text(c, offer.Notes).FontSize(12).TextColor(palette.TextSecondary)
				})
			}
			if !offer.CanInstall && offer.FallbackReason != "" {
				ui.Box(c).Padding(8, 10).Radius(6).
					Background(palette.WarnBg).Border(1, palette.WarnBorder).
					Children(func() {
						ui.Text(c, offer.FallbackReason).FontSize(11).TextColor(palette.Warn)
					})
			}
		})

	case updateDownloading:
		ver := ""
		if a.update.offer != nil {
			ver = a.update.offer.Version
		}
		progressVal := -1.0
		progressText := a.tr("正在连接下载服务器并校验签名...", "Downloading and verifying signature...")
		if a.update.total > 0 {
			progressVal = float64(a.update.downloaded) / float64(a.update.total)
			if progressVal < 0 {
				progressVal = 0
			}
			if progressVal > 1 {
				progressVal = 1
			}
			pct := int(progressVal * 100)
			progressText = fmt.Sprintf("%d%% (%s / %s)", pct, formatUpdateBytes(a.update.downloaded), formatUpdateBytes(a.update.total))
		} else if a.update.downloaded > 0 {
			progressText = a.trf("已下载 %s...", "Downloaded %s...", formatUpdateBytes(a.update.downloaded))
		}

		ui.Column(c).Padding(10, 12).Gap(8).Radius(8).
			Background(palette.InputBg).Border(1, palette.Border).Children(func() {
			ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
				ui.Text(c, a.tr("正在下载并校验 v", "Downloading & verifying v")+ver).FontSize(12).Bold().TextColor(palette.TextPrimary)
				ui.Text(c, progressText).FontSize(11).TextColor(palette.TextMuted)
			})
			ui.Progress(c, progressVal).Label(a.tr("更新下载进度", "Update download progress"))
		})

	case updateReady:
		ver := a.update.installedVersion
		if ver == "" && a.update.offer != nil {
			ver = a.update.offer.Version
		}
		ui.Column(c).Padding(10, 12).Gap(8).Radius(8).
			Background(palette.SuccessBg).Border(1, palette.SuccessBorder).
			Children(func() {
				ui.Text(c, a.trf("新版本 v%s 已下载并通过签名校验，重启即可完成更新。", "Version v%s verified. Restart to install.", ver)).
					FontSize(12).Bold().TextColor(palette.Success)
				if active := a.activeSessionCount(); active > 0 {
					ui.Box(c).Padding(8, 10).Radius(6).
						Background(palette.WarnBg).Border(1, palette.WarnBorder).
						Children(func() {
							ui.Text(c, a.trf("注意：当前有 %d 个活跃终端会话，重启将断开这些会话并锁定凭证库。", "%d active sessions will be disconnected and the vault locked on restart.", active)).
								FontSize(11).TextColor(palette.Warn)
						})
				}
			})

	case updateError:
		ui.Box(c).Padding(10, 12).Radius(8).
			Background(palette.DangerBg).Border(1, palette.DangerBorder).
			Children(func() {
				ui.Text(c, a.update.errMsg).FontSize(12).TextColor(palette.Danger)
			})
	}
}

func (a *App) renderAboutFooter(c *ui.Context) {
	ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(8).Children(func() {
		// Left-aligned update secondary action(s).
		ui.Row(c).Gap(8).Children(func() {
			switch a.update.phase {
			case updateIdle:
				if subtleButton(c, a.tr("检查更新", "Check for Updates"), 5, 12).Clicked() {
					a.startUpdateCheck()
				}
			case updateChecking:
				applyDisabledButton(subtleButton(c, a.tr("检查中...", "Checking..."), 5, 12), true)
			case updateUpToDate:
				if subtleButton(c, a.tr("重新检查", "Check Again"), 5, 12).Clicked() {
					a.startUpdateCheck()
				}
			case updateAvailable:
				if subtleButton(c, a.tr("重新检查", "Check Again"), 5, 12).Clicked() {
					a.startUpdateCheck()
				}
			case updateDownloading:
				if subtleButton(c, a.tr("取消下载", "Cancel"), 5, 12).Clicked() {
					a.cancelUpdateInstall()
				}
			case updateError:
				if subtleButton(c, a.tr("重试", "Retry"), 5, 12).Clicked() {
					if a.update.offer != nil && a.update.offer.CanInstall {
						a.startUpdateInstall()
					} else {
						a.startUpdateCheck()
					}
				}
				if a.update.offer != nil && a.update.offer.CanInstall {
					if subtleButton(c, a.tr("前往 GitHub 下载", "Download on GitHub"), 5, 12).Clicked() {
						a.openUpdateReleasePage()
					}
				}
			}
		})

		// Right-aligned primary action + dismiss.
		ui.Row(c).Gap(8).Children(func() {
			switch a.update.phase {
			case updateAvailable:
				if subtleButton(c, a.tr("关闭", "Close"), 5, 14).Clicked() {
					a.closeAboutModal()
				}
				if a.update.offer != nil && a.update.offer.CanInstall {
					if glowPrimaryButton(c, a.tr("立即更新", "Install Update"), 5, 14).Clicked() {
						a.startUpdateInstall()
					}
				} else {
					if glowPrimaryButton(c, a.tr("前往 GitHub 下载", "Download on GitHub"), 5, 14).Clicked() {
						a.openUpdateReleasePage()
					}
				}
			case updateReady:
				if subtleButton(c, a.tr("关闭", "Close"), 5, 14).Clicked() {
					a.closeAboutModal()
				}
				if glowPrimaryButton(c, a.tr("立即重启并更新", "Restart & Update"), 5, 14).Clicked() {
					a.restartToApplyUpdateLocked(a.win == nil)
				}
			default:
				if glowPrimaryButton(c, a.tr("关闭", "Close"), 5, 14).Clicked() {
					a.closeAboutModal()
				}
			}
		})
	})
}
