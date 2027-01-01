package desktopui

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"ssh-guard/internal/sshproxy"
)

type sftpSortField uint8

const (
	sftpSortName sftpSortField = iota
	sftpSortSize
	sftpSortModTime
)

type activeTransfer struct {
	upload     bool
	fileName   string
	copied     int64
	total      int64
	cancelling bool
}

type pathSegment struct {
	label    string
	fullPath string
}

type remoteFilePanel struct {
	live           *sshproxy.LiveSession
	twin           *twinPaneState
	list           sshproxy.RemoteDirectory
	listGen        uint64
	homeDir        string
	listState      ui.ListState
	selectedName   string
	listFocused    bool
	focusList      bool
	revealSelected bool
	navigation     *sftpNavigation
	locateName     string
	retryTarget    string

	// Path bar edit state
	editingPath bool
	pathDraft   string

	// In-memory filter, hidden toggle, and sort cache
	filterQuery   string
	filterFocused bool
	showHidden    bool
	sortBy        sftpSortField
	sortDesc      bool
	visible       []fs.FileInfo
	cacheReady    bool
	cacheGen      uint64
	cacheQuery    string
	cacheHidden   bool
	cacheSort     sftpSortField
	cacheDesc     bool

	// Operation & transfer state
	job           *queuedTransfer
	picking       bool
	refreshQueued bool
	busy          bool
	cancel        context.CancelFunc
	pending       *fileTransfer
	pendingOpen   bool
	transfer      *activeTransfer
	task          *sftpTransferTask
	status        string
	failed        bool
	editor        *remoteTextEditor
	preview       *remoteTextEditor
	follow        bool
	followSeen    uint64
	followTask    *sftpFollowTask

	// Context menu & modal dialogs
	contextMenuOpen  bool
	contextMenuEntry fs.FileInfo
	newFolderOpen    bool
	newFolderName    string
	newFolderErr     string
	renameOpen       bool
	renameOldName    string
	renameNewName    string
	renameErr        string
	mutation         *remoteEntryMutation
	clipboard        *remoteClipboard
	batchMode        bool
	batchSelected    map[string]bool
	batch            *sftpBatchDialog
}

type fileTransfer struct {
	upload    bool
	overwrite bool
	local     string
	remote    string
}

func (p *remoteFilePanel) blocksWorkspace() bool {
	return p != nil && (p.confirmingClose() || p.pending != nil || p.newFolderOpen || p.renameOpen ||
		p.mutation != nil || p.editor != nil || (p.batch != nil && p.batch.open))
}

func (p *remoteFilePanel) keyboardFocused() bool {
	return p != nil && (p.listFocused || p.focusList)
}

func (p *remoteFilePanel) requestListFocus() {
	if p != nil {
		p.focusList = true
	}
}

func (p *remoteFilePanel) releaseKeyboardFocus() {
	if p != nil {
		p.focusList, p.listFocused, p.filterFocused = false, false, false
	}
}

func (p *remoteFilePanel) hasActiveInput() bool {
	return p != nil && (p.editingPath || p.filterFocused || p.keyboardFocused() || p.blocksWorkspace())
}

func (a *App) leaveFilePane(panel *remoteFilePanel) {
	if panel == nil {
		return
	}
	panel.releaseKeyboardFocus()
	panel.closePreview()
	panel.closeTwin()
	if task := panel.task; task != nil && task.confirmClose {
		task.confirmClose = false
		// An interrupted confirmation can never authorize a new transfer.
		if task.checking {
			task.stop()
			if resume := task.deferredCheck; resume != nil {
				task.deferredCheck = nil
				resume()
			}
		}
	}
	panel.contextMenuOpen = false
	if nav := panel.navigation; nav != nil && (nav.locate || nav.next != nil && nav.next.locate) {
		panel.cancel()
		panel.navigation, panel.busy, panel.cancel = nil, false, nil
		panel.status, panel.failed = "", false
		if panel.list.Path == "" {
			panel.status, panel.failed = a.tr("已取消定位", "Navigation cancelled"), true
		}
	}
}

func (p *remoteFilePanel) visibleEntries() []fs.FileInfo {
	if p == nil {
		return nil
	}
	if p.cacheReady &&
		p.cacheGen == p.listGen &&
		p.cacheQuery == p.filterQuery &&
		p.cacheHidden == p.showHidden &&
		p.cacheSort == p.sortBy &&
		p.cacheDesc == p.sortDesc {
		return p.visible
	}

	q := strings.ToLower(strings.TrimSpace(p.filterQuery))
	filtered := make([]fs.FileInfo, 0, len(p.list.Entries))
	for _, entry := range p.list.Entries {
		name := entry.Name()
		if !p.showHidden && strings.HasPrefix(name, ".") {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(name), q) {
			continue
		}
		filtered = append(filtered, entry)
	}

	slices.SortFunc(filtered, func(a, b fs.FileInfo) int {
		if a.IsDir() != b.IsDir() {
			if a.IsDir() {
				return -1
			}
			return 1
		}
		var cmp int
		switch p.sortBy {
		case sftpSortSize:
			if a.Size() < b.Size() {
				cmp = -1
			} else if a.Size() > b.Size() {
				cmp = 1
			}
		case sftpSortModTime:
			ta, tb := a.ModTime(), b.ModTime()
			if ta.Before(tb) {
				cmp = -1
			} else if ta.After(tb) {
				cmp = 1
			}
		default:
			cmp = strings.Compare(strings.ToLower(a.Name()), strings.ToLower(b.Name()))
		}
		if cmp == 0 {
			cmp = strings.Compare(strings.ToLower(a.Name()), strings.ToLower(b.Name()))
		}
		if cmp == 0 {
			cmp = strings.Compare(a.Name(), b.Name())
		}
		if p.sortDesc {
			return -cmp
		}
		return cmp
	})

	p.visible = filtered
	p.cacheReady = true
	p.cacheGen = p.listGen
	p.cacheQuery = p.filterQuery
	p.cacheHidden = p.showHidden
	p.cacheSort = p.sortBy
	p.cacheDesc = p.sortDesc
	return p.visible
}

func formatByteSize(n int64) string {
	if n < 0 {
		return "--"
	}
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit && exp < 3; v /= unit {
		div *= unit
		exp++
	}
	suffixes := [...]string{"KB", "MB", "GB", "TB"}
	return fmt.Sprintf("%.1f %s", float64(n)/float64(div), suffixes[exp])
}

func posixPathSegments(raw string) []pathSegment {
	cleaned := path.Clean(strings.TrimSpace(raw))
	if cleaned == "" || cleaned == "." {
		return nil
	}
	if !strings.HasPrefix(cleaned, "/") {
		return []pathSegment{{label: cleaned, fullPath: cleaned}}
	}
	if cleaned == "/" {
		return []pathSegment{{label: "/", fullPath: "/"}}
	}
	parts := strings.Split(strings.TrimPrefix(cleaned, "/"), "/")
	segs := make([]pathSegment, 0, len(parts)+1)
	segs = append(segs, pathSegment{label: "/", fullPath: "/"})
	cur := ""
	for _, part := range parts {
		if part == "" {
			continue
		}
		cur += "/" + part
		segs = append(segs, pathSegment{label: part, fullPath: cur})
	}
	return segs
}

func formatEntryTooltip(entry fs.FileInfo) string {
	kind := "普通文件"
	switch {
	case entry.IsDir():
		kind = "目录"
	case entry.Mode()&fs.ModeSymlink != 0:
		kind = "符号链接"
	case !sshproxy.IsRegularTransferFile(entry):
		kind = "特殊文件"
	}
	parts := []string{entry.Name(), kind}
	if sshproxy.IsRegularTransferFile(entry) {
		parts = append(parts, formatByteSize(entry.Size()))
	}
	if t := entry.ModTime(); !t.IsZero() && t.After(time.Unix(0, 0)) {
		parts = append(parts, t.Local().Format("2006-01-02 15:04"))
	}
	if entry.Mode() != 0 {
		parts = append(parts, entry.Mode().String())
	}
	return strings.Join(parts, " · ")
}

func extractDroppedLocalFile(data transfer.Data) (string, error) {
	files, err := data.Files()
	if err != nil || len(files) == 0 {
		return "", errors.New("未识别到可上传的本地文件")
	}
	if len(files) > 1 {
		return "", errors.New("拖放支持单个普通文件。多个文件请使用批量上传。")
	}
	localPath := strings.TrimSpace(files[0])
	if localPath == "" {
		return "", errors.New("未识别到可上传的本地文件")
	}
	info, err := os.Lstat(localPath)
	if err != nil {
		return "", fmt.Errorf("无法读取拖放的文件: %w", err)
	}
	if info.IsDir() || !info.Mode().IsRegular() {
		return "", errors.New("拖放支持单个普通文件。文件夹请使用批量上传。")
	}
	return localPath, nil
}

