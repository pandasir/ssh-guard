package desktopui

import (
	"context"
	"math"
	"strconv"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

type recordingRetentionDialog struct {
	open, enabled     bool
	days, maxMiB, err string
}

type recordingCleanupDialog struct {
	recording store.Recording
	open      bool
}

func (a *App) renderRecordingCleanup(c *ui.Context) {
	d := a.recordingCleanup
	if d == nil {
		return
	}
	result := ui.AlertDialog(c, &d.open, "清理损坏或缺失的录像？",
		"将永久删除会话 "+d.recording.ID+" 的录像记录及仍在受管目录中的对应文件。",
		"取消", "确认清理")
	switch result {
	case 1:
		a.recordingCleanup = nil
		a.touchActivity()
		if err := sshproxy.DeleteDamagedRecording(context.Background(), a.store, a.vault, a.recordingsDir, d.recording); err != nil {
			a.pushToast("清理录像失败", err.Error(), "error")
			return
		}
		a.openRecordingsModal()
		signalRecordingSweep(a.recordingSweepSignal)
	case 0, ui.AlertDismissed:
		a.recordingCleanup = nil
	}
}

func (a *App) openRecordingRetention() {
	policy, err := a.store.GetRecordingRetention(context.Background())
	if err != nil {
		a.pushToast("读取录像策略失败", err.Error(), "error")
		return
	}
	a.recordingsOpen = false
	a.recordingRetention = &recordingRetentionDialog{open: true, enabled: policy.Enabled, days: strconv.FormatInt(policy.Days, 10), maxMiB: strconv.FormatInt(policy.MaxBytes/(1<<20), 10)}
}

func (a *App) saveRecordingRetention(d *recordingRetentionDialog) {
	days, err := strconv.ParseInt(d.days, 10, 64)
	if err != nil {
		d.err = "请输入有效的保留天数。"
		return
	}
	limit, err := strconv.ParseInt(d.maxMiB, 10, 64)
	if err != nil || limit < 0 || limit > math.MaxInt64/(1<<20) {
		d.err = "请输入有效的容量上限。"
		return
	}
	policy := store.RecordingRetention{Enabled: d.enabled, Days: days, MaxBytes: limit * (1 << 20)}
	if err := a.store.SetRecordingRetention(context.Background(), policy); err != nil {
		d.err = err.Error()
		return
	}
	a.recordingRetention = nil
	signalRecordingSweep(a.recordingSweepSignal)
}

func (a *App) renderRecordingRetention(c *ui.Context) {
	d := a.recordingRetention
	if d == nil {
		return
	}
	dialog := ui.DialogBase(c, &d.open, func(backdrop, panel ui.Element) {
		styleModalPanel(backdrop, panel, 510)
		ui.Text(c, "录像保留策略").FontSize(16).Bold().TextColor(colTextPrimary)
		ui.Checkbox(c.Key("recording-retention-enabled"), &d.enabled, "自动清理受管录像")
		ui.Text(c, "启用后也会清理符合条件的旧版明文录像。0 表示该项不限。").TextColor(colWarn)
		ui.Text(c, "容量上限适用于已完成和正在录制的录像。").TextColor(colTextMuted)
		ui.Field(c, "保留天数", func() { ui.TextInput(c.Key("recording-retention-days"), &d.days).Placeholder("0") })
		ui.Field(c, "总容量上限（MiB）", func() { ui.TextInput(c.Key("recording-retention-size"), &d.maxMiB).Placeholder("0") })
		if a.recordingSweepPending {
			ui.Text(c, "部分受管录像尚未清理，容量仍超过上限。").TextColor(colWarn)
		}
		if d.err != "" {
			ui.Text(c, d.err).TextColor(colDanger)
		}
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if subtleButton(c, "取消", 6, 12).Clicked() {
				a.recordingRetention = nil
			}
			if glowPrimaryButton(c, "保存", 6, 15).Clicked() {
				a.saveRecordingRetention(d)
			}
		})
	})
	if dialog.Dismissed() && a.recordingRetention == d {
		a.recordingRetention = nil
	}
}
