package desktopui

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

const ungroupedHostFilter = -1

type hostLabelDialog struct {
	open       bool
	kind       store.HostLabelKind
	editing    int64
	deleting   store.HostLabel
	name       string
	err        string
	generation int
	batch      *hostLabelBatch
}

func (d *hostLabelDialog) selectLabel(id int64, name string) {
	d.editing = id
	d.name = name
	d.err = ""
	d.deleting = store.HostLabel{}
	d.generation++
}

func labelPicker(c *ui.Context, selected *int64, defaults, labels []store.HostLabel) bool {
	options := append(slices.Clone(defaults), labels...)
	names := make([]string, 0, len(options))
	namesByID := make(map[int64]string, len(options))
	for i, label := range options {
		name := label.Name
		if i >= len(defaults) {
			name = "· " + name
		}
		names = append(names, name)
		namesByID[label.ID] = name
	}
	value := namesByID[*selected]
	if value == "" {
		value = names[0]
	}
	if !ui.Select(c, &value, names).Changed() {
		return false
	}
	for id, name := range namesByID {
		if name == value {
			*selected = id
			return true
		}
	}
	return false
}

func (a *App) inventoryFiltered() bool {
	return strings.TrimSpace(a.hostQuery) != "" || a.groupFilter != 0 || a.tagFilter != 0 || a.bastionFilter != 0
}

func (a *App) resetInventoryFilters() {
	a.touchActivity()
	a.hostQuery = ""
	a.groupFilter, a.tagFilter, a.bastionFilter = 0, 0, 0
}

func (a *App) inventoryFilterMenu(m *ui.Menu) {
	if !a.unlocked || a.hasOtherBlockingModal(a.activeSessionTab()) {
		return
	}
	addFilter := func(title string, options []store.HostLabel, selected *int64, all string) {
		if len(options) == 0 {
			return
		}
		m.Submenu(title, func(sub *ui.Menu) {
			if sub.Item(all).Radio(*selected == 0).Chosen() {
				a.touchActivity()
				*selected = 0
			}
			for _, opt := range options {
				if sub.Item(opt.Name).ID(fmt.Sprintf("%s-%d", title, opt.ID)).Radio(*selected == opt.ID).Chosen() {
					a.touchActivity()
					*selected = opt.ID
				}
			}
		})
	}
	if len(a.hostGroups) > 0 {
		groups := append(slices.Clone(a.hostGroups), store.HostLabel{ID: ungroupedHostFilter, Name: a.tr("未分组", "Ungrouped")})
		addFilter(a.tr("分组", "Groups"), groups, &a.groupFilter, a.tr("所有分组", "All Groups"))
	}
	addFilter(a.tr("标签", "Tags"), a.hostTags, &a.tagFilter, a.tr("所有标签", "All Tags"))
	var bastions []store.HostLabel
	labels := a.inventoryLabels()
	for _, h := range a.bastionHosts() {
		bastions = append(bastions, store.HostLabel{ID: h.ID, Name: labels[h.ID]})
	}
	addFilter(a.tr("跳板机", "Bastions"), bastions, &a.bastionFilter, a.tr("全部", "All"))
	if len(a.hostGroups)+len(a.hostTags)+len(bastions) > 0 {
		m.Separator()
	}
	if m.Item(a.tr("多选主机", "Select Multiple Hosts")).Checked(a.sidebar.selectedHosts != nil).Disabled(len(a.hosts) == 0).Chosen() {
		a.touchActivity()
		if a.sidebar.selectedHosts == nil {
			a.sidebar.selectedHosts = make(map[int64]bool)
		} else {
			a.sidebar.selectedHosts = nil
		}
	}
	if a.aiEnabled && a.sidebar.selectedHosts != nil {
		ids := a.selectedInventoryHosts(a.filteredHosts())
		if m.Item(a.tr("AI 排障", "AI Diagnostics")).Disabled(len(ids) == 0).Chosen() {
			a.openInventoryFleet(ids)
		}
	}
	if m.Item(a.tr("管理分组和标签", "Manage Groups & Tags")).Chosen() {
		a.touchActivity()
		a.closeSiblingModals()
		a.hostLabels = hostLabelDialog{open: true}
	}
	if m.Item(a.tr("SSH 密钥库", "SSH Key Library")).Chosen() {
		a.openSSHKeyEditor()
	}
	if m.Item(a.tr("导入 OpenSSH 配置", "Import OpenSSH Config")).Chosen() {
		a.openHostImport()
	}
	if m.Item(a.tr("从其他客户端导入…", "Import from Other Clients...")).Chosen() {
		a.openClientImport()
	}
}