func (a *App) toggleRemoteFiles(tab *SessionTab) {
	if tab == nil || tab != a.activeSessionTab() || tab.kind != tabKindSSH || !a.unlocked {
		return
	}
	a.touchActivity()
	if a.monitor != nil {
		a.dismissMonitor()
		if tab.remoteFiles != nil {
			return
		}
	}
	if panel := tab.remoteFiles; panel != nil {
		a.requestDrawerClose(tab, panel)
		return
	}
	if tab.conn == nil || tab.status != "connected" {
		return
	}
	live := tab.conn.liveSession()
	if live == nil {
		return
	}
	panel := &remoteFilePanel{live: live}
	tab.remoteFiles = panel
	// Reuse an OSC 7 hint only for file navigation. Never inject a cd command
	// into a restored terminal before we know what owns its input.
	dir := tab.restoreDir
	tab.restoreDir = ""
	a.loadRemoteFiles(tab, panel, dir)
}

func (a *App) hasRemotePanel(tab *SessionTab, panel *remoteFilePanel) bool {
	return a.unlocked && a.findTabByID(tab.id) == tab && !tab.closing && tab.remoteFiles == panel
}

func (a *App) remotePanelConnected(tab *SessionTab, panel *remoteFilePanel) bool {
	return a.hasRemotePanel(tab, panel) && tab.status == "connected" && tab.conn.liveSession() == panel.live
}

func (a *App) loadRemoteFiles(tab *SessionTab, panel *remoteFilePanel, dir string) {
	a.navigateSFTP(tab, panel, &sftpNavigation{target: dir})
}

func (a *App) chooseRemoteTransfer(tab *SessionTab, panel *remoteFilePanel, entry fs.FileInfo) {
	if !a.remotePanelConnected(tab, panel) || !panel.canQueueFile() {
		return
	}
	a.touchActivity()
	// Capture the connection and destination before opening the native picker.
	dir := panel.list.Path
	tr := fileTransfer{upload: entry == nil}
	if entry != nil {
		var err error
		tr.remote, err = sshproxy.RemoteFilePath(dir, entry.Name())
		if err != nil || !sshproxy.IsRegularTransferFile(entry) {
			return
		}
	}
	panel.picking = true
	parent, hostName := a.win, a.sftpHostLabel(tab, panel)
	downloadTitle := a.tr("保存下载文件", "Save Download")
	if panel.live.IsPTYJump() {
		downloadTitle += " · " + hostName
	}
	go func() {
		var err error
		if tr.upload {
			selected, pickErr := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: parent, Title: "选择要上传到 " + hostName + " 的文件", Multiple: true})
			a.runUI(func() { a.queueUploads(tab, panel, dir, selected, pickErr) })
			return
		}
		// Never join a server filename directly into a local destination path.
		tr.local, err = mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent: parent, Title: downloadTitle, DefaultPath: localNameSuggestion(entry.Name()),
		})
		a.runUI(func() { a.finishTransferPicker(tab, panel, dir, tr, err) })
	}()
}

func (a *App) finishTransferPicker(tab *SessionTab, panel *remoteFilePanel, originalDir string, tr fileTransfer, err error) {
	if !a.hasRemotePanel(tab, panel) {
		return
	}
	panel.picking = false
	defer a.startNextTransfer(tab, panel)
	if err != nil {
		panel.status, panel.failed = err.Error(), true
		return
	}
	if tr.local == "" {
		return
	}
	if !a.remotePanelConnected(tab, panel) || panel.list.Path != originalDir {
		panel.status, panel.failed = "原会话或目录已变更，请重新选择文件", true
		return
	}
	a.preflightRemoteTransfer(tab, panel, tr)
}

func (a *App) handleDroppedUpload(tab *SessionTab, panel *remoteFilePanel, data transfer.Data) {
	if !a.remotePanelConnected(tab, panel) || !panel.canQueueFile() {
		return
	}
	a.touchActivity()
	if paths, err := data.Files(); err == nil && len(paths) > 1 {
		a.queueUploads(tab, panel, panel.list.Path, paths, nil)
		return
	}
	localPath, err := extractDroppedLocalFile(data)
	if err != nil {
		panel.status, panel.failed = err.Error(), true
		return
	}
	remotePath, err := sshproxy.RemoteFilePath(panel.list.Path, filepath.Base(localPath))
	if err != nil {
		panel.status, panel.failed = err.Error(), true
		return
	}
	a.preflightRemoteTransfer(tab, panel, fileTransfer{
		upload: true,
		local:  localPath,
		remote: remotePath,
	})
}

func localNameSuggestion(name string) string {
	if name == "" || strings.ContainsAny(name, "/\\:*?\"<>|") || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return "download"
	}
	for _, r := range name {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return "download"
		}
	}
	return name
}

func (a *App) preflightRemoteTransfer(tab *SessionTab, panel *remoteFilePanel, tr fileTransfer) {
	if !a.remotePanelConnected(tab, panel) {
		return
	}
	// Keep a bounded recent list even after long sessions. Always retain
	// pending items and any write that still needs manual verification.
	if len(tab.transfers) >= 256 {
		if index := slices.IndexFunc(tab.transfers, func(job *queuedTransfer) bool { return job.state == transferDone || job.state == transferCancelled }); index >= 0 {
			tab.transfers = slices.Delete(tab.transfers, index, index+1)
		}
	}
	tab.transfers = append(tab.transfers, &queuedTransfer{file: tr, total: -1, origin: panel.live.TransferOrigin()})
	a.startNextTransfer(tab, panel)
}

func (a *App) checkQueuedTransfer(tab *SessionTab, panel *remoteFilePanel, job *queuedTransfer) {
	job.state = transferChecking
	tr := job.file
	ctx, cancel := context.WithCancel(context.Background())
	epoch := a.unlockEpoch.Load()
	task := panel.beginTransferTask(cancel, true)
	panel.status, panel.failed = a.tr("正在检查目标文件…", "Checking destination…"), false
	go func() {
		ticket, err := panel.live.PrepareSFTPTransfer(ctx, tr.upload, tr.local, tr.remote)
		cancel()
		a.runUIEpoch(epoch, func() {
			a.finishTransferCheck(tab, panel, task, func() {
				job.ticket = ticket
				a.finishPreflightResult(tab, panel, task.cancelled, tr, ticket != nil && ticket.NeedsOverwrite(), err)
			})
		})
	}()
}

func (a *App) finishPreflightResult(tab *SessionTab, panel *remoteFilePanel, cancelled bool, tr fileTransfer, exists bool, err error) {
	if !a.hasRemotePanel(tab, panel) {
		return
	}
	panel.busy, panel.cancel = false, nil
	panel.status, panel.failed = "", false
	if cancelled || !a.remotePanelConnected(tab, panel) {
		return
	}
	if panel.job == nil {
		panel.job = &queuedTransfer{file: tr, origin: panel.live.TransferOrigin()}
	}
	if err != nil {
		panel.status, panel.failed = err.Error(), true
		panel.job.state, panel.job.detail = transferFailed, err.Error()
		panel.job = nil
		a.startNextTransfer(tab, panel)
		return
	}
	// Only prompt for confirmation when replacing an existing destination.
	if exists {
		panel.job.state = transferConfirm
		if tab == a.activeSessionTab() {
			a.stopPaneMonitor(tab)
			a.transfersOpen = false
		}
		tr.overwrite = true
		panel.pending = &tr
		panel.pendingOpen = true
		return
	}
	a.startRemoteTransfer(tab, panel, tr, false)
}

