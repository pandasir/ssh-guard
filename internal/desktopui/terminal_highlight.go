package desktopui

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync/atomic"

	"ssh-guard/internal/privatefile"
	"ssh-guard/internal/termhighlight"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
)

// terminalHighlightTarget is satisfied by the patched MyGo terminal without
// naming patch-only types in ssh-guard packages.
type terminalHighlightTarget interface {
	SetHighlightFunc(
		versionFn func() uint64,
		allowAltFn func() bool,
		scanFn func(text string, colOfByte []int, emit func(startCol, endCol int, colorSlot, bgSlot, flags uint8)),
	)
	InvalidateHighlight()
}

type highlightSnapshot struct {
	engine         *termhighlight.Engine
	version        uint64
	allowAltScreen bool
}

type paneHighlighter struct {
	snap atomic.Pointer[highlightSnapshot]
}

func newPaneHighlighter(engine *termhighlight.Engine, version uint64, allowAlt bool) *paneHighlighter {
	h := &paneHighlighter{}
	h.update(engine, version, allowAlt)
	return h
}

func (h *paneHighlighter) update(engine *termhighlight.Engine, version uint64, allowAlt bool) {
	h.snap.Store(&highlightSnapshot{
		engine:         engine,
		version:        version,
		allowAltScreen: allowAlt,
	})
}

func (h *paneHighlighter) bind(term *terminal.Terminal) {
	if term == nil {
		return
	}
	target, ok := any(term).(terminalHighlightTarget)
	if !ok {
		return
	}
	var scratch []termhighlight.Span
	target.SetHighlightFunc(
		func() uint64 {
			if s := h.snap.Load(); s != nil {
				return s.version
			}
			return 0
		},
		func() bool {
			if s := h.snap.Load(); s != nil {
				return s.allowAltScreen
			}
			return false
		},
		func(text string, colOfByte []int, emit func(startCol, endCol int, colorSlot, bgSlot, flags uint8)) {
			s := h.snap.Load()
			if s == nil || s.engine == nil {
				return
			}
			scratch = s.engine.HighlightLine(text, colOfByte, scratch[:0])
			for _, sp := range scratch {
				var flags uint8
				if sp.Style.Bold {
					flags |= 1
				}
				if sp.Style.Italic {
					flags |= 2
				}
				if sp.Style.Underline {
					flags |= 4
				}
				if sp.Style.OverrideFG {
					flags |= 8
				}
				if sp.Style.OverrideBG {
					flags |= 16
				}
				if sp.Style.Dim {
					flags |= 32
				}
				emit(sp.StartCol, sp.EndCol, sp.Style.ColorSlot, sp.Style.BgSlot, flags)
			}
		},
	)
}

func (a *App) reloadHighlightConfig() {
	if a.store == nil {
		a.highlightRules = nil
		a.tagHighlightMap = nil
		a.refreshAllTabHighlighters()
		return
	}
	if rules, err := a.store.ListHighlightRules(); err == nil {
		a.highlightRules = rules
	}
	if tagMap, err := a.store.TagHighlightSchemeMap(); err == nil {
		a.tagHighlightMap = tagMap
	}
	a.refreshAllTabHighlighters()
}

func (a *App) hostTagNames(tagIDs []int64) []string {
	if len(tagIDs) == 0 || len(a.hostTags) == 0 {
		return nil
	}
	names := make([]string, 0, len(tagIDs))
	for _, id := range tagIDs {
		for _, tag := range a.hostTags {
			if tag.ID == id {
				names = append(names, tag.Name)
				break
			}
		}
	}
	return names
}

func (a *App) resolveTabHighlightScheme(tab *SessionTab) string {
	globalScheme := termhighlight.NormalizeScheme(a.termPrefs.HighlightScheme)
	if tab == nil {
		return globalScheme
	}
	if tab.kind == tabKindLocal {
		return termhighlight.ResolveEffectiveScheme(tab.highlightOverride, "", nil, nil, globalScheme)
	}
	return termhighlight.ResolveEffectiveScheme(
		tab.highlightOverride,
		tab.host.HighlightScheme,
		a.hostTagNames(tab.host.TagIDs),
		a.tagHighlightMap,
		globalScheme,
	)
}

