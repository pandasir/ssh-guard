package desktopui

import (
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"ssh-guard/internal/sshproxy"
)

var (
	iconCopyLeftSVG      = workspaceIcon(`<path d="M20 12H4m7-7-7 7 7 7"/>`)
	iconCopyRightSVG     = workspaceIcon(`<path d="M4 12h16m-7-7 7 7-7 7"/>`)
	iconLinkedFoldersSVG = workspaceIcon(`<path d="M10 13a5 5 0 0 0 7 0l3-3a5 5 0 0 0-7-7l-2 2M14 11a5 5 0 0 0-7 0l-3 3a5 5 0 0 0 7 7l2-2"/>`)
)

func (a *App) renderTwinBrowser(c *ui.Context, tab *SessionTab, p *remoteFilePanel, canBrowse, focus bool) {
	twin := p.twin
	left := &twin.left
	left.showHidden = p.showHidden
	if left.batchMode != p.batchMode {
		left.batchMode = p.batchMode
		left.batchSelected = nil
	}
	_, online := a.twinPeer(twin)
	if !online {
		twin.unlink()
	}
	ready := canBrowse && !left.busy && online && !p.picking
	canTransfer := ready && left.list.Path != "" && p.list.Path != ""
	palette := colors(c)
	for _, isLeft := range []bool{true, false} {
		pane := ui.Column(c.Key(isLeft)).Grow(1).Basis(0).MinWidth(0).FillHeight()
		if isLeft {
			pane.BorderWidth(0, 1, 0, 0).BorderColor(palette.BorderStrong)
		} else if p.canQueueFile() && a.acceptSFTPDrop(pane, tab, p) {
			pane.Border(1.5, palette.AccentLight).Background(palette.Selection)
		}
		if canTransfer {
			if drag, over := ui.DragOver[twinDrag](pane); over && drag.owner == twin && drag.fromLeft != isLeft {
				pane.Border(1.5, palette.AccentLight).Background(palette.Selection)
			}
			if drag, dropped := ui.Drop[twinDrag](pane); dropped && drag.fromLeft != isLeft {
				a.transferTwinSelection(tab, p, drag)
			}
		}
		pane.Children(func() {
			ui.Row(c).FillWidth().Height(36).Padding(0, 6).Gap(4).AlignItems(ui.Center).
				Background(palette.TopBarBg).BorderWidth(0, 0, 1, 0).BorderColor(palette.Divider).Children(func() {
				if isLeft {
					a.renderTwinPeerPicker(c, tab, p, canBrowse, online)
					a.renderTwinPath(c, tab, p, ready)
					a.twinCopyButton(c, tab, p, true, canTransfer)
					return
				}
				a.twinCopyButton(c, tab, p, false, canTransfer)
				name := a.tr("远端", "Remote")
				if twin.peerID != 0 {
					name = a.paneLabel(tab)
				}
				ui.Text(c, name).FontSize(12).TextColor(palette.TextSecondary).SingleLine().Grow(1).Basis(0).MinWidth(0).TruncateMiddle().Tooltip(p.list.Path)
				label := a.tr("同步浏览", "Synchronized Browsing")
				tip := a.tr("同步浏览两边当前目录下的同名子目录", "Browse matching subfolders from these two directories")
				if iconToolButtonWithTip(c, iconLinkedFoldersSVG, label, tip, twin.linked(), !canTransfer).Clicked() && canTransfer {
					a.touchActivity()
					if twin.linked() {
						twin.unlink()
					} else {
						p.follow = false
						twin.leftRoot, twin.rightRoot = left.list.Path, p.list.Path
					}
				}
			})
			ui.Box(c).Grow(1).Basis(0).MinHeight(0).FillWidth().Children(func() {
				if isLeft {
					a.renderTwinList(c, tab, p, ready, online)
				} else {
					a.renderSFTPListBody(c, tab, p, canBrowse, focus)
				}
			})
		})
	}
}

