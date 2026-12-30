package desktopui

import (
	"context"
	"fmt"
	"slices"
	"sort"

	"ssh-guard/internal/sshproxy"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type sftpBatchDialog struct {
	open       bool
	upload     bool
	picking    bool
	running    bool
	cancelling bool
	dir        string
	gen        uint64
	locals     []string
	plan       *sshproxy.SFTPBatchPlan
	inspect    []int
	approved   map[string]bool
	results    []sshproxy.SFTPBatchResult
	listState  ui.ListState
	err        string

	current   string
	processed int
	copied    int64
	bytes     int64
}

func (a *App) batchSelectionCurrent(tab *SessionTab, panel *remoteFilePanel, b *sftpBatchDialog) bool {
	return a.remotePanelConnected(tab, panel) && a.activeSessionTab() == tab &&
		panel.batch == b && panel.list.Path == b.dir && panel.listGen == b.gen
}

func (a *App) openSFTPBatch(tab *SessionTab, panel *remoteFilePanel, upload bool) {
	if !a.remotePanelConnected(tab, panel) || panel.busy || panel.list.Path == "" {
		return
	}
	a.touchActivity()
	b := &sftpBatchDialog{
		open: true, upload: upload, dir: panel.list.Path, gen: panel.listGen,
		approved: make(map[string]bool),
	}
	panel.batch = b
	if !upload {
		names := make([]string, 0, len(panel.batchSelected))
		for name := range panel.batchSelected {
			names = append(names, name)
		}
		sort.Strings(names)
		a.pickBatchPaths(tab, panel, b, true, names)
	}
}

func (a *App) pickBatchPaths(tab *SessionTab, panel *remoteFilePanel, b *sftpBatchDialog, folders bool, remoteNames []string) {
	if !a.batchSelectionCurrent(tab, panel, b) || b.picking {
		return
	}
	b.picking = true
	window := a.win
	title := "选择批量上传的文件"
	if folders {
		title = "选择批量上传的文件夹"
	}
	if !b.upload {
		title = "选择批量下载的目标文件夹"
	}
	go func() {
		found, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: window, Title: title, Directory: folders, Multiple: b.upload,
		})
		a.runUI(func() { a.finishBatchPicker(tab, panel, b, found, remoteNames, err) })
	}()
}

func (a *App) finishBatchPicker(tab *SessionTab, panel *remoteFilePanel, b *sftpBatchDialog, found, remoteNames []string, err error) {
	b.picking = false
	if !a.batchSelectionCurrent(tab, panel, b) {
		if a.hasRemotePanel(tab, panel) && panel.batch == b {
			panel.batch = nil
			panel.status, panel.failed = "原会话或目录已变更，请重新选择批次。", true
		}
		return
	}
	if err != nil {
		b.err = err.Error()
		return
	}
	if len(found) == 0 {
		if !b.upload {
			panel.batch = nil
		}
		return
	}
	if b.upload {
		for _, local := range found {
			if !slices.Contains(b.locals, local) {
				b.locals = append(b.locals, local)
			}
		}
		return
	}
	a.planSFTPBatch(tab, panel, b, sshproxy.SFTPBatchSelection{RemoteDir: b.dir, RemoteNames: remoteNames, LocalDestination: found[0]})
}

func (a *App) planSFTPBatch(tab *SessionTab, panel *remoteFilePanel, b *sftpBatchDialog, selection sshproxy.SFTPBatchSelection) {
	if !a.batchSelectionCurrent(tab, panel, b) || panel.busy {
		return
	}
	a.touchActivity()
	ctx, cancel := context.WithCancel(context.Background())
	task := panel.beginTransferTask(cancel, true)
	epoch := a.unlockEpoch.Load()
	b.err = ""
	go func() {
		plan, err := panel.live.PlanSFTPBatch(ctx, selection)
		cancel()
		a.runUIEpoch(epoch, func() {
			a.finishTransferCheck(tab, panel, task, func() {
				if panel.batch != b {
					return
				}
				if !a.batchSelectionCurrent(tab, panel, b) {
					panel.batch = nil
					panel.status, panel.failed = "原会话或目录已变更，请重新选择批次。", true
					return
				}
				if err != nil {
					b.err = err.Error()
					return
				}
				b.plan = plan
				b.listState = ui.ListState{}
				for i, item := range plan.Items {
					if item.Conflict || item.Issue != "" {
						b.inspect = append(b.inspect, i)
					}
				}
			})
		})
	}()
}

