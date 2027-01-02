package desktopui

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"

	"ssh-guard/internal/privatefile"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func (a *App) chooseSummaryPath(d *recordingSummaryDialog, run *summaryRun) {
	if run.markdown == "" || run.picking || run.writing != nil || !a.checkSummary(d, run) {
		return
	}
	run.picking = true
	d.err = ""
	opts := mygo.SaveDialogOptions{Parent: a.win, Title: a.tr("导出录像摘要", "Export Recording Summary"), DefaultPath: "summary.md", Filters: []mygo.FileFilter{{Name: "Markdown", Extensions: []string{"md"}}}}
	epoch := run.epoch
	go func() {
		path, err := mygo.Dialog.Save(opts)
		a.runUIEpoch(epoch, func() { a.summaryPathChosen(d, run, path, err) })
	}()
}

func (a *App) summaryPathChosen(d *recordingSummaryDialog, run *summaryRun, path string, pickErr error) {
	if !run.picking || !a.checkSummary(d, run) {
		return
	}
	run.picking = false
	if pickErr != nil {
		d.err = a.tr("无法选择保存位置。", "Could not choose a destination.")
		return
	}
	if path == "" {
		return
	}
	path, err := filepath.Abs(path)
	info, statErr := os.Lstat(path)
	if err != nil || path == d.recording.FilePath+".lock" || statErr != nil && !errors.Is(statErr, os.ErrNotExist) ||
		info != nil && (!info.Mode().IsRegular() || os.SameFile(run.source, info)) {
		d.err = a.tr("请选择其他文件。", "Choose a different file.")
		return
	}
	run.path, run.original = path, info
}

func stageSummary(ctx context.Context, path, markdown string) summaryStage {
	if err := ctx.Err(); err != nil {
		return summaryStage{err: err}
	}
	staging := filepath.Join(filepath.Dir(path), ".ssh-guard-summary-"+rand.Text())
	f, err := privatefile.Create(staging, false)
	if err != nil {
		return summaryStage{err: err}
	}
	if _, err = io.WriteString(f, markdown); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(staging)
		return summaryStage{err: err}
	}
	return summaryStage{path: staging}
}

func (a *App) startSummaryExport(d *recordingSummaryDialog, run *summaryRun) {
	if run.picking || run.writing != nil || run.markdown == "" || run.path == "" || !a.checkSummary(d, run) {
		return
	}
	a.touchActivity()
	d.err = ""
	run.writing = a.stageMarkdown(run.ctx, run.path, run.markdown)
}

func (a *App) stageMarkdown(ctx context.Context, path, markdown string) <-chan summaryStage {
	writing := make(chan summaryStage)
	a.trackTeardown(func() {
		stage := stageSummary(ctx, path, markdown)
		// An unbuffered handoff keeps cleanup with this worker if the review
		// closes or its source changes before the UI accepts the staged file.
		select {
		case writing <- stage:
		case <-ctx.Done():
			if stage.path != "" {
				os.Remove(stage.path)
			}
		}
	})
	return writing
}

func (a *App) finishSummaryExport(d *recordingSummaryDialog, run *summaryRun, stage summaryStage) {
	if stage.path != "" {
		defer os.Remove(stage.path)
	}
	if !a.checkSummary(d, run) {
		return
	}
	err := stage.err
	if err == nil {
		err = a.publishSummary(d, run, stage.path)
	}
	if err != nil {
		run.path, run.original = "", nil
		d.err = a.tr("导出失败，请核对录像和保存位置。", "Export failed. Check the recording and destination.")
		return
	}
	a.pushToast(a.tr("摘要已导出", "Summary exported"), run.path, "success")
	a.closeRecordingSummary()
}

func (a *App) publishSummary(d *recordingSummaryDialog, run *summaryRun, staging string) error {
	lock, err := privatefile.TryLock(d.recording.FilePath + ".lock")
	if err != nil {
		return err
	}
	defer lock.Close()
	return a.vault.CommitAt(run.vaultRevision, false, func() error {
		source, err := os.Lstat(d.recording.FilePath)
		if err != nil || !sameSummaryFile(run.source, source) {
			return os.ErrInvalid
		}
		if run.original != nil && os.SameFile(source, run.original) {
			return os.ErrInvalid
		}
		return a.publishMarkdown(run.ctx, run.epoch, staging, run.path, run.original)
	})
}

// Both summary and fleet exports hold the originating vault revision during
// publication. Only the reviewed destination may be replaced.
func (a *App) publishMarkdown(ctx context.Context, epoch uint64, staging, path string, original os.FileInfo) error {
	if original != nil {
		current, err := os.Lstat(path)
		if err != nil || !sameSummaryFile(original, current) {
			return os.ErrInvalid
		}
	}
	if ctx.Err() != nil || a.unlockEpoch.Load() != epoch {
		return context.Canceled
	}
	return privatefile.Publish(staging, path, original != nil)
}

func (a *App) renderSummaryExport(c *ui.Context, d *recordingSummaryDialog, run *summaryRun) {
	ui.TextArea(c.Key(run), &run.markdown).ReadOnly(true).FillWidth().Height(240).Label(a.tr("摘要预览", "Summary preview"))
	if run.picking {
		return
	}
	if run.path == "" {
		ui.Row(c).Justify(ui.End).Children(func() {
			if subtleButton(c, a.tr("导出 Markdown…", "Export Markdown…"), 6, 12).Clicked() {
				a.chooseSummaryPath(d, run)
			}
		})
		return
	}
	ui.Text(c, run.path).SingleLine().TruncateMiddle().Tooltip(run.path)
	label := a.tr("确认明文导出", "Export Plaintext")
	if run.original != nil {
		label = a.tr("明文导出并覆盖", "Export Plaintext and Replace")
	}
	ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
		if subtleButton(c, a.tr("取消", "Cancel"), 6, 12).Clicked() {
			if run.writing != nil {
				d.reset()
			} else {
				run.path, run.original = "", nil
			}
			return
		}
		if applyDisabledButton(glowPrimaryButton(c, label, 6, 14), run.writing != nil).Clicked() {
			a.startSummaryExport(d, run)
		}
	})
}
