package desktopui

import (
	"context"
	"errors"
	"fmt"

	"ssh-guard/internal/crypto"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type vaultAction int

const (
	vaultExport vaultAction = iota
	vaultRestore
	vaultRotate
	vaultQuickUnlock
)

type vaultDialog struct {
	action                   vaultAction
	open, picking, cancelled bool
	prepared                 bool
	path, err                string
	current, next, confirm   string
	inputKey                 int
	cancel                   context.CancelFunc
	done                     <-chan struct{}
}

func (d *vaultDialog) clearInputs() {
	d.current, d.next, d.confirm = "", "", ""
	d.inputKey++
}

func (a *App) openVaultDialog(action vaultAction) {
	if a.vaultDialog != nil || (action == vaultRestore && a.initialized) || (action != vaultRestore && !a.unlocked) {
		return
	}
	if action == vaultQuickUnlock {
		if a.quickPlatform == nil || a.quickScope == "" {
			return
		}
		a.reloadQuickUnlock()
	} else {
		a.cancelQuickUnlock()
	}
	a.touchActivity()
	a.clearUnlockInputs()
	a.closeHostImport()
	a.closeSSHKeyEditor()
	a.closeGuardRules()
	a.hostOpen = false
	a.hostModal.clearSecrets()
	a.vaultDialog = &vaultDialog{action: action, open: true}
}

func (a *App) closeVaultDialog() {
	if d := a.vaultDialog; d != nil {
		a.vaultDialog = nil
		if d.action == vaultQuickUnlock {
			a.cancelQuickUnlock()
		}
		d.clearInputs()
		if d.cancel != nil {
			d.cancel()
			<-d.done
		}
	}
}

func (a *App) chooseVaultFile(d *vaultDialog) {
	a.touchActivity()
	d.clearInputs()
	d.picking, d.err = true, ""
	go func() {
		path, err := a.pickVaultFile(d.action)
		a.runUI(func() {
			if a.vaultDialog != d {
				return
			}
			d.picking = false
			if err != nil {
				d.err = err.Error()
			} else if path != "" {
				d.path = path
			}
		})
	}()
}

func (a *App) pickVaultFile(action vaultAction) (string, error) {
	filters := []mygo.FileFilter{{Name: "SSH-Guard 加密备份", Extensions: []string{"sshguard"}}}
	if action == vaultExport {
		return mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent: a.win, Title: "保存加密备份", DefaultPath: "ssh-guard-backup.sshguard", Filters: filters,
		})
	}
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent: a.win, Title: "选择 SSH-Guard 加密备份", Filters: filters,
	})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

func (a *App) startVaultAction(d *vaultDialog) {
	if a.vaultDialog != d || d.done != nil || d.picking || (d.action != vaultRotate && d.path == "") {
		return
	}
	a.touchActivity()
	current, next, confirm := d.current, d.next, d.confirm
	d.clearInputs()
	d.err = ""
	if d.action != vaultExport && current == "" {
		if d.action == vaultRestore {
			d.err = "请输入备份密码。"
		} else {
			d.err = "请输入当前主密码。"
		}
		return
	}
	if len(next) < 8 || next != confirm {
		d.err = "新密码至少需要 8 位，两次输入必须一致。"
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	d.cancel, d.done = cancel, done
	action, path := d.action, d.path
	go func() {
		var err error
		switch action {
		case vaultExport:
			err = a.store.ExportVault(ctx, a.vault, next, path)
		case vaultRestore:
			err = a.store.RestoreVault(ctx, path, current, next)
		case vaultRotate:
			err = a.store.RotateVaultPrepared(ctx, a.vault, current, next, func(ctx context.Context) error { return a.prepareVaultRotation(ctx, d) })
		}
		current, next = "", ""
		cancel()
		close(done)
		a.runUI(func() { a.finishVaultAction(d, err) })
	}()
}

func (a *App) prepareVaultRotation(ctx context.Context, d *vaultDialog) error {
	ready := make(chan error, 1)
	go a.runUI(func() {
		if ctx.Err() != nil || a.vaultDialog != d || !a.unlocked {
			ready <- context.Canceled
			return
		}
		a.closeRecordingExport()
		a.closeAuditExport()
		a.recordingRetention = nil
		a.recordingCleanup = nil
		a.stopRecordingRecovery()
		a.cancelRouteDiagnostics()
		a.closeQuickJumpModal()
		a.closeHostImport()
		a.closeSSHKeyEditor()
		a.closeAllTabs()
		if a.jumpPool != nil {
			a.jumpPool.DrainAll()
		}
		a.stopReplay()
		d.prepared = true
		ready <- nil
	})
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-ready:
		return err
	}
}

