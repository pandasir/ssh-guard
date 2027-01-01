package desktopui

import (
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"time"

	"ssh-guard/internal/sshproxy"

	"github.com/egoist/mygo/ui"
)

type transferState int

const (
	transferWaiting transferState = iota
	transferChecking
	transferConfirm
	transferActive
	transferPausing
	transferPaused
	transferDiscarding
	transferCancelled
	transferFailed
	transferReview
	transferDone
)

type queuedTransfer struct {
	file          fileTransfer
	origin        sshproxy.TransferOrigin
	ticket        *sshproxy.SFTPTransfer
	state         transferState
	copied, total int64
	pause         func()
	finished      <-chan struct{}
	detail        string
}

func (p *remoteFilePanel) canQueueFile() bool {
	return p.list.Path != "" && !p.picking && !p.blocksWorkspace() && (!p.busy || p.job != nil || p.batch != nil && p.batch.running)
}

func (a *App) queueUploads(tab *SessionTab, panel *remoteFilePanel, dir string, files []string, err error) {
	if !a.hasRemotePanel(tab, panel) {
		return
	}
	panel.picking = false
	defer a.startNextTransfer(tab, panel)
	if err != nil {
		panel.status, panel.failed = err.Error(), true
		return
	}
	if !a.remotePanelConnected(tab, panel) || panel.list.Path != dir {
		panel.status, panel.failed = a.tr("原会话或目录已变更，请重新选择文件", "The original session or directory changed. Select the files again."), true
		return
	}
	for _, local := range files {
		remote, pathErr := sshproxy.RemoteFilePath(dir, filepath.Base(local))
		if pathErr != nil {
			a.pushToast(a.tr("上传失败", "Upload Failed"), pathErr.Error(), "error")
			continue
		}
		a.preflightRemoteTransfer(tab, panel, fileTransfer{upload: true, local: local, remote: remote})
	}
}

// A pane owns one SFTP operation slot. Each queued item is checked at the
// head of the queue. Other panes can continue to transfer independently.
func (a *App) startNextTransfer(tab *SessionTab, panel *remoteFilePanel) {
	if !a.remotePanelConnected(tab, panel) || panel.busy || panel.picking || panel.job != nil || panel.blocksWorkspace() {
		return
	}
	if panel.live.TransfersClosed() {
		a.suspendTransfers(tab)
		return
	}
	for _, job := range tab.transfers {
		if job.state != transferWaiting {
			continue
		}
		if job.origin != panel.live.TransferOrigin() {
			job.state = transferFailed
			job.detail = a.tr("连接目标已变化，请重新选择文件", "The endpoint changed. Select the file again.")
			continue
		}
		panel.job = job
		if job.ticket != nil && job.ticket.HasPartial() {
			a.startRemoteTransfer(tab, panel, job.file, job.file.overwrite)
		} else {
			a.checkQueuedTransfer(tab, panel, job)
		}
		return
	}
	if panel.refreshQueued && panel.list.Path != "" {
		panel.refreshQueued = false
		a.loadRemoteFiles(tab, panel, panel.list.Path)
	}
}

func (job *queuedTransfer) finish(err error, paused, cancelled bool) {
	job.pause = nil
	var uncertain *sshproxy.UnknownPublicationError
	var cleanup *sshproxy.StagingCleanupError
	switch {
	case err == nil:
		job.state = transferDone
		job.copied = job.total
	case errors.As(err, &uncertain) || errors.As(err, &cleanup):
		job.state, job.detail = transferReview, err.Error()
	case job.ticket != nil && !job.ticket.CanRetry() && !job.ticket.HasPartial():
		job.state, job.detail = transferReview, err.Error()
	case paused || errors.Is(err, sshproxy.ErrTransferPaused):
		job.state = transferPaused
	case cancelled:
		job.state = transferCancelled
	case job.ticket != nil && job.ticket.HasPartial() && !errors.Is(err, sshproxy.ErrTransferChanged):
		job.state, job.detail = transferPaused, err.Error()
	default:
		job.state, job.detail = transferFailed, err.Error()
	}
}