func (a *App) runSFTPBatch(tab *SessionTab, panel *remoteFilePanel, b *sftpBatchDialog) {
	if !a.batchSelectionCurrent(tab, panel, b) || panel.busy || b.plan == nil {
		return
	}
	a.touchActivity()
	ctx, cancel := context.WithCancel(context.Background())
	task := panel.beginTransferTask(cancel, false)
	panel.status, panel.failed = "", false
	b.running, b.open = true, false
	go func() {
		defer cancel()
		result, err := panel.live.RunSFTPBatch(ctx, b.plan, b.approved, func(processed, _ int, item sshproxy.SFTPBatchItem, copied, total int64) {
			a.runUI(func() {
				if a.hasRemotePanel(tab, panel) && panel.task == task && panel.batch == b && b.running {
					b.current, b.processed, b.copied, b.bytes = item.Relative, processed, copied, total
				}
			})
		})
		a.runUI(func() {
			if !a.hasRemotePanel(tab, panel) || panel.task != task || panel.batch != b {
				for _, entry := range result {
					if entry.State == sshproxy.BatchUnknown {
						if a.unlocked {
							a.pushToast("SFTP 批量传输", entry.Detail, "error")
						} else if len(a.sftpNotices) < 16 {
							a.sftpNotices = append(a.sftpNotices, entry.Detail)
						}
					}
				}
				return
			}
			b.running, b.cancelling, b.results = false, false, result
			if a.finishTransferTask(tab, panel, task, err != nil || batchNeedsReview(result)) {
				return
			}
			b.listState = ui.ListState{}
			if err != nil {
				panel.status, panel.failed = err.Error(), true
				a.pushToast("SFTP 批量传输失败", err.Error(), "error")
				return
			}
			summary := batchResultSummary(result)
			panel.status = summary
			toastLevel := "success"
			if slices.ContainsFunc(result, func(r sshproxy.SFTPBatchResult) bool { return r.State == sshproxy.BatchFailed }) {
				toastLevel = "error"
			}
			a.pushToast("SFTP 批量传输完成", summary, toastLevel)
			if b.upload && !task.closeAfterCancel && a.remotePanelConnected(tab, panel) && panel.list.Path == b.dir {
				a.loadRemoteFiles(tab, panel, b.dir)
			}
		})
	}()
}

func batchResultSummary(entries []sshproxy.SFTPBatchResult) string {
	done := 0
	for _, entry := range entries {
		if entry.State == sshproxy.BatchComplete {
			done++
		}
	}
	return fmt.Sprintf("成功 %d 项，共 %d 项", done, len(entries))
}

func (a *App) renderSFTPBatchBar(c *ui.Context, tab *SessionTab, panel *remoteFilePanel, canBrowse bool) {
	b := panel.batch
	if b != nil && b.running {
		ui.Column(c).Padding(6, 10).Gap(5).Background(colCardBg).BorderWidth(0, 0, 1, 0).BorderColor(colDivider).Children(func() {
			ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
				ui.Text(c, fmt.Sprintf("批量传输 %d / %d · %s", b.processed, len(b.plan.Items), b.current)).
					FontSize(12).TextColor(colTextPrimary).Grow(1).SingleLine()
				if b.bytes > 0 {
					ui.Text(c, formatByteSize(b.copied)+" / "+formatByteSize(b.bytes)).FontSize(11).TextColor(colTextMuted).SingleLine()
				}
				cancelLabel := "取消批次"
				if b.cancelling {
					cancelLabel = "正在取消…"
				}
				if applyDisabledButton(subtleButton(c, cancelLabel, 4, 9), b.cancelling).Clicked() && panel.cancel != nil {
					b.cancelling = true
					panel.cancel()
				}
			})
			var frac float64
			if len(b.plan.Items) > 0 {
				var fileFrac float64
				if b.bytes > 0 && b.copied > 0 {
					fileFrac = float64(b.copied) / float64(b.bytes)
					if fileFrac > 1 {
						fileFrac = 1
					}
				}
				frac = (float64(b.processed) + fileFrac) / float64(len(b.plan.Items))
				if frac > 1 {
					frac = 1
				}
			}
			ui.Progress(c, frac).Height(4)
		})
		return
	}
	if !panel.batchMode && (b == nil || b.results == nil) {
		return
	}
	ui.Row(c).Padding(5, 10).Gap(6).AlignItems(ui.Center).Background(colCardBg).BorderWidth(0, 0, 1, 0).BorderColor(colDivider).Children(func() {
		if panel.batchMode {
			if applyDisabledButton(subtleButton(c, "批量上传", 4, 9), !canBrowse).Clicked() {
				a.openSFTPBatch(tab, panel, true)
			}
			download := fmt.Sprintf("下载所选 (%d)", len(panel.batchSelected))
			if applyDisabledButton(subtleButton(c, download, 4, 9), !canBrowse || len(panel.batchSelected) == 0).Clicked() {
				a.openSFTPBatch(tab, panel, false)
			}
			visible := panel.visibleEntries()
			if applyDisabledButton(subtleButton(c, "全选", 4, 8), !canBrowse || len(visible) == 0).Clicked() {
				if panel.batchSelected == nil {
					panel.batchSelected = make(map[string]bool)
				}
				for _, entry := range visible {
					if entry.IsDir() || sshproxy.IsRegularTransferFile(entry) {
						panel.batchSelected[entry.Name()] = true
					}
				}
			}
			if len(panel.batchSelected) > 0 {
				if subtleButton(c, "清空", 4, 8).Clicked() {
					panel.batchSelected = nil
				}
			}
		}
		if b != nil && b.results != nil {
			if subtleButton(c, "批次结果", 4, 9).Clicked() {
				b.open = true
			}
			if subtleButton(c, "×", 4, 7).Label("关闭批次结果").Clicked() {
				panel.batch = nil
			}
		}
	})
}

