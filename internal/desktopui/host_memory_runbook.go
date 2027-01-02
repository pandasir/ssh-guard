package desktopui

import (
	"slices"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/sshproxy"

	"github.com/egoist/mygo/ui"
)

func (a *App) renderMemoryBook(c *ui.Context, book *ai.Runbook, facts []ai.MemoryFact, editable bool) {
	a.memoryField(c, a.tr("流程名称", "Runbook name"), &book.Name, editable, true)
	a.memoryField(c, a.tr("项目", "Project"), &book.Project, editable, false)
	a.memoryField(c, a.tr("适用条件", "When to use"), &book.AppliesTo, editable, false)
	a.memoryField(c, a.tr("变更意图", "Change intent"), &book.Intent, editable, false)
	a.memoryField(c, a.tr("验证标准", "Success criteria"), &book.Verification, editable, false)
	if book.DirectoryID != "" || slices.ContainsFunc(book.Steps, func(s ai.RunbookStep) bool { return s.Check == "directory" || s.Check == "filesystem" }) {
		label := a.tr("使用时填写目录", "Choose directory at use")
		if book.DirectoryID != "" {
			label = a.tr("请重新选择目录", "Choose a new directory")
			for _, f := range facts {
				if f.Kind == "directory" && f.ID == book.DirectoryID {
					label = f.Value
					break
				}
			}
		}
		ui.PopoverMenuButton(c.Key("directory"), label, func(m *ui.Menu) {
			if m.Item(a.tr("使用时填写目录", "Choose directory at use")).Radio(book.DirectoryID == "").Chosen() {
				book.DirectoryID = ""
			}
			for _, f := range facts {
				if f.Kind == "directory" && m.Item(f.Value).ID(f.ID).Radio(f.ID == book.DirectoryID).Chosen() {
					book.DirectoryID = f.ID
				}
			}
		}).Disabled(!editable).Label(a.tr("目录引用", "Directory reference")).Tooltip(label).MaxWidth(540)
	}
	for i := range book.Steps {
		if a.renderMemoryStep(c.Key(i), book, i, editable) {
			book.Steps = slices.Delete(book.Steps, i, i+1)
			for j := range book.Steps {
				if book.Steps[j].After > i+1 {
					book.Steps[j].After--
				}
			}
			return
		}
	}
	if editable && len(book.Steps) < 8 {
		ui.PopoverMenuButton(c.Key("add-step"), a.tr("添加检查", "Add check"), func(menu *ui.Menu) {
			for _, check := range []string{"resources", "processes", "service", "container", "filesystem", "directory", "log", "config"} {
				if slices.ContainsFunc(book.Steps, func(s ai.RunbookStep) bool { return s.Check == check }) {
					continue
				}
				if menu.Item(a.agentCheckTitle(check)).Chosen() {
					book.Steps = append(book.Steps, ai.RunbookStep{Check: check, Condition: "always", Stop: true})
				}
			}
		})
	}
	ui.Text(c, a.memorySource(book.MemoryMeta)).FontSize(12).TextColor(colors(c).TextSecondary)
}

func (a *App) memoryCondition(key string) string {
	switch key {
	case "http_502":
		return a.tr("502 次数 ≥", "502 count ≥")
	case "disk_percent":
		return a.tr("磁盘 % ≥", "Disk % ≥")
	case "inode_percent":
		return "inode % ≥"
	case "cpu_percent":
		return "CPU % ≥"
	case "memory_percent":
		return a.tr("内存 % ≥", "Memory % ≥")
	default:
		return a.tr("成功", "Succeeded")
	}
}

// Dependencies follow the checks when the user moves a step. The adjacent
// pair can trade places only if the second does not require the first.
func swapMemorySteps(steps []ai.RunbookStep, first int) {
	if first < 0 || first+1 >= len(steps) || steps[first+1].After == first+1 {
		return
	}
	steps[first], steps[first+1] = steps[first+1], steps[first]
	for i := range steps {
		switch steps[i].After {
		case first + 1:
			steps[i].After++
		case first + 2:
			steps[i].After--
		}
	}
}

