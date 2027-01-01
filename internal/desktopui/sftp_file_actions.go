package desktopui

import (
	"fmt"
	"io/fs"
	"path"

	"github.com/egoist/mygo/ui"

	"ssh-guard/internal/sshproxy"
)

// The clipboard belongs to this connection's file panel. Dropping the
// panel also drops any pending move, even if a replacement host looks alike.
type remoteClipboard struct {
	dir   string
	entry fs.FileInfo
	cut   bool
}

func (p *remoteFilePanel) targetFilesAvailable() bool {
	return p != nil && p.live != nil && !p.live.IsPTYJump()
}

func (a *App) sftpHostLabel(tab *SessionTab, panel *remoteFilePanel) string {
	if panel.live != nil && panel.live.IsPTYJump() {
		return a.trf("跳板机 %s", "Bastion %s", panel.live.SFTPEndpoint().String())
	}
	return tab.host.Name
}

func (a *App) rememberRemoteEntry(panel *remoteFilePanel, entry fs.FileInfo, cut bool) {
	if !panel.targetFilesAvailable() || panel.busy || panel.blocksWorkspace() || entry == nil || !entry.IsDir() && !sshproxy.IsRegularTransferFile(entry) {
		return
	}
	a.touchActivity()
	panel.contextMenuOpen = false
	panel.clipboard = &remoteClipboard{dir: panel.list.Path, entry: entry, cut: cut}
	label := a.tr("已复制", "Copied")
	if cut {
		label = a.tr("已剪切", "Cut")
	}
	a.pushToast(label, entry.Name(), "info")
}

func (a *App) pasteRemoteEntry(tab *SessionTab, panel *remoteFilePanel) {
	clip := panel.clipboard
	if clip == nil || !panel.targetFilesAvailable() || panel.busy || panel.blocksWorkspace() || !a.remotePanelConnected(tab, panel) {
		return
	}
	a.touchActivity()
	panel.contextMenuOpen = false
	if clip.cut {
		a.openFileAction(panel, actionMove, clip.dir, clip.entry)
		return
	}
	a.startRemoteCopy(tab, panel, panel.live, clip.dir, []string{clip.entry.Name()}, panel.live, panel.list.Path)
}

func (a *App) remoteFileShortcuts(area ui.Element, tab *SessionTab, panel *remoteFilePanel) {
	if !panel.targetFilesAvailable() {
		return
	}
	mod := ui.Ctrl
	if a.isDarwin() {
		mod = ui.Super
	}
	if panel.clipboard != nil && area.Shortcut(mod, ui.KeyV) {
		a.pasteRemoteEntry(tab, panel)
		return
	}
	cut := area.Shortcut(mod, ui.KeyX)
	if !cut && !area.Shortcut(mod, ui.KeyC) {
		return
	}
	for _, entry := range panel.visibleEntries() {
		if entry.Name() == panel.selectedName {
			a.rememberRemoteEntry(panel, entry, cut)
			return
		}
	}
}

func (a *App) remoteFileContextActions(c *ui.Context, cm ui.MenuParts, tab *SessionTab, panel *remoteFilePanel, entry fs.FileInfo) {
	if !panel.targetFilesAvailable() {
		return
	}
	if contextMenuItem(c, cm, a.tr("复制", "Copy")).Clicked() {
		a.rememberRemoteEntry(panel, entry, false)
	}
	if contextMenuItem(c, cm, a.tr("剪切", "Cut")).Clicked() {
		a.rememberRemoteEntry(panel, entry, true)
	}
	if panel.clipboard != nil && contextMenuItem(c, cm, a.tr("粘贴到当前目录", "Paste Here")).Clicked() {
		a.pasteRemoteEntry(tab, panel)
	}
	if contextMenuItem(c, cm, a.tr("移动到…", "Move to…")).Clicked() {
		a.openFileAction(panel, actionMove, panel.list.Path, entry)
	}
	if contextMenuItem(c, cm, a.tr("压缩…", "Compress…")).Clicked() {
		a.openFileAction(panel, actionCompress, panel.list.Path, entry)
	}
	if _, ok := sshproxy.RemoteArchiveBase(entry.Name()); ok && !entry.IsDir() {
		if contextMenuItem(c, cm, a.tr("解压到…", "Extract to…")).Clicked() {
			a.openFileAction(panel, actionExtract, panel.list.Path, entry)
		}
	}
}