func (a *App) startRemoteTransfer(tab *SessionTab, panel *remoteFilePanel, tr fileTransfer, overwrite bool) {
	if !a.remotePanelConnected(tab, panel) || panel.busy {
		return
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	task := panel.beginTransferTask(func() { cancel(context.Canceled) }, false)
	job := panel.job
	job.state, job.detail, job.file.overwrite = transferActive, "", overwrite
	finished := make(chan struct{})
	job.finished = finished
	job.pause = func() { cancel(sshproxy.ErrTransferPaused) }
	direction := a.tr("下载", "Download")
	if tr.upload {
		direction = a.tr("上传", "Upload")
	}
	fileName := path.Base(tr.remote)
	label := direction + " " + fileName
	panel.transfer = &activeTransfer{
		upload:   tr.upload,
		fileName: fileName,
		total:    job.total,
		copied:   job.copied,
	}
	panel.status, panel.failed = "", false
	go func() {
		defer cancel(nil)
		progress := func(copied, total int64) {
			a.runUI(func() {
				if ctx.Err() == nil && panel.task == task && panel.transfer != nil && a.hasRemotePanel(tab, panel) {
					panel.transfer.copied = copied
					panel.transfer.total = total
					job.copied, job.total = copied, total
				}
			})
		}
		err := panel.live.RunSFTPTransfer(ctx, job.ticket, overwrite, progress)
		close(finished)
		paused := errors.Is(context.Cause(ctx), sshproxy.ErrTransferPaused)
		a.runUI(func() {
			current := a.hasRemotePanel(tab, panel) && panel.task == task
			var uncertain *sshproxy.UnknownPublicationError
			var cleanup *sshproxy.StagingCleanupError
			job.finish(err, paused, task.cancelled)
			if !current {
				if errors.As(err, &uncertain) || errors.As(err, &cleanup) {
					if a.unlocked {
						a.pushToast(direction, err.Error(), "error")
					} else if len(a.sftpNotices) < 16 {
						a.sftpNotices = append(a.sftpNotices, err.Error())
					}
				}
				return
			}
			panel.transfer, panel.job = nil, nil
			if a.finishTransferTask(tab, panel, task, job.state == transferReview || job.state == transferFailed) {
				return
			}
			defer a.startNextTransfer(tab, panel)
			if job.state == transferPaused || job.state == transferCancelled {
				return
			}
			panel.status, panel.failed = "", err != nil
			msg := label + a.tr("完成", " completed")
			kind := "success"
			if err != nil {
				panel.status = tr.remote + " · " + err.Error()
				msg = err.Error()
				kind = "error"
			}
			a.pushToast(label, msg, kind)
			if tr.upload && err == nil {
				panel.refreshQueued = true
			}
		})
	}()
}

func (a *App) openNewFolderModal(panel *remoteFilePanel) {
	if panel == nil || panel.busy || panel.pending != nil || panel.list.Path == "" {
		return
	}
	a.touchActivity()
	panel.contextMenuOpen = false
	panel.newFolderName = ""
	panel.newFolderErr = ""
	panel.newFolderOpen = true
}

func (a *App) submitNewFolder(tab *SessionTab, panel *remoteFilePanel) {
	if !a.remotePanelConnected(tab, panel) || panel.busy || panel.list.Path == "" {
		return
	}
	name := strings.TrimSpace(panel.newFolderName)
	if err := sshproxy.ValidateRemoteEntryName(name); err != nil {
		panel.newFolderErr = err.Error()
		return
	}
	a.touchActivity()
	dir := panel.list.Path
	panel.newFolderOpen = false
	panel.newFolderErr = ""
	ctx, cancel := context.WithCancel(context.Background())
	panel.busy, panel.cancel = true, cancel
	panel.status, panel.failed = "正在创建文件夹…", false
	go func() {
		defer cancel()
		_, err := panel.live.CreateRemoteDir(ctx, dir, name)
		a.runUI(func() {
			if !a.hasRemotePanel(tab, panel) {
				return
			}
			panel.busy, panel.cancel = false, nil
			if err != nil {
				panel.status, panel.failed = err.Error(), true
				a.pushToast("新建文件夹", err.Error(), "error")
				return
			}
			panel.status, panel.failed = "", false
			a.pushToast("新建文件夹", "已创建 "+name, "success")
			if a.remotePanelConnected(tab, panel) && panel.list.Path == dir {
				a.loadRemoteFiles(tab, panel, dir)
			}
		})
	}()
}

func (a *App) openRenameModal(panel *remoteFilePanel, entry fs.FileInfo) {
	if panel == nil || entry == nil || panel.busy || panel.pending != nil || panel.list.Path == "" {
		return
	}
	a.touchActivity()
	panel.contextMenuOpen = false
	panel.renameOldName = entry.Name()
	panel.renameNewName = entry.Name()
	panel.renameErr = ""
	panel.renameOpen = true
}

func (a *App) submitRename(tab *SessionTab, panel *remoteFilePanel) {
	if !a.remotePanelConnected(tab, panel) || panel.busy || panel.list.Path == "" {
		return
	}
	oldName := panel.renameOldName
	newName := strings.TrimSpace(panel.renameNewName)
	if err := sshproxy.ValidateRemoteEntryName(newName); err != nil {
		panel.renameErr = err.Error()
		return
	}
	if newName == oldName {
		panel.renameErr = "新名称与原名称相同"
		return
	}
	a.touchActivity()
	dir := panel.list.Path
	panel.renameOpen = false
	panel.renameErr = ""
	ctx, cancel := context.WithCancel(context.Background())
	panel.busy, panel.cancel = true, cancel
	panel.status, panel.failed = "正在重命名…", false
	go func() {
		defer cancel()
		_, err := panel.live.RenameRemoteEntry(ctx, dir, oldName, newName)
		a.runUI(func() {
			if !a.hasRemotePanel(tab, panel) {
				return
			}
			panel.busy, panel.cancel = false, nil
			if err != nil {
				panel.status, panel.failed = err.Error(), true
				a.pushToast("重命名失败", err.Error(), "error")
				return
			}
			panel.status, panel.failed = "", false
			a.pushToast("重命名成功", oldName+" → "+newName, "success")
			if a.remotePanelConnected(tab, panel) && panel.list.Path == dir {
				a.loadRemoteFiles(tab, panel, dir)
			}
		})
	}()
}

func (a *App) copyRemoteEntryPath(c *ui.Context, panel *remoteFilePanel, entry fs.FileInfo) {
	if panel == nil || entry == nil || panel.list.Path == "" {
		return
	}
	fullPath := path.Join(panel.list.Path, entry.Name())
	c.Services().WriteClipboard(fullPath)
	a.pushToast("已复制路径", fullPath, "info")
}

func startSFTPCleanup(tabs []*SessionTab) []<-chan struct{} {
	var pending []<-chan struct{}
	for _, tab := range tabs {
		if tab.remoteFiles != nil && tab.remoteFiles.cancel != nil {
			tab.remoteFiles.cancel()
		}
		if tab.conn != nil {
			if live := tab.conn.liveSession(); live != nil {
				if done := live.CancelSFTP(); done != nil {
					pending = append(pending, done)
				}
			}
		}
	}
	return pending
}

func waitSFTPCleanup(pending []<-chan struct{}) {
	if len(pending) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), sshproxy.SFTPCleanupBudget)
	defer cancel()
	for _, done := range pending {
		select {
		case <-done:
		case <-ctx.Done():
			return
		}
	}
}

func awaitSFTPCleanup(tabs []*SessionTab) {
	waitSFTPCleanup(startSFTPCleanup(tabs))
}

