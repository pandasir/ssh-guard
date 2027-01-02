package desktopui

import (
	"context"
	"slices"
	"strings"

	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

type inventoryDrag struct {
	hostID  int64
	groupID int64
}

type hostLabelBatch struct {
	hosts []int64
	group int64
	tags  map[int64]int
}

var iconFleet = workspaceIcon(`<path d="M2 12h5l3-8 4 16 3-8h5"/>`)

// Refresh group and tag-dependent UI for live panes. A saved profile can be
// retargeted while its previous connection is still open.
func (a *App) syncOpenHostLabels() {
	if len(a.tabs) == 0 {
		return
	}
	byID := make(map[int64]*store.Host, len(a.hosts))
	for i := range a.hosts {
		byID[a.hosts[i].ID] = &a.hosts[i]
	}
	for _, pane := range a.tabs {
		host := byID[pane.host.ID]
		if host != nil && !pane.ephemeral && pane.kind == tabKindSSH && sameSSHEndpoint(pane.host, *host) {
			pane.host.GroupID = host.GroupID
			if !slices.Equal(pane.host.TagIDs, host.TagIDs) {
				pane.host.TagIDs = slices.Clone(host.TagIDs)
			}
		}
	}
}

func (a *App) toggleHostSelection(id int64) {
	a.touchActivity()
	if a.sidebar.selectedHosts == nil {
		a.sidebar.selectedHosts = make(map[int64]bool)
		if a.sidebar.selectedHost != 0 && a.sidebar.selectedHost != id {
			a.sidebar.selectedHosts[a.sidebar.selectedHost] = true
		}
	}
	if a.sidebar.selectedHosts[id] {
		delete(a.sidebar.selectedHosts, id)
	} else {
		a.sidebar.selectedHosts[id] = true
	}
}

// Only include hosts matching the current filter, even after a search changes.
func (a *App) selectedInventoryHosts(hosts []store.Host) []int64 {
	var selected []int64
	for _, h := range hosts {
		if a.sidebar.selectedHosts[h.ID] {
			selected = append(selected, h.ID)
		}
	}
	return selected
}

func (a *App) renderHostSelection(c *ui.Context, hosts []store.Host) {
	selected := a.selectedInventoryHosts(hosts)
	all := len(hosts) > 0 && len(selected) == len(hosts)
	canRun := slices.ContainsFunc(hosts, func(h store.Host) bool {
		return a.sidebar.selectedHosts[h.ID] && supportsBackground(h)
	})
	ui.Row(c.Key("host-selection")).Padding(2, 6, 5, 6).Gap(3).AlignItems(ui.Center).Children(func() {
		if ui.Checkbox(c.Key("all"), &all, a.tr("全选", "All")).Disabled(len(hosts) == 0).Changed() {
			a.touchActivity()
			clear(a.sidebar.selectedHosts)
			if all {
				for _, host := range hosts {
					a.sidebar.selectedHosts[host.ID] = true
				}
			}
		}
		ui.Box(c).Grow(1)
		title := a.trf("整理 %d", "Edit %d", len(selected))
		if applyDisabledButton(subtleButton(c, title, 4, 5), len(selected) == 0).Clicked() {
			a.touchActivity()
			a.closeSiblingModals()
			a.hostLabels = hostLabelDialog{open: true}
			if len(a.hostGroups)+len(a.hostTags) > 0 {
				a.hostLabels.batch = &hostLabelBatch{hosts: selected, group: -1, tags: make(map[int64]int)}
			}
		}
		if iconToolButton(c.Key("run-selected"), iconMonitorResume, a.tr("批量执行", "Run on Hosts"), false, !canRun).Size(22, 22).Clicked() && canRun {
			a.openScriptPanel()
		}
		if a.aiEnabled && iconToolButton(c.Key("diagnose-selected"), iconFleet, a.tr("AI 排障", "AI Diagnostics"), false, len(selected) == 0).Size(22, 22).Clicked() {
			a.openInventoryFleet(selected)
		}
		if iconToolButton(c, iconCloseSVG, a.tr("结束多选", "End Selection"), false).Size(22, 22).Clicked() {
			a.sidebar.selectedHosts = nil
		}
	})
}

func (a *App) renderHostLabelBatch(c *ui.Context, d *hostLabelDialog) {
	batch := d.batch
	ui.DialogBase(c, &d.open, func(backdrop, panel ui.Element) {
		styleModalPanel(c, backdrop, panel, 440)
		modalHeader(c, a.trf("整理 %d 台主机", "Organize %d Hosts", len(batch.hosts)), func() { d.open = false })
		if len(a.hostGroups) > 0 {
			ui.Field(c, a.tr("移动到", "Move to"), func() {
				defaults := []store.HostLabel{{ID: -1, Name: a.tr("保留原分组", "Keep current groups")}, {Name: a.tr("未分组", "Ungrouped")}}
				labelPicker(c.Key("move-to"), &batch.group, defaults, a.hostGroups)
			})
		}
		change := store.HostLabelChange{}
		if batch.group >= 0 {
			change.GroupID = &batch.group
		}
		if len(a.hostTags) > 0 {
			const (
				keep = iota
				add
				remove
			)
			ui.Field(c, a.tr("标签", "Tags"), func() {
				ui.Scroll(c.Key("batch-tags")).MaxHeight(250).Gap(4).Children(func() {
					for _, tag := range a.hostTags {
						action := batch.tags[tag.ID]
						ui.Row(c.Key(tag.ID)).AlignItems(ui.Center).Gap(8).Children(func() {
							ui.Text(c, tag.Name).SingleLine().Grow(1).Shrink(1).TruncateMiddle().Tooltip(tag.Name)
							ui.RadioGroup(c, func() {
								ui.Radio(c, &action, keep, a.tr("保留", "Keep"))
								ui.Radio(c, &action, add, a.tr("添加", "Add"))
								ui.Radio(c, &action, remove, a.tr("移除", "Remove"))
							}).Row().Gap(8)
						})
						batch.tags[tag.ID] = action
						switch action {
						case add:
							change.AddTags = append(change.AddTags, tag.ID)
						case remove:
							change.RemoveTags = append(change.RemoveTags, tag.ID)
						}
					}
				})
			})
		}
		errorBanner(c, d.err)
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if subtleButton(c, a.tr("取消", "Cancel"), 5, 10).Clicked() {
				d.open = false
			}
			unchanged := change.GroupID == nil && len(change.AddTags)+len(change.RemoveTags) == 0
			if applyDisabledButton(glowPrimaryButton(c, a.tr("应用", "Apply"), 5, 12), unchanged).Clicked() {
				if err := a.applyHostLabels(batch.hosts, change); err != nil {
					d.err = err.Error()
					return
				}
				d.open = false
			}
		})
	})
}