type remoteFileAction uint8

const (
	actionDelete remoteFileAction = iota
	actionChmod
	actionNewFile
	actionMove
	actionCompress
	actionExtract
)

func (a *App) fileActionLabels(m *remoteEntryMutation) (title, confirm, field string) {
	switch m.action {
	case actionChmod:
		return a.tr("修改远程权限", "Change Permissions"), a.tr("确认修改", "Apply"), ""
	case actionNewFile:
		return a.tr("新建文件", "New File"), a.tr("创建", "Create"), a.tr("文件名", "File Name")
	case actionMove:
		return a.tr("移动到…", "Move to…"), a.tr("移动", "Move"), a.tr("目标目录（绝对路径）", "Destination Folder (Absolute Path)")
	case actionCompress:
		return a.tr("压缩", "Compress"), a.tr("压缩", "Compress"), a.tr("压缩包名称（.zip、.tar 或 .tar.gz）", "Archive Name (.zip, .tar or .tar.gz)")
	case actionExtract:
		return a.tr("解压", "Extract"), a.tr("解压", "Extract"), a.tr("新文件夹名称", "New Folder Name")
	default:
		if m.entry.IsDir() {
			return a.tr("删除远程文件夹", "Delete Remote Folder"), a.tr("确认删除", "Delete"), ""
		}
		return a.tr("删除远程文件", "Delete Remote File"), a.tr("确认删除", "Delete"), ""
	}
}

func (p *remoteFilePanel) permitsFileAction(action remoteFileAction, entry fs.FileInfo) bool {
	return p.targetFilesAvailable() || action == actionChmod || action == actionDelete && entry != nil && !entry.IsDir()
}

func (a *App) openFileAction(panel *remoteFilePanel, action remoteFileAction, sourceDir string, entry fs.FileInfo) {
	if panel == nil || panel.busy || panel.blocksWorkspace() || panel.list.Path == "" || !panel.permitsFileAction(action, entry) {
		return
	}
	m := &remoteEntryMutation{open: true, action: action, dir: panel.list.Path, path: sourceDir, gen: panel.listGen, entry: entry}
	if action != actionNewFile {
		if entry == nil || !entry.IsDir() && !sshproxy.IsRegularTransferFile(entry) {
			return
		}
		full, err := sshproxy.RemoteFilePath(sourceDir, entry.Name())
		if err != nil {
			panel.status, panel.failed = err.Error(), true
			return
		}
		m.path = full
	}
	switch action {
	case actionMove:
		m.target = panel.list.Path
	case actionCompress:
		m.target = panel.suggestRemoteName(entry.Name(), ".zip")
	case actionExtract:
		base, ok := sshproxy.RemoteArchiveBase(entry.Name())
		if !ok {
			return
		}
		m.target = panel.suggestRemoteName(base, "")
	case actionChmod:
		m.mode = fmt.Sprintf("%03o", entry.Mode().Perm())
	}
	a.touchActivity()
	panel.contextMenuOpen = false
	panel.mutation = m
}

func (p *remoteFilePanel) suggestRemoteName(base, suffix string) string {
	taken := make(map[string]bool, len(p.list.Entries))
	for _, entry := range p.list.Entries {
		taken[entry.Name()] = true
	}
	name := base + suffix
	for i := 2; taken[name]; i++ {
		name = fmt.Sprintf("%s (%d)%s", base, i, suffix)
	}
	return name
}

func (m *remoteEntryMutation) outputPath() string {
	switch m.action {
	case actionNewFile, actionCompress, actionExtract:
		return path.Join(m.dir, m.target)
	case actionMove:
		return path.Join(m.target, m.entry.Name())
	default:
		return m.path
	}
}