func (a *App) renderRemoteFiles(c *ui.Context, tab *SessionTab) {
	panel := tab.remoteFiles
	if panel == nil {
		return
	}
	connected := a.remotePanelConnected(tab, panel)
	if connected {
		a.followSFTPDirectory(tab, panel)
	}
	canBrowse := connected && !panel.busy && !panel.blocksWorkspace()
	canQueue := connected && panel.canQueueFile()

	palette := colors(c)
	workspace := a.fileWorkspace
	// Keep focus and input state local even when two sessions show the same path.
	drawer := ui.Column(c.Key(panel)).Fill()
	if workspace {
		drawer.Background(palette.CanvasBg)
	} else {
		drawer.Background(palette.SidebarBg).BorderWidth(0, 0, 0, 1).BorderColor(palette.BorderStrong)
	}
	drawer.Children(func() {
		ui.Row(c).FillWidth().Padding(7, 8).Gap(6).Justify(ui.SpaceBetween).AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(palette.Divider).Children(func() {
			if workspace && connected {
				a.renderSFTPPathBar(c, tab, panel, canBrowse || panel.followTask != nil)
				a.renderSFTPFilterBar(c, panel)
			} else {
				ui.Text(c, "SFTP").FontSize(13).FontWeight(600).TextColor(palette.TextPrimary).SingleLine().Shrink(1)
			}
			ui.Row(c).Gap(3).AlignItems(ui.Center).Children(func() {
				canMutate := canBrowse && panel.list.Path != ""
				if workspace {
					a.renderFilePreviewButton(c, tab, panel, canBrowse)
				}
				upload := a.tr("上传", "Upload")
				batch := a.tr("批量", "Batch")
				// Localized labels and system font metrics vary across platforms.
				// Reserve the full hit area for all seven actions in a narrow drawer.
				compact := !workspace && a.effectiveFileWidth() < 340
				var uploadButton ui.Element
				if compact {
					uploadButton = iconToolButton(c, iconUploadSVG, upload, false, !canQueue)
				} else {
					uploadButton = applyDisabledButton(glowPrimaryButton(c, upload, 4, 10), !canQueue)
				}
				if uploadButton.Clicked() && canQueue {
					a.chooseRemoteTransfer(tab, panel, nil)
				}
				iconToolButton(c.Key("show-transfer-queue"), iconQueueSVG, a.tr("传输队列", "Transfer Queue"), false).OnClick(a.openTransferQueue)
				if !panel.targetFilesAvailable() {
					if iconToolButton(c, iconNewFolderSVG, a.tr("新建文件夹", "New Folder"), false, !canMutate).Clicked() && canMutate {
						a.openNewFolderModal(panel)
					}
				} else {
					iconToolButton(c, iconNewFolderSVG, a.tr("新建或粘贴", "New or Paste"), false, !canMutate).
						PopoverMenuButton(func(menu *ui.Menu) {
							if menu.Item(a.tr("新建文件", "New File")).Chosen() && canMutate {
								a.openFileAction(panel, actionNewFile, panel.list.Path, nil)
							}
							if menu.Item(a.tr("新建文件夹", "New Folder")).Chosen() && canMutate {
								a.openNewFolderModal(panel)
							}
							if panel.clipboard != nil && menu.Item(a.tr("粘贴", "Paste")).Chosen() && canMutate {
								a.pasteRemoteEntry(tab, panel)
							}
						})
				}
				var batchBtn ui.Element
				if compact {
					batchBtn = iconToolButton(c, iconFileBatchSVG, batch, panel.batchMode, !canMutate)
				} else {
					batchBtn = applyDisabledButton(subtleButton(c, batch, 4, 10), !canMutate)
					if panel.batchMode {
						batchBtn.Background(palette.Selection)
					}
				}
				if batchBtn.Clicked() && canMutate {
					panel.closePreview()
					panel.batchMode = !panel.batchMode
					panel.batchSelected = nil
				}
				if workspace {
					iconToolButton(c.Key("file-drawer"), iconRestorePaneSVG, a.tr("返回文件栏", "Return to File Drawer"), true).
						KeepFocus().OnClick(a.toggleFileWorkspace)
				} else {
					iconToolButton(c.Key("file-workspace"), iconExpandPaneSVG, a.tr("文件工作区", "File Workspace"), false).
						KeepFocus().OnClick(a.toggleFileWorkspace)
					iconToolButton(c.Key("file-layout"), iconMoreSVG, a.tr("文件栏布局", "File layout"), a.fileFocus).
						PopoverMenuButton(func(menu *ui.Menu) {
							label := a.tr("文件专注", "Focus Files")
							if a.fileFocus {
								label = a.tr("还原布局", "Restore Layout")
							}
							if menu.Item(label).Disabled(a.workspaceWidth < 2*minTerminalWidth).Chosen() {
								a.toggleFileFocus()
							}
						})
				}
				iconToolButton(c, iconCloseSVG, a.tr("关闭文件抽屉", "Close SFTP drawer"), false).
					OnClick(func() { a.toggleRemoteFiles(tab) })
			})
		})

		if !connected {
			ui.Column(c).Grow(1).FillWidth().Center().Padding(24).Gap(8).Children(func() {
				ui.Text(c, a.tr("SSH 已断开", "SSH Disconnected")).FontSize(13).Bold().TextColor(palette.TextSecondary)
				ui.Text(c, a.tr("请重连会话后重新打开远程文件。", "Reconnect to browse remote files.")).FontSize(12).TextColor(palette.TextMuted).TextAlign(ui.Center)
			})
			return
		}

		if !workspace {
			a.renderSFTPPathBar(c, tab, panel, canBrowse || panel.followTask != nil)
			a.renderSFTPFilterBar(c, panel)
		}
		a.renderSFTPBatchBar(c, tab, panel, canBrowse)

		// Status, errors and truncation only occupy space when relevant.
		if panel.status != "" && panel.transfer == nil && (panel.list.Path != "" || !panel.failed) {
			bg := palette.Accent.Alpha(0.10)
			fg := palette.TextSecondary
			if panel.failed {
				bg = palette.DangerBg
				fg = palette.Danger
			}
			ui.Row(c).FillWidth().Padding(6, 12).Gap(8).AlignItems(ui.Center).Background(bg).
				BorderWidth(0, 0, 1, 0).BorderColor(palette.Divider).Children(func() {
				ui.Text(c, panel.status).FontSize(11.5).TextColor(fg).Grow(1).Basis(0).MinWidth(0).
					SingleLine().Tooltip(panel.status)
				if panel.retryTarget != "" && subtleButton(c, a.tr("重试", "Retry"), 2, 8).Clicked() {
					a.openRemotePathFromTerminal(tab.id, panel.retryTarget)
				}
				if panel.locateName != "" && subtleButton(c, a.tr("显示文件", "Reveal"), 2, 8).Clicked() {
					if strings.HasPrefix(panel.locateName, ".") {
						panel.showHidden = true
					}
					panel.filterQuery = ""
					a.locateRemoteEntry(panel, panel.locateName)
					panel.requestListFocus()
				}
				if panel.cancel != nil && subtleButton(c, a.tr("取消", "Cancel"), 2, 8).Clicked() {
					panel.cancel()
					panel.status = a.tr("正在取消…", "Canceling...")
				}
			})
		}
		if panel.list.Truncated {
			ui.Box(c).FillWidth().Padding(5, 12).Background(palette.WarnBg).
				BorderWidth(0, 0, 1, 0).BorderColor(palette.Divider).Children(func() {
				ui.Text(c, a.tr("目录过大，仅显示服务器返回的前 2000 项。", "Directory truncated to first 2,000 entries.")).FontSize(11).TextColor(palette.Warn)
			})
		}

		browser := ui.Column
		if workspace {
			browser = ui.Row
		}
		listArea := browser(c.Key("sftp-drop-zone")).Grow(1).FillWidth().MinHeight(0)
		dragOver := canQueue && !panel.twinVisible() && a.acceptSFTPDrop(listArea, tab, panel)
		listArea.Children(func() {
			a.renderSFTPBrowser(c, listArea, tab, panel, canBrowse)
			if dragOver {
				ui.Box(c).Absolute().Top(0).Left(0).Fill().Padding(14).Background(palette.CanvasBg.Alpha(0.94)).Children(func() {
					ui.Column(c).Fill().Center().Gap(8).Radius(10).
						Background(palette.Accent.Alpha(0.08)).
						Border(1.5, palette.AccentLight).Children(func() {
						ui.Icon(c, iconUploadSVG).Size(26, 26).TextColor(palette.AccentText)
						ui.Text(c, a.tr("松开以上传到当前目录", "Drop to upload here")).FontSize(13).Bold().TextColor(palette.TextPrimary)
						ui.Text(c, panel.list.Path).FontSize(11.5).TextColor(palette.AccentText).SingleLine()
					})
				})
			}
		})

		// Reserve space only for active progress or a filtered listing.
		if panel.transfer != nil {
			a.renderSFTPTransferDock(c, panel)
		} else if slices.ContainsFunc(tab.transfers, func(job *queuedTransfer) bool { return job.state == transferPaused }) {
			subtleButton(c, a.tr("查看已暂停的传输", "View Paused Transfers"), 6, 10).OnClick(a.openTransferQueue)
		} else if panel.list.Path != "" && len(panel.visibleEntries()) < len(panel.list.Entries) {
			a.renderSFTPFooterBar(c, panel)
		}
	})

	// DialogBase renders these outside the clipped file region.
	a.renderSFTPOverwriteModal(c, tab, panel)
	a.renderSFTPNewFolderModal(c, tab, panel)
	a.renderSFTPRenameModal(c, tab, panel)
	a.renderRemoteMutation(c, tab, panel)
	a.renderSFTPBatchDialog(c, tab, panel)
	a.renderRemoteTextEditor(c, tab, panel)
	a.renderDrawerCloseDialog(c, tab, panel)
}

func (a *App) acceptSFTPDrop(area ui.Element, tab *SessionTab, panel *remoteFilePanel) bool {
	options := transfer.DropOptions{Formats: []transfer.Format{transfer.FileList, transfer.URIList}}
	_, over := ui.DataDragOver(area, options)
	if dropped, ok := ui.DropData(area, options); ok {
		a.handleDroppedUpload(tab, panel, dropped.Data)
	}
	return over
}

