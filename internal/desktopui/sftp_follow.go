package desktopui

import (
	"context"

	"ssh-guard/internal/sshproxy"
)

type sftpFollowTask struct {
	ctx          context.Context
	cancel       context.CancelFunc
	manualTarget *string
}

func (panel *remoteFilePanel) replaceDirectory(listing sshproxy.RemoteDirectory) {
	panel.list = listing
	panel.listGen++
	panel.cacheReady = false
	panel.selectedName = ""
	panel.batchSelected = nil
	if panel.homeDir == "" && listing.Path != "" {
		panel.homeDir = listing.Path
	}
}

func (a *App) followSFTPDirectory(tab *SessionTab, panel *remoteFilePanel) {
	if panel == nil || !panel.follow || panel.live.IsPTYJump() || tab != a.activeSessionTab() ||
		!a.remotePanelConnected(tab, panel) || panel.list.Path == "" || panel.busy ||
		panel.hasActiveInput() || panel.contextMenuOpen || panel.batchMode || a.hasOtherBlockingModal(tab) {
		return
	}
	hint := panel.live.WorkingDirectory()
	if hint.Path == "" || hint.Revision <= panel.followSeen {
		return
	}
	panel.followSeen = hint.Revision
	if hint.Path == panel.list.Path {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	task := &sftpFollowTask{ctx: ctx, cancel: cancel}
	panel.followTask, panel.busy, panel.cancel = task, true, cancel
	panel.status, panel.failed = "正在跟随终端目录…", false
	go func() {
		listing, err := panel.live.ListRemoteFiles(ctx, hint.Path)
		a.runUI(func() {
			defer cancel()
			a.finishSFTPFollow(tab, panel, task, listing, err)
		})
	}()
}

func (a *App) finishSFTPFollow(tab *SessionTab, panel *remoteFilePanel, task *sftpFollowTask, listing sshproxy.RemoteDirectory, err error) {
	if panel.followTask != task {
		return
	}
	panel.followTask, panel.busy, panel.cancel = nil, false, nil
	panel.status, panel.failed = "", false
	if tab != a.activeSessionTab() || !a.remotePanelConnected(tab, panel) {
		return
	}
	if task.manualTarget != nil {
		a.loadRemoteFiles(tab, panel, *task.manualTarget)
		return
	}
	if !panel.follow || task.ctx.Err() != nil || panel.hasActiveInput() || panel.contextMenuOpen {
		return
	}
	if err != nil {
		panel.status, panel.failed = "无法跟随终端目录："+err.Error(), true
		return
	}
	panel.replaceDirectory(listing)
}

func (a *App) cancelSFTPFollow(panel *remoteFilePanel) {
	if panel == nil || panel.followTask == nil {
		return
	}
	panel.followTask.cancel()
	panel.followTask, panel.busy, panel.cancel = nil, false, nil
	panel.status, panel.failed = "", false
}
