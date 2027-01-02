package desktopui

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

type memoryPage int

const (
	memoryProfile memoryPage = iota
	memoryHistory
	memoryRunbooks
)

type hostMemoryDialog struct {
	open, broken, confirm bool
	returnToTask          bool
	file                  *memoryFile
	pane                  *SessionTab
	draft                 *memoryDraft
	page                  memoryPage
	query, err            string
	edit                  *hostMemoryEdit
}

// Work on copies until the user confirms. Failed validation or cancelling an
// edit must never mutate the version currently used by an active task.
type hostMemoryEdit struct {
	index               int // -1 for a new entry
	fact                *ai.MemoryFact
	task                *ai.MemoryTask
	book                *ai.Runbook
	facts               []ai.MemoryFact
	keep                []bool
	steps               []bool
	includeTask, enable bool
}

func (a *App) hasStoredHostMemory(hostID int64) bool {
	if !a.unlocked || hostID <= 0 || a.store == nil {
		return false
	}
	ok, err := a.store.HasHostMemory(context.Background(), hostID)
	return err == nil && ok
}

func (a *App) openHostMemory(host store.Host, pane *SessionTab, draft *memoryDraft) {
	if !a.unlocked || a.hostMemory != nil || host.ID <= 0 || a.hasSecurityPromptOpen(a.activeSessionTab()) {
		return
	}
	if pane != nil && (pane != a.activeSessionTab() || !a.canDiagnose(pane) || pane.host.ID != host.ID) {
		return
	}
	file, err := a.readMemory(host)
	if file == nil || err != nil && file.row.ID == 0 {
		a.pushToast(a.tr("主机记忆", "Host memory"), a.memoryError(err), "error")
		return
	}
	d := &hostMemoryDialog{open: true, file: file, pane: pane, draft: draft}
	if err != nil {
		d.broken = true
		d.err = a.memoryError(err)
	} else if draft != nil && (!file.writable || file.row.ID > 0 && !file.row.Enabled) {
		d.draft = nil
		d.returnToTask = file.writable
		if !file.writable {
			d.err = a.memoryError(store.ErrAISettingsChanged)
		}
	} else if draft != nil {
		e := &hostMemoryEdit{index: -1, enable: file.row.Enabled, includeTask: draft.task != nil, facts: slices.Clone(draft.facts)}
		for _, fact := range e.facts {
			e.keep = append(e.keep, fact.Kind != "directory")
		}
		if draft.task != nil {
			task := *draft.task
			e.steps = make([]bool, len(task.Checks)+len(task.Actions))
			for i := range e.steps {
				e.steps[i] = true
			}
			e.task = &task
			d.page = memoryHistory
		}
		if draft.book != nil {
			book := *draft.book
			book.Steps = slices.Clone(book.Steps)
			e.book = &book
			d.page = memoryRunbooks
		}
		d.edit = e
	}
	a.touchActivity()
	a.hostMemory = d
}

func (a *App) closeHostMemory() {
	d := a.hostMemory
	if d == nil {
		return
	}
	if a.hostOpen && d.file != nil && a.hostModal.editingID == d.file.host.ID {
		a.hostModal.hasMemory = d.file.row.ID > 0
	}
	if chat := a.aiChat; chat != nil && chat.pane == d.pane {
		chat.focus = true
	}
	if d.file != nil {
		clear(d.file.row.Data)
	}
	*d = hostMemoryDialog{}
	a.hostMemory = nil
}

