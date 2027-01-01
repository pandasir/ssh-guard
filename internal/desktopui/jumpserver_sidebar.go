package desktopui

import (
	"slices"
	"strings"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

type jumpAssetKey struct {
	bastionID   int64
	asset       sshproxy.JumpServerAsset
	inFavorites bool
}

var iconFavoriteAssetSVG = workspaceIcon(`<path d="M12 2.5l3 6.2 6.8 1-4.9 4.8 1.1 6.8-6-3.2-6 3.2 1.1-6.8-4.9-4.8 6.8-1z"/>`)

func (a *App) renderJumpFavorites(c *ui.Context, hosts []store.Host, labels map[int64]string, query string) {
	// While searching, show each result only once under its source bastion.
	if query != "" || len(a.jumpServers) == 0 {
		return
	}
	const favoritesID = -2
	header := false
	for _, h := range hosts {
		tree := a.jumpServers[h.ID]
		if tree == nil {
			continue
		}
		for _, r := range tree.rows {
			if !r.bookmark.Favorite {
				continue
			}
			if !header {
				collapsed := a.collapsedGroups[favoritesID]
				a.renderHostGroup(c, hostGroupSection{id: favoritesID, name: a.tr("我的收藏", "Favorites")}, collapsed, false)
				if collapsed {
					return
				}
				header = true
			}
			label := r.label
			if len(a.jumpServers) > 1 {
				label += " · " + labels[h.ID]
			}
			a.renderJumpAssetRow(c, tree, r, label, true)
		}
	}
	if header {
		ui.Divider(c).Background(colors(c).Divider)
	}
}

func (a *App) renderJumpAssets(c *ui.Context, tree *jumpServerTree, query string) {
	palette := colors(c)
	if tree.load != nil || tree.loadError != "" || (tree.loaded && len(tree.rows) == 0) {
		ui.Row(c.Key("jump-state")).Padding(2, 5, 2, 24).Height(30).Gap(3).AlignItems(ui.Center).Children(func() {
			switch {
			case tree.load != nil:
				label := a.tr("正在获取资产…", "Loading assets…")
				if tree.load.hardwareWaiting {
					label = a.tr("请触碰安全密钥", "Touch security key")
				}
				ui.Text(c, label).FontSize(12).TextColor(palette.TextSecondary).Grow(1).Shrink(1).SingleLine()
				if iconToolButton(c, iconCloseSVG, a.tr("取消获取资产", "Cancel Loading Assets"), false).Size(20, 20).Clicked() {
					a.cancelJumpServerLoad(tree)
					tree.expanded = tree.loaded || len(tree.rows) > 0
				}
			case tree.loadError != "":
				ui.Text(c, a.tr("获取资产失败", "Load failed")).FontSize(12).TextColor(palette.Warn).Grow(1).Shrink(1).SingleLine().Tooltip(tree.loadError)
				if iconToolButton(c, iconRefreshSVG, a.tr("重新获取资产", "Retry Loading Assets"), false).Size(20, 20).Clicked() {
					a.refreshJumpServer(tree)
				}
				if iconToolButton(c, iconJumpSVG, a.tr("打开堡垒机终端", "Open Bastion Terminal"), false).Size(20, 20).Clicked() {
					a.connectHost(tree.host.ID)
				}
			default:
				ui.Text(c, a.tr("暂无授权资产", "No authorized assets")).FontSize(12).TextColor(palette.TextMuted).Grow(1).Shrink(1).SingleLine()
				if iconToolButton(c, iconPlusSVG, a.tr("手动添加资产", "Add Asset Manually"), false).Size(20, 20).Clicked() {
					a.openJumpAssetEditor(tree, jumpAssetRow{})
				}
			}
		})
	}
	rows := tree.visibleAssets(query)
	for len(rows) != 0 {
		group := rows[0].asset.Group
		end := 1
		for end < len(rows) && rows[end].asset.Group == group {
			end++
		}
		members := rows[:end]
		rows = rows[end:]
		if group != "" {
			ui.Row(c.Key(struct{ Group string }{group})).Height(26).AlignItems(ui.Center).Padding(0, 4, 0, 22).Children(func() {
				if query == "" {
					a.renderGroupChevron(c, tree.collapsed[group], group, func() { tree.collapsed[group] = !tree.collapsed[group] })
				}
				ui.Text(c, group).SingleLine().Shrink(1).FontSize(11).TextColor(palette.TextSecondary).Tooltip(group)
			})
			if query == "" && tree.collapsed[group] {
				continue
			}
		}
		// Preserve the outer sidebar scroll range for large inventories while
		// only building controls for the visible blocks and their neighbors.
		for block := range slices.Chunk(members, 32) {
			column := ui.Column(c.Key(block[0].asset)).FillWidth().Height(float32(len(block) * 30)).Shrink(0)
			if len(members) > 64 && !column.InViewMargin(320) && !a.sidebar.revealAsset {
				continue
			}
			column.Children(func() {
				for _, r := range block {
					a.renderJumpAssetRow(c, tree, r, r.label, false)
				}
			})
		}
	}
}

func (a *App) renderJumpAssetRow(c *ui.Context, tree *jumpServerTree, r jumpAssetRow, label string, favorite bool) {
	key := jumpAssetKey{tree.host.ID, r.asset, favorite}
	selection := a.sidebar.selectedAsset
	if strings.TrimSpace(a.hostQuery) != "" {
		// Search shows a favorite only at its source in the inventory.
		selection.inFavorites = false
	}
	selected := selection == key
	menu := func(m *ui.Menu) { a.jumpAssetMenu(m, tree, r) }
	indent := float32(25)
	if favorite {
		indent = 7
	} else if r.asset.Group != "" {
		indent = 42
	}
	tip := tree.host.Name + " · " + r.asset.Address
	if r.asset.Name != "" && r.asset.Name != r.asset.Address {
		tip = r.asset.Name + " · " + tip
	}
	if r.unavailable {
		tip += "\n" + a.tr("当前授权列表中没有此资产", "Asset missing from current authorization list")
	}
	row := ui.Row(c.Key(key)).Height(30).FillWidth().Padding(0, 6, 0, indent).AlignItems(ui.Center).Radius(6).ContextMenu(menu)
	styleInventoryRow(c, row, selected)
	if selected && a.sidebar.revealAsset {
		row.ScrollIntoView()
		a.sidebar.revealAsset = false
	}
	palette := colors(c)
	row.Children(func() {
		button := ui.ButtonBase(c.Key("asset")).Height(30).Grow(1).Shrink(1).Cursor(ui.CursorPointer).Tooltip(tip).
			Label(a.tr("选择资产 ", "Select asset ") + label).AccessSelected(selected)
		button.Children(func() {
			color := palette.TextPrimary
			if r.unavailable {
				color = palette.TextMuted
			}
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				glyph, tint := iconRailHostsSVG, palette.TextMuted
				if r.bookmark.Favorite {
					glyph, tint = iconFavoriteAssetSVG, palette.Warn
				}
				ui.Icon(c, glyph).Size(14, 14).TextColor(tint).Shrink(0)
				ui.Text(c, label).FontSize(13).TextColor(color).SingleLine().TruncateMiddle().Shrink(1)
			})
		})
		if button.Clicked() {
			a.touchActivity()
			a.sidebar.selectedHost = 0
			a.sidebar.selectedAsset = key
		}
		if button.DoubleClicked() && !r.unavailable {
			a.connectJumpAsset(tree, r)
		}
		if row.Hovered() || row.FocusWithin() || selected {
			iconToolButton(c.Key("asset-more"), iconMoreSVG, a.tr("更多操作 ", "More actions for ")+label, false).Size(22, 22).Menu(menu)
		}
	})
}