func (a *App) renderSFTPBatchDialog(c *ui.Context, tab *SessionTab, panel *remoteFilePanel) {
	b := panel.batch
	if b == nil || !b.open {
		return
	}
	if b.results == nil && !a.remotePanelConnected(tab, panel) {
		panel.batch = nil
		return
	}
	dialog := ui.DialogBase(c, &b.open, func(backdrop, body ui.Element) {
		styleModalPanel(backdrop, body, 660)
		body.MaxHeight(650)
		if panel.confirmingClose() {
			a.renderDrawerCloseActions(c, tab, panel, panel.task)
			return
		}
		title := "批量下载"
		if b.upload {
			title = "批量上传"
		}
		modalHeader(c, title, func() { b.open = false })
		ui.Text(c, b.dir).TextColor(colTextMuted)
		switch {
		case b.results != nil:
			renderSFTPBatchResults(c, b)
		case b.picking || panel.busy:
			ui.Text(c, "正在准备批次…")
		case b.plan != nil:
			a.renderSFTPBatchReview(c, tab, panel, b)
		case b.upload:
			a.renderSFTPBatchUploadSelection(c, tab, panel, b)
		}
		errorBanner(c, b.err)
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if b.plan != nil && b.upload && !panel.busy && b.results == nil {
				if subtleButton(c, "返回修改", 5, 12).Clicked() {
					b.plan = nil
					b.inspect = nil
					b.approved = make(map[string]bool)
					b.err = ""
				}
			}
			if subtleButton(c, "关闭", 5, 12).Clicked() {
				b.open = false
			}
			switch {
			case b.results != nil || b.picking || panel.busy:
			case b.plan != nil:
				if applyDisabledButton(glowPrimaryButton(c, "开始传输", 5, 14), len(b.plan.Items) == 0).Clicked() {
					a.runSFTPBatch(tab, panel, b)
				}
			case b.upload:
				if applyDisabledButton(glowPrimaryButton(c, "预览批次", 5, 14), len(b.locals) == 0).Clicked() {
					a.planSFTPBatch(tab, panel, b, sshproxy.SFTPBatchSelection{RemoteDir: b.dir, LocalSources: slices.Clone(b.locals)})
				}
			}
		})
	})
	if !b.running && (dialog.Dismissed() || !b.open) {
		if task := panel.task; task != nil && task.checking {
			b.open = true
			if task.confirmClose {
				a.answerDrawerClose(tab, panel, task, false)
			} else {
				a.requestDrawerClose(tab, panel)
			}
			return
		}
		if b.results == nil {
			panel.batch = nil
		}
	}
}

func (a *App) renderSFTPBatchUploadSelection(c *ui.Context, tab *SessionTab, panel *remoteFilePanel, b *sftpBatchDialog) {
	ui.Row(c).Gap(7).Children(func() {
		if subtleButton(c, "添加文件", 5, 10).Clicked() {
			a.pickBatchPaths(tab, panel, b, false, nil)
		}
		if subtleButton(c, "添加文件夹", 5, 10).Clicked() {
			a.pickBatchPaths(tab, panel, b, true, nil)
		}
	})
	if len(b.locals) == 0 {
		ui.Box(c).Padding(12, 10).Radius(7).Background(colInputBg).Border(1, colBorder).Children(func() {
			ui.Text(c, "尚未选择本地文件或文件夹，请点击上方按钮添加。").FontSize(12).TextColor(colTextDim)
		})
		return
	}
	removeIdx := -1
	ui.List(c.Key("batch-local"), &b.listState, len(b.locals)).Height(190).Rows(func(row ui.ListRow) {
		idx := row.Index
		ui.Row(row.Context).Gap(8).Height(34).Children(func() {
			ui.Text(row.Context, b.locals[idx]).Grow(1).SingleLine()
			if subtleButton(row.Context, "移除", 4, 8).Clicked() {
				removeIdx = idx
			}
		})
	})
	if removeIdx >= 0 && removeIdx < len(b.locals) {
		b.locals = slices.Delete(b.locals, removeIdx, removeIdx+1)
	}
}