func (a *App) renderTwinPeerPicker(c *ui.Context, tab *SessionTab, p *remoteFilePanel, enabled, online bool) {
	twin := p.twin
	local := a.tr("本机", "Local")
	name := local
	if !online {
		name = a.tr("已断开", "Offline")
	} else if twin.peerID != 0 {
		name = a.paneLabel(a.findTabByID(twin.peerID))
	}
	btn := ui.ButtonBase(c.Key("twin-peer")).Height(26).MaxWidth(116).Padding(0, 5).Gap(3).Radius(5).AlignItems(ui.Center).
		Label(a.tr("选择左栏位置", "Choose Left Location")).Tooltip(name).Cursor(ui.CursorPointer).Disabled(!enabled)
	if btn.Hovered() {
		btn.Background(colors(c).SurfaceBtnHover)
	}
	btn.Children(func() {
		ui.Text(c, name).SingleLine().TruncateMiddle().Shrink(1).FontSize(12).TextColor(colors(c).TextPrimary)
		ui.Icon(c, iconChevronDownSVG).Size(12, 12).TextColor(colors(c).TextSecondary)
	})
	btn.PopoverMenuButton(func(menu *ui.Menu) {
		if menu.Item(local).Radio(twin.peerID == 0).Chosen() {
			a.selectTwinPeer(tab, p, nil)
		}
		for _, peer := range a.tabs {
			if peer == tab || peer.status != "connected" || peer.closing || !peer.supportsSSHChannels() || peer.conn == nil {
				continue
			}
			live := peer.conn.liveSession()
			if live == nil || live.IsPTYJump() || live.TransfersClosed() {
				continue
			}
			if menu.Item(a.paneLabel(peer)).ID(fmt.Sprintf("peer-%d", peer.id)).Radio(online && peer.id == twin.peerID).Chosen() {
				a.selectTwinPeer(tab, p, peer)
			}
		}
	})
}

func (t *twinPaneState) leftDirectory(name string) string {
	if t.peerID == 0 {
		return filepath.Join(t.left.list.Path, name)
	}
	return path.Join(t.left.list.Path, name)
}

func (a *App) renderTwinPath(c *ui.Context, tab *SessionTab, p *remoteFilePanel, ready bool) {
	left := &p.twin.left
	parent := p.twin.leftDirectory("..")
	canParent := ready && left.list.Path != "" && parent != left.list.Path
	if iconToolButton(c, iconParentDirSVG, a.tr("左栏上一级", "Left Parent"), false, !canParent).Clicked() && canParent {
		a.loadTwinDirectory(tab, p, parent)
	}
	if left.editingPath {
		input := ui.TextInput(c.Key("left-path"), &left.pathDraft).Label(a.tr("左栏路径", "Left Path")).AutoFocus().
			Height(25).Grow(1).Basis(0).MinWidth(0)
		if input.Submitted() {
			a.loadTwinDirectory(tab, p, strings.TrimSpace(left.pathDraft))
		} else if input.Shortcut(0, ui.KeyEscape) || !input.Focused() && !input.FocusWithin() {
			left.editingPath = false
		}
	} else {
		button := ui.ButtonBase(c.Key("left-path-button")).Height(26).Grow(1).Basis(0).MinWidth(0).Padding(0, 4).Radius(5).
			Label(a.tr("输入左栏路径", "Go to Left Path")).Tooltip(left.list.Path).Cursor(ui.CursorPointer).Disabled(!ready)
		button.Children(func() {
			ui.Text(c, left.list.Path).FontSize(12).SingleLine().TruncateMiddle().Shrink(1).TextColor(colors(c).TextPrimary)
		})
		if button.Clicked() && ready {
			left.editingPath, left.pathDraft = true, left.list.Path
		}
	}
	if iconToolButton(c, iconRefreshSVG, a.tr("刷新左栏", "Refresh Left Pane"), false, !ready).Clicked() && ready {
		a.loadTwinDirectory(tab, p, left.list.Path)
	}
}

func (a *App) twinCopyButton(c *ui.Context, tab *SessionTab, p *remoteFilePanel, fromLeft, ready bool) {
	source, icon, label := p, iconCopyLeftSVG, a.tr("复制到左栏", "Copy to Left")
	if fromLeft {
		source, icon, label = &p.twin.left, iconCopyRightSVG, a.tr("复制到右栏", "Copy to Right")
	}
	name := source.selectedName
	if source.batchMode {
		name = ""
	}
	ready = ready && slices.ContainsFunc(source.visibleEntries(), func(entry fs.FileInfo) bool {
		return source.transferSelected(entry, name)
	})
	if iconToolButton(c, icon, label, false, !ready).Clicked() && ready {
		a.transferTwinSelection(tab, p, p.twinDrag(name, fromLeft))
	}
}