func (a *App) jumpAssetMenu(m *ui.Menu, tree *jumpServerTree, row jumpAssetRow) {
	if !a.unlocked || a.jumpServers[tree.host.ID] != tree || a.hasOtherBlockingModal(a.activeSessionTab()) {
		return
	}
	if m.Item(a.tr("连接", "Connect")).Disabled(row.unavailable).Chosen() {
		a.connectJumpAsset(tree, row)
	}
	b := row.bookmark
	if m.Item(a.favoriteAction(b)).Chosen() {
		a.toggleJumpFavorite(tree, b)
	}
	if m.Item(a.tr("设置别名…", "Set Alias…")).Chosen() {
		a.openJumpAssetEditor(tree, row)
	}
	if b.Manual && m.Item(a.tr("移除手动资产", "Remove Manual Asset")).Chosen() {
		b.Manual = false
		if !b.Favorite {
			b.Alias = ""
		}
		if err := a.saveJumpBookmark(tree, b); err != nil {
			a.pushToast(a.tr("移除失败", "Remove Failed"), err.Error(), "error")
		}
	}
}

func (a *App) favoriteAction(b store.JumpServerBookmark) string {
	if b.Favorite {
		return a.tr("取消收藏", "Remove from Favorites")
	}
	return a.tr("收藏", "Add to Favorites")
}