func (a *App) attachTabHighlighter(tab *SessionTab) {
	if tab == nil || tab.term == nil {
		return
	}
	scheme := a.resolveTabHighlightScheme(tab)
	eng := termhighlight.CompileEngine(scheme, a.highlightRules)
	ver := a.highlightVer.Add(1)
	if tab.highlighter == nil {
		tab.highlighter = newPaneHighlighter(eng, ver, a.termPrefs.HighlightAltScreen)
	} else {
		tab.highlighter.update(eng, ver, a.termPrefs.HighlightAltScreen)
	}
	tab.highlighter.bind(tab.term)
}

func (a *App) refreshTabHighlighter(tab *SessionTab) {
	if tab == nil || tab.term == nil {
		return
	}
	scheme := a.resolveTabHighlightScheme(tab)
	eng := termhighlight.CompileEngine(scheme, a.highlightRules)
	ver := a.highlightVer.Add(1)
	if tab.highlighter == nil {
		tab.highlighter = newPaneHighlighter(eng, ver, a.termPrefs.HighlightAltScreen)
		tab.highlighter.bind(tab.term)
		return
	}
	tab.highlighter.update(eng, ver, a.termPrefs.HighlightAltScreen)
	if target, ok := any(tab.term).(terminalHighlightTarget); ok {
		target.InvalidateHighlight()
	}
}

func (a *App) refreshAllTabHighlighters() {
	for _, tab := range a.tabs {
		a.refreshTabHighlighter(tab)
	}
}

func (a *App) toggleActiveTabHighlight() {
	tab := a.activeSessionTab()
	if !a.unlocked || tab == nil || tab.term == nil || tab.closing || a.hasBlockingModal(tab) {
		return
	}
	a.touchActivity()
	cur := a.resolveTabHighlightScheme(tab)
	if cur != termhighlight.SchemeOff {
		tab.highlightOverride = termhighlight.SchemeOff
	} else {
		// Restore inherited scheme if it is non-off; otherwise activate Linux preset.
		tab.highlightOverride = ""
		if a.resolveTabHighlightScheme(tab) == termhighlight.SchemeOff {
			tab.highlightOverride = termhighlight.SchemeLinux
		}
	}
	a.refreshTabHighlighter(tab)
	a.terminalFocus = tab.term
	a.syncAppMenu()
}

func (a *App) setActiveTabHighlightScheme(schemeID string) {
	tab := a.activeSessionTab()
	if !a.unlocked || tab == nil || tab.term == nil || tab.closing || a.hasBlockingModal(tab) {
		return
	}
	a.touchActivity()
	tab.highlightOverride = termhighlight.NormalizeBindingScheme(schemeID)
	a.refreshTabHighlighter(tab)
	a.terminalFocus = tab.term
	a.syncAppMenu()
}

// --- Highlight scheme option helpers ---

func (a *App) highlightSchemeLabel(id string) string {
	switch termhighlight.NormalizeScheme(id) {
	case termhighlight.SchemeLogs:
		return a.tr("日志", "Logs")
	case termhighlight.SchemeNetwork:
		return a.tr("网络设备", "Network")
	case termhighlight.SchemeOff:
		return a.tr("关闭", "Off")
	default:
		return "Linux / Shell"
	}
}

func (a *App) highlightSchemeIDByLabel(label string) string {
	for _, item := range termhighlight.BuiltinSchemes {
		if a.highlightSchemeLabel(item.ID) == label {
			return item.ID
		}
	}
	return termhighlight.SchemeLinux
}