func (a *App) renderSFTPBatchReview(c *ui.Context, tab *SessionTab, panel *remoteFilePanel, b *sftpBatchDialog) {
	hasConflict := slices.ContainsFunc(b.plan.Items, func(item sshproxy.SFTPBatchItem) bool { return item.Conflict })
	if len(b.inspect) > 0 {
		ui.Text(c, fmt.Sprintf("共 %d 项，其中 %d 项需确认或告警。勾选允许覆盖的目标。", len(b.plan.Items), len(b.inspect)))
	} else {
		ui.Text(c, fmt.Sprintf("共 %d 项待传输，无覆盖冲突。", len(b.plan.Items))).TextColor(colSuccess)
	}
	if b.plan.Notice != "" {
		ui.Text(c, b.plan.Notice).TextColor(colWarn)
	}
	if hasConflict {
		allApproved := true
		for _, idx := range b.inspect {
			entry := b.plan.Items[idx]
			if entry.Conflict && !b.approved[entry.Target] {
				allApproved = false
				break
			}
		}
		ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "覆盖使用暂存文件的权限、所有者和 ACL。").FontSize(11.5).TextColor(colWarn).Shrink(1)
			if ui.Checkbox(c.Key("batch-approve-all"), &allApproved, "全部允许覆盖").Changed() {
				if b.approved == nil {
					b.approved = make(map[string]bool)
				}
				for _, idx := range b.inspect {
					entry := b.plan.Items[idx]
					if entry.Conflict {
						if allApproved {
							b.approved[entry.Target] = true
						} else {
							delete(b.approved, entry.Target)
						}
					}
				}
			}
		})
	}
	if len(b.inspect) > 0 {
		ui.List(c.Key("batch-review"), &b.listState, len(b.inspect)).Height(230).Rows(func(row ui.ListRow) {
			entry := b.plan.Items[b.inspect[row.Index]]
			ui.Column(row.Context).Height(48).Tooltip(entry.Target).Children(func() {
				if entry.Conflict {
					allowed := b.approved[entry.Target]
					if ui.Checkbox(row.Context, &allowed, entry.Target).Changed() {
						b.approved[entry.Target] = allowed
					}
				} else {
					ui.Text(row.Context, entry.Relative+" · "+entry.Issue).TextColor(colWarn).SingleLine()
				}
			})
		})
	} else if len(b.plan.Items) > 0 {
		ui.List(c.Key("batch-preview-all"), &b.listState, len(b.plan.Items)).Height(220).Rows(func(row ui.ListRow) {
			entry := b.plan.Items[row.Index]
			kind := "文件"
			if entry.Directory {
				kind = "目录"
			}
			ui.Row(row.Context).Height(32).Gap(8).AlignItems(ui.Center).Tooltip(entry.Target).Children(func() {
				ui.Text(row.Context, kind).FontSize(11).TextColor(colTextDim).SingleLine()
				ui.Text(row.Context, entry.Relative).FontSize(12).TextColor(colTextPrimary).Grow(1).SingleLine()
			})
		})
	}
}

func batchStateLabelAndColor(state sshproxy.BatchItemState) (string, ui.Color) {
	switch state {
	case sshproxy.BatchComplete:
		return "成功", colSuccess
	case sshproxy.BatchFailed:
		return "失败", colDanger
	case sshproxy.BatchSkipped:
		return "跳过", colWarn
	case sshproxy.BatchCanceled:
		return "已取消", colTextMuted
	case sshproxy.BatchUnknown:
		return "状态未知", colWarn
	default:
		return string(state), colTextSecondary
	}
}

func renderSFTPBatchResults(c *ui.Context, b *sftpBatchDialog) {
	ui.Text(c, batchResultSummary(b.results))
	if len(b.results) == 0 {
		return
	}
	ui.List(c.Key("batch-results"), &b.listState, len(b.results)).Height(290).Rows(func(row ui.ListRow) {
		result := b.results[row.Index]
		stateLabel, stateColor := batchStateLabelAndColor(result.State)
		ui.Column(row.Context).Height(47).Tooltip(result.Detail).Children(func() {
			ui.Row(row.Context).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(row.Context, stateLabel).FontSize(12).Bold().TextColor(stateColor).SingleLine()
				ui.Text(row.Context, result.Item.Relative).FontSize(12).TextColor(colTextPrimary).Grow(1).SingleLine()
			})
			if result.Detail != "" {
				ui.Text(row.Context, result.Detail).TextColor(colTextMuted).FontSize(11).SingleLine()
			}
		})
	})
}
