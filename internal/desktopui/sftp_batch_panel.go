package desktopui

import (
	"context"
	"slices"
	"sync/atomic"

	"ssh-guard/internal/sshproxy"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type sftpBatchDialog struct {
	open       bool
	upload     bool
	route      string
	remoteCopy *remoteCopySelection
	picking    bool
	running    bool
	pause      atomic.Pointer[chan struct{}]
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

type remoteCopySelection struct {
	source, destination       *sshproxy.LiveSession
	sourceDir, destinationDir string
	names                     []string
}

func (a *App) copySession(live *sshproxy.LiveSession) *SessionTab {
	if live == nil || live.IsPTYJump() || live.TransfersClosed() {
		return nil
	}
	for _, candidate := range a.tabs {
		if !candidate.closing && candidate.status == "connected" && candidate.conn != nil && candidate.conn.liveSession() == live {
			return candidate
		}
	}
	return nil
}

func (a *App) startRemoteCopy(tab *SessionTab, panel *remoteFilePanel, source *sshproxy.LiveSession, sourceDir string, names []string, destination *sshproxy.LiveSession, destinationDir string) {
	if !a.remotePanelConnected(tab, panel) || a.activeSessionTab() != tab || panel.busy || panel.picking || len(names) == 0 ||
		(panel.live != source && panel.live != destination) || panel.batch != nil && panel.batch.open {
		return
	}
	from, to := a.copySession(source), a.copySession(destination)
	if from == nil || to == nil {
		panel.status, panel.failed = a.tr("原会话已断开，请重新选择", "Session disconnected. Select the files again."), true
		return
	}
	b := &sftpBatchDialog{
		open: true, upload: destination == panel.live, dir: panel.list.Path, gen: panel.listGen, approved: make(map[string]bool),
		route:      a.paneLabel(from) + " · " + sourceDir + " → " + a.paneLabel(to) + " · " + destinationDir,
		remoteCopy: &remoteCopySelection{source, destination, sourceDir, destinationDir, slices.Clone(names)},
	}
	panel.batch = b
	a.planSFTPBatch(tab, panel, b, sshproxy.SFTPBatchSelection{})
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
		names := panel.transferNames("")
		if len(names) == 0 {
			panel.batch = nil
			return
		}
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
	if panel.live.IsPTYJump() {
		title += " · " + a.sftpHostLabel(tab, panel)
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
		var plan *sshproxy.SFTPBatchPlan
		var err error
		if remote := b.remoteCopy; remote != nil {
			plan, err = remote.source.PlanRemoteCopy(ctx, remote.sourceDir, remote.names, remote.destination, remote.destinationDir)
		} else {
			plan, err = panel.live.PlanSFTPBatch(ctx, selection)
		}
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
	runner := panel.live
	var peerDone <-chan struct{}
	if remote := b.remoteCopy; remote != nil {
		if a.copySession(remote.source) == nil || a.copySession(remote.destination) == nil {
			b.err = a.tr("原会话已断开，请重新选择", "Session disconnected. Select the files again.")
			return
		}
		runner = remote.source
		peerDone = remote.destination.Done()
	}
	a.touchActivity()
	ctx, cancel := context.WithCancel(context.Background())
	task := panel.beginTransferTask(cancel, false)
	panel.status, panel.failed = "", false
	b.running, b.open = true, false
	go func() {
		defer cancel()
		result, err := runner.RunSFTPBatch(ctx, b.plan, b.approved, func(processed, _ int, item sshproxy.SFTPBatchItem, copied, total int64) {
			// A batch keeps its pinned directory roots, overwrite selections
			// and audit IDs while the worker waits between progress updates.
			if wait := b.pause.Load(); wait != nil {
				select {
				case <-*wait:
				case <-ctx.Done():
				case <-runner.Done():
				case <-peerDone:
				}
			}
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
			b.pause.Store(nil)
			if a.finishTransferTask(tab, panel, task, err != nil || batchNeedsReview(result)) {
				return
			}
			defer a.startNextTransfer(tab, panel)
			b.listState = ui.ListState{}
			if err != nil {
				panel.status, panel.failed = err.Error(), true
				a.pushToast(a.tr("SFTP 批量传输失败", "SFTP Batch Transfer Failed"), err.Error(), "error")
				return
			}
			a.showBatchOutcome(panel, result)
			if !b.upload && panel.twinVisible() && !task.closeAfterCancel {
				a.loadTwinDirectory(tab, panel, panel.twin.left.list.Path)
			}
			if remote := b.remoteCopy; remote != nil && remote.destination != panel.live && !panel.twinVisible() {
				if peer := a.copySession(remote.destination); peer != nil {
					if other := peer.remoteFiles; other != nil && other.live == remote.destination && other.list.Path == remote.destinationDir && !other.busy && !other.blocksWorkspace() {
						a.loadRemoteFiles(peer, other, remote.destinationDir)
					}
				}
			}
			if b.upload && !task.closeAfterCancel && a.remotePanelConnected(tab, panel) && panel.list.Path == b.dir {
				panel.refreshQueued = true
			}
		})
	}()
}

func (a *App) showBatchOutcome(panel *remoteFilePanel, results []sshproxy.SFTPBatchResult) {
	var failed, unknown, cancelled, review bool
	for _, item := range results {
		switch item.State {
		case sshproxy.BatchUnknown:
			unknown = true
		case sshproxy.BatchFailed:
			failed = true
		case sshproxy.BatchCanceled:
			cancelled = true
		case sshproxy.BatchSkipped:
			review = true
		case sshproxy.BatchComplete:
			review = review || item.Detail != ""
		}
	}
	title, level := a.tr("SFTP 批量传输完成", "SFTP Batch Transfer Complete"), "success"
	switch {
	case unknown:
		title, level = a.tr("部分结果未知，请核对目标文件", "Some results are unknown. Check the destination files."), "warning"
	case failed:
		title, level = a.tr("SFTP 批量传输有失败项", "Some SFTP transfers failed"), "error"
	case cancelled:
		title, level = a.tr("SFTP 批量传输已取消", "SFTP batch transfer cancelled"), "warning"
	case review:
		title, level = a.tr("请查看批次结果", "Review batch results"), "warning"
	}
	panel.status, panel.failed = a.batchResultSummary(results), unknown || failed
	a.pushToast(title, panel.status, level)
}

func (a *App) batchResultSummary(entries []sshproxy.SFTPBatchResult) string {
	done := 0
	for _, entry := range entries {
		if entry.State == sshproxy.BatchComplete {
			done++
		}
	}
	return a.trf("成功 %d 项，共 %d 项", "%d of %d items copied", done, len(entries))
}

func (a *App) renderSFTPBatchBar(c *ui.Context, tab *SessionTab, panel *remoteFilePanel, canBrowse bool) {
	palette := colors(c)
	b := panel.batch
	if b != nil && b.running {
		ui.Column(c).Padding(6, 10).Gap(5).Background(palette.CardBg).BorderWidth(0, 0, 1, 0).BorderColor(palette.Divider).Children(func() {
			a.renderBatchProgress(c, panel, a.tr("批量传输", "Batch Transfer"))
		})
		return
	}
	if !panel.batchMode && (b == nil || b.results == nil) {
		return
	}
	ui.Row(c).Padding(5, 10).Gap(6).AlignItems(ui.Center).Background(palette.CardBg).BorderWidth(0, 0, 1, 0).BorderColor(palette.Divider).Children(func() {
		if panel.batchMode {
			if applyDisabledButton(subtleButton(c, a.tr("批量上传", "Batch Upload"), 4, 9), !canBrowse).Clicked() {
				a.openSFTPBatch(tab, panel, true)
			}
			visible := panel.visibleEntries()
			selected := 0
			for _, entry := range visible {
				if panel.transferSelected(entry, "") {
					selected++
				}
			}
			download := a.trf("下载所选 (%d)", "Download (%d)", selected)
			if applyDisabledButton(subtleButton(c, download, 4, 9), !canBrowse || selected == 0).Clicked() {
				a.openSFTPBatch(tab, panel, false)
			}
			if applyDisabledButton(subtleButton(c, a.tr("全选", "Select All"), 4, 8), !canBrowse || len(visible) == 0).Clicked() {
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
				if subtleButton(c, a.tr("清空", "Clear"), 4, 8).Clicked() {
					panel.batchSelected = nil
				}
			}
		}
		if b != nil && b.results != nil {
			if subtleButton(c, a.tr("批次结果", "Batch Results"), 4, 9).Clicked() {
				b.open = true
			}
			if subtleButton(c, "×", 4, 7).Label(a.tr("关闭批次结果", "Close Batch Results")).Clicked() {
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
		styleModalPanel(c, backdrop, body, 660)
		body.MaxHeight(650)
		if panel.confirmingClose() {
			a.renderDrawerCloseActions(c, tab, panel, panel.task)
			return
		}
		title := a.tr("批量下载", "Batch Download")
		if b.upload {
			title = a.tr("批量上传", "Batch Upload")
		}
		if b.remoteCopy != nil {
			title = a.tr("远程复制", "Remote Copy")
		}
		a.modalHeader(c, title, func() { b.open = false })
		route := b.route
		if route == "" {
			route = b.dir
		}
		if panel.live != nil && panel.live.IsPTYJump() {
			route = a.sftpHostLabel(tab, panel) + ":" + route
		}
		ui.Text(c, route).TextColor(colors(c).TextMuted).SingleLine().TruncateMiddle().Tooltip(route)
		switch {
		case b.results != nil:
			a.renderSFTPBatchResults(c, b)
		case b.picking || panel.busy:
			ui.Text(c, a.tr("正在准备批次…", "Preparing transfer…"))
		case b.plan != nil:
			a.renderSFTPBatchReview(c, tab, panel, b)
		case b.upload && b.route == "":
			a.renderSFTPBatchUploadSelection(c, tab, panel, b)
		}
		errorBanner(c, b.err)
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if b.plan != nil && b.upload && b.route == "" && !panel.busy && b.results == nil {
				if subtleButton(c, "返回修改", 5, 12).Clicked() {
					b.plan = nil
					b.inspect = nil
					b.approved = make(map[string]bool)
					b.err = ""
				}
			}
			if subtleButton(c, a.tr("关闭", "Close"), 5, 12).Clicked() {
				b.open = false
			}
			switch {
			case b.results != nil || b.picking || panel.busy:
			case b.plan != nil:
				if applyDisabledButton(glowPrimaryButton(c, a.tr("开始传输", "Start Transfer"), 5, 14), len(b.plan.Items) == 0).Clicked() {
					a.runSFTPBatch(tab, panel, b)
				}
			case b.upload && b.route == "":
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
	palette := colors(c)
	ui.Row(c).Gap(7).Children(func() {
		if subtleButton(c, "添加文件", 5, 10).Clicked() {
			a.pickBatchPaths(tab, panel, b, false, nil)
		}
		if subtleButton(c, "添加文件夹", 5, 10).Clicked() {
			a.pickBatchPaths(tab, panel, b, true, nil)
		}
	})
	if len(b.locals) == 0 {
		ui.Box(c).Padding(12, 10).Radius(7).Background(palette.InputBg).Border(1, palette.Border).Children(func() {
			ui.Text(c, "尚未选择本地文件或文件夹，请点击上方按钮添加。").FontSize(12).TextColor(palette.TextDim)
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
	palette := colors(c)
	hasConflict := slices.ContainsFunc(b.plan.Items, func(item sshproxy.SFTPBatchItem) bool { return item.Conflict })
	if len(b.inspect) > 0 {
		ui.Text(c, a.trf("共 %d 项，其中 %d 项需确认或告警。勾选允许覆盖的目标。", "%d items, %d need review. Select targets to overwrite.", len(b.plan.Items), len(b.inspect)))
	} else {
		ui.Text(c, a.trf("共 %d 项待传输，无覆盖冲突。", "%d items ready. No conflicts.", len(b.plan.Items))).TextColor(palette.Success)
	}
	if b.plan.Notice != "" {
		ui.Text(c, b.plan.Notice).TextColor(palette.Warn)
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
			ui.Text(c, a.tr("覆盖使用暂存文件的权限、所有者和 ACL。", "Overwrites use the staged file's permissions, owner, and ACL.")).FontSize(11.5).TextColor(palette.Warn).Shrink(1)
			if ui.Checkbox(c.Key("batch-approve-all"), &allApproved, a.tr("全部允许覆盖", "Overwrite All")).Changed() {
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
					ui.Text(row.Context, entry.Relative+" · "+entry.Issue).TextColor(palette.Warn).SingleLine()
				}
			})
		})
	} else if len(b.plan.Items) > 0 {
		ui.List(c.Key("batch-preview-all"), &b.listState, len(b.plan.Items)).Height(220).Rows(func(row ui.ListRow) {
			entry := b.plan.Items[row.Index]
			kind := a.tr("文件", "File")
			if entry.Directory {
				kind = a.tr("目录", "Folder")
			}
			ui.Row(row.Context).Height(32).Gap(8).AlignItems(ui.Center).Tooltip(entry.Target).Children(func() {
				ui.Text(row.Context, kind).FontSize(11).TextColor(palette.TextDim).SingleLine()
				ui.Text(row.Context, entry.Relative).FontSize(12).TextColor(palette.TextPrimary).Grow(1).SingleLine()
			})
		})
	}
}

func (a *App) batchStateLabelAndColor(c *ui.Context, state sshproxy.BatchItemState) (string, ui.Color) {
	palette := colors(c)
	switch state {
	case sshproxy.BatchComplete:
		return a.tr("成功", "Complete"), palette.Success
	case sshproxy.BatchFailed:
		return a.tr("失败", "Failed"), palette.Danger
	case sshproxy.BatchSkipped:
		return a.tr("跳过", "Skipped"), palette.Warn
	case sshproxy.BatchCanceled:
		return a.tr("已取消", "Canceled"), palette.TextMuted
	case sshproxy.BatchUnknown:
		return a.tr("状态未知", "Unknown"), palette.Warn
	default:
		return string(state), palette.TextSecondary
	}
}

func (a *App) renderSFTPBatchResults(c *ui.Context, b *sftpBatchDialog) {
	ui.Text(c, a.batchResultSummary(b.results))
	if len(b.results) == 0 {
		return
	}
	ui.List(c.Key("batch-results"), &b.listState, len(b.results)).Height(290).Rows(func(row ui.ListRow) {
		result := b.results[row.Index]
		stateLabel, stateColor := a.batchStateLabelAndColor(row.Context, result.State)
		ui.Column(row.Context).Height(47).Tooltip(result.Detail).Children(func() {
			ui.Row(row.Context).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(row.Context, stateLabel).FontSize(12).Bold().TextColor(stateColor).SingleLine()
				ui.Text(row.Context, result.Item.Relative).FontSize(12).TextColor(colors(row.Context).TextPrimary).Grow(1).SingleLine()
			})
			if result.Detail != "" {
				ui.Text(row.Context, result.Detail).TextColor(colors(row.Context).TextMuted).FontSize(11).SingleLine()
			}
		})
	})
}
