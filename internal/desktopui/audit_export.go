package desktopui

import (
	"context"
	"errors"
	"os"

	"ssh-guard/internal/store"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type auditExportDialog struct {
	open, picking, overwrite bool
	path, format, err        string
	filter                   store.AuditFilter
	cancel                   context.CancelFunc
	done                     <-chan struct{}
}

func (a *App) beginAuditExport() {
	if !a.unlocked || a.auditExport != nil {
		return
	}
	a.auditOpen = false
	a.auditExport = &auditExportDialog{open: true, format: "csv", filter: a.auditSearch.applied}
}

func (a *App) chooseAuditExport(d *auditExportDialog) {
	if a.auditExport != d || d.picking || d.done != nil {
		return
	}
	d.picking = true
	format := d.format
	go func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: a.win, Title: "导出审计记录", DefaultPath: "ssh-guard-audit." + format, Filters: []mygo.FileFilter{{Name: "审计记录", Extensions: []string{format}}}})
		a.runUI(func() {
			if a.auditExport != d {
				return
			}
			d.picking = false
			if err != nil {
				d.err = err.Error()
				return
			}
			if path == "" {
				return
			}
			_, statErr := os.Lstat(path)
			if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
				d.err = statErr.Error()
				return
			}
			d.path, d.overwrite, d.err = path, statErr == nil, ""
		})
	}()
}

func (a *App) closeAuditExport() {
	d := a.auditExport
	if d == nil {
		return
	}
	a.auditExport = nil
	if d.cancel != nil {
		d.cancel()
		<-d.done
	}
}

func (a *App) startAuditExport(d *auditExportDialog) {
	if a.auditExport != d || d.picking || d.done != nil || d.path == "" {
		return
	}
	_, statErr := os.Lstat(d.path)
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		d.err = statErr.Error()
		return
	}
	if (statErr == nil) != d.overwrite {
		d.err = "目标文件状态已改变，请重新选择导出位置。"
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	d.cancel, d.done = cancel, done
	go func() {
		err := a.store.ExportAudit(ctx, a.vault, d.filter, d.path, d.format, d.overwrite)
		cancel()
		close(done)
		a.runUI(func() {
			if a.auditExport != d {
				return
			}
			d.cancel, d.done = nil, nil
			if err != nil {
				d.err = err.Error()
				return
			}
			a.auditExport = nil
			a.pushToast("审计记录已导出", d.path, "success")
		})
	}()
}

func (a *App) renderAuditExport(c *ui.Context) {
	d := a.auditExport
	if d == nil {
		return
	}
	palette := colors(c)
	modal := ui.DialogBase(c, &d.open, func(backdrop, panel ui.Element) {
		styleModalPanel(c, backdrop, panel, 540)
		modalHeader(c, "导出审计记录", a.closeAuditExport)
		ui.Text(c, "导出包含当前筛选条件下的全部记录和远端路径，凭据与历史详情不会导出。").TextColor(palette.TextMuted)
		old := d.format
		ui.RadioGroup(c, func() { ui.Radio(c, &d.format, "csv", "CSV"); ui.Radio(c, &d.format, "ndjson", "NDJSON") }).Row().Gap(12)
		if old != d.format {
			d.path = ""
			d.overwrite = false
		}
		if applyDisabledButton(subtleButton(c, "选择保存位置", 4, 10), d.picking || d.done != nil).Clicked() {
			a.chooseAuditExport(d)
		}
		if d.path != "" {
			ui.Text(c, d.path).TextColor(palette.TextPrimary)
		}
		if d.overwrite {
			ui.Text(c, "确认后将替换已有文件。").TextColor(palette.Warn)
		}
		errorBanner(c, d.err)
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if subtleButton(c, "取消", 6, 12).Clicked() {
				a.closeAuditExport()
			}
			if applyDisabledButton(glowPrimaryButton(c, "确认导出", 6, 15), d.path == "" || d.picking || d.done != nil).Clicked() {
				a.startAuditExport(d)
			}
		})
	})
	if modal.Dismissed() {
		a.closeAuditExport()
	}
}