func (a *App) highlightOptions(inherit bool) []string {
	opts := make([]string, 0, len(termhighlight.BuiltinSchemes)+1)
	if inherit {
		opts = append(opts, a.hostHighlightLabel(termhighlight.SchemeInherit))
	}
	for _, item := range termhighlight.BuiltinSchemes {
		opts = append(opts, a.highlightSchemeLabel(item.ID))
	}
	return opts
}

func (a *App) hostHighlightLabel(id string) string {
	if termhighlight.NormalizeBindingScheme(id) == termhighlight.SchemeInherit {
		return a.tr("跟随全局 / 标签", "Use Global or Tag Setting")
	}
	return a.highlightSchemeLabel(id)
}

func (a *App) hostHighlightIDByLabel(label string) string {
	if label == a.hostHighlightLabel(termhighlight.SchemeInherit) {
		return termhighlight.SchemeInherit
	}
	return a.highlightSchemeIDByLabel(label)
}

// --- Custom Highlight Rules & Tag Bindings Modal ---

type highlightRulesDialog struct {
	open       bool
	activeTab  int // 0 = 自定义规则, 1 = 标签方案绑定
	editingID  int64
	name       string
	pattern    string
	matchMode  string
	ignoreCase bool
	scope      string
	colorSlot  string
	bold       bool
	italic     bool
	underline  bool
	dim        bool
	overrideFG bool
	priority   string
	enabled    bool
	err        string
	info       string
	busyIO     bool
}

func (a *App) openHighlightRulesModal() {
	if !a.unlocked {
		return
	}
	a.touchActivity()
	a.closeSiblingModals()
	a.reloadHighlightConfig()
	d := &highlightRulesDialog{open: true}
	d.resetEditor()
	a.highlightModal = d
}

func (a *App) closeHighlightRulesModal() {
	a.highlightModal = nil
}

func (d *highlightRulesDialog) resetEditor() {
	d.editingID = 0
	d.name = ""
	d.pattern = ""
	d.matchMode = termhighlight.MatchModeLiteral
	d.ignoreCase = true
	d.scope = termhighlight.SchemeAll
	d.colorSlot = termhighlight.SlotWarning
	d.bold = false
	d.italic = false
	d.underline = false
	d.dim = false
	d.overrideFG = false
	d.priority = "10"
	d.enabled = true
	d.err = ""
}

func (d *highlightRulesDialog) loadRule(r termhighlight.CustomRule) {
	d.editingID = r.ID
	d.name = r.Name
	d.pattern = r.Pattern
	d.matchMode = r.MatchMode
	d.ignoreCase = r.IgnoreCase
	d.scope = r.SchemeScope
	d.colorSlot = r.ColorSlot
	d.bold = r.Bold
	d.italic = r.Italic
	d.underline = r.Underline
	d.dim = r.Dim
	d.overrideFG = r.OverrideFG
	d.priority = strconv.Itoa(r.Priority)
	d.enabled = r.Enabled
	d.err = ""
	d.info = ""
}

func (a *App) saveHighlightRuleModal(d *highlightRulesDialog) {
	if d == nil || a.store == nil {
		return
	}
	d.err, d.info = "", ""
	prio := 0
	if raw := strings.TrimSpace(d.priority); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < -1000 || v > 1000 {
			d.err = a.tr("优先级需为 -1000 到 1000 之间的整数。", "Priority must be an integer between -1000 and 1000.")
			return
		}
		prio = v
	}
	rule := termhighlight.NormalizeCustomRule(termhighlight.CustomRule{
		ID:          d.editingID,
		Name:        d.name,
		Pattern:     d.pattern,
		MatchMode:   d.matchMode,
		IgnoreCase:  d.ignoreCase,
		SchemeScope: d.scope,
		ColorSlot:   d.colorSlot,
		Bold:        d.bold,
		Italic:      d.italic,
		Underline:   d.underline,
		Dim:         d.dim,
		OverrideFG:  d.overrideFG,
		Priority:    prio,
		Enabled:     d.enabled,
	})
	if err := termhighlight.ValidateCustomRule(rule); err != nil {
		d.err = err.Error()
		return
	}
	a.touchActivity()
	var err error
	if rule.ID == 0 {
		_, err = a.store.CreateHighlightRule(rule)
	} else {
		err = a.store.UpdateHighlightRule(rule)
	}
	if err != nil {
		d.err = err.Error()
		return
	}
	d.resetEditor()
	d.info = a.tr("规则已保存并即时生效。", "Rule saved.")
	a.reloadHighlightConfig()
}