func (job *queuedTransfer) requestPause() {
	if job.state == transferActive && job.pause != nil {
		job.state = transferPausing
		job.pause()
	}
}

// Losing the connection never constitutes permission to start a new task or
// reuse an unanswered overwrite prompt. Resume is explicit after reconnect.
func (a *App) suspendTransfers(tab *SessionTab) {
	if tab == nil {
		return
	}
	for _, job := range tab.transfers {
		switch job.state {
		case transferWaiting, transferConfirm, transferChecking:
			job.state = transferPaused
		}
	}
	if panel := tab.remoteFiles; panel != nil && panel.job != nil && panel.job.state == transferPaused {
		panel.job, panel.pending, panel.pendingOpen = nil, nil, false
	}
}

func (a *App) closeTransfers(tab *SessionTab) {
	type checkpoint struct {
		ticket *sshproxy.SFTPTransfer
		done   <-chan struct{}
	}
	var pending []checkpoint
	for _, job := range tab.transfers {
		if job.ticket != nil && (job.ticket.HasPartial() || job.state == transferPausing) {
			pending = append(pending, checkpoint{job.ticket, job.finished})
		}
	}
	tab.transfers = nil
	if len(pending) == 0 || tab.conn == nil {
		return
	}
	// Detach synchronously, but keep the verified transport available for
	// bounded removal of paused uploads before the session is closed.
	if p := tab.remoteFiles; p != nil && p.cancel != nil {
		p.cancel()
	}
	live := tab.conn.beginClose()
	deadline := time.Now().Add(sshproxy.SFTPCleanupBudget)
	a.trackTeardown(func() {
		ctx, cancel := context.WithDeadline(context.Background(), deadline)
		defer cancel()
		if live != nil {
			defer live.Close()
			stop := context.AfterFunc(ctx, func() { _ = live.Close() })
			defer stop()
		}
		for _, item := range pending {
			if item.done != nil {
				select {
				case <-item.done:
				case <-ctx.Done():
				}
			}
			if !item.ticket.HasPartial() {
				continue
			}
			if err := live.DiscardTransfer(ctx, item.ticket); err != nil {
				message := item.ticket.PartPath() + " · " + err.Error()
				go a.runUI(func() { a.transferCleanupNotice(message) })
			}
		}
	})
}

func (a *App) resumeTransfer(tab *SessionTab, job *queuedTransfer) {
	if !a.unlocked || tab.closing || tab.status != "connected" || tab.conn == nil || job.state != transferPaused && job.state != transferFailed {
		return
	}
	live := tab.conn.liveSession()
	if live == nil || live.TransferOrigin() != job.origin {
		job.detail = a.tr("主机、账号或指纹已变化，请核对原目标。", "Host, account or fingerprint changed. Check the original destination.")
		return
	}
	if job.ticket != nil && !job.ticket.CanRetry() {
		return
	}
	panel := tab.remoteFiles
	if panel == nil {
		panel = &remoteFilePanel{live: live, refreshQueued: true}
		panel.list.Path = path.Dir(job.file.remote)
		tab.remoteFiles = panel
	}
	if panel.live != live || panel.blocksWorkspace() || panel.busy && panel.job == nil && (panel.batch == nil || !panel.batch.running) {
		job.detail = a.tr("文件操作进行中，请稍后重试。", "File operation in progress. Try again shortly.")
		return
	}
	job.state, job.detail = transferWaiting, ""
	a.startNextTransfer(tab, panel)
}

func (a *App) discardTransfer(live *sshproxy.LiveSession, job *queuedTransfer) {
	if job.ticket == nil || !job.ticket.HasPartial() {
		job.state = transferCancelled
		return
	}
	job.state = transferDiscarding
	ticket := job.ticket
	done := make(chan struct{})
	job.finished = done
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), sshproxy.SFTPCleanupBudget)
		defer cancel()
		err := live.DiscardTransfer(ctx, ticket)
		close(done)
		a.runUI(func() {
			if err != nil {
				job.state = transferFailed
				job.detail = ticket.PartPath() + " · " + err.Error()
				a.transferCleanupNotice(job.detail)
			} else {
				job.state, job.detail = transferCancelled, ""
			}
		})
	}()
}

