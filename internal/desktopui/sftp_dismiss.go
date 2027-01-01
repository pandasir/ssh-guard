package desktopui

import (
	"context"

	"ssh-guard/internal/sshproxy"

	"github.com/egoist/mygo/ui"
)

// A preflight and the resulting transfer each have their own identity. A
// late answer must never cancel the operation that replaced the original.
type sftpTransferTask struct {
	operation        string
	checking         bool
	cancel           context.CancelFunc
	cancelled        bool
	confirmClose     bool
	closeAfterCancel bool
	deferredCheck    func()
}

func (task *sftpTransferTask) stop() {
	if !task.cancelled {
		task.cancelled = true
		task.cancel()
	}
}

func (panel *remoteFilePanel) beginTransferTask(cancel context.CancelFunc, checking bool) *sftpTransferTask {
	panel.closePreview()
	task := &sftpTransferTask{cancel: cancel, checking: checking}
	panel.task, panel.busy, panel.cancel = task, true, task.stop
	return task
}

func (panel *remoteFilePanel) confirmingClose() bool {
	return panel.task != nil && panel.task.confirmClose
}

func (a *App) requestDrawerClose(tab *SessionTab, panel *remoteFilePanel) {
	if task := panel.task; task != nil && a.remotePanelConnected(tab, panel) {
		if !task.cancelled {
			task.confirmClose = true
		}
		return
	}
	if !panel.blocksWorkspace() || !a.remotePanelConnected(tab, panel) {
		a.dismissDrawer(tab, panel)
	}
}

func (a *App) dismissDrawer(tab *SessionTab, panel *remoteFilePanel) {
	if tab.remoteFiles != panel {
		return
	}
	a.leaveFilePane(panel)
	a.closeRemoteTextEditor(panel)
	a.cancelSFTPFollow(panel)
	if panel.cancel != nil {
		panel.cancel()
	}
	tab.remoteFiles = nil
	if tab == a.activeSessionTab() {
		a.fileFocus = false
		a.fileWorkspace = false
		a.terminalFocus = tab.term
	}
}

func (a *App) answerDrawerClose(tab *SessionTab, panel *remoteFilePanel, task *sftpTransferTask, cancel bool) {
	if task == nil || !task.confirmClose || panel.task != task || tab != a.activeSessionTab() || !a.remotePanelConnected(tab, panel) {
		return
	}
	task.confirmClose = false
	if cancel {
		task.closeAfterCancel = true
		for _, job := range tab.transfers {
			if job.state == transferWaiting {
				job.state = transferPaused
			}
		}
		task.stop()
		if panel.transfer != nil {
			panel.transfer.cancelling = true
		}
		if panel.batch != nil && panel.batch.running {
			panel.batch.cancelling = true
		}
	}
	if resume := task.deferredCheck; resume != nil {
		task.deferredCheck = nil
		resume()
	}
}

// Hold a completed check while the user decides. In particular a negative
// existence check must not automatically start writing during confirmation.
func (a *App) finishTransferCheck(tab *SessionTab, panel *remoteFilePanel, task *sftpTransferTask, apply func()) {
	if !a.hasRemotePanel(tab, panel) || panel.task != task {
		return
	}
	if task.confirmClose && a.remotePanelConnected(tab, panel) {
		task.deferredCheck = func() { a.finishTransferCheck(tab, panel, task, apply) }
		return
	}
	if task.cancelled && panel.job != nil {
		panel.job.state = transferCancelled
		panel.job = nil
	}
	if a.finishTransferTask(tab, panel, task, false) {
		return
	}
	if task.cancelled || !a.remotePanelConnected(tab, panel) {
		panel.status, panel.failed = "", false
		a.startNextTransfer(tab, panel)
		return
	}
	apply()
}

// Return true when the caller must not update the drawer any further.
func (a *App) finishTransferTask(tab *SessionTab, panel *remoteFilePanel, task *sftpTransferTask, needsReview bool) bool {
	if !a.hasRemotePanel(tab, panel) || panel.task != task {
		return true
	}
	task.confirmClose = false
	panel.task, panel.busy, panel.cancel = nil, false, nil
	if task.closeAfterCancel && !needsReview {
		a.dismissDrawer(tab, panel)
		return true
	}
	return false
}

func batchNeedsReview(items []sshproxy.SFTPBatchResult) bool {
	for _, r := range items {
		switch r.State {
		case sshproxy.BatchComplete:
			if r.Detail != "" {
				return true
			}
		case sshproxy.BatchCanceled:
			if r.Detail != "" && r.Detail != context.Canceled.Error() {
				return true
			}
		default:
			return true
		}
	}
	return false
}

func (a *App) renderDrawerCloseActions(c *ui.Context, tab *SessionTab, panel *remoteFilePanel, task *sftpTransferTask) {
	title := a.tr("取消传输并关闭文件栏？", "Cancel transfer and close files?")
	keep := a.tr("继续传输", "Continue Transfer")
	if task.checking {
		title = a.tr("取消检查并关闭文件栏？", "Cancel check and close files?")
		keep = a.tr("继续检查", "Continue Check")
	} else if task.operation != "" {
		title = a.trf("取消“%s”并关闭文件栏？", "Cancel “%s” and close files?", task.operation)
		keep = a.tr("继续操作", "Continue")
	}
	ui.Text(c, title).FontSize(15).Bold().TextColor(colors(c).TextPrimary)
	ui.Row(c).FillWidth().Gap(8).Justify(ui.End).Children(func() {
		if subtleButton(c, keep, 5, 10).AutoFocus().Clicked() {
			a.answerDrawerClose(tab, panel, task, false)
		}
		if dangerActionButton(c, a.tr("取消并关闭", "Cancel and Close"), 5, 10).Clicked() {
			a.answerDrawerClose(tab, panel, task, true)
		}
	})
}

func (a *App) renderDrawerCloseDialog(c *ui.Context, tab *SessionTab, panel *remoteFilePanel) {
	if !panel.confirmingClose() || panel.batch != nil && panel.batch.open {
		return
	}
	task := panel.task
	open := true
	dialog := ui.DialogBase(c.Key(task), &open, func(background, body ui.Element) {
		styleModalPanel(c, background, body, 420)
		a.renderDrawerCloseActions(c, tab, panel, task)
	})
	if dialog.Dismissed() {
		a.answerDrawerClose(tab, panel, task, false)
	}
}