func (a *App) toggleHighlightRuleEnabled(r termhighlight.CustomRule) {
	if a.store == nil {
		return
	}
	a.touchActivity()
	r.Enabled = !r.Enabled
	if err := a.store.UpdateHighlightRule(r); err != nil {
		if a.highlightModal != nil {
			a.highlightModal.err = err.Error()
		}
		return
	}
	a.reloadHighlightConfig()
}

func (a *App) bumpHighlightRulePriority(r termhighlight.CustomRule, delta int) {
	if a.store == nil {
		return
	}
	a.touchActivity()
	r.Priority += delta
	if r.Priority > 1000 {
		r.Priority = 1000
	} else if r.Priority < -1000 {
		r.Priority = -1000
	}
	if err := a.store.UpdateHighlightRule(r); err != nil {
		if a.highlightModal != nil {
			a.highlightModal.err = err.Error()
		}
		return
	}
	a.reloadHighlightConfig()
}

func (a *App) deleteHighlightRule(id int64) {
	if a.store == nil {
		return
	}
	a.touchActivity()
	if err := a.store.DeleteHighlightRule(id); err != nil {
		if a.highlightModal != nil {
			a.highlightModal.err = err.Error()
		}
		return
	}
	if a.highlightModal != nil && a.highlightModal.editingID == id {
		a.highlightModal.resetEditor()
	}
	a.reloadHighlightConfig()
}

func (a *App) exportHighlightRulesAsync(d *highlightRulesDialog) {
	if a.highlightModal != d || d.busyIO {
		return
	}
	data, err := termhighlight.ExportRulesJSON(a.highlightRules)
	if err != nil {
		d.err = err.Error()
		return
	}
	d.busyIO = true
	d.err, d.info = "", ""
	title, filter := a.tr("导出高亮规则", "Export Highlight Rules"), a.tr("JSON 规则", "JSON Rules")
	go func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent:      a.win,
			Title:       title,
			DefaultPath: "ssh-guard-highlight-rules.json",
			Filters:     []mygo.FileFilter{{Name: filter, Extensions: []string{"json"}}},
		})
		if err == nil && path != "" {
			err = os.WriteFile(path, data, 0o600)
		}
		a.runUI(func() {
			if a.highlightModal != d {
				return
			}
			d.busyIO = false
			if err != nil {
				d.err = a.tr("导出失败：", "Export failed: ") + err.Error()
				return
			}
			if path != "" {
				d.info = a.trf("已导出 %d 条规则。", "Exported %d rules.", len(a.highlightRules))
			}
		})
	}()
}

func (a *App) importHighlightRulesAsync(d *highlightRulesDialog) {
	if a.highlightModal != d || d.busyIO || a.store == nil {
		return
	}
	d.busyIO = true
	d.err, d.info = "", ""
	title, filter := a.tr("导入高亮规则", "Import Highlight Rules"), a.tr("JSON 规则", "JSON Rules")
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:  a.win,
			Title:   title,
			Filters: []mygo.FileFilter{{Name: filter, Extensions: []string{"json"}}},
		})
		var imported []termhighlight.CustomRule
		if err == nil && len(paths) > 0 && paths[0] != "" {
			var f *os.File
			f, err = privatefile.OpenRegular(paths[0])
			if err == nil {
				var raw []byte
				raw, err = os.ReadFile(f.Name())
				_ = f.Close()
				if err == nil {
					imported, err = termhighlight.ImportRulesJSON(raw)
				}
			}
		}
		a.runUI(func() {
			if a.highlightModal != d {
				return
			}
			d.busyIO = false
			if err != nil {
				d.err = err.Error()
				return
			}
			if len(paths) == 0 || paths[0] == "" {
				return
			}
			if err := a.store.ReplaceHighlightRules(imported); err != nil {
				d.err = err.Error()
				return
			}
			d.resetEditor()
			d.info = a.trf("已导入 %d 条规则并即时生效。", "Imported %d rules.", len(imported))
			a.reloadHighlightConfig()
		})
	}()
}