func (a *App) renderTwinList(c *ui.Context, tab *SessionTab, p *remoteFilePanel, ready, online bool) {
	left := &p.twin.left
	palette := colors(c)
	items := left.visibleEntries()
	if left.busy || !online || len(items) == 0 && left.status == "" {
		text := a.tr("空目录", "Empty directory")
		if !online {
			text = a.tr("SSH 已断开", "SSH Disconnected")
		} else if left.busy {
			text = a.tr("正在读取目录…", "Loading directory…")
		}
		ui.Box(c).Fill().Center().Children(func() { ui.Text(c, text).FontSize(12).TextColor(palette.TextMuted) })
		return
	}
	ui.Column(c).Fill().Children(func() {
		if left.status != "" {
			ui.Text(c, left.status).Padding(6, 8).SingleLine().Tooltip(left.status).FontSize(12).TextColor(palette.Danger)
		} else if left.list.Truncated {
			ui.Text(c, a.tr("仅显示前 2000 项", "Showing the first 2,000 entries")).Padding(6, 8).FontSize(12).TextColor(palette.Warn)
		}
		list := ui.List(c.Key("left-"+left.list.Path), &left.listState, len(items)).Grow(1).FillWidth().Focusable().Label(a.tr("左栏文件列表", "Left File List"))
		if ready && list.Focused() {
			a.moveFileSelection(list, left, items)
			if list.Shortcut(0, ui.KeyBackspace) {
				a.loadTwinDirectory(tab, p, p.twin.leftDirectory(".."))
			} else if list.Shortcut(0, ui.KeyEnter) {
				for _, item := range items {
					if item.IsDir() && item.Name() == left.selectedName {
						a.loadTwinDirectory(tab, p, p.twin.leftDirectory(item.Name()))
						break
					}
				}
			}
		}
		list.Rows(func(row ui.ListRow) {
			item := items[row.Index]
			name := item.Name()
			regular := sshproxy.IsRegularTransferFile(item)
			box := ui.Row(row.Context.Key(name)).FillWidth().Height(34).Padding(0, 10).Gap(8).AlignItems(ui.Center).Tooltip(name).Cursor(ui.CursorPointer)
			if ready && (item.IsDir() || regular) {
				box.Drag(p.twinDrag(name, true))
			}
			if left.selectedName == name {
				box.Background(palette.Selection)
			} else if row.Hovered() {
				box.Background(palette.CardBgHover)
			} else if row.Index%2 == 1 {
				box.Background(palette.TopBarBg)
			}
			if box.Clicked() && ready {
				a.touchActivity()
				left.selectEntry(name)
				list.Focus()
			}
			if box.DoubleClicked() && ready && item.IsDir() {
				a.loadTwinDirectory(tab, p, p.twin.leftDirectory(name))
			}
			box.Children(func() {
				if left.batchMode && (item.IsDir() || regular) {
					selected := left.batchSelected[name]
					if ui.Checkbox(row.Context, &selected, "").Label(a.tr("左栏选择 ", "Select Left ") + name).Disabled(!ready).Changed() {
						if selected {
							if left.batchSelected == nil {
								left.batchSelected = make(map[string]bool)
							}
							left.batchSelected[name] = true
						} else {
							delete(left.batchSelected, name)
						}
					}
				}
				icon, fg := iconFileSVG, palette.TextSecondary
				switch {
				case item.IsDir():
					icon, fg = iconFolderSVG, palette.AccentText
				case item.Mode()&fs.ModeSymlink != 0:
					icon, fg = iconSymlinkSVG, palette.Warn
				case !regular:
					icon = iconSpecialFileSVG
				}
				ui.Icon(row.Context, icon).Size(15, 15).TextColor(fg)
				ui.Text(row.Context, name).SingleLine().Grow(1).Shrink(1).FontSize(12.5).TextColor(palette.TextPrimary)
				if regular {
					ui.Text(row.Context, formatByteSize(item.Size())).SingleLine().FontSize(11).TextColor(palette.TextMuted)
				}
			})
		})
	})
}