func (a *App) transferCleanupNotice(message string) {
	if a.unlocked {
		a.pushToast(a.tr("断点清理失败", "Could Not Remove Partial File"), message, "error")
	} else if len(a.sftpNotices) < 16 {
		a.sftpNotices = append(a.sftpNotices, message)
	}
}

func (a *App) cancelQueuedTransfer(tab *SessionTab, job *queuedTransfer) {
	if !a.unlocked || tab.closing {
		return
	}
	panel := tab.remoteFiles
	if panel != nil && panel.job == job {
		if panel.task != nil {
			panel.task.stop()
		}
		if panel.transfer != nil {
			panel.transfer.cancelling = true
		}
		return
	}
	if job.state == transferWaiting || job.state == transferFailed || job.state == transferPaused {
		var live *sshproxy.LiveSession
		if tab.conn != nil {
			live = tab.conn.liveSession()
		}
		a.discardTransfer(live, job)
	}
}

func (a *App) queueLabel(state transferState) string {
	switch state {
	case transferWaiting:
		return a.tr("排队中", "Queued")
	case transferChecking:
		return a.tr("预检中", "Checking")
	case transferConfirm:
		return a.tr("待确认", "Review")
	case transferActive:
		return a.tr("传输中", "Transferring")
	case transferPausing:
		return a.tr("暂停中", "Pausing")
	case transferPaused:
		return a.tr("已暂停", "Paused")
	case transferDiscarding:
		return a.tr("清理中", "Removing")
	case transferCancelled:
		return a.tr("已取消", "Cancelled")
	case transferFailed:
		return a.tr("失败", "Failed")
	case transferReview:
		return a.tr("需核对", "Check Destination")
	case transferDone:
		return a.tr("完成", "Completed")
	}
	return ""
}

func (a *App) openTransferQueue() {
	if !a.unlocked || a.hasOtherBlockingModal(a.activeSessionTab()) {
		return
	}
	a.closeSiblingModals()
	a.transfersOpen = true
}

func (a *App) renderTransferQueue(c *ui.Context) {
	if !a.transfersOpen || !a.unlocked {
		return
	}
	dialog := ui.DialogBase(c.Key("transfer-queue"), &a.transfersOpen, func(backdrop, panel ui.Element) {
		styleModalPanel(c, backdrop, panel, 660)
		a.modalHeader(c, a.tr("传输队列", "Transfer Queue"), func() { a.transfersOpen = false })
		count := 0
		canClear := false
		ui.Scroll(c.Key("transfer-items")).MaxHeight(390).Gap(5).Children(func() {
			for _, tab := range a.tabs {
				if p := tab.remoteFiles; p != nil && p.batch != nil && p.batch.running {
					count++
					ui.Column(c.Key(p.batch)).Padding(9, 10).Gap(5).Radius(6).Background(colors(c).CardBg).Children(func() {
						a.renderBatchProgress(c, p, a.paneLabel(tab))
					})
				}
				for _, job := range tab.transfers {
					count++
					canClear = canClear || job.finishedState()
					a.renderQueuedTransfer(c.Key(job), tab, job)
				}
			}
			if count == 0 {
				ui.Text(c, a.tr("暂无传输任务", "No transfers")).Padding(12).TextColor(colors(c).TextMuted)
			}
		})
		if canClear && subtleButton(c, a.tr("清除已结束任务", "Clear Finished"), 4, 10).Clicked() {
			for _, tab := range a.tabs {
				tab.transfers = slices.DeleteFunc(tab.transfers, (*queuedTransfer).finishedState)
			}
		}
	})
	if dialog.Dismissed() {
		a.transfersOpen = false
	}
}

func (job *queuedTransfer) finishedState() bool {
	return job.state == transferDone || job.state == transferCancelled || job.state == transferReview
}