func (a *App) renderHighlightRulesModal(c *ui.Context) {
	d := a.highlightModal
	if d == nil {
		return
	}
	dialog := ui.DialogBase(c, &d.open, func(backdrop, panel ui.Element) {
		styleModalPanel(c, backdrop, panel, 680)
		a.modalHeader(c, a.tr("终端语法高亮规则", "Syntax Highlighting Rules"), a.closeHighlightRulesModal)

		// Compact tab switcher: Custom Rules | Tag Bindings
		ui.Row(c).Gap(6).Children(func() {
			for idx, label := range []string{a.tr("自定义规则", "Custom Rules"), a.tr("标签方案绑定", "Tag Bindings")} {
				btn := subtleButton(c.Key(fmt.Sprintf("hl-tab-%d", idx)), label, 4, 10)
				if d.activeTab == idx {
					btn.Background(colors(c).Selection)
				}
				if btn.Clicked() {
					d.activeTab = idx
					d.err, d.info = "", ""
				}
			}
		})

		if d.activeTab == 0 {
			a.renderHighlightCustomRulesTab(c, d)
		} else {
			a.renderHighlightTagBindingsTab(c, d)
		}

		errorBanner(c, d.err)
		if d.info != "" {
			ui.Text(c, d.info).FontSize(11.5).TextColor(colors(c).Accent)
		}

		ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Margin(4, 0, 0, 0).Children(func() {
			ui.Row(c).Gap(6).Children(func() {
				if d.activeTab == 0 {
					if subtleButton(c.Key("hl-export"), a.tr("导出 JSON", "Export JSON"), 5, 10).Clicked() {
						a.exportHighlightRulesAsync(d)
					}
					if subtleButton(c.Key("hl-import"), a.tr("导入 JSON", "Import JSON"), 5, 10).Clicked() {
						a.importHighlightRulesAsync(d)
					}
				}
			})
			if subtleButton(c.Key("hl-close"), a.tr("完成", "Done"), 6, 14).Clicked() {
				a.closeHighlightRulesModal()
			}
		})
	})
	if dialog.Dismissed() {
		a.closeHighlightRulesModal()
	}
}

