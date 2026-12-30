package desktopui

import (
	"context"
	"path"
	"regexp"
	"strings"
	"unicode"

	"ssh-guard/internal/sshproxy"
)

var terminalPathLineColSuffix = regexp.MustCompile(`:\d+(?::\d+)?$`)

func parseTerminalRemotePath(raw, cwd string) (string, bool) {
	p := strings.TrimSpace(raw)
	if len(p) >= 2 && ((p[0] == '"' && p[len(p)-1] == '"') || (p[0] == '\'' && p[len(p)-1] == '\'')) {
		p = strings.TrimSpace(p[1 : len(p)-1])
	}
	p = terminalPathLineColSuffix.ReplaceAllString(p, "")
	if p == "" || strings.IndexFunc(p, unicode.IsControl) >= 0 {
		return "", false
	}
	if strings.HasPrefix(p, "/") {
		return path.Clean(p), true
	}
	if strings.HasPrefix(p, "~/") || p == "~" {
		return "", false
	}
	if cwd != "" && strings.HasPrefix(cwd, "/") {
		return path.Clean(path.Join(cwd, p)), true
	}
	return "", false
}

func (a *App) openRemotePathFromTerminal(tabID int, raw string) bool {
	tab := a.findSessionTabByID(tabID)
	if tab == nil || tab.closing || tab.kind != tabKindSSH || tab.status != "connected" || tab.conn == nil {
		return false
	}
	live := tab.conn.liveSession()
	if live == nil || live.IsPTYJump() {
		return false
	}
	cwd := live.WorkingDirectory().Path
	if cwd == "" && tab.remoteFiles != nil && tab.remoteFiles.list.Path != "" {
		cwd = tab.remoteFiles.list.Path
	}
	target, ok := parseTerminalRemotePath(raw, cwd)
	if !ok {
		return false
	}
	a.touchActivity()
	panel := tab.remoteFiles
	if panel == nil {
		panel = &remoteFilePanel{live: live}
		tab.remoteFiles = panel
	}
	a.loadRemotePathOrParent(tab, panel, target)
	return true
}

func (a *App) loadRemotePathOrParent(tab *SessionTab, panel *remoteFilePanel, target string) {
	if !a.remotePanelConnected(tab, panel) || panel.pending != nil || panel.editor != nil {
		return
	}
	if panel.followTask != nil {
		a.cancelSFTPFollow(panel)
	}
	if panel.busy {
		return
	}
	a.touchActivity()
	panel.followSeen = panel.live.WorkingDirectory().Revision
	ctx, cancel := context.WithCancel(context.Background())
	panel.busy, panel.cancel = true, cancel
	panel.editingPath = false
	panel.contextMenuOpen = false
	panel.status, panel.failed = "正在读取目录…", false
	go func() {
		defer cancel()
		listing, err := panel.live.ListRemoteFiles(ctx, target)
		if err != nil && ctx.Err() == nil {
			parent := path.Dir(target)
			if parent != target && parent != "." && parent != "" {
				if parentListing, parentErr := panel.live.ListRemoteFiles(ctx, parent); parentErr == nil {
					listing, err = parentListing, nil
				}
			}
		}
		a.runUI(func() {
			if !a.hasRemotePanel(tab, panel) {
				return
			}
			panel.busy, panel.cancel = false, nil
			panel.followSeen = panel.live.WorkingDirectory().Revision
			panel.status, panel.failed = "", err != nil
			if err != nil {
				panel.status = err.Error()
				return
			}
			if a.remotePanelConnected(tab, panel) {
				panel.replaceDirectory(listing)
			}
		})
	}()
}

type sftpFollowTask struct {
	ctx          context.Context
	cancel       context.CancelFunc
	cancelled    bool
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
	epoch := a.unlockEpoch.Load()
	task := &sftpFollowTask{ctx: ctx, cancel: cancel}
	panel.followTask, panel.busy = task, true
	panel.cancel = func() {
		task.cancelled = true
		task.cancel()
	}
	panel.status, panel.failed = "正在跟随终端目录…", false
	go func() {
		listing, err := panel.live.ListRemoteFiles(task.ctx, hint.Path)
		// Release I/O resources even when the unlock epoch drops the UI callback.
		cancel()
		a.runUIEpoch(epoch, func() {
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
	if !panel.follow || task.cancelled || panel.hasActiveInput() || panel.contextMenuOpen {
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