func (a *App) finishVaultAction(d *vaultDialog, err error) {
	if a.vaultDialog != d {
		return
	}
	d.cancel, d.done = nil, nil
	d.cancelled = false
	if err != nil && d.prepared && a.unlocked {
		d.prepared = false
		a.startRecordingRecovery()
	}
	switch {
	case errors.Is(err, context.Canceled):
		a.closeVaultDialog()
		return
	case errors.Is(err, crypto.ErrInvalidMasterKey):
		if d.action == vaultRestore {
			d.err = "备份密码错误。"
		} else {
			d.err = "当前主密码错误。"
		}
		return
	case err != nil:
		d.err = err.Error()
		return
	}
	a.closeVaultDialog()
	switch d.action {
	case vaultExport:
		a.pushToast("加密备份已保存", d.path, "success")
	case vaultRestore:
		a.initialized = true
		a.reloadQuickUnlock()
		a.cleanupQuickUnlockWithNotice()
		a.unlockErr = ""
		a.unlockInfo = "已恢复备份，请使用新主密码解锁。"
	case vaultRotate:
		a.LockVault("主密码已更换，请使用新主密码解锁。")
		a.cleanupQuickUnlockWithNotice()
	}
}

func (a *App) cancelVaultAction(d *vaultDialog) {
	d.clearInputs()
	if d.cancel != nil {
		d.cancelled = true
		d.cancel()
		d.open = true
		return
	}
	a.closeVaultDialog()
}

func (a *App) renderVaultDialog(c *ui.Context) {
	d := a.vaultDialog
	if d == nil {
		return
	}
	if d.action == vaultQuickUnlock {
		a.renderQuickUnlockSettings(c, d)
		return
	}
	dialog := ui.DialogBase(c.Key("vault-operation"), &d.open, func(backdrop, panel ui.Element) {
		styleModalPanel(backdrop, panel, 470)
		title, nextLabel := "导出加密备份", "备份密码"
		if d.action == vaultRestore {
			title, nextLabel = "恢复加密备份", "新的主密码"
		} else if d.action == vaultRotate {
			title, nextLabel = "更换主密码", "新的主密码"
		}
		ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
			ui.Text(c, title).FontSize(16).Bold().TextColor(colTextPrimary)
			if subtleButton(c, "×", 2, 8).Disabled(d.cancelled).Clicked() {
				a.cancelVaultAction(d)
			}
		})
		if d.action == vaultExport {
			ui.Text(c, "请为备份设置独立密码，并选择一个新文件名。").TextColor(colTextMuted)
		} else if d.action == vaultRestore {
			ui.Text(c, "选择离线加密备份文件，并输入备份密码与新的主密码。").TextColor(colTextMuted)
		} else if d.action == vaultRotate {
			ui.Text(c, "更换成功后会关闭当前会话并锁定保险库。").TextColor(colTextMuted)
		}
		busy := d.done != nil || d.picking
		if d.action != vaultRotate {
			step1Title, pickLabel := "步骤 1 · 选择备份文件", "选择备份文件"
			if d.action == vaultExport {
				step1Title, pickLabel = "步骤 1 · 选择保存位置", "选择保存位置"
			}
			ui.Column(c).Gap(6).Padding(10).Radius(8).Background(colInputBg).Border(1, colBorder).Children(func() {
				ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
					ui.Text(c, step1Title).FontSize(12).Bold().TextColor(colTextSecondary)
					if applyDisabledButton(subtleButton(c, pickLabel, 4, 10), busy).Clicked() {
						a.chooseVaultFile(d)
					}
				})
				if d.path != "" {
					ui.Text(c, d.path).FontSize(11.5).TextColor(colTextMuted)
				} else {
					ui.Text(c, "尚未选择文件").FontSize(11.5).TextColor(colTextDim)
				}
			})
		}
		if !busy && (d.path != "" || d.action == vaultRotate) {
			if d.action != vaultRotate {
				step2Title := "步骤 2 · 设置独立备份密码"
				if d.action == vaultRestore {
					step2Title = "步骤 2 · 验证备份密码并设置新主密码"
				}
				ui.Text(c, step2Title).FontSize(12).Bold().TextColor(colTextSecondary)
			}
			fields := c.Key(fmt.Sprintf("passwords-%d", d.inputKey))
			if d.action != vaultExport {
				currentLabel := "当前主密码"
				if d.action == vaultRestore {
					currentLabel = "备份密码"
				}
				ui.Field(fields, currentLabel, func() {
					ui.TextInput(fields.Key("current"), &d.current).Password().AutoFocus()
				})
			}
			ui.Field(fields, nextLabel, func() {
				inp := ui.TextInput(fields.Key("next"), &d.next).Password()
				if d.action == vaultExport {
					inp.AutoFocus()
				}
			})
			ui.Field(fields, "确认"+nextLabel, func() {
				if ui.TextInput(fields.Key("confirm"), &d.confirm).Password().Submitted() {
					a.startVaultAction(d)
				}
			})
		}
		if d.err != "" {
			ui.Text(c, d.err).TextColor(colDanger)
		}
		if d.done != nil {
			label := "正在处理…"
			if d.cancelled {
				label = "正在取消…"
			}
			ui.Text(c, label).TextColor(colTextMuted)
		}
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if applyDisabledButton(subtleButton(c, "取消", 5, 10), d.cancelled).Clicked() {
				a.cancelVaultAction(d)
			}
			if applyDisabledButton(glowPrimaryButton(c, title, 5, 10), busy || (d.path == "" && d.action != vaultRotate)).Clicked() {
				a.startVaultAction(d)
			}
		})
	})
	if (dialog.Dismissed() || !d.open) && a.vaultDialog == d {
		a.cancelVaultAction(d)
	}
}
