package desktopui

import (
	"context"
	"fmt"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

type guardRulesDialog struct {
	open               bool
	rules              []store.GuardRule
	actions            map[string]string
	exceptions         map[string]bool
	hostID, editingID  int64
	name, pattern, err string
	confirm            bool
}

func (a *App) openGuardRules() {
	if !a.unlocked || a.vaultDialog != nil {
		return
	}
	a.closeSiblingModals()
	d := &guardRulesDialog{open: true, actions: make(map[string]string), exceptions: make(map[string]bool)}
	a.guardRules = d
	a.reloadGuardRules(d)
}

func (a *App) closeGuardRules() {
	if a.guardRules == nil {
		return
	}
	a.guardRules.pattern, a.guardRules.name = "", ""
	for i := range a.guardRules.rules {
		a.guardRules.rules[i].Pattern = ""
	}
	a.guardRules = nil
}

func (a *App) reloadGuardRules(d *guardRulesDialog) {
	rules, err := a.store.ListGuardRules(context.Background(), a.vault)
	if err != nil {
		d.err = err.Error()
		return
	}
	actions, err := a.store.GuardBuiltinActions(context.Background())
	if err != nil {
		d.err = err.Error()
		return
	}
	exceptions, err := a.store.GuardExceptions(context.Background(), d.hostID)
	if err != nil {
		d.err = err.Error()
		return
	}
	d.rules, d.actions, d.exceptions = rules, actions, exceptions
	d.err = ""
}

func (a *App) saveGuardRule(d *guardRulesDialog) {
	action := "block"
	if d.confirm {
		action = "confirm"
	}
	err := a.store.SaveGuardRule(context.Background(), a.vault, store.GuardRule{ID: d.editingID, Name: d.name, Pattern: d.pattern, Action: action})
	if err != nil {
		d.err = err.Error()
		return
	}
	d.editingID, d.name, d.pattern, d.confirm = 0, "", "", false
	a.reloadGuardRules(d)
}

func (a *App) renderGuardRules(c *ui.Context) {
	d := a.guardRules
	if d == nil {
		return
	}
	palette := colors(c)
	modal := ui.DialogBase(c, &d.open, func(backdrop, panel ui.Element) {
		styleModalPanel(c, backdrop, panel, 760)
		panel.MaxHeight(620)
		modalHeader(c, a.tr("命令守卫规则", "Command Guard Rules"), a.closeGuardRules)
		ui.Text(c, a.tr("策略修改在下次连接生效。硬阻断优先于确认放行。", "Changes apply to new connections. Hard blocks take precedence over confirmation.")).FontSize(12).TextColor(palette.TextMuted)
		ui.Scroll(c.Key("guard-rules-scroll")).MaxHeight(410).Gap(7).Children(func() {
			ui.Text(c, a.tr("内置规则", "Built-in Rules")).Bold().TextColor(palette.TextPrimary)
			for _, rule := range sshproxy.BuiltinGuardRules {
				selected := d.actions[rule.ID] == "confirm"
				if ui.Checkbox(c.Key("builtin-"+rule.ID), &selected, rule.Name+a.tr(" · 允许确认放行", " · Allow confirmation")).Changed() {
					action := "block"
					if selected {
						action = "confirm"
					}
					if err := a.store.SetGuardBuiltinAction(context.Background(), a.vault, rule.ID, action); err != nil {
						d.err = err.Error()
					} else {
						d.actions[rule.ID] = action
					}
				}
			}
			ui.Text(c, a.tr("自定义规则", "Custom Rules")).Bold().TextColor(palette.TextPrimary)
			for _, rule := range d.rules {
				rule := rule
				ui.Row(c.Key(fmt.Sprintf("custom-%d", rule.ID))).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, rule.Name).Grow(1).SingleLine()
					if subtleButton(c, a.tr("编辑", "Edit"), 3, 8).Clicked() {
						d.editingID, d.name, d.pattern, d.confirm = rule.ID, rule.Name, rule.Pattern, rule.Action == "confirm"
					}
					if dangerActionButton(c, a.tr("删除", "Delete"), 3, 8).Clicked() {
						if err := a.store.DeleteGuardRule(context.Background(), a.vault, rule.ID); err != nil {
							d.err = err.Error()
						} else {
							a.reloadGuardRules(d)
						}
					}
				})
			}
			ui.Field(c, a.tr("规则名称", "Rule Name"), func() { ui.TextInput(c.Key("guard-rule-name"), &d.name) })
			ui.Field(c, a.tr("正则表达式", "Regex Pattern"), func() { ui.TextInput(c.Key("guard-rule-pattern"), &d.pattern) })
			ui.Checkbox(c.Key("guard-rule-confirm"), &d.confirm, a.tr("命中时允许确认放行", "Allow one-time confirmation on match"))
			ui.Row(c).Gap(8).Children(func() {
				if glowPrimaryButton(c, a.tr("保存规则", "Save Rule"), 4, 10).Clicked() {
					a.saveGuardRule(d)
				}
				if d.editingID != 0 && subtleButton(c, a.tr("取消编辑", "Cancel"), 4, 10).Clicked() {
					d.editingID, d.name, d.pattern, d.confirm = 0, "", "", false
				}
			})
			ui.Text(c, a.tr("按主机豁免规则", "Host Exceptions")).Bold().TextColor(palette.TextPrimary)
			hosts := make([]store.HostLabel, 0, len(a.hosts))
			for _, host := range a.hosts {
				hosts = append(hosts, store.HostLabel{ID: host.ID, Name: host.Name})
			}
			if labelPicker(c.Key("guard-exempt-host"), &d.hostID, []store.HostLabel{{Name: a.tr("选择主机", "Select Host")}}, hosts) {
				a.reloadGuardRules(d)
			}
			if d.hostID != 0 {
				for _, rule := range sshproxy.BuiltinGuardRules {
					a.renderGuardException(c, d, rule.ID, rule.Name)
				}
				for _, rule := range d.rules {
					a.renderGuardException(c, d, fmt.Sprintf("custom:%d", rule.ID), rule.Name)
				}
			}
		})
		errorBanner(c, d.err)
	})
	if modal.Dismissed() && a.guardRules == d {
		a.closeGuardRules()
	}
}

func (a *App) renderGuardException(c *ui.Context, d *guardRulesDialog, id, name string) {
	exempt := d.exceptions[id]
	if ui.Checkbox(c.Key("exception-"+id), &exempt, name).Changed() {
		if err := a.store.SetGuardException(context.Background(), a.vault, d.hostID, id, exempt); err != nil {
			d.err = err.Error()
		} else {
			d.exceptions[id] = exempt
		}
	}
}