func (a *App) applyHostLabels(ids []int64, change store.HostLabelChange) error {
	a.touchActivity()
	writer, err := a.store.NewCredentialWriter(a.vault)
	if err != nil {
		return err
	}
	if err := writer.UpdateHostLabels(context.Background(), ids, change); err != nil {
		return err
	}
	if err := a.loadHosts(); err != nil {
		return err
	}
	a.sidebar.selectedHosts = nil
	if change.GroupID != nil {
		a.revealHostGroup(*change.GroupID)
	}
	return nil
}

func (a *App) hostGroupActions(row ui.Element, target hostGroupSection, highlight ui.Color) {
	if target.id > 0 {
		row.Drag(inventoryDrag{groupID: target.id}).Tooltip(target.path).ContextMenu(func(m *ui.Menu) {
			if m.Item(a.tr("添加主机", "Add Host")).Chosen() {
				a.openAddHostModal()
				a.hostModal.groupID = target.id
			}
			if m.Item(a.tr("新建子分组", "New Subgroup")).Chosen() {
				a.closeSiblingModals()
				a.hostLabels = hostLabelDialog{open: true, name: target.path + "/"}
			}
			if m.Item(a.tr("重命名", "Rename")).Chosen() {
				a.closeSiblingModals()
				a.hostLabels = hostLabelDialog{open: true, editing: target.id, name: target.path}
			}
		})
	}
	if drag, ok := ui.DragOver[inventoryDrag](row); ok && (drag.groupID == 0 || !store.GroupContains(a.groupPath(drag.groupID), target.path)) {
		row.Background(highlight)
	}
	drag, dropped := ui.Drop[inventoryDrag](row)
	if !dropped || !a.unlocked || a.hasOtherBlockingModal(a.activeSessionTab()) {
		return
	}
	a.touchActivity()
	if drag.groupID > 0 {
		path := a.groupPath(drag.groupID)
		if path == "" || store.GroupContains(path, target.path) {
			return
		}
		name := path[strings.LastIndexByte(path, '/')+1:]
		if target.path != "" {
			name = target.path + "/" + name
		}
		if err := a.store.SaveHostLabel(store.GroupLabel, drag.groupID, name); err != nil {
			a.pushToast(a.tr("移动分组失败", "Cannot Move Group"), a.tr("请检查分组名称是否重复。", "Check for a duplicate group name."), "error")
			return
		}
		if err := a.loadHosts(); err != nil {
			a.pushToast(a.tr("加载主机失败", "Failed to Load Hosts"), err.Error(), "error")
		}
		a.revealHostGroup(target.id)
		return
	}
	ids := []int64{drag.hostID}
	if a.sidebar.selectedHosts[drag.hostID] {
		ids = a.selectedInventoryHosts(a.filteredHosts())
	}
	if err := a.applyHostLabels(ids, store.HostLabelChange{GroupID: &target.id}); err != nil {
		a.pushToast(a.tr("移动主机失败", "Cannot Move Hosts"), err.Error(), "error")
	}
}