func (a *App) renderSFTPPathBar(c *ui.Context, tab *SessionTab, panel *remoteFilePanel, canBrowse bool) {
	palette := colors(c)
	bar := ui.Row(c).Gap(4).AlignItems(ui.Center)
	if a.fileWorkspace {
		bar.Grow(1).Basis(0).MinWidth(0)
	} else {
		bar.FillWidth().Padding(6, 10).Background(palette.TopBarBg).BorderWidth(0, 0, 1, 0).BorderColor(palette.Divider)
	}
	bar.Children(func() {
		canParent := canBrowse && panel.list.Path != "" && panel.list.Path != "/"
		if iconToolButton(c, iconParentDirSVG, a.tr("上一级", "Parent"), false, !canParent).Clicked() && canParent {
			a.loadRemoteFiles(tab, panel, path.Dir(panel.list.Path))
		}
		canHome := canBrowse && panel.homeDir != ""
		if iconToolButton(c, iconHomeSVG, a.tr("回到初始目录 (~)", "Home (~)"), panel.list.Path == panel.homeDir && canHome, !canHome).Clicked() && canHome {
			a.loadRemoteFiles(tab, panel, panel.homeDir)
		}
		if iconToolButton(c, iconRefreshSVG, a.tr("刷新目录", "Refresh"), false, !canBrowse).Clicked() && canBrowse {
			a.loadRemoteFiles(tab, panel, panel.list.Path)
		}

		if panel.editingPath {
			inp := ui.TextInput(c.Key("sftp-path-input"), &panel.pathDraft).
				Placeholder(a.tr("输入绝对路径后回车…", "Enter absolute path...")).Height(26).Grow(1).AutoFocus()
			if inp.Submitted() {
				target := strings.TrimSpace(panel.pathDraft)
				panel.editingPath = false
				if target != "" {
					a.loadRemoteFiles(tab, panel, target)
				}
			}
			cancel := subtleButton(c, a.tr("取消", "Cancel"), 3, 7)
			if inp.Shortcut(0, ui.KeyEscape) || cancel.Clicked() {
				panel.editingPath = false
				panel.requestListFocus()
			}
			return
		}

		// Clickable POSIX Breadcrumbs (prioritize keeping the current directory visible)
		segs := posixPathSegments(panel.list.Path)
		ui.Row(c.Key("sftp-breadcrumbs")).Grow(1).Basis(0).MinWidth(0).Height(26).Gap(2).AlignItems(ui.Center).Tooltip(panel.list.Path).Children(func() {
			if len(segs) == 0 {
				ui.Text(c, "—").FontSize(12).TextColor(palette.TextDim)
				return
			}
			startIdx := 0
			if len(segs) > 3 {
				// Reserve room for the current directory even on deep paths.
				rootSeg := segs[0]
				if breadcrumbButton(c, rootSeg.label, false, 0).Clicked() && canBrowse {
					a.loadRemoteFiles(tab, panel, rootSeg.fullPath)
				}
				ui.Text(c, "› …").FontSize(11).TextColor(palette.TextDim).SingleLine()
				startIdx = len(segs) - 2
				if !a.fileWorkspace && a.effectiveFileWidth() < 420 && len(segs[startIdx].label) > 10 {
					startIdx++
				}
			}
			for i := startIdx; i < len(segs); i++ {
				seg := segs[i]
				if i > 0 {
					ui.Text(c, "›").FontSize(11).TextColor(palette.TextDim).SingleLine()
				}
				isLast := i == len(segs)-1
				var maxW float32
				if !isLast && seg.label != "/" {
					maxW = 72
				}
				if breadcrumbButton(c, seg.label, isLast, maxW).Clicked() && canBrowse && !isLast {
					a.loadRemoteFiles(tab, panel, seg.fullPath)
				}
			}
			// Clicking blank space in the path bar enters direct edit mode.
			if canBrowse && panel.list.Path != "" {
				spacer := ui.ButtonBase(c).Label(a.tr("编辑路径", "Edit Path")).Grow(1).FillHeight().Cursor(ui.CursorText)
				if spacer.Clicked() {
					panel.pathDraft = panel.list.Path
					panel.editingPath = true
				}
			}
		})

		canEdit := canBrowse && panel.list.Path != ""
		if iconToolButton(c, iconEditPathSVG, a.tr("输入路径直达", "Go to Path"), false, !canEdit).Clicked() && canEdit {
			panel.pathDraft = panel.list.Path
			panel.editingPath = true
		}
		followDisabled := panel.live.IsPTYJump()
		followLabel := a.tr("跟随终端目录", "Follow Terminal Directory")
		followTip := followLabel
		if followDisabled {
			followTip = a.tr("交互式 PTY 跳板的 SFTP 通道连接跳板端点，无法跟随目标终端", "SFTP on this route accesses the bastion, so directory following is unavailable.")
		}
		if iconToolButtonWithTip(c.Key("sftp-follow"), iconFollowSVG, followLabel, followTip, panel.follow, followDisabled).Clicked() && !followDisabled {
			a.touchActivity()
			panel.follow = !panel.follow
			if panel.follow {
				if panel.twin.linked() {
					panel.twin.unlink()
				}
				panel.followSeen = 0
				a.followSFTPDirectory(tab, panel)
			} else if panel.followTask == nil || panel.followTask.manualTarget == nil {
				a.cancelSFTPFollow(panel)
			}
		}
	})
}

func breadcrumbButton(c *ui.Context, label string, current bool, maxWidth float32) ui.Element {
	palette := colors(c)
	btn := ui.ButtonBase(c).Padding(3, 5).Radius(5).Cursor(ui.CursorPointer)
	if current {
		btn.Shrink(1)
	}
	fg := palette.TextMuted
	if current {
		fg = palette.TextPrimary
	} else if btn.Hovered() {
		btn.Background(palette.SurfaceBtnHover)
		fg = palette.TextPrimary
	}
	btn.Children(func() {
		txt := ui.Text(c, label).FontSize(11.5).TextColor(fg).SingleLine()
		if maxWidth > 0 {
			txt.MaxWidth(maxWidth)
		}
		if current {
			txt.FontWeight(600)
		}
	})
	return btn
}

func (a *App) renderSFTPFilterBar(c *ui.Context, panel *remoteFilePanel) {
	palette := colors(c)
	bar := ui.Row(c).Gap(6).AlignItems(ui.Center)
	if a.fileWorkspace {
		bar.Width(222)
	} else {
		bar.FillWidth().Padding(6, 10).BorderWidth(0, 0, 1, 0).BorderColor(palette.Divider)
	}
	bar.Children(func() {
		sf := ui.SearchField(c.Key("sftp-filter"), &panel.filterQuery).Label(a.tr("过滤当前目录", "Filter directory")).
			Placeholder(a.tr("过滤当前目录…", "Filter directory…")).Height(28).Grow(1).Shrink(1).
			Background(palette.InputBg).Border(1, palette.Border).Radius(6)
		panel.filterFocused = sf.Focused()
		if sf.Shortcut(0, ui.KeyEscape) {
			panel.requestListFocus()
		}
		if sf.Changed() {
			a.touchActivity()
			panel.closePreview()
		}

		// Hidden files toggle
		dotBtn := ui.ButtonBase(c).Label(a.tr("显示隐藏文件", "Show Hidden Files")).Tooltip(a.tr("显示/隐藏以 . 开头的文件", "Toggle hidden files")).
			Height(28).Padding(0, 8).Center().Radius(6).Cursor(ui.CursorPointer)
		dotFg := palette.TextMuted
		if panel.showHidden {
			dotBtn.Background(palette.Selection)
			dotFg = palette.AccentText
		} else {
			dotBtn.Background(palette.SurfaceBtn).Border(1, palette.Border)
			if dotBtn.Hovered() {
				dotBtn.Background(palette.SurfaceBtnHover)
				dotFg = palette.TextPrimary
			}
		}
		dotBtn.OnClick(func() {
			a.touchActivity()
			panel.closePreview()
			panel.showHidden = !panel.showHidden
		}).Children(func() {
			ui.Text(c, ".*").FontSize(11).Bold().TextColor(dotFg).SingleLine()
		})

		if a.fileWorkspace {
			// The workspace uses sortable column headers instead.
			return
		}
		// Sort field & direction toggle
		sortLabel := a.tr("名称", "Name")
		switch panel.sortBy {
		case sftpSortSize:
			sortLabel = a.tr("大小", "Size")
		case sftpSortModTime:
			sortLabel = a.tr("时间", "Modified")
		}
		dirArrow := "↑"
		if panel.sortDesc {
			dirArrow = "↓"
		}
		sortBtn := ui.ButtonBase(c).Label(a.tr("切换排序字段", "Sort By")).Tooltip(a.tr("按名称、大小或时间排序", "Sort by name, size or modification time")).
			Height(28).Padding(0, 8).Center().Radius(6).Background(palette.SurfaceBtn).Border(1, palette.Border).Cursor(ui.CursorPointer)
		sortFg := palette.TextSecondary
		if sortBtn.Hovered() {
			sortBtn.Background(palette.SurfaceBtnHover)
			sortFg = palette.TextPrimary
		}
		sortBtn.OnClick(func() {
			a.touchActivity()
			panel.sortBy = (panel.sortBy + 1) % 3
		}).Children(func() {
			ui.Text(c, sortLabel).FontSize(11).TextColor(sortFg).SingleLine()
		})

		orderBtn := ui.ButtonBase(c).Label(a.tr("切换排序方向", "Sort Order")).Tooltip(a.tr("切换升序/降序", "Reverse sort order")).
			Size(28, 28).Center().Radius(6).Background(palette.SurfaceBtn).Border(1, palette.Border).Cursor(ui.CursorPointer)
		orderFg := palette.TextSecondary
		if orderBtn.Hovered() {
			orderBtn.Background(palette.SurfaceBtnHover)
			orderFg = palette.TextPrimary
		}
		orderBtn.OnClick(func() {
			a.touchActivity()
			panel.sortDesc = !panel.sortDesc
		}).Children(func() {
			ui.Text(c, dirArrow).FontSize(11).TextColor(orderFg).SingleLine()
		})
	})
}