func (a *App) temporaryHostMenu(m *ui.Menu, tab *SessionTab) {
	if tab.host.RouteMode != store.RoutePTYJump {
		if m.Item(a.tr("保存为主机", "Save Host")).Chosen() {
			a.openSaveEphemeralHostModal(tab)
		}
		return
	}
	if len(tab.host.JumpIDs) != 1 {
		return
	}
	tree := a.jumpServers[tab.host.JumpIDs[0]]
	if tree == nil {
		return
	}
	asset, ok := sshproxy.JumpServerAssetForHost(tab.host, tree.host)
	if !ok {
		return
	}
	bookmark := tree.bookmarkForAsset(asset)
	if m.Item(a.favoriteAction(bookmark)).Chosen() {
		a.toggleJumpFavorite(tree, bookmark)
	}
}

func (a *App) toggleJumpFavorite(tree *jumpServerTree, b store.JumpServerBookmark) {
	b.Favorite = !b.Favorite
	if err := a.saveJumpBookmark(tree, b); err != nil {
		a.pushToast(a.tr("更新收藏失败", "Could Not Update Favorites"), err.Error(), "error")
	}
}

func (a *App) saveJumpBookmark(tree *jumpServerTree, b store.JumpServerBookmark) error {
	if !a.unlocked || a.jumpServers[b.BastionID] != tree || tree == nil {
		return store.ErrNotFound
	}
	a.touchActivity()
	if err := a.store.SaveJumpServerBookmark(b, tree.host); err != nil {
		return err
	}
	bookmarks, err := a.store.ListJumpServerBookmarks()
	if err != nil {
		return err
	}
	a.syncJumpServers(bookmarks)
	return nil
}

type jumpAssetEditor struct {
	open                   bool
	tree                   *jumpServerTree
	row                    jumpAssetRow
	address, alias, errMsg string
}

func (a *App) openJumpAssetEditor(tree *jumpServerTree, row jumpAssetRow) {
	a.touchActivity()
	a.closeSiblingModals()
	a.jumpEditor = &jumpAssetEditor{open: true, tree: tree, row: row, address: row.asset.Address, alias: row.bookmark.Alias}
}

// Reuse a unique row when adding an asset already present in the inventory.
func (tree *jumpServerTree) matchTarget(address string) (jumpAssetRow, bool) {
	var match jumpAssetRow
	for _, r := range tree.rows {
		if r.unavailable || (r.asset.Address != address && r.asset.Name != address) {
			continue
		}
		if match.asset.Address != "" {
			return jumpAssetRow{}, false
		}
		match = r
	}
	if match.asset.Address != "" {
		return match, true
	}
	return jumpAssetRow{asset: sshproxy.JumpServerAsset{Address: address}, bookmark: store.JumpServerBookmark{BastionID: tree.host.ID, Address: address}}, true
}

