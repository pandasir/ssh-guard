package desktopui

import (
	"context"
	"os"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func (a *App) chooseObservationPath(d *observationView) {
	if d.export != nil || d.report == "" || !a.observationSourceCurrent(d.sources) {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	e := &fleetExport{ctx: ctx, cancel: cancel, markdown: d.report}
	d.export = e
	opts := mygo.SaveDialogOptions{Parent: a.win, Title: a.tr("导出观察摘要", "Export observation summary"), DefaultPath: "observation.md", Filters: []mygo.FileFilter{{Name: "Markdown", Extensions: []string{"md"}}}}
	epoch := a.unlockEpoch.Load()
	go func() {
		path, err := mygo.Dialog.Save(opts)
		a.runUIEpoch(epoch, func() { a.observationPathChosen(d, e, path, err) })
	}()
}

func (a *App) observationPathChosen(d *observationView, e *fleetExport, path string, err error) {
	if d.export != e || e.ctx.Err() != nil || e.path != "" {
		return
	}
	if err != nil || path == "" || !e.setPath(path) || !a.observationSourceCurrent(d.sources) {
		if path != "" || err != nil {
			d.err = a.tr("请选择其他文件。", "Choose a different file.")
		}
		d.cancelExport()
	}
}

func (a *App) pollObservationExport(d *observationView) {
	e := d.export
	if e == nil || e.writing == nil {
		return
	}
	select {
	case stage := <-e.writing:
		if stage.path != "" {
			defer os.Remove(stage.path)
		}
		defer d.cancelExport()
		if e.markdown != d.report || !a.observationSourceCurrent(d.sources) {
			return
		}
		err := stage.err
		if err == nil {
			target := d.sources.targets[0]
			err = a.vault.CommitAt(target.vaultRevision, false, func() error { return a.publishMarkdown(e.ctx, target.epoch, stage.path, e.path, e.original) })
		}
		if err != nil {
			d.err = a.tr("导出失败，请核对位置。", "Export failed. Check the destination.")
			return
		}
		a.pushToast(a.tr("已导出观察摘要", "Observation exported"), e.path, "success")
	default:
	}
}

func (a *App) renderObservationExport(c *ui.Context, d *observationView) {
	ui.TextArea(c.Key("report"), &d.report).ReadOnly(true).FillWidth().Grow(1).MinHeight(0).Basis(0).Label(a.tr("摘要预览", "Summary preview"))
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		e := d.export
		if e == nil {
			if subtleButton(c, a.tr("返回", "Back"), 5, 10).Clicked() {
				d.report = ""
				d.err = ""
			}
			ui.Spacer(c)
			if glowPrimaryButton(c, a.tr("导出 Markdown…", "Export Markdown…"), 5, 10).Clicked() {
				a.chooseObservationPath(d)
			}
			return
		}
		if subtleButton(c, a.tr("取消导出", "Cancel export"), 5, 10).Clicked() {
			d.cancelExport()
			return
		}
		if e.path == "" {
			return
		}
		ui.Text(c, e.path).SingleLine().TruncateMiddle().Grow(1).Tooltip(e.path)
		label := a.tr("确认明文导出", "Export plaintext")
		if e.original != nil {
			label = a.tr("明文导出并覆盖", "Export plaintext and replace")
		}
		if applyDisabledButton(glowPrimaryButton(c, label, 5, 10), e.writing != nil).Clicked() && a.observationSourceCurrent(d.sources) {
			a.touchActivity()
			e.writing = a.stageMarkdown(e.ctx, e.path, e.markdown)
		}
	})
}