func (a *App) renderHostFormLabels(c *ui.Context, form *hostFormState) {
	palette := colors(c)
	if len(a.hostGroups) > 0 {
		ui.Field(c, a.tr("分组", "Group"), func() {
			labelPicker(c.Key("host-group"), &form.groupID, []store.HostLabel{{Name: a.tr("未分组", "Ungrouped")}}, a.hostGroups)
		})
	} else {
		ui.Text(c, a.tr("暂无分组，可在侧边栏筛选栏中管理分组和标签。", "No groups yet. Manage groups & tags from the sidebar.")).FontSize(12).TextColor(palette.TextDim)
	}
	if len(a.hostTags) > 0 {
		ui.Field(c, a.tr("标签", "Tags"), func() {
			ui.Row(c).Wrap().Gap(6).Children(func() {
				for _, tag := range a.hostTags {
					selected := slices.Contains(form.tagIDs, tag.ID)
					chip := ui.ButtonBase(c.Key(fmt.Sprintf("host-tag-%d", tag.ID))).Padding(4, 10).Radius(999).Cursor(ui.CursorPointer)
					bg, border, fg := palette.InputBg, palette.Border, palette.TextSecondary
					if selected {
						bg = palette.Selection
						border = palette.Accent.Alpha(0.55)
						fg = palette.AccentText
					} else if chip.Hovered() {
						bg = palette.SurfaceBtnHover
						border = palette.BorderStrong
					}
					chip.Background(bg).Border(1, border).Children(func() {
						prefix := ""
						if selected {
							prefix = "✓ "
						}
						ui.Text(c, prefix+tag.Name).FontSize(11.5).TextColor(fg).SingleLine()
					})
					if chip.Clicked() {
						if !selected {
							form.tagIDs = append(form.tagIDs, tag.ID)
						} else {
							form.tagIDs = slices.DeleteFunc(form.tagIDs, func(id int64) bool { return id == tag.ID })
						}
					}
				}
			})
		})
	}
}

func (a *App) saveHostLabel() {
	a.touchActivity()
	d := &a.hostLabels
	if err := a.store.SaveHostLabel(d.kind, d.editing, d.name); err != nil {
		d.err = a.tr("名称无效或已被使用。", "Invalid or duplicate name.")
		return
	}
	d.selectLabel(0, "")
	if err := a.loadHosts(); err != nil {
		d.err = err.Error()
	}
}

func (a *App) deleteHostLabel() {
	a.touchActivity()
	d := &a.hostLabels
	if err := a.store.DeleteHostLabel(d.kind, d.deleting.ID); err != nil {
		d.err = err.Error()
		if errors.Is(err, store.ErrGroupHasChildren) {
			d.err = a.tr("请先移走或删除子分组。", "Move or delete the subgroups first.")
		}
		return
	}
	if d.kind == store.GroupLabel && a.groupFilter == d.deleting.ID {
		a.groupFilter = 0
	}
	if d.kind == store.TagLabel && a.tagFilter == d.deleting.ID {
		a.tagFilter = 0
	}
	d.selectLabel(0, "")
	if err := a.loadHosts(); err != nil {
		d.err = err.Error()
	}
}