func (a *App) renderSFTPBrowser(c *ui.Context, area ui.Element, tab *SessionTab, panel *remoteFilePanel, canBrowse bool) {
	// Focus a stable owner while the path lookup replaces the list widget.
	// A later pointer action can transfer focus away before the reply arrives.
	requested := panel.focusList && !a.hasOtherBlockingModal(tab)
	if requested {
		a.terminalFocus = nil
		area.Focus()
		panel.focusList = false
	}
	if canBrowse && !panel.contextMenuOpen && !a.hasOtherBlockingModal(tab) && area.Focused() {
		a.remoteFileShortcuts(area, tab, panel)
	}
	if !panel.contextMenuOpen && !a.hasOtherBlockingModal(tab) && area.Shortcut(0, ui.KeyEscape) {
		if panel.twinVisible() && panel.twin.left.editingPath {
			panel.twin.left.editingPath = false
			return
		}
		if panel.preview != nil {
			panel.closePreview()
			panel.requestListFocus()
			return
		}
		panel.releaseKeyboardFocus()
		a.terminalFocus = tab.term
		if !panel.busy {
			a.toggleRemoteFiles(tab)
		}
		return
	}
	if a.fileWorkspace {
		a.renderFileWorkspaceList(c, tab, panel, canBrowse, area.Focused())
	} else if panel.preview == nil || !a.compactFilePreview() {
		dir := ui.Box(c.Key("file-list-region")).FillWidth().Grow(1).Basis(0)
		dir.Children(func() {
			a.renderSFTPListBody(c, tab, panel, canBrowse, area.Focused())
		})
	}
	if panel.preview != nil {
		a.renderFilePreview(c, tab, panel, area.Focused())
	}
	// A new list's parents are linked at layout commit. Keep the explicit
	// request through any earlier build passes that would autofocus the PTY.
	panel.listFocused = requested || area.FocusWithin() || panel.listState.Focused(c)
}

func (a *App) moveFileSelection(list ui.Element, panel *remoteFilePanel, visible []fs.FileInfo) {
	delta := 1
	if list.Shortcut(0, ui.KeyUp) {
		delta = -1
	} else if !list.Shortcut(0, ui.KeyDown) {
		return
	}
	if len(visible) == 0 {
		return
	}
	current := slices.IndexFunc(visible, func(entry fs.FileInfo) bool { return entry.Name() == panel.selectedName })
	if current < 0 && delta < 0 {
		current = len(visible)
	}
	next := min(max(0, current+delta), len(visible)-1)
	panel.selectEntry(visible[next].Name())
	panel.listState.ScrollIntoView(next)
	a.touchActivity()
}