func (a *App) renderMemoryStep(c *ui.Context, book *ai.Runbook, index int, editable bool) bool {
	step := &book.Steps[index]
	remove := false
	ui.Column(c).FillWidth().Padding(9, 10).Gap(6).Radius(6).Background(colors(c).InputBg).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, a.trf("%d. %s", "%d. %s", index+1, a.agentCheckTitle(step.Check))).Grow(1).TextColor(colors(c).TextPrimary)
			ui.Checkbox(c, &step.Stop, a.tr("失败时停止", "Stop on failure")).Disabled(!editable)
			if editable {
				dependent := slices.ContainsFunc(book.Steps, func(s ai.RunbookStep) bool { return s.After == index+1 })
				label := a.trf("第 %d 步的操作", "Actions for step %d", index+1)
				iconToolButton(c, iconMoreSVG, label, false).PopoverMenuButton(func(m *ui.Menu) {
					if m.Item(a.tr("上移", "Move up")).Disabled(index == 0 || step.After == index).Chosen() {
						swapMemorySteps(book.Steps, index-1)
					}
					if m.Item(a.tr("下移", "Move down")).Disabled(index+1 >= len(book.Steps) || book.Steps[index+1].After == index+1).Chosen() {
						swapMemorySteps(book.Steps, index)
					}
					remove = m.Item(a.tr("移除检查", "Remove check")).Disabled(dependent).Chosen()
				})
			}
		})
		if index == 0 {
			return
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			label := a.tr("始终检查", "Always")
			if step.After > 0 && step.After <= index {
				label = a.trf("第 %d 步", "Step %d", step.After)
			}
			ui.PopoverMenuButton(c.Key("after"), label, func(menu *ui.Menu) {
				if menu.Item(a.tr("始终检查", "Always")).Radio(step.After == 0).Chosen() {
					step.After, step.Condition, step.Threshold = 0, "always", 0
				}
				for j, prev := range book.Steps[:index] {
					if menu.Item(a.trf("第 %d 步 · %s", "Step %d · %s", j+1, a.agentCheckTitle(prev.Check))).Radio(step.After == j+1).Chosen() && step.After != j+1 {
						step.After, step.Condition, step.Threshold = j+1, "success", 0
					}
				}
			}).Disabled(!editable).Label(a.trf("第 %d 步的前置检查", "Prerequisite for step %d", index+1))
			if step.After <= 0 || step.After > index {
				return
			}
			prior := book.Steps[step.After-1].Check
			ui.PopoverMenuButton(c.Key("condition"), a.memoryCondition(step.Condition), func(menu *ui.Menu) {
				for _, key := range []string{"success", "http_502", "disk_percent", "inode_percent", "cpu_percent", "memory_percent"} {
					if key != "success" && !sshproxy.AgentFactAllowed(prior, key, 1) {
						continue
					}
					if menu.Item(a.memoryCondition(key)).Radio(step.Condition == key).Chosen() && key != step.Condition {
						step.Condition = key
						switch key {
						case "success":
							step.Threshold = 0
						case "http_502":
							step.Threshold = 1
						default:
							step.Threshold = 90
						}
					}
				}
			}).Disabled(!editable).Label(a.trf("第 %d 步的触发条件", "Condition for step %d", index+1))
			if step.Condition != "success" {
				value, limit := float64(step.Threshold), 100.0
				if step.Condition == "http_502" {
					limit = sshproxy.MaxDiagnosticOutputBytes
				}
				if ui.NumberInput(c.Key(step.Condition), &value, 1, limit, 1).Label(a.trf("第 %d 步的阈值", "Threshold for step %d", index+1)).Disabled(!editable).Changed() {
					step.Threshold = int64(value)
				}
			}
		})
	})
	return remove
}