func (a *App) renderHostMemory(c *ui.Context) {
	d := a.hostMemory
	if d == nil {
		return
	}
	if !a.unlocked || a.hasSecurityPromptOpen(a.activeSessionTab()) || d.pane != nil && d.pane != a.activeSessionTab() {
		a.closeHostMemory()
		return
	}
	modal := ui.DialogBase(c.Key(d), &d.open, func(backdrop, panel ui.Element) {
		styleModalPanel(c, backdrop, panel, 650)
		panel.MaxHeightPercent(94)
		title := a.tr("主机记忆", "Host memory")
		if d.draft != nil && !d.broken {
			title = a.tr("记住所选内容", "Remember selection")
			if d.edit.book != nil {
				title = a.tr("保存为流程", "Save as runbook")
			}
		}
		a.modalHeader(c, title+" · "+d.file.host.Name, func() { d.open = false })
		errorBanner(c, d.err)
		switch {
		case d.confirm:
			a.renderMemoryRemoval(c, d)
		case d.broken:
			if dangerActionButton(c, a.tr("清空记忆", "Clear memory"), 5, 10).Clicked() {
				d.confirm = true
			}
		case d.edit != nil:
			a.renderMemoryEdit(c, d)
		default:
			a.renderMemoryList(c, d)
		}
	})
	if a.hostMemory == d && (!d.open || modal.Dismissed()) {
		a.closeHostMemory()
	}
}

func (a *App) renderMemoryRemoval(c *ui.Context, d *hostMemoryDialog) {
	label := a.tr("删除所选记录？", "Delete this entry?")
	if d.edit == nil {
		label = a.tr("清除此主机的档案、历史任务和运维流程？", "Clear this host’s profile, task history and runbooks?")
	}
	ui.Text(c, label).TextColor(colors(c).TextPrimary)
	ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
		if subtleButton(c, a.tr("取消", "Cancel"), 5, 10).Clicked() {
			d.confirm = false
			d.err = ""
		}
		if dangerActionButton(c, a.tr("确认删除", "Confirm deletion"), 5, 10).Clicked() {
			a.touchActivity()
			var err error
			if d.edit == nil {
				err = a.clearMemory(d.file)
			} else {
				index := d.edit.index
				next := d.file.clone()
				switch d.page {
				case memoryProfile:
					next.Facts = slices.Delete(next.Facts, index, index+1)
				case memoryHistory:
					next.Tasks = slices.Delete(next.Tasks, index, index+1)
				case memoryRunbooks:
					next.Runbooks = slices.Delete(next.Runbooks, index, index+1)
				}
				err = a.saveMemory(d.file, nil, next, d.file.row.Enabled)
			}
			if err != nil {
				d.err = a.memoryError(err)
				return
			}
			if d.broken {
				d.open = false
				return
			}
			d.confirm, d.edit, d.err = false, nil, ""
		}
	})
}

func (a *App) memoryToggle(c *ui.Context, d *hostMemoryDialog) {
	f := d.file
	enabled := f.row.Enabled
	label := a.tr("启用主机记忆", "Enable host memory")
	if ui.Checkbox(c, &enabled, label).Disabled(!f.writable).Changed() {
		a.touchActivity()
		if err := a.saveMemory(f, nil, f.data, enabled); err != nil {
			d.err = a.memoryError(err)
			return
		}
		d.err = ""
		if enabled && d.returnToTask {
			d.open = false
		}
	}
}