func (a *App) renderSFTPListBody(c *ui.Context, tab *SessionTab, panel *remoteFilePanel, canBrowse, focus bool) {
	palette := colors(c)
	if panel.list.Path == "" {
		if panel.failed && !panel.busy {
			ui.Column(c).Fill().Center().Padding(24).Gap(10).Children(func() {
				msg := panel.status
				if msg == "" {
					msg = a.tr("读取远程目录失败", "Failed to load directory")
				}
				ui.Text(c, msg).FontSize(12).TextColor(palette.Danger).TextAlign(ui.Center)
				if subtleButton(c, a.tr("重试", "Retry"), 5, 12).Clicked() {
					if panel.retryTarget != "" {
						a.openRemotePathFromTerminal(tab.id, panel.retryTarget)
					} else {
						a.loadRemoteFiles(tab, panel, "")
					}
				}
			})
			return
		}
		ui.Column(c).Fill().Center().Padding(24).Children(func() {
			ui.Text(c, a.tr("正在加载远程目录…", "Loading directory…")).FontSize(12).TextColor(palette.TextMuted)
		})
		return
	}
	visible := panel.visibleEntries()
	if len(visible) == 0 {
		msg := a.tr("空目录", "Empty directory")
		if len(panel.list.Entries) > 0 {
			msg = a.tr("没有匹配的条目", "No matching items")
		}
		ui.Column(c).Fill().Center().Padding(24).Gap(6).Children(func() {
			ui.Text(c, msg).FontSize(12.5).TextColor(palette.TextMuted)
			if canBrowse && panel.targetFilesAvailable() && panel.clipboard != nil && subtleButton(c, a.tr("粘贴", "Paste"), 4, 8).Clicked() {
				a.pasteRemoteEntry(tab, panel)
			}
			if panel.filterQuery == "" && !panel.showHidden && len(panel.list.Entries) > 0 {
				if subtleButton(c, a.tr("显示隐藏文件", "Show Hidden Files"), 4, 8).Clicked() {
					panel.showHidden = true
				}
			}
		})
		return
	}

	listEl := ui.List(c.Key("sftp-list-"+panel.list.Path), &panel.listState, len(visible)).Fill().Focusable().Label(a.tr("文件列表", "File list"))
	if panel.revealSelected {
		// The list state belongs to the UI build, not the async directory reply.
		panel.revealSelected = false
		for i, entry := range visible {
			if entry.Name() == panel.selectedName {
				panel.listState.ScrollIntoView(i)
				break
			}
		}
	}
	if focus && panel.navigation == nil && panel.followTask == nil {
		listEl.Focus(ui.FocusOptions{PreventScroll: true})
	}
	if canBrowse && !panel.contextMenuOpen && !panel.blocksWorkspace() && listEl.Focused() {
		a.remoteFileShortcuts(listEl, tab, panel)
		a.moveFileSelection(listEl, panel, visible)
		preview := !panel.batchMode && listEl.Shortcut(0, ui.KeySpace)
		if (preview || listEl.Shortcut(0, ui.KeyEnter)) && panel.selectedName != "" {
			for _, e := range visible {
				if e.Name() == panel.selectedName {
					if preview {
						a.toggleFilePreview(tab, panel, e)
					} else if e.IsDir() {
						a.loadRemoteFiles(tab, panel, path.Join(panel.list.Path, e.Name()))
					} else if sshproxy.IsRegularTransferFile(e) {
						a.openRemoteTextEditor(tab, panel, e)
					}
					break
				}
			}
		}
		if listEl.Shortcut(0, ui.KeyBackspace) && panel.list.Path != "" && panel.list.Path != "/" {
			a.loadRemoteFiles(tab, panel, path.Dir(panel.list.Path))
		}
	}
	listEl.Rows(func(row ui.ListRow) {
		entry := visible[row.Index]
		name := entry.Name()
		isDir := entry.IsDir()
		isRegular := sshproxy.IsRegularTransferFile(entry)
		isSymlink := entry.Mode()&fs.ModeSymlink != 0
		isSelected := panel.selectedName == name

		rowBox := ui.Row(row.Context.Key(name)).FillWidth().Height(34).Padding(0, 10).Gap(8).
			AlignItems(ui.Center).Tooltip(formatEntryTooltip(entry)).Cursor(ui.CursorPointer)
		draggable := canBrowse && a.fileWorkspace && panel.twinVisible() && (isDir || isRegular)
		if draggable {
			rowBox.Drag(panel.twinDrag(name, false))
		}
		if isSelected {
			rowBox.Background(palette.Selection).
				BorderWidth(0, 0, 0, 2).BorderColor(palette.AccentLight)
		} else if row.Hovered() {
			rowBox.Background(palette.CardBgHover)
		} else if a.fileWorkspace && row.Index%2 == 1 {
			rowBox.Background(palette.TopBarBg)
		}
		if rowBox.RowClicked() || draggable && rowBox.Clicked() {
			a.touchActivity()
			panel.selectEntry(name)
			listEl.Focus()
			panel.listFocused = true
		}
		if (rowBox.RowDoubleClicked() || draggable && rowBox.DoubleClicked()) && canBrowse {
			if isDir {
				a.loadRemoteFiles(tab, panel, path.Join(panel.list.Path, name))
			} else if isRegular {
				a.openRemoteTextEditor(tab, panel, entry)
			}
		}

		// Right-click context menu for this entry
		menuOpen := panel.contextMenuOpen && panel.contextMenuEntry != nil && panel.contextMenuEntry.Name() == name
		cm := ui.ContextMenuBase(row.Context, rowBox, &menuOpen)
		if menuOpen && (!panel.contextMenuOpen || panel.contextMenuEntry == nil || panel.contextMenuEntry.Name() != name) {
			panel.contextMenuOpen = true
			panel.contextMenuEntry = entry
			panel.selectEntry(name)
		} else if !menuOpen && panel.contextMenuOpen && panel.contextMenuEntry != nil && panel.contextMenuEntry.Name() == name {
			panel.contextMenuOpen = false
		}
		cm.Popup(func(menuPanel ui.Element) {
			menuPanel.MinWidth(168).Padding(5).Gap(2).Radius(8).
				Background(palette.ModalBg).Border(1, palette.BorderStrong).
				Shadow(0, 12, 32, 0, ui.RGBA(0, 0, 0, 0.55))
			if canBrowse && isDir {
				if contextMenuItem(row.Context, cm, a.tr("打开目录", "Open Directory")).Clicked() {
					panel.contextMenuOpen = false
					a.loadRemoteFiles(tab, panel, path.Join(panel.list.Path, name))
				}
			}
			if canBrowse && isRegular {
				if !panel.batchMode && !panel.live.IsPTYJump() {
					label := a.tr("预览", "Preview")
					if panel.preview != nil {
						label = a.tr("关闭预览", "Close Preview")
					}
					if contextMenuItem(row.Context, cm, label).Clicked() {
						panel.contextMenuOpen = false
						a.toggleFilePreview(tab, panel, entry)
					}
				}
				if contextMenuItem(row.Context, cm, a.tr("编辑文本", "Edit Text")).Clicked() {
					panel.contextMenuOpen = false
					a.openRemoteTextEditor(tab, panel, entry)
				}
			}
			if isRegular && panel.canQueueFile() {
				if contextMenuItem(row.Context, cm, a.tr("下载文件", "Download File")).Clicked() {
					panel.contextMenuOpen = false
					a.chooseRemoteTransfer(tab, panel, entry)
				}
			}
			if canBrowse && (isRegular || isDir) {
				a.remoteFileContextActions(row.Context, cm, tab, panel, entry)
				if contextMenuItem(row.Context, cm, a.tr("修改权限", "Permissions")).Clicked() {
					a.openRemoteMutation(panel, entry, true)
				}
				label := a.tr("删除文件", "Delete File")
				if isDir {
					label = a.tr("删除文件夹…", "Delete Folder…")
				}
				if panel.permitsFileAction(actionDelete, entry) && contextMenuItem(row.Context, cm, label).Clicked() {
					a.openRemoteMutation(panel, entry, false)
				}
			}
			if canBrowse {
				if contextMenuItem(row.Context, cm, a.tr("重命名", "Rename")).Clicked() {
					panel.contextMenuOpen = false
					a.openRenameModal(panel, entry)
				}
			}
			if contextMenuItem(row.Context, cm, a.tr("复制完整路径", "Copy Full Path")).Clicked() {
				panel.contextMenuOpen = false
				a.copyRemoteEntryPath(row.Context, panel, entry)
			}
			ui.Divider(row.Context).Background(palette.Divider)
			if canBrowse {
				if panel.targetFilesAvailable() && contextMenuItem(row.Context, cm, a.tr("新建文件", "New File")).Clicked() {
					a.openFileAction(panel, actionNewFile, panel.list.Path, nil)
				}
				if contextMenuItem(row.Context, cm, a.tr("新建文件夹", "New Folder")).Clicked() {
					panel.contextMenuOpen = false
					a.openNewFolderModal(panel)
				}
				if contextMenuItem(row.Context, cm, a.tr("刷新目录", "Refresh")).Clicked() {
					panel.contextMenuOpen = false
					a.loadRemoteFiles(tab, panel, panel.list.Path)
				}
			}
		})

		rowBox.Children(func() {
			if panel.batchMode && (isDir || isRegular) {
				selected := panel.batchSelected[name]
				if ui.Checkbox(row.Context.Key("sftp-batch-select"), &selected, "").Label("选择 " + name).Disabled(!canBrowse).Changed() {
					if selected {
						if panel.batchSelected == nil {
							panel.batchSelected = make(map[string]bool)
						}
						panel.batchSelected[name] = true
					} else {
						delete(panel.batchSelected, name)
					}
				}
			}
			icon := iconFileSVG
			iconColor := palette.TextSecondary
			switch {
			case isDir:
				icon = iconFolderSVG
				iconColor = palette.AccentText
			case isSymlink:
				icon = iconSymlinkSVG
				iconColor = palette.Warn
			case !isRegular:
				icon = iconSpecialFileSVG
				iconColor = palette.TextDim
			}
			ui.Icon(row.Context, icon).Size(15, 15).TextColor(iconColor)

			nameColor := palette.TextPrimary
			if !isDir && !isRegular {
				nameColor = palette.TextMuted
			}
			ui.Text(row.Context, name).FontSize(12.5).TextColor(nameColor).SingleLine().Grow(1).Shrink(1)

			showActions := row.Hovered() || isSelected
			if a.fileWorkspace && !panel.twinVisible() {
				renderFileMetadata(row.Context, entry)
				if !showActions {
					ui.Box(row.Context).Width(fileActionsColumn)
					return
				}
			}
			if showActions {
				actions := ui.Row(row.Context).Gap(3).AlignItems(ui.Center)
				if a.fileWorkspace && !panel.twinVisible() {
					actions.Width(fileActionsColumn).Justify(ui.End)
				}
				actions.Children(func() {
					if isRegular && panel.canQueueFile() {
						if iconToolButton(row.Context, iconDownloadSVG, a.tr("下载 ", "Download ")+name, false).Clicked() {
							a.chooseRemoteTransfer(tab, panel, entry)
						}
					}
					if canBrowse {
						if iconToolButton(row.Context, iconRenameSVG, a.tr("重命名 ", "Rename ")+name, false).Clicked() {
							a.openRenameModal(panel, entry)
						}
					}
					if iconToolButton(row.Context, iconCopySVG, a.tr("复制路径 ", "Copy Path ")+name, false).Clicked() {
						a.copyRemoteEntryPath(row.Context, panel, entry)
					}
				})
			} else {
				switch {
				case isDir:
					ui.Text(row.Context, "›").FontSize(13).TextColor(palette.TextDim).SingleLine()
				case isRegular:
					ui.Text(row.Context, formatByteSize(entry.Size())).FontSize(11).TextColor(palette.TextMuted).SingleLine()
				case isSymlink:
					ui.Text(row.Context, a.tr("链接", "Link")).FontSize(10.5).TextColor(palette.Warn).SingleLine()
				default:
					ui.Text(row.Context, a.tr("特殊", "Special")).FontSize(10.5).TextColor(palette.TextDim).SingleLine()
				}
			}
		})
	})
}

func contextMenuItem(c *ui.Context, cm ui.MenuParts, label string) ui.Element {
	palette := colors(c)
	item := cm.Item().FillWidth().Padding(6, 10).Radius(6).Cursor(ui.CursorPointer)
	fg := palette.TextSecondary
	if item.Hovered() {
		item.Background(palette.SurfaceBtnHover)
		fg = palette.TextPrimary
	}
	item.Children(func() {
		ui.Text(c, label).FontSize(12).TextColor(fg).SingleLine()
	})
	return item
}