func (a *App) renderHighlightCustomRulesTab(c *ui.Context, d *highlightRulesDialog) {
	palette := colors(c)
	// Rule list
	ui.Scroll(c.Key("hl-rules-scroll")).MaxHeight(200).Gap(4).Padding(6).Radius(8).
		Background(palette.InputBg).Border(1, palette.Border).Children(func() {
		if len(a.highlightRules) == 0 {
			ui.Text(c, a.tr("暂无自定义规则，可在下方新增关键词或正则高亮规则。", "No custom rules")).FontSize(11.5).TextColor(palette.TextMuted)
			return
		}
		for _, r := range a.highlightRules {
			rule := r
			ui.Row(c.Key(fmt.Sprintf("hl-rule-%d", rule.ID))).Padding(5, 8).Radius(6).
				Background(palette.CardBg).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).Shrink(1).Children(func() {
					en := rule.Enabled
					if ui.Checkbox(c.Key(fmt.Sprintf("hl-en-%d", rule.ID)), &en, "").Changed() {
						a.toggleHighlightRuleEnabled(rule)
					}
					ui.Text(c, rule.Name).FontSize(12).FontWeight(500).TextColor(palette.TextPrimary).SingleLine()
					ui.Text(c, rule.Pattern).FontSize(11).TextColor(palette.TextMuted).SingleLine()
				})
				ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
					if subtleButton(c.Key(fmt.Sprintf("hl-up-%d", rule.ID)), "↑", 2, 6).Tooltip(a.tr("提高优先级", "Raise Priority")).Clicked() {
						a.bumpHighlightRulePriority(rule, 5)
					}
					if subtleButton(c.Key(fmt.Sprintf("hl-dn-%d", rule.ID)), "↓", 2, 6).Tooltip(a.tr("降低优先级", "Lower Priority")).Clicked() {
						a.bumpHighlightRulePriority(rule, -5)
					}
					if subtleButton(c.Key(fmt.Sprintf("hl-ed-%d", rule.ID)), a.tr("编辑", "Edit"), 2, 7).Clicked() {
						d.loadRule(rule)
					}
					if subtleButton(c.Key(fmt.Sprintf("hl-del-%d", rule.ID)), a.tr("删除", "Delete"), 2, 7).Clicked() {
						a.deleteHighlightRule(rule.ID)
					}
				})
			})
		}
	})

	// Rule editor
	ui.Column(c).Gap(8).Padding(10).Radius(8).Background(palette.CardBg).Border(1, palette.Border).Children(func() {
		ui.Row(c).Gap(8).Children(func() {
			ui.Box(c).Grow(1).Shrink(1).Children(func() {
				ui.Field(c, a.tr("规则名称", "Rule Name"), func() {
					ui.TextInput(c.Key("hl-form-name"), &d.name).Placeholder(a.tr("例如：核心告警", "e.g. Service Alerts"))
				})
			})
			ui.Box(c).Grow(2).Shrink(1).Children(func() {
				ui.Field(c, a.tr("匹配内容 *", "Pattern *"), func() {
					ui.TextInput(c.Key("hl-form-pattern"), &d.pattern).Placeholder(a.tr("关键词或 Go 正则表达式", "Keyword or Go regular expression"))
				})
			})
		})

		modeOptions := []string{a.tr("字面量", "Literal"), a.tr("正则", "Regex")}
		curMode := modeOptions[0]
		if d.matchMode == termhighlight.MatchModeRegex {
			curMode = modeOptions[1]
		}

		scopeOptions := []string{
			a.tr("全部方案", "All"),
			a.highlightSchemeLabel(termhighlight.SchemeLinux),
			a.highlightSchemeLabel(termhighlight.SchemeLogs),
			a.highlightSchemeLabel(termhighlight.SchemeNetwork),
		}
		curScope := scopeOptions[0]
		if d.scope != termhighlight.SchemeAll {
			curScope = a.highlightSchemeLabel(d.scope)
		}

		colorLabels := make([]string, len(termhighlight.ColorSlots))
		curColor := ""
		for i, cs := range termhighlight.ColorSlots {
			colorLabels[i] = a.tr(cs.Label, cs.ID)
			if i == 0 || cs.ID == d.colorSlot {
				curColor = colorLabels[i]
			}
		}

		ui.Row(c).Gap(8).Children(func() {
			ui.Box(c).Grow(1).Shrink(1).Children(func() {
				ui.Field(c, a.tr("匹配模式", "Match Mode"), func() {
					if ui.Select(c.Key("hl-form-mode"), &curMode, modeOptions).Changed() {
						if curMode == modeOptions[1] {
							d.matchMode = termhighlight.MatchModeRegex
						} else {
							d.matchMode = termhighlight.MatchModeLiteral
						}
					}
				})
			})
			ui.Box(c).Grow(1).Shrink(1).Children(func() {
				ui.Field(c, a.tr("生效方案", "Scheme"), func() {
					if ui.Select(c.Key("hl-form-scope"), &curScope, scopeOptions).Changed() {
						if curScope == scopeOptions[0] {
							d.scope = termhighlight.SchemeAll
						} else {
							d.scope = a.highlightSchemeIDByLabel(curScope)
						}
					}
				})
			})
			ui.Box(c).Grow(1).Shrink(1).Children(func() {
				ui.Field(c, a.tr("语义色", "Color"), func() {
					if ui.Select(c.Key("hl-form-color"), &curColor, colorLabels).Changed() {
						for i, cs := range termhighlight.ColorSlots {
							if colorLabels[i] == curColor {
								d.colorSlot = cs.ID
								break
							}
						}
					}
				})
			})
			ui.Box(c).Width(72).Children(func() {
				ui.Field(c, a.tr("优先级", "Priority"), func() {
					ui.TextInput(c.Key("hl-form-prio"), &d.priority).Placeholder("10")
				})
			})
		})

		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Checkbox(c.Key("hl-form-icase"), &d.ignoreCase, a.tr("忽略大小写", "Ignore Case"))
			ui.Checkbox(c.Key("hl-form-bold"), &d.bold, a.tr("粗体", "Bold"))
			ui.Checkbox(c.Key("hl-form-ul"), &d.underline, a.tr("下划线", "Underline"))
			ui.Checkbox(c.Key("hl-form-dim"), &d.dim, a.tr("淡化", "Dim"))
			ui.Checkbox(c.Key("hl-form-override"), &d.overrideFG, a.tr("覆盖原生 ANSI 颜色", "Override ANSI Colors")).
				Tooltip(a.tr("默认仅对无自定义前景色的字符生效；勾选后将强制覆盖程序原有配色", "Apply highlighting even to text with an explicit ANSI foreground color"))
		})

		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if d.editingID != 0 {
				if subtleButton(c.Key("hl-form-reset"), a.tr("取消编辑", "Cancel Edit"), 4, 10).Clicked() {
					d.resetEditor()
				}
			}
			label := a.tr("添加规则", "Add Rule")
			if d.editingID != 0 {
				label = a.tr("更新规则", "Update Rule")
			}
			if glowPrimaryButton(c.Key("hl-form-save"), label, 5, 12).Clicked() {
				a.saveHighlightRuleModal(d)
			}
		})
	})
}

