package desktopui

import (
	"reflect"
	"slices"

	"ssh-guard/internal/ai"

	"github.com/egoist/mygo/ui"
)

func (a *App) memoryField(c *ui.Context, label string, value *string, editable, focus bool) {
	ui.Row(c.Key(value)).AlignItems(ui.Center).Gap(10).Children(func() {
		caption := ui.Text(c, label).Width(116).FontSize(13).TextColor(colors(c).TextSecondary)
		if !editable {
			ui.Text(c, *value).Grow(1).Shrink(1).TextColor(colors(c).TextPrimary)
			return
		}
		field := ui.TextInput(c, value).Label(label).LabelledBy(caption).Grow(1).MinWidth(0)
		if focus {
			field.AutoFocus()
		}
		if field.Changed() {
			a.touchActivity()
		}
	})
}

func (a *App) renderMemoryEdit(c *ui.Context, d *hostMemoryDialog) {
	e, f := d.edit, d.file
	if d.draft != nil && !f.row.Enabled {
		ui.Checkbox(c, &e.enable, a.tr("启用主机记忆", "Enable host memory")).Disabled(!f.writable)
	}
	editable := f.writable && (f.row.Enabled || d.draft != nil && f.row.ID == 0)
	ui.Scroll(c.Key(e)).Shrink(1).Gap(9).Children(func() {
		switch {
		case e.fact != nil:
			a.renderMemoryFact(c, e.fact, editable)
		case e.task != nil:
			if d.draft != nil {
				ui.Checkbox(c.Key("use-task"), &e.includeTask, a.tr("保存任务记录", "Save task record"))
			}
			a.renderMemoryTask(c, e, editable && (e.includeTask || d.draft == nil))
		case e.book != nil:
			a.renderMemoryBook(c, e.book, f.data.Facts, editable)
		}
		for i := range e.facts {
			fact := &e.facts[i]
			label := a.memoryKind(fact.Kind)
			ui.Row(c.Key(fact)).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Checkbox(c, &e.keep[i], label).MinWidth(116)
				if ui.TextInput(c, &fact.Value).Label(label).Grow(1).MinWidth(0).Disabled(!editable).Changed() {
					a.touchActivity()
				}
			})
		}
	})
	if d.draft == nil && e.index >= 0 && editable {
		a.renderMemoryActions(c, d)
	}
	if d.edit != e || d != a.hostMemory {
		return
	}
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		if e.index >= 0 && dangerActionButton(c, a.tr("删除", "Delete"), 5, 10).Clicked() {
			d.confirm = true
		}
		ui.Spacer(c)
		if subtleButton(c, a.tr("取消", "Cancel"), 5, 10).Clicked() {
			if d.draft != nil {
				d.open = false
			} else {
				d.edit, d.err = nil, ""
			}
			return
		}
		if !editable {
			return
		}
		title := a.tr("保存", "Save")
		if d.draft != nil {
			title = a.tr("保存所选", "Save selected")
		}
		if applyDisabledButton(glowPrimaryButton(c, title, 5, 14), !f.row.Enabled && !e.enable).Clicked() {
			a.saveMemoryEdit(d)
		}
	})
}

func (a *App) renderMemoryFact(c *ui.Context, f *ai.MemoryFact, editable bool) {
	ui.RadioGroup(c, func() {
		for _, kind := range []string{"environment", "directory", "deployment", "convention"} {
			ui.Radio(c.Key(kind), &f.Kind, kind, a.memoryKind(kind)).Disabled(!editable)
		}
	}).Row().Gap(12)
	a.memoryField(c, a.tr("内容", "Value"), &f.Value, editable, true)
	a.memoryField(c, a.tr("项目", "Project"), &f.Project, editable, false)
	if !f.At.IsZero() {
		ui.Text(c, a.memorySource(f.MemoryMeta)).FontSize(12).TextColor(colors(c).TextSecondary)
	}
}

func (a *App) memoryStatus(status string) string {
	switch status {
	case "unverified", "success", "failed", "unknown":
		return a.repairStatus(status)
	case "partial":
		return a.tr("部分结果", "Partial")
	case "audit_incomplete":
		return a.tr("审计未完成", "Audit incomplete")
	default:
		return ai.FleetStatusText(status, a.isEnglish())
	}
}