func (a *App) renderSFTPFooterBar(c *ui.Context, panel *remoteFilePanel) {
	palette := colors(c)
	visible := panel.visibleEntries()
	total := len(panel.list.Entries)
	summary := a.trf("共 %d 项 · 已隐藏 %d 项", "%d shown · %d hidden", len(visible), total-len(visible))
	if strings.TrimSpace(panel.filterQuery) != "" {
		summary = a.trf("匹配 %d / %d 项", "%d of %d items", len(visible), total)
	}
	ui.Row(c.Key("sftp-footer-bar")).FillWidth().Height(28).Padding(0, 12).
		AlignItems(ui.Center).
		Background(palette.TopBarBg).BorderWidth(1, 0, 0, 0).BorderColor(palette.Divider).Children(func() {
		ui.Text(c, summary).FontSize(11).TextColor(palette.TextMuted).SingleLine()
	})
}

func (a *App) renderSFTPTransferDock(c *ui.Context, panel *remoteFilePanel) {
	tr := panel.transfer
	if tr == nil {
		return
	}
	palette := colors(c)
	icon := iconDownloadSVG
	dirText := a.tr("下载", "Download")
	if tr.upload {
		icon = iconUploadSVG
		dirText = a.tr("上传", "Upload")
	}
	ratio := -1.0
	pctText := "…"
	sizeText := formatByteSize(tr.copied)
	if tr.total > 0 {
		ratio = float64(tr.copied) / float64(tr.total)
		if ratio > 1 {
			ratio = 1
		}
		pctText = fmt.Sprintf("%d%%", int(ratio*100))
		sizeText = fmt.Sprintf("%s / %s", formatByteSize(tr.copied), formatByteSize(tr.total))
	} else if tr.total == 0 {
		ratio = 1
		pctText = "100%"
		sizeText = "0 B / 0 B"
	}

	ui.Column(c.Key("sftp-transfer-dock")).FillWidth().Padding(9, 12).Gap(6).
		Background(palette.TopBarBg).BorderWidth(1, 0, 0, 0).BorderColor(palette.BorderStrong).Children(func() {
		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, icon).Size(14, 14).TextColor(palette.AccentText)
			title := dirText + " " + tr.fileName
			if tr.cancelling {
				title = a.trf("正在取消 %s…", "Cancelling %s…", tr.fileName)
			}
			ui.Text(c, title).FontSize(12).FontWeight(600).TextColor(palette.TextPrimary).SingleLine().Grow(1).Shrink(1)
			ui.Text(c, pctText).FontSize(11.5).Bold().TextColor(palette.AccentText).SingleLine()
			if panel.job != nil && panel.job.state == transferActive && !tr.cancelling {
				if subtleButton(c, a.tr("暂停", "Pause"), 2, 7).Clicked() {
					panel.job.requestPause()
				}
			}
			if panel.cancel != nil && !tr.cancelling {
				if subtleButton(c, a.tr("取消", "Cancel"), 2, 7).Clicked() {
					tr.cancelling = true
					panel.cancel()
				}
			}
		})
		ui.Progress(c, ratio).FillWidth().Height(5).TextColor(palette.AccentLight).Background(palette.Border)
		ui.Text(c, sizeText).FontSize(11).TextColor(palette.TextMuted).SingleLine()
	})
}

func (a *App) renderSFTPOverwriteModal(c *ui.Context, tab *SessionTab, panel *remoteFilePanel) {
	if panel.pending == nil || !panel.pendingOpen {
		return
	}
	palette := colors(c)
	tr := panel.pending
	target := tr.local
	title := "覆盖本地文件？"
	if tr.upload {
		target = a.sftpHostLabel(tab, panel) + ":" + tr.remote
		title = "覆盖远程文件？"
	} else if panel.live != nil && panel.live.IsPTYJump() {
		target = a.sftpHostLabel(tab, panel) + ":" + tr.remote + " → " + target
	}
	ui.DialogBase(c.Key("sftp-overwrite-modal"), &panel.pendingOpen, func(backdrop, modal ui.Element) {
		styleModalPanel(c, backdrop, modal, 460)
		modalHeader(c, title, func() {
			panel.pending = nil
			panel.pendingOpen = false
		})
		ui.Box(c).FillWidth().Padding(8, 10).Radius(6).Background(palette.InputBg).Border(1, palette.Border).Children(func() {
			ui.Text(c, target).FontSize(12).TextColor(palette.AccentText)
		})
		ui.Text(c, "目标文件已存在。替换会使用新文件的私有权限（0600），原所有者及访问权限可能改变。目标路径在传输期间也可能被其他程序修改。").
			FontSize(12).LineHeight(1.55).TextColor(palette.TextSecondary)
		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Margin(6, 0, 0, 0).Children(func() {
			if subtleButton(c, "取消", 6, 14).Clicked() {
				panel.pending = nil
				panel.pendingOpen = false
			}
			if dangerActionButton(c, "确认覆盖", 6, 14).Clicked() {
				chosen := *tr
				panel.pending = nil
				panel.pendingOpen = false
				a.startRemoteTransfer(tab, panel, chosen, true)
			}
		})
	})
	if !panel.pendingOpen && panel.pending != nil {
		panel.pending = nil
	}
	if !panel.pendingOpen && panel.job != nil && panel.job.state == transferConfirm {
		panel.job.state = transferCancelled
		panel.job = nil
		a.startNextTransfer(tab, panel)
	}
}

func (a *App) renderSFTPNewFolderModal(c *ui.Context, tab *SessionTab, panel *remoteFilePanel) {
	if !panel.newFolderOpen {
		return
	}
	ui.DialogBase(c.Key("sftp-newfolder-modal"), &panel.newFolderOpen, func(backdrop, modal ui.Element) {
		styleModalPanel(c, backdrop, modal, 420)
		modalHeader(c, "新建远程文件夹", func() {
			panel.newFolderOpen = false
			panel.newFolderErr = ""
		})
		dir := panel.list.Path
		if panel.live != nil && panel.live.IsPTYJump() {
			dir = a.sftpHostLabel(tab, panel) + ":" + dir
		}
		ui.Text(c, a.tr("目标目录：", "Folder: ")+dir).FontSize(11.5).TextColor(colors(c).TextMuted).SingleLine().Tooltip(dir)
		inp := ui.TextInput(c.Key("sftp-newfolder-input"), &panel.newFolderName).
			Placeholder("输入文件夹名称（不含 /）").FillWidth().AutoFocus()
		if inp.Changed() {
			panel.newFolderErr = ""
		}
		if inp.Submitted() {
			a.submitNewFolder(tab, panel)
		}
		errorBanner(c, panel.newFolderErr)
		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Margin(4, 0, 0, 0).Children(func() {
			if subtleButton(c, "取消", 6, 14).Clicked() {
				panel.newFolderOpen = false
				panel.newFolderErr = ""
			}
			if glowPrimaryButton(c, "创建", 6, 14).Clicked() {
				a.submitNewFolder(tab, panel)
			}
		})
	})
}

func (a *App) renderSFTPRenameModal(c *ui.Context, tab *SessionTab, panel *remoteFilePanel) {
	if !panel.renameOpen {
		return
	}
	ui.DialogBase(c.Key("sftp-rename-modal"), &panel.renameOpen, func(backdrop, modal ui.Element) {
		styleModalPanel(c, backdrop, modal, 420)
		modalHeader(c, "重命名远程条目", func() {
			panel.renameOpen = false
			panel.renameErr = ""
		})
		original := panel.renameOldName
		if panel.live != nil && panel.live.IsPTYJump() {
			original = a.sftpHostLabel(tab, panel) + ":" + path.Join(panel.list.Path, original)
		}
		ui.Text(c, a.tr("原名称：", "Original: ")+original).FontSize(11.5).TextColor(colors(c).TextMuted).SingleLine().Tooltip(original)
		inp := ui.TextInput(c.Key("sftp-rename-input"), &panel.renameNewName).
			Placeholder("输入新名称（不含 /）").FillWidth().AutoFocus()
		if inp.Changed() {
			panel.renameErr = ""
		}
		if inp.Submitted() {
			a.submitRename(tab, panel)
		}
		errorBanner(c, panel.renameErr)
		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Margin(4, 0, 0, 0).Children(func() {
			if subtleButton(c, "取消", 6, 14).Clicked() {
				panel.renameOpen = false
				panel.renameErr = ""
			}
			if glowPrimaryButton(c, "确认重命名", 6, 14).Clicked() {
				a.submitRename(tab, panel)
			}
		})
	})
}