func (a *App) renderHighlightTagBindingsTab(c *ui.Context, d *highlightRulesDialog) {
	opts := a.highlightOptions(true)
	palette := colors(c)
	ui.Scroll(c.Key("hl-tags-scroll")).MaxHeight(320).Gap(6).Padding(8).Radius(8).
		Background(palette.InputBg).Border(1, palette.Border).Children(func() {
		if len(a.hostTags) == 0 {
			ui.Text(c, a.tr("暂无主机标签。可在主机分组/标签管理中创建标签后再绑定默认高亮方案。", "No host tags")).FontSize(11.5).TextColor(palette.TextMuted)
			return
		}
		for _, tag := range a.hostTags {
			tg := tag
			curID := a.tagHighlightMap[strings.ToLower(strings.TrimSpace(tg.Name))]
			curLabel := a.hostHighlightLabel(curID)
			ui.Row(c.Key(fmt.Sprintf("hl-tag-%d", tg.ID))).Padding(4, 8).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(12).Children(func() {
				ui.Text(c, "#"+tg.Name).FontSize(12).FontWeight(500).TextColor(palette.TextPrimary)
				ui.Box(c).Width(200).Children(func() {
					if ui.Select(c.Key(fmt.Sprintf("hl-tag-sel-%d", tg.ID)), &curLabel, opts).Changed() {
						nextID := a.hostHighlightIDByLabel(curLabel)
						if a.store != nil {
							if err := a.store.SetTagHighlightScheme(tg.ID, nextID); err != nil {
								d.err = err.Error()
							} else {
								d.err = ""
								a.reloadHighlightConfig()
							}
						}
					}
				})
			})
		}
	})
}
