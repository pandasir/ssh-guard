package desktopui

import (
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

func (a *App) renderInventoryFilters(c *ui.Context) {
	hasFilter := a.groupFilter != 0 || a.tagFilter != 0 || strings.TrimSpace(a.hostQuery) != ""
	ui.Row(c).Padding(2, 12, 6, 12).Gap(5).AlignItems(ui.Center).Children(func() {
		if len(a.hostGroups) > 0 {
			ui.Box(c).Grow(1).Shrink(1).Children(func() {
				defaults := []store.HostLabel{{Name: "所有分组"}, {ID: ungroupedHostFilter, Name: "未分组"}}
				if labelPicker(c.Key("group-filter"), &a.groupFilter, defaults, a.hostGroups) {
					a.touchActivity()
				}
			})
		}
		if len(a.hostTags) > 0 {
			ui.Box(c).Grow(1).Shrink(1).Children(func() {
				if labelPicker(c.Key("tag-filter"), &a.tagFilter, []store.HostLabel{{Name: "所有标签"}}, a.hostTags) {
					a.touchActivity()
				}
			})
		}
		if hasFilter {
			if subtleButton(c, "清除", 4, 8).Clicked() {
				a.touchActivity()
				a.groupFilter = 0
				a.tagFilter = 0
				a.hostQuery = ""
			}
		}
		manageBtnLabel := "⚙"
		if len(a.hostGroups) == 0 && len(a.hostTags) == 0 {
			manageBtnLabel = "管理分组和标签"
		}
		if subtleButton(c, manageBtnLabel, 4, 9).Label("管理分组和标签").Clicked() {
			a.touchActivity()
			a.closeSiblingModals()
			a.hostLabels = hostLabelDialog{open: true}
		}
	})
}

func (a *App) renderHostFormLabels(c *ui.Context, form *hostFormState) {
	if len(a.hostGroups) > 0 {
		ui.Field(c, "分组", func() {
			labelPicker(c.Key("host-group"), &form.groupID, []store.HostLabel{{Name: "未分组"}}, a.hostGroups)
		})
	} else {
		ui.Text(c, "暂无分组，可在侧边栏筛选栏中管理分组和标签。").FontSize(12).TextColor(colTextDim)
	}
	if len(a.hostTags) > 0 {
		ui.Field(c, "标签", func() {
			ui.Row(c).Wrap().Gap(6).Children(func() {
				for _, tag := range a.hostTags {
					selected := slices.Contains(form.tagIDs, tag.ID)
					chip := ui.ButtonBase(c.Key(fmt.Sprintf("host-tag-%d", tag.ID))).Padding(4, 10).Radius(999).Cursor(ui.CursorPointer)
					bg, border, fg := colInputBg, colBorder, colTextSecondary
					if selected {
						bg = ui.RGBA(59, 130, 246, 0.20)
						border = ui.RGBA(96, 165, 250, 0.55)
						fg = colAccentText
					} else if chip.Hovered() {
						bg = colSurfaceBtnHover
						border = colBorderStrong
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
		d.err = "无法保存名称，请检查它是否为空或已被使用。"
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
	ui.DialogBase(c, &d.open, func(backdrop, panel ui.Element) {
		styleModalPanel(backdrop, panel, 440)
		panel.MaxHeight(560)
		ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "分组和标签").FontSize(16).Bold().TextColor(colTextPrimary)
			if subtleButton(c, "×", 2, 8).Clicked() {
				d.open = false
			}
		})
		previous := d.kind
		ui.RadioGroup(c, func() {
			ui.Radio(c, &d.kind, store.GroupLabel, "分组")
			ui.Radio(c, &d.kind, store.TagLabel, "标签")
		}).Row().Gap(12)
		if d.kind != previous {
			d.selectLabel(0, "")
		}
		labels := a.hostGroups
		emptyMsg := "暂无分组，可在下方新增。"
		if d.kind == store.TagLabel {
			labels = a.hostTags
			emptyMsg = "暂无标签，可在下方新增。"
		}
		ui.Scroll(c.Key("labels-list")).MaxHeight(240).Gap(5).Children(func() {
			if len(labels) == 0 {
				ui.Box(c).Padding(12, 10).Radius(7).Background(colInputBg).Border(1, colBorder).Children(func() {
					ui.Text(c, emptyMsg).FontSize(12).TextColor(colTextDim)
				})
				return
			}
			for _, label := range labels {
				activeLabel := label.ID == d.editing
				rowBg := colInputBg
				rowBorder := colBorder
				if activeLabel {
					rowBg = ui.RGBA(59, 130, 246, 0.14)
					rowBorder = ui.RGBA(96, 165, 250, 0.45)
				}
				ui.Row(c.Key(label.ID)).AlignItems(ui.Center).Gap(8).Padding(5, 8).Radius(7).Background(rowBg).Border(1, rowBorder).Children(func() {
					ui.Text(c, label.Name).Grow(1).SingleLine().TextColor(colTextPrimary)
					if subtleButton(c, "重命名", 3, 9).Clicked() {
						d.selectLabel(label.ID, label.Name)
					}
					if dangerActionButton(c, "删除", 3, 9).Clicked() {
						d.deleting = label
					}
				})
			}
		})
		if d.deleting.ID != 0 {
			ui.Text(c, fmt.Sprintf("删除 %q？主机和凭据会保留。", d.deleting.Name)).TextColor(colWarn)
			ui.Row(c).Gap(5).Children(func() {
				if subtleButton(c, "取消删除", 4, 10).Clicked() {
					d.deleting = store.HostLabel{}
				}
				if dangerActionButton(c, "确认删除", 4, 10).Clicked() {
					a.deleteHostLabel()
				}
			})
		}
		title := "新增名称"
		if d.editing != 0 {
			title = "编辑名称"
		}
		ui.Field(c, title, func() {
			if ui.TextInput(c.Key(d.generation), &d.name).Placeholder("输入名称").Submitted() {
				a.saveHostLabel()
			}
		})
		if d.err != "" {
			ui.Text(c, d.err).TextColor(colDanger)
		}
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			label := "新增"
			if d.editing != 0 {
				label = "保存名称"
				if subtleButton(c, "取消编辑", 4, 10).Clicked() {
					d.selectLabel(0, "")
				}
			}
			if glowPrimaryButton(c, label, 4, 10).Clicked() {
				a.saveHostLabel()
			}
			if subtleButton(c, "关闭", 4, 10).Clicked() {
				d.open = false
			}
		})
	})
}
