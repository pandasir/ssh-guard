package desktopui

import (
	"context"
	"errors"
	"os"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type recordingExportDialog struct {
	recording     store.Recording
	path, err     string
	open, picking bool
	overwrite     bool
	cancel        context.CancelFunc
	done          <-chan struct{}
}

func (a *App) beginRecordingExport(rec store.Recording) {
	if !a.unlocked || a.recordingExport != nil {
		return
	}
	a.recordingsOpen = false
	d := &recordingExportDialog{recording: rec, open: true, picking: true}
	a.recordingExport = d
	go func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: a.win, Title: "导出明文录像", DefaultPath: rec.ID + ".cast", Filters: []mygo.FileFilter{{Name: "asciinema 录像", Extensions: []string{"cast"}}}})
		a.runUI(func() {
			if a.recordingExport != d {
				return
			}
			d.picking = false
			if err != nil {
				d.err = err.Error()
				return
			}
			if path == "" {
				a.recordingExport = nil
				return
			}
			d.path = path
			_, statErr := os.Lstat(path)
			if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
				d.err = statErr.Error()
				return
			}
			d.overwrite = statErr == nil
		})
	}()
}

func (a *App) closeRecordingExport() {
	d := a.recordingExport
	if d == nil {
		return
	}
	a.recordingExport = nil
	if d.cancel != nil {
		d.cancel()
		<-d.done
	}
	signalRecordingSweep(a.recordingSweepSignal)
}

func (a *App) startRecordingExport(d *recordingExportDialog) {
	if a.recordingExport != d || d.picking || d.done != nil || d.path == "" {
		return
	}
	_, statErr := os.Lstat(d.path)
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		d.err = statErr.Error()
		return
	}
	overwrite := statErr == nil
	if overwrite != d.overwrite {
		d.err = "目标文件状态已改变，请重新选择导出位置。"
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	d.cancel, d.done = cancel, done
	go func() {
		err := sshproxy.ExportRecording(ctx, a.vault, d.recording, d.path, overwrite)
		cancel()
		close(done)
		a.runUI(func() {
			if a.recordingExport != d {
				return
			}
			d.cancel, d.done = nil, nil
			if err != nil {
				d.err = err.Error()
				return
			}
			signalRecordingSweep(a.recordingSweepSignal)
			a.recordingExport = nil
			a.pushToast("录像已导出", d.path, "success")
		})
	}()
}

func (a *App) renderRecordingExport(c *ui.Context) {
	d := a.recordingExport
	if d == nil {
		return
	}
	dialog := ui.DialogBase(c, &d.open, func(backdrop, panel ui.Element) {
		styleModalPanel(backdrop, panel, 520)
		ui.Text(c, "导出明文录像").FontSize(16).Bold().TextColor(colTextPrimary)
		if d.picking {
			ui.Text(c, "正在选择保存位置…").TextColor(colTextMuted)
			return
		}
		ui.Text(c, "导出的录像包含可读取的终端内容，请妥善保管。").TextColor(colWarn)
		ui.Text(c, d.path).TextColor(colTextPrimary)
		if d.overwrite {
			ui.Text(c, "确认后将替换已有文件。").TextColor(colWarn)
		}
		if d.err != "" {
			ui.Text(c, d.err).TextColor(colDanger)
		}
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if subtleButton(c, "取消", 6, 12).Clicked() {
				a.closeRecordingExport()
			}
			if glowPrimaryButton(c, "确认导出", 6, 15).Disabled(d.done != nil).Clicked() {
				a.startRecordingExport(d)
			}
		})
	})
	if dialog.Dismissed() {
		a.closeRecordingExport()
	}
}
