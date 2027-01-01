package desktopui

import (
	"context"
	"io/fs"
	"path"
	"regexp"
	"slices"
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
	if tab == nil || tab != a.activeSessionTab() || tab.closing || tab.kind != tabKindSSH || tab.status != "connected" || tab.conn == nil {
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
	a.stopPaneMonitor(tab)
	panel := tab.remoteFiles
	if panel == nil {
		panel = &remoteFilePanel{live: live}
		tab.remoteFiles = panel
	}
	if panel.blocksWorkspace() || panel.batchMode ||
		(panel.busy && panel.followTask == nil && panel.navigation == nil) {
		return false
	}
	a.closeTerminalFind()
	panel.requestListFocus()
	a.navigateSFTP(tab, panel, &sftpNavigation{target: target, locate: true})
	return true
}

type sftpNavigation struct {
	target string
	locate bool
	next   *sftpNavigation
	// Preserve partial-operation details when refreshing a changed directory.
	failure string
}

func (a *App) navigateSFTP(tab *SessionTab, panel *remoteFilePanel, nav *sftpNavigation) {
	if !a.remotePanelConnected(tab, panel) || panel.pending != nil || panel.editor != nil {
		return
	}
	// SSH permits one SFTP operation per pane. Let the cancelled listing
	// relinquish its channel before starting the most recent navigation.
	if task := panel.followTask; task != nil {
		task.manualTarget = nav
		task.cancel()
		return
	}
	if prev := panel.navigation; prev != nil {
		prev.next = nav
		panel.cancel()
		return
	}
	if panel.busy {
		return
	}
	panel.closePreview()
	twin := panel.twin
	var other *sshproxy.LiveSession
	var otherDir, otherRoot string
	if twin.linked() && panel.list.Path != nav.target {
		if target, ok := twin.counterpart(nav.target, false); ok && !nav.locate {
			var ready bool
			other, ready = a.twinPeer(twin)
			if !ready || twin.left.busy {
				panel.status, panel.failed = a.tr("左栏尚未就绪", "The left pane is unavailable"), true
				return
			}
			otherDir, otherRoot = target, twin.leftRoot
		} else {
			twin.unlink()
		}
	}
	a.touchActivity()
	panel.navigation = nav
	panel.locateName, panel.retryTarget = "", ""
	panel.followSeen = panel.live.WorkingDirectory().Revision
	ctx, cancel := context.WithCancel(context.Background())
	epoch := a.unlockEpoch.Load()
	panel.busy, panel.cancel = true, cancel
	panel.editingPath = false
	panel.contextMenuOpen = false
	panel.status, panel.failed = a.tr("正在读取目录…", "Loading directory…"), false
	go func() {
		listing, err := panel.live.ListRemoteFiles(ctx, nav.target)
		var paired sshproxy.RemoteDirectory
		if err == nil && otherDir != "" {
			paired, err = readTwinDirectory(ctx, other, otherDir, otherRoot)
		}
		var name string
		if nav.locate && err != nil && ctx.Err() == nil {
			parent := path.Dir(nav.target)
			if parent != nav.target && parent != "." && parent != "" {
				if parentListing, parentErr := panel.live.ListRemoteFiles(ctx, parent); parentErr == nil {
					listing, name, err = parentListing, path.Base(nav.target), nil
				}
			}
		}
		cancel()
		a.runUIEpoch(epoch, func() {
			if !a.hasRemotePanel(tab, panel) || panel.navigation != nav {
				return
			}
			panel.navigation, panel.busy, panel.cancel = nil, false, nil
			if !a.remotePanelConnected(tab, panel) {
				return
			}
			if nav.next != nil {
				a.navigateSFTP(tab, panel, nav.next)
				return
			}
			panel.followSeen = panel.live.WorkingDirectory().Revision
			panel.status, panel.failed = nav.failure, nav.failure != "" || err != nil
			if err != nil {
				panel.status = err.Error()
				if nav.failure != "" {
					panel.status = nav.failure + " · " + panel.status
				}
				if nav.locate {
					panel.retryTarget = nav.target
				}
				return
			}
			// Commit both locations together; a missing counterpart leaves the
			// two original selections and directories intact.
			if otherDir != "" {
				if live, ok := a.twinPeer(twin); panel.twin != twin || !ok || live != other {
					return
				}
				twin.left.replaceDirectory(paired)
				twin.left.status = ""
			}
			panel.replaceDirectory(listing)
			if name != "" {
				a.locateRemoteEntry(panel, name)
			}
		})
	}()
}

func (a *App) locateRemoteEntry(panel *remoteFilePanel, name string) {
	match := func(entry fs.FileInfo) bool { return entry.Name() == name }
	panel.locateName, panel.selectedName = "", ""
	panel.status, panel.failed = "", false
	if slices.ContainsFunc(panel.visibleEntries(), match) {
		panel.selectedName = name
		panel.revealSelected = true
		return
	}
	panel.failed = true
	switch {
	case slices.ContainsFunc(panel.list.Entries, match):
		panel.locateName = name
		panel.status = a.tr("目标文件已被筛选或隐藏", "The file is filtered or hidden")
	case panel.list.Truncated:
		panel.status = a.tr("已达目录上限，未找到目标文件", "File not found in the truncated listing")
	default:
		panel.status = a.tr("未找到目标文件", "File not found")
	}
}

type sftpFollowTask struct {
	ctx          context.Context
	cancel       context.CancelFunc
	cancelled    bool
	manualTarget *sftpNavigation
}

func (panel *remoteFilePanel) replaceDirectory(listing sshproxy.RemoteDirectory) {
	panel.closePreview()
	panel.list = listing
	panel.listGen++
	panel.cacheReady = false
	panel.revealSelected = false
	panel.selectedName = ""
	panel.locateName, panel.retryTarget = "", ""
	panel.batchSelected = nil
	if panel.homeDir == "" && listing.Path != "" {
		panel.homeDir = listing.Path
	}
}

func (a *App) followSFTPDirectory(tab *SessionTab, panel *remoteFilePanel) {
	if panel == nil || !panel.follow || panel.twin.linked() || panel.live.IsPTYJump() || tab != a.activeSessionTab() ||
		!a.remotePanelConnected(tab, panel) || panel.list.Path == "" || panel.busy ||
		panel.preview != nil || panel.hasActiveInput() || panel.contextMenuOpen || panel.batchMode || a.hasOtherBlockingModal(tab) {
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
		a.navigateSFTP(tab, panel, task.manualTarget)
		return
	}
	if !panel.follow || task.cancelled || panel.preview != nil || panel.hasActiveInput() || panel.contextMenuOpen {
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
