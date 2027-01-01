package desktopui

import (
	"io/fs"

	"github.com/egoist/mygo/ui"

	"ssh-guard/internal/sshproxy"
)

const (
	defaultFileWorkspaceHeight float32 = 62 // percentage of the working area
	fileSizeColumn             float32 = 78
	fileModeColumn             float32 = 92
	fileModifiedColumn         float32 = 122
	fileActionsColumn          float32 = 84
)

var (
	iconFilePreviewSVG = workspaceIcon(`<rect x="2.5" y="4" width="19" height="16" rx="3"/><path d="M14 4v16M17 8h1.5m-1.5 4h1.5"/>`)
	iconFileTwinSVG    = workspaceIcon(`<rect x="2" y="4" width="20" height="16" rx="3"/><path d="M12 4v16M5 8h4M15 8h4"/>`)
	iconFileBatchSVG   = workspaceIcon(`<path d="m3 7 2 2 4-5m-6 12 2 2 4-5m3-6h9m-9 9h9"/>`)
)

func (a *App) toggleFileWorkspace() {
	tab := a.activeSessionTab()
	if !a.unlocked || !a.hasFileDrawer() || a.monitor != nil || a.hasOtherBlockingModal(tab) {
		return
	}
	a.touchActivity()
	a.fileFocus = false
	a.fileWorkspace = !a.fileWorkspace
	if !a.fileWorkspace {
		tab.remoteFiles.closeTwin()
	}
	a.dismissSidebarOverlay()
	// The stacked drawer has less room for rows than the full-width list.
	tab.remoteFiles.revealSelected = tab.remoteFiles.selectedName != ""
	if tab.remoteFiles.keyboardFocused() {
		tab.remoteFiles.requestListFocus()
	}
}

func (a *App) renderFileWorkspace(c *ui.Context, active *SessionTab) {
	// The split owns the available height below the toolbar. Keep its ratio
	// across window resizes and leave room for both the controls and the PTY.
	height := a.fileWorkspaceHeight
	if height == 0 {
		height = defaultFileWorkspaceHeight
	}
	ui.SplitVerticalPercent(c.Key("file-workspace"), &height, func() {
		a.renderRemoteFiles(c, active)
	}, func() {
		a.renderTerminalLayout(c, active)
	}).Grow(1).FillWidth().SplitReset(defaultFileWorkspaceHeight).OnChange(func() {
		a.fileWorkspaceHeight = min(max(height, 42), 76)
	})
}

func (a *App) renderFileWorkspaceList(c *ui.Context, tab *SessionTab, panel *remoteFilePanel, canBrowse, focus bool) {
	if panel.twinVisible() {
		a.renderTwinBrowser(c, tab, panel, canBrowse, focus)
		return
	}
	palette := colors(c)
	column := func(field sftpSortField, title string, width float32) {
		label := a.trf("按%s排序", "Sort by %s", title)
		button := ui.ButtonBase(c.Key(field)).Label(label).Tooltip(label).Height(26).Radius(5).
			KeepFocus().Cursor(ui.CursorPointer).Justify(ui.Start).Gap(4)
		if field == sftpSortName {
			button.Grow(1).Basis(0).MinWidth(0).Padding(0, 0, 0, 23)
		} else {
			button.Width(width)
		}
		if button.Hovered() {
			button.Background(palette.SurfaceBtnHover)
		}
		button.OnClick(func() {
			a.touchActivity()
			panel.sortDesc = panel.sortBy == field && !panel.sortDesc
			panel.sortBy = field
			panel.revealSelected = panel.selectedName != ""
		}).Children(func() {
			ui.Text(c, title).FontSize(12).TextColor(palette.TextSecondary).SingleLine()
			if panel.sortBy == field {
				arrow := iconParentDirSVG
				if panel.sortDesc {
					arrow = iconChevronDownSVG
				}
				ui.Icon(c, arrow).Size(13, 13).TextColor(palette.AccentText)
			}
		})
	}
	ui.Column(c.Key("file-list-region")).FillHeight().Grow(16).Basis(0).MinWidth(0).Children(func() {
		ui.Row(c.Key("file-columns")).FillWidth().Height(32).Padding(0, 10).Gap(8).AlignItems(ui.Center).
			Background(palette.TopBarBg).BorderWidth(0, 0, 1, 0).BorderColor(palette.Divider).Children(func() {
			column(sftpSortName, a.tr("名称", "Name"), 0)
			column(sftpSortSize, a.tr("大小", "Size"), fileSizeColumn)
			ui.Text(c, a.tr("权限", "Permissions")).Width(fileModeColumn).FontSize(12).TextColor(palette.TextSecondary).SingleLine()
			column(sftpSortModTime, a.tr("修改时间", "Modified"), fileModifiedColumn)
			ui.Box(c).Width(fileActionsColumn)
		})
		ui.Box(c).FillWidth().Grow(1).Basis(0).MinHeight(0).Children(func() {
			a.renderSFTPListBody(c, tab, panel, canBrowse, focus)
		})
	})
}

func renderFileMetadata(c *ui.Context, entry fs.FileInfo) {
	palette := colors(c)
	size, modified := "—", "—"
	if sshproxy.IsRegularTransferFile(entry) {
		size = formatByteSize(entry.Size())
	}
	if t := entry.ModTime(); t.Unix() > 0 {
		modified = t.Local().Format("2006-01-02 15:04")
	}
	ui.Text(c, size).Width(fileSizeColumn).FontSize(12).TextColor(palette.TextSecondary).SingleLine()
	ui.Text(c, entry.Mode().String()).Width(fileModeColumn).Font("monospace").FontSize(12).TextColor(palette.TextSecondary).SingleLine()
	ui.Text(c, modified).Width(fileModifiedColumn).FontSize(12).TextColor(palette.TextSecondary).SingleLine()
}

func (a *App) renderFilePreviewButton(c *ui.Context, tab *SessionTab, panel *remoteFilePanel, canBrowse bool) {
	canOpen := canBrowse && panel.list.Path != "" && !panel.live.IsPTYJump()
	if iconToolButton(c.Key("toggle-twin"), iconFileTwinSVG, a.tr("双栏文件管理", "Dual Pane"), panel.twinVisible(), !canOpen).Clicked() && canOpen {
		a.touchActivity()
		if panel.twinVisible() {
			panel.closeTwin()
		} else {
			panel.closePreview()
			if panel.twin == nil {
				a.selectTwinPeer(tab, panel, nil)
			}
		}
	}
	var selected fs.FileInfo
	if canBrowse && !panel.batchMode && !panel.live.IsPTYJump() && panel.selectedName != "" {
		for _, entry := range panel.visibleEntries() {
			if entry.Name() == panel.selectedName && sshproxy.IsRegularTransferFile(entry) {
				selected = entry
				break
			}
		}
	}
	label := a.tr("预览所选文件", "Preview Selected File")
	if iconToolButton(c.Key("toggle-file-preview"), iconFilePreviewSVG, label, panel.preview != nil, selected == nil).Clicked() && selected != nil {
		a.toggleFilePreview(tab, panel, selected)
	}
}