func (a *App) renderHostLabels(c *ui.Context) {
	d := &a.hostLabels
	if !d.open {
		return
	}
	if d.batch != nil {
		a.renderHostLabelBatch(c, d)
		return
	}
	palette := colors(c)
	ui.DialogBase(c, &d.open, func(backdrop, panel ui.Element) {
		styleModalPanel(c, backdrop, panel, 440)
		panel.MaxHeight(560)
		modalHeader(c, a.tr("分组和标签", "Groups & Tags"), func() { d.open = false })
		previous := d.kind
		ui.RadioGroup(c, func() {
			ui.Radio(c, &d.kind, store.GroupLabel, a.tr("分组", "Groups"))
			ui.Radio(c, &d.kind, store.TagLabel, a.tr("标签", "Tags"))
		}).Row().Gap(12)
		if d.kind != previous {
			d.selectLabel(0, "")
		}
		labels := a.hostGroups
		emptyMsg := a.tr("暂无分组，可在下方新增。", "No groups yet. Add one below.")
		if d.kind == store.TagLabel {
			labels = a.hostTags
			emptyMsg = a.tr("暂无标签，可在下方新增。", "No tags yet. Add one below.")
		}
		ui.Scroll(c.Key("labels-list")).MaxHeight(240).Gap(5).Children(func() {
			if len(labels) == 0 {
				ui.Box(c).Padding(12, 10).Radius(7).Background(palette.InputBg).Border(1, palette.Border).Children(func() {
					ui.Text(c, emptyMsg).FontSize(12).TextColor(palette.TextDim)
				})
				return
			}
			for _, label := range labels {
				activeLabel := label.ID == d.editing
				rowBg := palette.InputBg
				rowBorder := palette.Border
				if activeLabel {
					rowBg = palette.Selection
					rowBorder = palette.Accent.Alpha(0.45)
				}
				ui.Row(c.Key(label.ID)).AlignItems(ui.Center).Gap(8).Padding(5, 8).Radius(7).Background(rowBg).Border(1, rowBorder).Children(func() {
					ui.Text(c, label.Name).Grow(1).Shrink(1).SingleLine().TruncateMiddle().Tooltip(label.Name).TextColor(palette.TextPrimary)
					if d.kind == store.GroupLabel && iconToolButton(c, iconPlusSVG, a.tr("新建子分组", "New Subgroup"), false).Size(22, 22).Clicked() {
						d.selectLabel(0, label.Name+"/")
					}
					if subtleButton(c, a.tr("重命名", "Rename"), 3, 9).Clicked() {
						d.selectLabel(label.ID, label.Name)
					}
					if dangerActionButton(c, a.tr("删除", "Delete"), 3, 9).Clicked() {
						d.deleting = label
					}
				})
			}
		})
		if d.deleting.ID != 0 {
			ui.Text(c, a.trf("删除 %q？主机和凭据会保留。", "Delete %q? Hosts and credentials are kept.", d.deleting.Name)).TextColor(palette.Warn)
			ui.Row(c).Gap(5).Children(func() {
				if subtleButton(c, a.tr("取消删除", "Cancel"), 4, 10).Clicked() {
					d.deleting = store.HostLabel{}
				}
				if dangerActionButton(c, a.tr("确认删除", "Delete"), 4, 10).Clicked() {
					a.deleteHostLabel()
				}
			})
		}
		title := a.tr("新增名称", "New Name")
		if d.editing != 0 {
			title = a.tr("编辑名称", "Rename")
		}
		ui.Field(c, title, func() {
			hint := a.tr("输入名称", "Enter name")
			if d.kind == store.GroupLabel {
				hint = a.tr("分组路径，如 生产/华东", "Group path, e.g. Production/East")
			}
			if ui.TextInput(c.Key(d.generation), &d.name).Placeholder(hint).Submitted() {
				a.saveHostLabel()
			}
		})
		errorBanner(c, d.err)
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			label := a.tr("新增", "Add")
			if d.editing != 0 {
				label = a.tr("保存名称", "Save")
				if subtleButton(c, a.tr("取消编辑", "Cancel"), 4, 10).Clicked() {
					d.selectLabel(0, "")
				}
			}
			if glowPrimaryButton(c, label, 4, 10).Clicked() {
				a.saveHostLabel()
			}
			if subtleButton(c, a.tr("关闭", "Close"), 4, 10).Clicked() {
				d.open = false
			}
		})
	})
}
