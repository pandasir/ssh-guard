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
	a.touchActivity()
	a.clearUnlockInputs()
	if a.unlocked {
		a.closeSiblingModals()
	}
	a.vaultDialog = &vaultDialog{action: action, open: true}
}

func (a *App) closeVaultDialog() {
	if d := a.vaultDialog; d != nil {
		a.vaultDialog = nil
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
	d.err = ""
	if d.action != vaultExport && current == "" {
		if d.action == vaultRestore {
			d.err = a.tr("请输入备份密码。", "Enter the backup password.")
		} else {
			d.err = a.tr("请输入当前主密码。", "Enter your current master password.")
		}
		return
	}
	if len(next) < 8 || next != confirm {
		d.err = a.tr("新密码至少需要 8 位，两次输入必须一致。", "Password must be at least 8 characters and match.")
		return
	}
	d.clearInputs()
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
		a.stopBackgroundWork()
		a.closeAllTabs()
		if a.jumpPool != nil {
			a.jumpPool.DrainAll()
		}
		a.stopReplay()
		d.prepared = true
		// Pane closure detaches immediately. Let recordings and pending dials
		// finish before rotation takes its write lock, keeping Cancel responsive.
		go func() {
			a.teardownWG.Wait()
			ready <- nil
		}()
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
			d.err = a.tr("备份密码错误。", "Incorrect backup password.")
		} else {
			d.err = a.tr("当前主密码错误。", "Incorrect master password.")
		}
		return
	case err != nil:
		d.err = err.Error()
		return
	}
	a.closeVaultDialog()
	switch d.action {
	case vaultExport:
		a.pushToast(a.tr("加密备份已保存", "Backup saved"), d.path, "success")
	case vaultRestore:
		a.initialized = true
		a.unlockErr = ""
		a.unlockInfo = a.tr("已恢复备份，请使用新主密码解锁。", "Vault restored. Unlock with your new master password.")
	case vaultRotate:
		a.LockVault(a.tr("主密码已更换，请使用新主密码解锁。", "Master password changed. Unlock with your new password."))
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
	palette := colors(c)
	dialog := ui.DialogBase(c.Key("vault-operation"), &d.open, func(backdrop, panel ui.Element) {
		styleModalPanel(c, backdrop, panel, 470)
		title, nextLabel := a.tr("导出加密备份", "Export Encrypted Backup"), a.tr("备份密码", "Backup Password")
		if d.action == vaultRestore {
			title, nextLabel = a.tr("恢复加密备份", "Restore Encrypted Backup"), a.tr("新的主密码", "New Master Password")
		} else if d.action == vaultRotate {
			title, nextLabel = a.tr("更换主密码", "Change Master Password"), a.tr("新的主密码", "New Master Password")
		}
		modalHeader(c, title, func() { a.cancelVaultAction(d) }, d.cancelled)
		if d.action == vaultExport {
			ui.Text(c, a.tr("请为备份设置独立密码，并选择一个新文件名。", "Choose a separate backup password and destination file.")).TextColor(palette.TextMuted)
		} else if d.action == vaultRestore {
			ui.Text(c, a.tr("选择离线加密备份文件，并输入备份密码与新的主密码。", "Choose a backup file and enter its password and a new master password.")).TextColor(palette.TextMuted)
		} else if d.action == vaultRotate {
			noteColor := palette.TextMuted
			if len(a.tabs) > 0 {
				noteColor = palette.Warn
			}
			ui.Text(c, a.tr("更换成功后会关闭当前会话并锁定保险库。", "Active sessions will close and the vault will lock after changing the password.")).TextColor(noteColor)
		}
		busy := d.done != nil || d.picking
		if d.action != vaultRotate {
			step1Title, pickLabel := a.tr("步骤 1 · 选择备份文件", "Step 1 · Choose Backup File"), a.tr("选择备份文件", "Choose File")
			if d.action == vaultExport {
				step1Title, pickLabel = a.tr("步骤 1 · 选择保存位置", "Step 1 · Choose Destination"), a.tr("选择保存位置", "Save As")
			}
			ui.Column(c).Gap(6).Padding(10).Radius(8).Background(palette.InputBg).Border(1, palette.Border).Children(func() {
				ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
					ui.Text(c, step1Title).FontSize(12).Bold().TextColor(palette.TextSecondary)
					if applyDisabledButton(subtleButton(c, pickLabel, 4, 10), busy).Clicked() {
						a.chooseVaultFile(d)
					}
				})
				if d.path != "" {
					ui.Text(c, d.path).FontSize(11.5).TextColor(palette.TextMuted)
				} else {
					ui.Text(c, a.tr("尚未选择文件", "No file selected")).FontSize(11.5).TextColor(palette.TextDim)
				}
			})
		}
		if d.path != "" || d.action == vaultRotate {
			if d.action != vaultRotate {
				step2Title := a.tr("步骤 2 · 设置独立备份密码", "Step 2 · Set Backup Password")
				if d.action == vaultRestore {
					step2Title = a.tr("步骤 2 · 验证备份密码并设置新主密码", "Step 2 · Verify Backup & Set Master Password")
				}
				ui.Text(c, step2Title).FontSize(12).Bold().TextColor(palette.TextSecondary)
			}
			fields := c.Key(fmt.Sprintf("passwords-%d", d.inputKey))
			if d.action != vaultExport {
				currentLabel := a.tr("当前主密码", "Current Master Password")
				if d.action == vaultRestore {
					currentLabel = a.tr("备份密码", "Backup Password")
				}
				ui.Field(fields, currentLabel, func() {
					ui.TextInput(fields.Key("current"), &d.current).Password().Disabled(busy).AutoFocus()
				})
			}
			ui.Field(fields, nextLabel, func() {
				inp := ui.TextInput(fields.Key("next"), &d.next).Password().Disabled(busy)
				if d.action == vaultExport {
					inp.AutoFocus()
				}
			})
			ui.Field(fields, a.tr("确认", "Confirm ")+nextLabel, func() {
				if ui.TextInput(fields.Key("confirm"), &d.confirm).Password().Disabled(busy).Submitted() {
					a.startVaultAction(d)
				}
			})
		}
		errorBanner(c, d.err)
		if d.done != nil {
			label := a.tr("正在处理…", "Working...")
			if d.cancelled {
				label = a.tr("正在取消…", "Canceling...")
			}
			ui.Text(c, label).TextColor(palette.TextMuted)
		}
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if applyDisabledButton(subtleButton(c, a.tr("取消", "Cancel"), 5, 10), d.cancelled).Clicked() {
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