func (a *App) saveJumpAssetEditor(e *jumpAssetEditor, connect bool) {
	if a.jumpEditor != e || !a.unlocked {
		return
	}
	row := e.row
	adding := row.asset.Address == ""
	if adding {
		address := strings.TrimSpace(e.address)
		if address == "" {
			e.errMsg = a.tr("请输入资产名称或 IP", "Enter an asset name or IP")
			return
		}
		var unique bool
		row, unique = e.tree.matchTarget(address)
		if !unique {
			e.errMsg = a.tr("有多个匹配的资产，请从列表选择", "Multiple matches. Select an asset from the list.")
			return
		}
		if _, err := sshproxy.JumpServerAssetHost(e.tree.host, row.asset); err != nil {
			e.errMsg = err.Error()
			return
		}
		row.bookmark.Manual = true
	}
	if !adding || strings.TrimSpace(e.alias) != "" {
		row.bookmark.Alias = strings.TrimSpace(e.alias)
	}
	if err := a.saveJumpBookmark(e.tree, row.bookmark); err != nil {
		e.errMsg = err.Error()
		return
	}
	a.jumpEditor = nil
	if adding {
		a.resetInventoryFilters()
		delete(a.collapsedGroups, e.tree.host.GroupID)
		e.tree.expanded = true
		delete(e.tree.collapsed, row.asset.Group)
		a.sidebar.selectedHost = 0
		a.sidebar.selectedAsset = jumpAssetKey{e.tree.host.ID, row.asset, false}
		a.sidebar.revealAsset = true
	}
	if connect {
		row.label = row.name()
		a.connectJumpAsset(e.tree, row)
	}
}

func (a *App) renderJumpAssetEditor(c *ui.Context) {
	e := a.jumpEditor
	if e == nil {
		return
	}
	adding := e.row.asset.Address == ""
	title := a.tr("设置别名", "Set Alias")
	if adding {
		title = a.tr("手动添加资产", "Add Asset Manually")
	}
	modal := ui.DialogBase(c.Key(e), &e.open, func(backdrop, panel ui.Element) {
		styleModalPanel(c, backdrop, panel, 440)
		a.modalHeader(c, title, func() { a.jumpEditor = nil })
		label := a.inventoryLabels()[e.tree.host.ID]
		if !adding {
			label += " · " + e.row.asset.Address
		}
		ui.Text(c, label).SingleLine().TruncateMiddle().FontSize(13).TextColor(colors(c).TextSecondary)
		if adding {
			ui.Field(c, a.tr("资产名称或 IP", "Asset Name or IP"), func() {
				if ui.TextInput(c.Key("asset-target"), &e.address).AutoFocus().Submitted() {
					a.saveJumpAssetEditor(e, false)
				}
			})
		}
		ui.Field(c, a.tr("本地别名", "Local Alias"), func() {
			field := ui.TextInput(c.Key("asset-alias"), &e.alias).Placeholder(a.tr("可选", "Optional"))
			if !adding {
				field.AutoFocus()
			}
			if field.Submitted() {
				a.saveJumpAssetEditor(e, false)
			}
		})
		errorBanner(c, e.errMsg)
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if subtleButton(c, a.tr("取消", "Cancel"), 6, 14).Clicked() {
				a.jumpEditor = nil
			}
			if adding && subtleButton(c, a.tr("保存并连接", "Save & Connect"), 6, 14).Clicked() {
				a.saveJumpAssetEditor(e, true)
			}
			if glowPrimaryButton(c, a.tr("保存", "Save"), 6, 16).Clicked() {
				a.saveJumpAssetEditor(e, false)
			}
		})
	})
	if modal.Dismissed() || !e.open {
		a.jumpEditor = nil
	}
}