func (a *App) renderMemoryTask(c *ui.Context, e *hostMemoryEdit, editable bool) {
	t := e.task
	a.memoryField(c, a.tr("症状", "Symptom"), &t.Symptom, editable, true)
	a.memoryField(c, a.tr("项目", "Project"), &t.Project, editable, false)
	if t.Service != "" {
		a.memoryField(c, a.tr("服务", "Service"), &t.Service, false, false)
	}
	a.memoryField(c, a.tr("推测", "Hypothesis"), &t.Hypothesis, editable, false)
	a.memoryField(c, a.tr("补注", "Notes"), &t.Note, editable, false)
	step := func(i int, name, value string) {
		if e.index >= 0 {
			a.memoryField(c, name, &value, false, false)
			return
		}
		ui.Row(c.Key(i)).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Checkbox(c, &e.steps[i], name).Disabled(!editable).Label(a.trf("保留第 %d 项", "Keep item %d", i+1))
			ui.Text(c, value).Grow(1).Shrink(1).TextColor(colors(c).TextPrimary)
		})
	}
	for i, check := range t.Checks {
		step(i, a.agentCheckTitle(check.Name), a.memoryCheckText(check))
	}
	for i, action := range t.Actions {
		step(len(t.Checks)+i, a.repairStepTitle(action.Kind), a.memoryStatus(action.Status))
	}
	value := a.memoryStatus(t.Verification)
	a.memoryField(c, a.tr("验证结果", "Verification"), &value, false, false)
	ui.Text(c, a.memorySource(t.MemoryMeta)).FontSize(12).TextColor(colors(c).TextSecondary)
}

func (a *App) renderMemoryActions(c *ui.Context, d *hostMemoryDialog) {
	e := d.edit
	var id string
	var changed bool
	switch {
	case e.task != nil:
		id = e.task.ID
		changed = !reflect.DeepEqual(*e.task, d.file.data.Tasks[e.index])
	case e.book != nil:
		id = e.book.ID
		changed = !reflect.DeepEqual(*e.book, d.file.data.Runbooks[e.index])
	default:
		return
	}
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		if e.task != nil && len(e.task.Checks) > 0 && applyDisabledButton(subtleButton(c, a.tr("保存为流程", "Save as runbook"), 4, 10), changed).Clicked() {
			book := ai.NewRunbook(*e.task)
			d.page, d.err = memoryRunbooks, ""
			d.edit = &hostMemoryEdit{index: -1, book: &book}
			return
		}
		if d.pane == nil || d.pane.agent != nil || d.pane.repair != nil {
			return
		}
		ui.Spacer(c)
		if e.book != nil && applyDisabledButton(subtleButton(c, a.tr("限时观察", "Observe"), 4, 10), changed).Clicked() {
			a.openRunbookObservation(d, *e.book)
			return
		}
		for _, mode := range []struct{ key, label string }{{"ask", a.tr("问答", "Ask")}, {"diagnose", a.tr("复查", "Diagnose")}, {"agent", "Agent"}} {
			if mode.key != "ask" && e.task != nil && len(e.task.Checks) == 0 {
				continue
			}
			if applyDisabledButton(subtleButton(c.Key(mode.key), mode.label, 4, 10), changed).Clicked() {
				if err := a.useMemory(d.file, d.pane, id, mode.key); err != nil {
					d.err = a.memoryError(err)
				}
				return
			}
		}
	})
}

func (a *App) saveMemoryEdit(d *hostMemoryDialog) {
	e := d.edit
	next := d.file.clone()
	switch {
	case e.fact != nil:
		if e.index < 0 {
			next.Facts = append(next.Facts, *e.fact)
		} else {
			next.Facts[e.index] = *e.fact
		}
	case e.task != nil:
		if e.index >= 0 {
			next.Tasks[e.index] = *e.task
		} else if e.includeTask {
			task := *e.task
			task.Checks, task.Actions = nil, nil
			for i, check := range e.task.Checks {
				if e.steps[i] {
					task.Checks = append(task.Checks, check)
				}
			}
			for i, action := range e.task.Actions {
				if e.steps[len(e.task.Checks)+i] {
					task.Actions = append(task.Actions, action)
				}
			}
			if len(task.Checks)+len(task.Actions) == 0 {
				d.err = a.tr("请保留至少一项检查或操作。", "Keep at least one check or action.")
				return
			}
			next.Tasks = append(next.Tasks, task)
		}
	case e.book != nil:
		if e.index < 0 {
			next.Runbooks = append(next.Runbooks, *e.book)
		} else {
			next.Runbooks[e.index] = *e.book
		}
	}
	for i, fact := range e.facts {
		if e.keep[i] {
			if e.task != nil {
				fact.Project = e.task.Project
			}
			next.Facts = append(next.Facts, fact)
		}
	}
	if d.draft != nil && !e.includeTask && !slices.Contains(e.keep, true) && e.book == nil {
		d.err = a.tr("请选择要保存的内容。", "Select an entry to save.")
		return
	}
	if err := a.saveMemory(d.file, d.draft, next, true); err != nil {
		d.err = a.memoryError(err)
		return
	}
	if d.draft != nil {
		d.open = false
		return
	}
	d.edit, d.query, d.err = nil, "", ""
}