func (a *App) renderBatchProgress(c *ui.Context, panel *remoteFilePanel, title string) {
	b := panel.batch
	count := len(b.plan.Items)
	ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
		line := fmt.Sprintf("%s %d / %d · %s", title, b.processed, count, b.current)
		ui.Text(c, line).FontSize(12).TextColor(colors(c).TextPrimary).Grow(1).SingleLine().TruncateMiddle().Tooltip(line)
		if !b.cancelling {
			if gate := b.pause.Load(); gate != nil {
				if subtleButton(c, a.tr("继续", "Resume"), 4, 7).Clicked() {
					b.pause.Store(nil)
					close(*gate)
				}
			} else if subtleButton(c, a.tr("暂停", "Pause"), 4, 7).Clicked() {
				gate := make(chan struct{})
				b.pause.Store(&gate)
			}
		}
		label := a.tr("取消批次", "Cancel Batch")
		if b.cancelling {
			label = a.tr("正在取消…", "Cancelling…")
		}
		if applyDisabledButton(subtleButton(c, label, 4, 7), b.cancelling).Clicked() && panel.cancel != nil {
			b.cancelling = true
			panel.cancel()
		}
	})
	var fileFrac float64
	if b.bytes > 0 {
		fileFrac = min(1, float64(b.copied)/float64(b.bytes))
		ui.Text(c, formatByteSize(b.copied)+" / "+formatByteSize(b.bytes)).FontSize(11).TextColor(colors(c).TextMuted).SingleLine()
	}
	ui.Progress(c, min(1, (float64(b.processed)+fileFrac)/float64(max(1, count)))).Height(4)
}

func (a *App) renderQueuedTransfer(c *ui.Context, tab *SessionTab, job *queuedTransfer) {
	icon := iconDownloadSVG
	if job.file.upload {
		icon = iconUploadSVG
	}
	palette := colors(c)
	ui.Column(c).Gap(6).Padding(9, 10).Radius(6).Background(palette.CardBg).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, icon).Size(16, 16).TextColor(palette.AccentText)
			ui.Text(c, a.paneLabel(tab)+" · "+path.Base(job.file.remote)).SingleLine().TruncateMiddle().Grow(1).Tooltip(job.file.remote + "\n" + job.file.local)
			if job.total > 0 {
				ui.Text(c, formatByteSize(job.copied)+" / "+formatByteSize(job.total)).FontSize(11).TextColor(palette.TextMuted)
			}
			ui.Text(c, a.queueLabel(job.state)).FontSize(12).TextColor(palette.TextSecondary)
			switch job.state {
			case transferActive:
				if subtleButton(c, a.tr("暂停", "Pause"), 4, 8).Clicked() {
					job.requestPause()
				}
			case transferPaused, transferFailed:
				label := a.tr("继续", "Resume")
				if job.state == transferFailed {
					label = a.tr("重试", "Retry")
				}
				disabled := tab.status != "connected" || job.ticket != nil && !job.ticket.CanRetry()
				if applyDisabledButton(subtleButton(c, label, 4, 8), disabled).Clicked() {
					a.resumeTransfer(tab, job)
				}
			case transferConfirm:
				if subtleButton(c, a.tr("查看", "Review"), 4, 8).Clicked() {
					a.transfersOpen = false
					a.stopMonitor()
					a.focusTerminalPane(tab)
				}
			}
			if job.state == transferActive || job.state == transferPaused || job.state == transferWaiting || job.state == transferFailed || job.state == transferChecking {
				if iconToolButton(c, iconCloseSVG, a.tr("取消传输", "Cancel Transfer"), false).Clicked() {
					a.cancelQueuedTransfer(tab, job)
				}
			}
		})
		if job.state == transferActive || job.state == transferPaused {
			ui.Progress(c, float64(job.copied)/float64(max(job.total, 1))).Height(4).FillWidth().TextColor(palette.AccentLight).Background(palette.Border)
		}
		if job.detail != "" {
			ui.Text(c, job.detail).SingleLine().TruncateMiddle().Tooltip(job.detail).FontSize(12).TextColor(palette.Warn)
		}
	})
}
