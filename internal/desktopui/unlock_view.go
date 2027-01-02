package desktopui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
)

func (a *App) clearUnlockInputs() {
	a.unlockPass = ""
	a.unlockConfirm = ""
	a.unlockGen++
}

func (a *App) submitUnlock() {
	if a.vaultDialog != nil {
		return
	}
	pw := a.unlockPass
	confirm := a.unlockConfirm
	// Immediately discard bound plaintext secrets & rotate input keys so Undo cannot restore them.
	a.clearUnlockInputs()
	a.unlockErr = ""
	a.unlockInfo = ""

	if !a.initialized {
		if len(pw) < 8 {
			a.unlockErr = a.tr("主密码长度至少需要 8 位", "Master password must be at least 8 characters")
			return
		}
		if pw != confirm {
			a.unlockErr = a.tr("两次输入的主密码不一致", "Passwords do not match")
			return
		}
		meta, err := a.vault.Setup(pw)
		if err != nil {
			a.unlockErr = err.Error()
			return
		}
		if err := a.store.SaveVaultMeta(meta); err != nil {
			a.vault.Lock()
			a.unlockErr = a.tr("保存主密钥元数据失败: ", "Failed to save vault metadata: ") + err.Error()
			return
		}
		a.store.AddAuditLog(0, "Vault", "VAULT_SETUP", "INFO", "desktop-local", "初始化主密钥并解锁凭证库")
		a.initialized = true
	} else {
		meta, err := a.store.GetVaultMeta()
		if err != nil {
			a.unlockErr = a.tr("读取主密钥元数据失败: ", "Failed to read vault metadata: ") + err.Error()
			return
		}
		if err := a.vault.Unlock(pw, meta); err != nil {
			a.store.AddAuditLog(0, "Vault", "VAULT_UNLOCK_FAILED", "WARN", "desktop-local", "主密码校验失败")
			a.unlockErr = a.tr("主密码错误", "Incorrect master password")
			return
		}
		a.store.AddAuditLog(0, "Vault", "VAULT_UNLOCK", "INFO", "desktop-local", "主密钥已解锁至内存")
	}

	a.unlocked = true
	epoch := a.unlockEpoch.Add(1)
	a.reloadAIEnabled()
	a.startRecordingRecovery()
	for _, message := range a.sftpNotices {
		a.pushToast(a.tr("SFTP 文件传输", "SFTP File Transfer"), message, "error")
	}
	a.sftpNotices = nil
	if err := a.loadHosts(); err != nil {
		a.pushToast(a.tr("加载主机列表失败", "Failed to load hosts"), err.Error(), "error")
	} else {
		a.startConfiguredTunnels()
	}
	if err := a.loadWorkspaces(); err != nil {
		a.pushToast(a.tr("加载工作区失败", "Failed to load workspaces"), err.Error(), "error")
	}
	if a.idle != nil {
		a.idle.Start(func(reason string) {
			a.runUIEpoch(epoch, func() {
				if a.unlocked {
					a.LockVault(reason)
				}
			})
		})
	}
}

func (a *App) renderUnlockView(c *ui.Context) {
	title := a.tr("解锁凭证保险库", "Unlock Vault")
	btnLabel := a.tr("解锁", "Unlock")
	if !a.initialized {
		title = a.tr("初始化主密钥 (首次启动)", "Create Master Password")
		btnLabel = a.tr("创建保险库", "Create Vault")
	}

	palette := colors(c)
	ui.Column(c).Fill().Center().Background(palette.CanvasBg).Children(func() {
		ui.Column(c).Width(410).Padding(24).Gap(14).Radius(12).
			Background(palette.ModalBg).Border(1, palette.BorderStrong).
			Children(func() {
				ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, iconLockSVG).Size(18, 18).TextColor(palette.TextSecondary)
						ui.Text(c, title).FontSize(17).FontWeight(600).TextColor(palette.TextPrimary)
					})
					toggleLabel := "EN"
					nextLang := LangEn
					tip := "Switch to English"
					if a.isEnglish() {
						toggleLabel = "中文"
						nextLang = LangZhCN
						tip = "切换到简体中文"
					}
					if subtleButton(c.Key("unlock-lang-toggle"), toggleLabel, 3, 8).Label(tip).Tooltip(tip).Clicked() {
						a.setLanguage(nextLang)
					}
				})

				if a.unlockInfo != "" {
					bg, border, fg := palette.WarnBg, palette.WarnBorder, palette.Warn
					if strings.HasPrefix(a.unlockInfo, "已") || strings.HasPrefix(a.unlockInfo, "Restored") || strings.HasPrefix(a.unlockInfo, "Vault") {
						bg = palette.Selection
						border = palette.BorderStrong
						fg = palette.AccentText
					}
					ui.Box(c).Padding(8, 10).Radius(6).
						Background(bg).Border(1, border).
						Children(func() {
							ui.Text(c, a.unlockInfo).FontSize(12).TextColor(fg)
						})
				}

				ui.Column(c).Gap(10).Children(func() {
					ui.Field(c, a.tr("主密码", "Master Password"), func() {
						// Intentionally omit AutoFocus so the lock screen does not start a 30s
						// 530 ms caret-blink redraw loop on launch that blocks 2s idle framebuffer
						// / Metal drawable trimming (+85 MiB on macOS Retina, +4-9 MiB on Windows).
						placeholder := a.tr("输入主密码", "Enter master password")
						if !a.initialized {
							placeholder = a.tr("请输入至少 8 位主密码", "At least 8 characters")
						}
						in := ui.TextInput(c.Key(fmt.Sprintf("unlock-pw-%d", a.unlockGen)), &a.unlockPass).
							Password().Placeholder(placeholder)
						if in.Submitted() && a.initialized {
							a.submitUnlock()
						}
					})

					if !a.initialized {
						ui.Field(c, a.tr("确认主密码", "Confirm Password"), func() {
							in := ui.TextInput(c.Key(fmt.Sprintf("unlock-confirm-%d", a.unlockGen)), &a.unlockConfirm).
								Password().Placeholder(a.tr("再次输入主密码", "Re-enter master password"))
							if in.Submitted() {
								a.submitUnlock()
							}
						})
					}
				})

				errorBanner(c, a.unlockErr)

				if glowPrimaryButton(c, btnLabel, 9, 16).FillWidth().Clicked() {
					a.submitUnlock()
				}
				if !a.initialized && subtleButton(c, a.tr("从加密备份恢复", "Restore from Backup"), 6, 10).FillWidth().Clicked() {
					a.openVaultDialog(vaultRestore)
				}
			})
	})
}
