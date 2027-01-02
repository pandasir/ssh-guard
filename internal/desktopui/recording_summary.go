package desktopui

import (
	"context"
	"errors"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/privatefile"
	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

type recordingSummaryDialog struct {
	recording       store.Recording
	open            bool
	start, end, err string
	run             *summaryRun
}

type summaryRun struct {
	epoch         uint64
	vaultRevision uint64
	settings      store.AISettings
	sources       []aiSource
	interval      ai.SummaryInterval
	source        os.FileInfo
	ctx           context.Context
	cancel        context.CancelFunc
	reading       <-chan summaryRead
	evidence      ai.SummaryEvidence
	request       *aiRequest
	nextCheck     time.Time
	markdown      string
	picking       bool
	path          string
	original      os.FileInfo
	writing       <-chan summaryStage
}

type summaryRead struct {
	evidence ai.SummaryEvidence
	err      error
}

type summaryStage struct {
	path string
	err  error
}

func (d *recordingSummaryDialog) reset() {
	if run := d.run; run != nil {
		run.cancel()
		if run.request != nil {
			run.request.cancel()
		}
		*run = summaryRun{}
		d.run = nil
	}
	d.err = ""
}

func (a *App) closeRecordingSummary() {
	if d := a.recordingSummary; d != nil {
		a.recordingSummary = nil
		d.reset()
		*d = recordingSummaryDialog{}
	}
}

func (a *App) openRecordingSummary(rec store.Recording) {
	if !a.aiEnabled || !a.unlocked || !a.recordingsOpen {
		return
	}
	a.touchActivity()
	a.closeRecordingSummary()
	if _, _, _, reason := a.summarySource(rec); reason != "" {
		a.pushToast(a.tr("录像摘要", "Recording Summary"), reason, "error")
		return
	}
	seconds := max(1, math.Ceil(rec.EndedAt.Sub(rec.StartedAt).Seconds()))
	a.recordingSummary = &recordingSummaryDialog{recording: rec, open: true, start: "0", end: strconv.FormatFloat(seconds, 'f', 0, 64)}
}

func (d *recordingSummaryDialog) interval() ai.SummaryInterval {
	from, err1 := strconv.ParseFloat(strings.TrimSpace(d.start), 64)
	to, err2 := strconv.ParseFloat(strings.TrimSpace(d.end), 64)
	if err1 != nil || err2 != nil {
		return ai.SummaryInterval{}
	}
	return ai.SummaryInterval{Start: from, End: to}
}

func (a *App) recordingAIModel(rec store.Recording) (store.AISettings, []aiSource, string) {
	if rec.HostID <= 0 || !a.aiEnabled || !a.unlocked {
		return store.AISettings{}, nil, a.aiSourceError()
	}
	ctx := context.Background()
	inventory, err := a.store.ReadRouteInventory(ctx, []int64{rec.HostID})
	if err != nil {
		return store.AISettings{}, nil, a.aiSourceError()
	}
	route, err := inventory.ResolveRoute(rec.HostID)
	if err != nil || rec.SourceTag != "" && !sshproxy.RecordingMatchesRoute(rec, a.vault, route) {
		return store.AISettings{}, nil, a.tr("无法核对录制时的主机或跳板。", "Could not verify the recorded host or jump route.")
	}
	settings, sources, reason := a.aiModelForRoute(route, false)
	if reason != "" {
		return settings, nil, reason
	}
	if rec.SourceTag == "" {
		// A legacy title or host ID cannot establish the original jump chain.
		if _, local, err := ai.NormalizeBaseURL(settings.BaseURL); err != nil || !local {
			return settings, nil, a.tr("旧版录像仅支持本机模型。", "Legacy recordings require a local model.")
		}
	}
	if revision, err := a.store.InventoryRevision(ctx); err != nil || revision != inventory.Revision {
		return settings, nil, a.aiSourceError()
	}
	return settings, sources, ""
}

// Keep the original row and file identity pinned while releasing the reader's
// exclusive lock between extraction and the user's next action.
func (a *App) summarySource(rec store.Recording) (store.AISettings, []aiSource, os.FileInfo, string) {
	settings, sources, reason := a.recordingAIModel(rec)
	if reason != "" {
		return settings, nil, nil, reason
	}
	current, err := a.store.GetRecording(rec.ID)
	info, statErr := os.Lstat(rec.FilePath)
	if err != nil || statErr != nil || !info.Mode().IsRegular() || rec.SizeBytes <= 0 || info.Size() != rec.SizeBytes ||
		current.HostID != rec.HostID || current.HostName != rec.HostName || current.FilePath != rec.FilePath || current.SizeBytes != rec.SizeBytes ||
		current.EncDEK != rec.EncDEK || current.SourceTag != rec.SourceTag || current.Format != rec.Format || current.State != rec.State ||
		!current.StartedAt.Equal(rec.StartedAt) || !current.EndedAt.Equal(rec.EndedAt) ||
		(rec.State != "complete" && !(rec.State == "" && rec.Format != "encrypted")) {
		return settings, nil, nil, a.tr("录像未完成、已更改或无法读取。", "Recording incomplete, changed or unavailable.")
	}
	// Older recordings may still contain a previous host label.
	sources = append(sources, aiSource{name: rec.HostName, address: rec.FilePath})
	return settings, sources, info, ""
}

func sameSummaryFile(original, current os.FileInfo) bool {
	return original != nil && current != nil && current.Mode().IsRegular() && os.SameFile(original, current) &&
		original.Size() == current.Size() && original.ModTime().Equal(current.ModTime())
}

func (a *App) checkSummary(d *recordingSummaryDialog, run *summaryRun) bool {
	if a.recordingSummary != d || d.run != run || run == nil {
		return false
	}
	settings, sources, info, reason := a.summarySource(d.recording)
	revision, err := a.vault.Revision()
	if reason != "" || err != nil || revision != run.vaultRevision || run.epoch != a.unlockEpoch.Load() || run.interval != d.interval() || !sameSummaryFile(run.source, info) ||
		settings.Revision != run.settings.Revision || settings.BaseURL != run.settings.BaseURL || settings.Model != run.settings.Model || !slices.Equal(sources, run.sources) {
		d.reset()
		if reason == "" {
			reason = a.aiSourceError()
		}
		d.err = reason
		return false
	}
	run.nextCheck = time.Now().Add(time.Second)
	return true
}

func (a *App) previewSummary(d *recordingSummaryDialog) {
	if a.recordingSummary != d {
		return
	}
	d.reset()
	interval := d.interval()
	if !interval.Valid() {
		d.err = a.summaryError(ai.ErrSummaryRange)
		return
	}
	rec := d.recording
	settings, sources, info, reason := a.summarySource(rec)
	if reason != "" {
		d.err = reason
		return
	}
	revision, err := a.vault.Revision()
	if err != nil {
		d.err = a.aiSourceError()
		return
	}
	a.touchActivity()
	ctx, cancel := context.WithCancel(context.Background())
	reading := make(chan summaryRead, 1)
	d.run = &summaryRun{
		epoch: a.unlockEpoch.Load(), vaultRevision: revision,
		settings: settings, sources: sources, source: info, interval: interval,
		ctx: ctx, cancel: cancel, reading: reading, nextCheck: time.Now().Add(time.Second),
	}
	signal := a.recordingSweepSignal
	a.trackTeardown(func() {
		reader, err := sshproxy.OpenRecordingReader(rec, a.vault)
		if err != nil {
			reading <- summaryRead{err: err}
			return
		}
		evidence, err := ai.ExtractSummary(ctx, reader, interval, func(text string) (string, error) { return a.aiRedact(text, sources) })
		if closeErr := reader.Close(); err == nil {
			err = closeErr
		}
		signalRecordingSweep(signal)
		if ctx.Err() == nil {
			reading <- summaryRead{evidence: evidence, err: err}
		}
	})
}

func (a *App) summaryError(err error) string {
	switch {
	case errors.Is(err, ai.ErrSummaryRange):
		return a.tr("请选择有输出的有效时间段。", "Choose a valid interval containing output.")
	case errors.Is(err, privatefile.ErrLockBusy):
		return a.tr("录像正在使用，请稍后重试。", "Recording in use. Try again later.")
	case errors.Is(err, ai.ErrSensitive), errors.Is(err, ai.ErrPreviewSize):
		return a.aiRequestError(err)
	default:
		return a.tr("录像读取或完整性检查失败。", "Could not read or verify the recording.")
	}
}

func (a *App) sendSummary(d *recordingSummaryDialog) {
	run := d.run
	if run == nil || run.request != nil || run.evidence.Preview == "" || run.markdown != "" || !a.checkSummary(d, run) {
		return
	}
	request, err := a.startModelRequest(run.settings, ai.SummaryPrompt(a.isEnglish()), run.evidence.Preview)
	if err != nil {
		d.reset()
		d.err = a.aiRequestError(err)
		return
	}
	run.request = request
	d.err = ""
}

func (a *App) pollRecordingSummary(d *recordingSummaryDialog) {
	run := d.run
	if run != nil && run.interval != d.interval() {
		d.reset()
		return
	}
	if run == nil || time.Now().After(run.nextCheck) && !a.checkSummary(d, run) {
		return
	}
	select {
	case result := <-run.reading:
		run.reading = nil
		if result.err != nil {
			d.reset()
			d.err = a.summaryError(result.err)
			return
		}
		if a.checkSummary(d, run) {
			run.evidence = result.evidence
		}
	case stage := <-run.writing:
		run.writing = nil
		a.finishSummaryExport(d, run, stage)
	default:
	}
	if run.request == nil {
		return
	}
	text, done, err := run.request.snapshot()
	if !done || !a.checkSummary(d, run) {
		return
	}
	run.request = nil
	if err == nil {
		run.markdown, err = run.evidence.Markdown(text, a.isEnglish(), func(text string) (string, error) { return a.aiRedact(text, run.sources) })
	}
	if err != nil {
		d.err = a.aiRequestError(err)
	}
}

func (a *App) renderRecordingSummary(c *ui.Context, d *recordingSummaryDialog) {
	if !a.unlocked || !a.aiEnabled || a.hasSecurityPromptOpen(a.activeSessionTab()) {
		a.closeRecordingSummary()
		return
	}
	a.pollRecordingSummary(d)
	if a.recordingSummary != d {
		return
	}
	dialog := ui.DialogBase(c, &d.open, func(backdrop, panel ui.Element) {
		styleModalPanel(c, backdrop, panel, 660)
		a.modalHeader(c, a.tr("录像摘要", "Recording Summary"), a.closeRecordingSummary)
		if a.recordingSummary != d {
			return
		}
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, d.recording.HostName).SingleLine().TruncateMiddle().Grow(1).Shrink(1)
			for _, field := range []struct {
				label string
				value *string
			}{
				{a.tr("起始秒", "Start (s)"), &d.start}, {a.tr("截止秒（不含）", "End (s, exclusive)"), &d.end},
			} {
				ui.Text(c, field.label).FontSize(12)
				if ui.TextInput(c.Key(field.label), field.value).Label(field.label).Width(82).Changed() {
					d.reset()
				}
			}
		})
		errorBanner(c, d.err)
		run := d.run
		if run == nil {
			ui.Row(c).Justify(ui.End).Children(func() {
				if glowPrimaryButton(c, a.tr("预览", "Preview"), 6, 14).Clicked() {
					a.previewSummary(d)
				}
			})
			return
		}
		busy := run.reading != nil || run.request != nil || run.writing != nil
		if busy {
			c.After(50 * time.Millisecond)
		} else {
			c.After(time.Second)
		}
		if run.markdown != "" {
			a.renderSummaryExport(c, d, run)
			return
		}
		if run.evidence.Preview != "" {
			target := run.settings.Model + " · " + run.settings.BaseURL
			ui.Text(c, target).SingleLine().TruncateMiddle().Tooltip(target)
			ui.TextArea(c.Key(&run.evidence.Preview), &run.evidence.Preview).ReadOnly(true).FillWidth().Height(244).Label(a.tr("发送内容", "Message to send"))
		}
		ui.Row(c).Justify(ui.End).AlignItems(ui.Center).Gap(8).Children(func() {
			switch {
			case run.reading != nil:
				ui.Text(c, a.tr("正在核验录像…", "Verifying recording…"))
			case run.request != nil:
				ui.Text(c, a.tr("正在生成摘要…", "Generating summary…"))
			}
			if busy {
				if subtleButton(c, a.tr("停止", "Stop"), 6, 12).Clicked() {
					d.reset()
				}
			} else if glowPrimaryButton(c, a.tr("生成摘要", "Generate Summary"), 6, 14).Clicked() {
				a.sendSummary(d)
			}
		})
	})
	if dialog.Dismissed() && a.recordingSummary == d {
		a.closeRecordingSummary()
	}
}
