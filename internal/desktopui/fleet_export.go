package desktopui

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type fleetExport struct {
	ctx            context.Context
	cancel         context.CancelFunc
	markdown, path string
	original       os.FileInfo
	writing        <-chan summaryStage
}

func (d *fleetDialog) cancelExport() {
	if d.export != nil {
		d.export.cancel()
		d.export.markdown, d.export.path = "", ""
		d.export.original = nil
		d.export = nil
	}
}

func (a *App) chooseFleetPath(d *fleetDialog) {
	if d.page != fleetReportPage || d.export != nil || d.report == "" || !a.checkFleet(d) {
		return
	}
	ctx, cancel := context.WithCancel(d.ctx)
	export := &fleetExport{ctx: ctx, cancel: cancel, markdown: d.report}
	d.export, d.err = export, ""
	opts := mygo.SaveDialogOptions{Parent: a.win, Title: a.tr("导出运维报告", "Export Operations Report"), DefaultPath: "diagnostics.md",
		Filters: []mygo.FileFilter{{Name: "Markdown", Extensions: []string{"md"}}}}
	epoch := d.epoch
	go func() {
		path, err := mygo.Dialog.Save(opts)
		a.runUIEpoch(epoch, func() { a.fleetPathChosen(d, export, path, err) })
	}()
}

func (a *App) fleetPathChosen(d *fleetDialog, export *fleetExport, path string, err error) {
	if d.export != export || export.ctx.Err() != nil || d.report != export.markdown || export.path != "" || !a.checkFleet(d) {
		return
	}
	if err != nil || path == "" {
		d.cancelExport()
		if err != nil {
			d.err = a.tr("无法选择保存位置。", "Could not select a destination.")
		}
		return
	}
	if !export.setPath(path) {
		d.cancelExport()
		d.err = a.tr("请选择其他文件。", "Choose a different file.")
	}
}

func (export *fleetExport) setPath(path string) bool {
	path, err := filepath.Abs(path)
	info, statErr := os.Lstat(path)
	if err != nil || (statErr != nil && !errors.Is(statErr, os.ErrNotExist)) || (info != nil && !info.Mode().IsRegular()) {
		return false
	}
	export.path, export.original = path, info
	return true
}

func (a *App) startFleetExport(d *fleetDialog) {
	e := d.export
	if e == nil || e.writing != nil || e.path == "" || e.markdown != d.report || !a.checkFleet(d) {
		return
	}
	a.touchActivity()
	e.writing = a.stageMarkdown(e.ctx, e.path, e.markdown)
}

func (a *App) pollFleetExport(d *fleetDialog) {
	e := d.export
	if e == nil || e.writing == nil {
		return
	}
	select {
	case stage := <-e.writing:
		if stage.path != "" {
			defer os.Remove(stage.path)
		}
		if !a.checkFleet(d) {
			return
		}
		err := stage.err
		if err == nil && e.markdown == d.report {
			err = a.vault.CommitAt(d.vaultRevision, false, func() error {
				return a.publishMarkdown(e.ctx, d.epoch, stage.path, e.path, e.original)
			})
		} else if err == nil {
			err = context.Canceled
		}
		path := e.path
		d.cancelExport()
		if err != nil {
			d.err = a.tr("导出失败，请重新选择保存位置。", "Export failed. Choose the destination again.")
			return
		}
		a.pushToast(a.tr("报告已导出", "Report exported"), path, "success")
	default:
	}
}

func (a *App) renderFleetReport(c *ui.Context, d *fleetDialog) {
	ui.TextArea(c.Key("fleet-report"), &d.report).ReadOnly(true).FillWidth().Grow(1).Basis(0).MinHeight(0).Label(a.tr("报告预览", "Report preview"))
	e := d.export
	if e != nil && e.path != "" {
		ui.Text(c, e.path).SingleLine().TruncateMiddle().Tooltip(e.path)
	}
	ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
		if e == nil {
			a.fleetBack(c, d)
			ui.Spacer(c)
			if glowPrimaryButton(c, a.tr("导出 Markdown…", "Export Markdown…"), 6, 12).Clicked() {
				a.chooseFleetPath(d)
			}
			return
		}
		if subtleButton(c, a.tr("取消", "Cancel"), 6, 12).Clicked() {
			d.cancelExport()
			return
		}
		ui.Spacer(c)
		if e.path == "" {
			return
		}
		label := a.tr("确认明文导出", "Export Plaintext")
		if e.original != nil {
			label = a.tr("明文导出并覆盖", "Export Plaintext and Replace")
		}
		if applyDisabledButton(glowPrimaryButton(c, label, 6, 12), e.writing != nil).Clicked() {
			a.startFleetExport(d)
		}
	})
}