func (a *App) renderMemoryList(c *ui.Context, d *hostMemoryDialog) {
	f := d.file
	if d.returnToTask {
		ui.Text(c, a.tr("主机记忆已停用。请重新启用，再从任务中选择保存。", "Host memory is off. Enable it here, then return to the task to save.")).FillWidth().TextColor(colors(c).TextPrimary)
	}
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		a.memoryToggle(c, d)
		ui.Spacer(c)
		if f.row.ID > 0 && subtleButton(c, a.tr("清空记忆", "Clear memory"), 4, 9).Clicked() {
			d.confirm = true
		}
	})
	if f.row.ID == 0 {
		return
	}
	data := f.data
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.RadioGroup(c, func() {
			ui.Radio(c, &d.page, memoryProfile, a.tr("档案", "Profile"))
			ui.Radio(c, &d.page, memoryHistory, a.tr("历史任务", "Tasks"))
			ui.Radio(c, &d.page, memoryRunbooks, a.tr("运维流程", "Runbooks"))
		}).Row().Gap(14)
		ui.Spacer(c)
		if f.writable && f.row.Enabled && d.page == memoryProfile && subtleButton(c, a.tr("添加档案", "Add fact"), 4, 9).Clicked() {
			d.err = ""
			d.edit = &hostMemoryEdit{index: -1, fact: &ai.MemoryFact{Kind: "environment"}}
		}
	})
	query := a.tr("查找项目或记录", "Find project or entry")
	if ui.TextInput(c.Key("filter"), &d.query).Label(query).Placeholder(query).FillWidth().AutoFocus().Changed() {
		a.touchActivity()
	}
	filter := strings.ToLower(strings.TrimSpace(d.query))
	ui.Scroll(c.Key(d.page)).MinHeight(88).MaxHeight(330).Shrink(1).Gap(4).Children(func() {
		found := false
		row := func(i int, meta ai.MemoryMeta, name, kind string) {
			if filter != "" && !strings.Contains(strings.ToLower(meta.Project+" "+name+" "+kind), filter) {
				return
			}
			found = true
			item := ui.ButtonBase(c.Key(meta.ID)).Label(name).FillWidth().Padding(8, 10).Radius(6).Cursor(ui.CursorPointer)
			styleInventoryRow(c, item, false)
			item.Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
					if meta.Project != "" {
						ui.Text(c, meta.Project).MaxWidth(122).SingleLine().TruncateMiddle().TextColor(colors(c).TextSecondary)
					}
					ui.Text(c, name).Grow(1).Shrink(1).SingleLine().TruncateMiddle().Tooltip(name).TextColor(colors(c).TextPrimary)
					ui.Text(c, kind).FontSize(12).TextColor(colors(c).TextSecondary).SingleLine()
					ui.Icon(c, iconChevronRightSVG).Size(13, 13).TextColor(colors(c).TextMuted)
				})
			})
			if item.Clicked() {
				a.touchActivity()
				d.err = ""
				copy := f.clone()
				d.edit = &hostMemoryEdit{index: i}
				switch d.page {
				case memoryProfile:
					d.edit.fact = &copy.Facts[i]
				case memoryHistory:
					d.edit.task = &copy.Tasks[i]
				case memoryRunbooks:
					d.edit.book = &copy.Runbooks[i]
				}
			}
		}
		switch d.page {
		case memoryProfile:
			for i, entry := range data.Facts {
				row(i, entry.MemoryMeta, entry.Value, a.memoryKind(entry.Kind))
			}
		case memoryHistory:
			for i, entry := range data.Tasks {
				row(i, entry.MemoryMeta, entry.Symptom, entry.At.Local().Format("2006-01-02"))
			}
		case memoryRunbooks:
			for i, entry := range data.Runbooks {
				row(i, entry.MemoryMeta, entry.Name, a.trf("%d 步", "%d steps", len(entry.Steps)))
			}
		}
		if !found {
			text := a.tr("暂无记录", "No entries")
			if filter != "" {
				text = a.tr("无匹配记录", "No matches")
			}
			ui.Text(c, text).TextColor(colors(c).TextSecondary)
		}
	})
}

func (a *App) memoryKind(kind string) string {
	switch kind {
	case "directory":
		return a.tr("项目目录", "Project directory")
	case "deployment":
		return a.tr("部署方式", "Deployment")
	case "convention":
		return a.tr("运维约定", "Convention")
	default:
		return a.tr("环境", "Environment")
	}
}

func (a *App) memorySource(meta ai.MemoryMeta) string {
	source := a.tr("手动录入", "Manual")
	switch meta.Source {
	case "diagnose":
		source = a.tr("单机排查", "Diagnosis")
	case "agent":
		source = "Agent"
	case "task":
		source = a.tr("历史任务", "Task")
	case "runbook":
		source = a.tr("运维流程", "Runbook")
	}
	if meta.At.IsZero() {
		return source
	}
	return fmt.Sprintf("%s · %s", source, meta.At.Local().Format("2006-01-02 15:04"))
}
