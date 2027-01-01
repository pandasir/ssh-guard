package desktopui

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"ssh-guard/internal/termhighlight"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
)

const (
	defaultTermRightClick   = "menu"
	defaultTermColorScheme  = "default"
	defaultTermCursorStyle  = "block"
	defaultTermLineHeight   = float32(1.0)
	minTermLineHeight       = float32(1.0)
	maxTermLineHeight       = float32(1.5)
	defaultTermMinContrast  = float32(1.0)
	defaultTermScrollbackKB = 256
)

type terminalPreferences struct {
	CopyOnSelect       bool
	RightClick         string // "menu" | "paste" | "copy_or_paste"
	ColorScheme        string // "default" | "light" | "high-contrast" | "solarized-dark" | "catppuccin-mocha" | "tokyo-night"
	FontFamily         string
	LineHeight         float32
	MinimumContrast    float32 // 1.0 (off) | 3.0 | 4.5 | 7.0
	FontThicken        bool
	FontLigatures      bool
	CursorStyle        string // "block" | "bar" | "underline"
	ScrollbackKB       int    // 256 | 1024 | 2048
	NotifyLongCmd      bool
	AutoReconnect      bool
	DisableHistory     bool
	HighlightScheme    string // "linux" | "logs" | "network" | "off"
	HighlightAltScreen bool
}

type termSchemeOption struct {
	id          string
	label       string
	labelEn     string
	ghosttyName string
}

var terminalColorSchemes = []termSchemeOption{
	{id: "default", label: "跟随界面（默认）", labelEn: "Match Appearance (Default)"},
	{id: "light", label: "经典亮色", labelEn: "Classic Light"},
	{id: "high-contrast", label: "高对比度暗色", labelEn: "High Contrast Dark", ghosttyName: "GitHub Dark High Contrast"},
	{id: "solarized-dark", label: "Solarized Dark", labelEn: "Solarized Dark", ghosttyName: "iTerm2 Solarized Dark"},
	{id: "catppuccin-mocha", label: "Catppuccin Mocha", labelEn: "Catppuccin Mocha", ghosttyName: "Catppuccin Mocha"},
	{id: "tokyo-night", label: "Tokyo Night", labelEn: "Tokyo Night", ghosttyName: "TokyoNight"},
}

type termOptionItem struct {
	id      string
	label   string
	labelEn string
}

var terminalRightClickOptions = []termOptionItem{
	{id: "menu", label: "右键菜单", labelEn: "Context Menu"},
	{id: "paste", label: "直接粘贴", labelEn: "Paste"},
	{id: "copy_or_paste", label: "有选区复制 / 无选区粘贴", labelEn: "Copy or Paste"},
}

var terminalCursorStyleOptions = []termOptionItem{
	{id: "block", label: "方块", labelEn: "Block"},
	{id: "bar", label: "竖线", labelEn: "Bar"},
	{id: "underline", label: "下划线", labelEn: "Underline"},
}

type termScrollbackOption struct {
	kb      int
	label   string
	labelEn string
}

var terminalScrollbackOptions = []termScrollbackOption{
	{kb: 256, label: "256 KiB（默认）", labelEn: "256 KiB (Default)"},
	{kb: 1024, label: "1 MiB（约 2,000 行）", labelEn: "1 MiB (~2,000 lines)"},
	{kb: 2048, label: "2 MiB（约 4,000 行）", labelEn: "2 MiB (~4,000 lines)"},
}

type termContrastOption struct {
	ratio   float32
	label   string
	labelEn string
}

var terminalContrastOptions = []termContrastOption{
	{ratio: 1.0, label: "关闭（保持原色）", labelEn: "Off (Original)"},
	{ratio: 3.0, label: "轻度（3.0）", labelEn: "Light (3.0)"},
	{ratio: 4.5, label: "标准 WCAG AA（4.5）", labelEn: "WCAG AA (4.5)"},
	{ratio: 7.0, label: "高对比度 AAA（7.0）", labelEn: "WCAG AAA (7.0)"},
}

func defaultTerminalPreferences() terminalPreferences {
	return terminalPreferences{
		CopyOnSelect:       false,
		RightClick:         defaultTermRightClick,
		ColorScheme:        defaultTermColorScheme,
		FontFamily:         "",
		LineHeight:         defaultTermLineHeight,
		MinimumContrast:    defaultTermMinContrast,
		FontThicken:        false,
		FontLigatures:      true,
		CursorStyle:        defaultTermCursorStyle,
		ScrollbackKB:       defaultTermScrollbackKB,
		NotifyLongCmd:      true,
		AutoReconnect:      true,
		HighlightScheme:    termhighlight.SchemeLinux,
		HighlightAltScreen: false,
	}
}

func normalizeTerminalPreferences(p terminalPreferences) terminalPreferences {
	switch p.RightClick {
	case "menu", "paste", "copy_or_paste":
	default:
		p.RightClick = defaultTermRightClick
	}
	validScheme := false
	for _, opt := range terminalColorSchemes {
		if opt.id == p.ColorScheme {
			validScheme = true
			break
		}
	}
	if !validScheme {
		p.ColorScheme = defaultTermColorScheme
	}
	p.FontFamily = strings.TrimSpace(p.FontFamily)
	if len(p.FontFamily) > 128 {
		p.FontFamily = p.FontFamily[:128]
	}
	if math.IsNaN(float64(p.LineHeight)) || math.IsInf(float64(p.LineHeight), 0) || p.LineHeight <= 0 {
		p.LineHeight = defaultTermLineHeight
	} else if p.LineHeight < minTermLineHeight {
		p.LineHeight = minTermLineHeight
	} else if p.LineHeight > maxTermLineHeight {
		p.LineHeight = maxTermLineHeight
	} else {
		p.LineHeight = float32(math.Round(float64(p.LineHeight)*20) / 20)
	}
	validContrast := false
	if !math.IsNaN(float64(p.MinimumContrast)) && !math.IsInf(float64(p.MinimumContrast), 0) {
		for _, opt := range terminalContrastOptions {
			if p.MinimumContrast == opt.ratio {
				validContrast = true
				break
			}
		}
	}
	if !validContrast {
		p.MinimumContrast = defaultTermMinContrast
	}
	switch p.CursorStyle {
	case "block", "bar", "underline":
	default:
		p.CursorStyle = defaultTermCursorStyle
	}
	switch p.ScrollbackKB {
	case 256, 1024, 2048:
	default:
		p.ScrollbackKB = defaultTermScrollbackKB
	}
	p.HighlightScheme = termhighlight.NormalizeScheme(p.HighlightScheme)
	return p
}

func resolveTerminalTheme(schemeID string) *terminal.Theme {
	if schemeID == "light" {
		return terminal.LightTheme()
	}
	for _, opt := range terminalColorSchemes {
		if opt.id == schemeID && opt.ghosttyName != "" {
			if th, err := terminal.GhosttyTheme(opt.ghosttyName); err == nil && th != nil {
				return th
			}
			break
		}
	}
	th := terminal.DarkTheme()
	th.Background = ui.Hex("#101319")
	return th
}

func (a *App) terminalCopyOnSelect() terminal.CopyOnSelect {
	if a.termPrefs.CopyOnSelect {
		return terminal.CopyOnSelectClipboard
	}
	return terminal.CopyOnSelectNone
}

func (a *App) terminalRightClickAction() terminal.RightClickAction {
	switch a.termPrefs.RightClick {
	case "paste":
		return terminal.RightClickPaste
	case "copy_or_paste":
		return terminal.RightClickCopyOrPaste
	default:
		return terminal.RightClickContextMenu
	}
}

func (a *App) terminalCursorStyle() terminal.CursorStyle {
	switch a.termPrefs.CursorStyle {
	case "bar":
		return terminal.CursorBar
	case "underline":
		return terminal.CursorUnderline
	default:
		return terminal.CursorBlock
	}
}

func (a *App) terminalTheme() *terminal.Theme {
	if a.lightTerminal() {
		return terminal.LightTheme()
	}
	return resolveTerminalTheme(a.termPrefs.ColorScheme)
}

func (a *App) lightTerminal() bool {
	scheme := a.termPrefs.ColorScheme
	return scheme == "light" || ((scheme == "" || scheme == defaultTermColorScheme) && a.lightAppearance())
}

func (a *App) terminalFont() terminal.Font {
	tp := normalizeTerminalPreferences(a.termPrefs)
	var features []string
	if !tp.FontLigatures {
		features = []string{"-calt", "-liga"}
	}
	return terminal.Font{
		Family:     tp.FontFamily,
		Size:       a.terminalFontSize(),
		Features:   features,
		LineHeight: tp.LineHeight,
		Thicken:    tp.FontThicken,
	}
}

func (a *App) terminalMinimumContrast() float32 {
	tp := normalizeTerminalPreferences(a.termPrefs)
	if tp.MinimumContrast <= 1.0 {
		return 0
	}
	return tp.MinimumContrast
}

func (a *App) effectiveScrollbackBytes() int {
	if a.scrollbackOverride && a.scrollbackBytes > 0 {
		return a.scrollbackBytes
	}
	tp := normalizeTerminalPreferences(a.termPrefs)
	return tp.ScrollbackKB * 1024
}

func (a *App) applyTerminalPreferences() {
	font := a.terminalFont()
	theme := a.terminalTheme()
	copyOnSelect := a.terminalCopyOnSelect()
	minContrast := a.terminalMinimumContrast()
	for _, tab := range a.tabs {
		if tab != nil && tab.term != nil {
			tab.term.SetFont(font)
			tab.term.SetTheme(theme, theme)
			tab.term.SetCopyOnSelect(copyOnSelect)
			tab.term.SetMinimumContrast(minContrast)
		}
	}
	a.refreshAllTabHighlighters()
}

type terminalPrefsDialog struct {
	open               bool
	lightAppearance    bool
	copyOnSelect       bool
	rightClick         string
	colorScheme        string
	fontFamily         string
	lineHeight         string
	minimumContrast    float32
	fontThicken        bool
	fontLigatures      bool
	cursorStyle        string
	scrollbackKB       int
	notifyLongCmd      bool
	autoReconnect      bool
	disableHistory     bool
	highlightScheme    string
	highlightAltScreen bool
	err                string
}

func (a *App) openTerminalPrefsModal() {
	if !a.unlocked {
		return
	}
	a.touchActivity()
	a.closeSiblingModals()
	tp := normalizeTerminalPreferences(a.termPrefs)
	a.termPrefsModal = &terminalPrefsDialog{
		open:               true,
		lightAppearance:    a.lightAppearance(),
		copyOnSelect:       tp.CopyOnSelect,
		rightClick:         tp.RightClick,
		colorScheme:        tp.ColorScheme,
		fontFamily:         tp.FontFamily,
		lineHeight:         fmt.Sprintf("%.2g", tp.LineHeight),
		minimumContrast:    tp.MinimumContrast,
		fontThicken:        tp.FontThicken,
		fontLigatures:      tp.FontLigatures,
		cursorStyle:        tp.CursorStyle,
		scrollbackKB:       tp.ScrollbackKB,
		notifyLongCmd:      tp.NotifyLongCmd,
		autoReconnect:      tp.AutoReconnect,
		disableHistory:     tp.DisableHistory,
		highlightScheme:    tp.HighlightScheme,
		highlightAltScreen: tp.HighlightAltScreen,
	}
}

func (a *App) saveTerminalPrefsModal(d *terminalPrefsDialog) {
	if d == nil {
		return
	}
	lhText := strings.TrimSpace(d.lineHeight)
	lh := defaultTermLineHeight
	if lhText != "" {
		parsed, err := strconv.ParseFloat(lhText, 32)
		if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) || parsed < float64(minTermLineHeight) || parsed > float64(maxTermLineHeight) {
			d.err = a.tr("行高需在 1.0 到 1.5 之间。", "Line height must be between 1.0 and 1.5.")
			return
		}
		lh = float32(parsed)
	}
	a.touchActivity()
	a.termPrefs = normalizeTerminalPreferences(terminalPreferences{
		CopyOnSelect:       d.copyOnSelect,
		RightClick:         d.rightClick,
		ColorScheme:        d.colorScheme,
		FontFamily:         d.fontFamily,
		LineHeight:         lh,
		MinimumContrast:    d.minimumContrast,
		FontThicken:        d.fontThicken,
		FontLigatures:      d.fontLigatures,
		CursorStyle:        d.cursorStyle,
		ScrollbackKB:       d.scrollbackKB,
		NotifyLongCmd:      d.notifyLongCmd,
		AutoReconnect:      d.autoReconnect,
		DisableHistory:     d.disableHistory,
		HighlightScheme:    d.highlightScheme,
		HighlightAltScreen: d.highlightAltScreen,
	})
	a.setAppearance(d.lightAppearance)
	a.applyTerminalPreferences()
	a.applyHistoryPreference()
	a.saveUIPrefs()
	a.syncAppMenu()
	a.termPrefsModal = nil
	if active := a.activeSessionTab(); active != nil && active.term != nil {
		a.terminalFocus = active.term
	}
}

func (a *App) optionLabel(items []termOptionItem, id string) string {
	for _, item := range items {
		if item.id == id {
			return a.tr(item.label, item.labelEn)
		}
	}
	if len(items) > 0 {
		return a.tr(items[0].label, items[0].labelEn)
	}
	return ""
}

func optionIDByLabel(items []termOptionItem, label string) string {
	for _, item := range items {
		if item.label == label || item.labelEn == label {
			return item.id
		}
	}
	if len(items) > 0 {
		return items[0].id
	}
	return ""
}

func (a *App) schemeLabel(id string) string {
	for _, item := range terminalColorSchemes {
		if item.id == id {
			return a.tr(item.label, item.labelEn)
		}
	}
	return a.tr(terminalColorSchemes[0].label, terminalColorSchemes[0].labelEn)
}

func schemeIDByLabel(label string) string {
	for _, item := range terminalColorSchemes {
		if item.label == label || item.labelEn == label {
			return item.id
		}
	}
	return terminalColorSchemes[0].id
}

func (a *App) scrollbackLabel(kb int) string {
	for _, item := range terminalScrollbackOptions {
		if item.kb == kb {
			return a.tr(item.label, item.labelEn)
		}
	}
	return a.tr(terminalScrollbackOptions[0].label, terminalScrollbackOptions[0].labelEn)
}

func scrollbackKBByLabel(label string) int {
	for _, item := range terminalScrollbackOptions {
		if item.label == label || item.labelEn == label {
			return item.kb
		}
	}
	return defaultTermScrollbackKB
}

func (a *App) contrastLabel(ratio float32) string {
	for _, item := range terminalContrastOptions {
		if item.ratio == ratio {
			return a.tr(item.label, item.labelEn)
		}
	}
	return a.tr(terminalContrastOptions[0].label, terminalContrastOptions[0].labelEn)
}

func contrastRatioByLabel(label string) float32 {
	for _, item := range terminalContrastOptions {
		if item.label == label || item.labelEn == label {
			return item.ratio
		}
	}
	return defaultTermMinContrast
}

func (a *App) renderTerminalPrefsModal(c *ui.Context) {
	d := a.termPrefsModal
	if d == nil {
		return
	}
	dialog := ui.DialogBase(c, &d.open, func(backdrop, panel ui.Element) {
		styleModalPanel(c, backdrop, panel, 540)
		panel.MaxHeightPercent(94)
		a.modalHeader(c, a.tr("终端偏好设置", "Terminal Preferences"), func() { a.termPrefsModal = nil })

		ui.Scroll(c.Key("terminal-prefs-form")).Shrink(1).Gap(11).Children(func() {
			a.renderTerminalPrefsForm(c, d)
		})

		errorBanner(c, d.err)

		ui.Row(c).Justify(ui.End).Gap(8).Margin(4, 0, 0, 0).Children(func() {
			if subtleButton(c, a.tr("取消", "Cancel"), 6, 12).Clicked() {
				a.termPrefsModal = nil
			}
			if glowPrimaryButton(c, a.tr("保存", "Save"), 6, 15).Clicked() {
				a.saveTerminalPrefsModal(d)
			}
		})
	})
	if dialog.Dismissed() {
		a.termPrefsModal = nil
	}
}

func (a *App) renderTerminalPrefsForm(c *ui.Context, d *terminalPrefsDialog) {
	ui.Field(c, a.tr("界面外观", "Appearance"), func() {
		choices := []string{a.tr("深色", "Dark"), a.tr("浅色", "Light")}
		value := choices[0]
		if d.lightAppearance {
			value = choices[1]
		}
		if ui.Select(c.Key("desktop-appearance"), &value, choices).Changed() {
			d.lightAppearance = value == choices[1]
		}
	})
	langOptions := []string{"简体中文", "English"}
	curLang := "简体中文"
	if a.isEnglish() {
		curLang = "English"
	}
	ui.Field(c, a.tr("界面语言", "Interface Language"), func() {
		if ui.Select(c.Key("term-pref-language"), &curLang, langOptions).Changed() {
			if curLang == "English" {
				a.setLanguage(LangEn)
			} else {
				a.setLanguage(LangZhCN)
			}
		}
	})

	schemeLabels := make([]string, len(terminalColorSchemes))
	for i, item := range terminalColorSchemes {
		schemeLabels[i] = a.tr(item.label, item.labelEn)
	}
	curScheme := a.schemeLabel(d.colorScheme)

	contrastLabels := make([]string, len(terminalContrastOptions))
	for i, item := range terminalContrastOptions {
		contrastLabels[i] = a.tr(item.label, item.labelEn)
	}
	curContrast := a.contrastLabel(d.minimumContrast)

	ui.Row(c).Gap(10).Children(func() {
		ui.Box(c).Grow(1).Shrink(1).Children(func() {
			ui.Field(c, a.tr("终端配色方案", "Color Scheme"), func() {
				if ui.Select(c.Key("term-pref-scheme"), &curScheme, schemeLabels).Changed() {
					d.colorScheme = schemeIDByLabel(curScheme)
				}
			})
		})
		ui.Box(c).Grow(1).Shrink(1).Children(func() {
			ui.Field(c, a.tr("最小对比度保护", "Minimum Contrast"), func() {
				sel := ui.Select(c.Key("term-pref-contrast"), &curContrast, contrastLabels).
					Tooltip(a.tr("自动微调低对比度前景色（WCAG），改善暗灰或深蓝文字可读性", "Adjust low-contrast foreground text (WCAG) to improve readability"))
				if sel.Changed() {
					d.minimumContrast = contrastRatioByLabel(curContrast)
				}
			})
		})
	})

	ui.Row(c).Gap(10).Children(func() {
		ui.Box(c).Grow(2).Shrink(1).Children(func() {
			ui.Field(c, a.tr("等宽字体族", "Font Family"), func() {
				ui.TextInput(c.Key("term-pref-font-family"), &d.fontFamily).Placeholder(a.tr("留空使用系统等宽字体", "Leave empty for system monospace font"))
			})
		})
		ui.Box(c).Grow(1).Shrink(1).Children(func() {
			ui.Field(c, a.tr("行高（1.0–1.5）", "Line Height (1.0–1.5)"), func() {
				ui.TextInput(c.Key("term-pref-line-height"), &d.lineHeight).Placeholder("1.0")
			})
		})
	})

	rcLabels := make([]string, len(terminalRightClickOptions))
	for i, item := range terminalRightClickOptions {
		rcLabels[i] = a.tr(item.label, item.labelEn)
	}
	curRC := a.optionLabel(terminalRightClickOptions, d.rightClick)

	cursorLabels := make([]string, len(terminalCursorStyleOptions))
	for i, item := range terminalCursorStyleOptions {
		cursorLabels[i] = a.tr(item.label, item.labelEn)
	}
	curCursor := a.optionLabel(terminalCursorStyleOptions, d.cursorStyle)

	ui.Row(c).Gap(10).Children(func() {
		ui.Box(c).Grow(1).Shrink(1).Children(func() {
			ui.Field(c, a.tr("右键行为", "Right-Click Action"), func() {
				sel := ui.Select(c.Key("term-pref-right-click"), &curRC, rcLabels).Tooltip(a.tr("新建终端窗格生效", "Applies to new terminal panes"))
				if sel.Changed() {
					d.rightClick = optionIDByLabel(terminalRightClickOptions, curRC)
				}
			})
		})
		ui.Box(c).Grow(1).Shrink(1).Children(func() {
			ui.Field(c, a.tr("光标形态", "Cursor Style"), func() {
				sel := ui.Select(c.Key("term-pref-cursor"), &curCursor, cursorLabels).Tooltip(a.tr("保持默认静止光标，新建终端窗格生效", "Static cursor; applies to new terminal panes"))
				if sel.Changed() {
					d.cursorStyle = optionIDByLabel(terminalCursorStyleOptions, curCursor)
				}
			})
		})
	})

	sbLabels := make([]string, len(terminalScrollbackOptions))
	for i, item := range terminalScrollbackOptions {
		sbLabels[i] = a.tr(item.label, item.labelEn)
	}
	curSB := a.scrollbackLabel(d.scrollbackKB)
	ui.Field(c, a.tr("单窗格回滚缓冲上限", "Scrollback Limit per Pane"), func() {
		sel := ui.Select(c.Key("term-pref-scrollback"), &curSB, sbLabels).
			Tooltip(a.tr("新建终端窗格生效。调大档位会按窗格数量增加常驻内存（例如 4 窗格 2 MiB 约增加 7 MiB）", "Applies to new panes. Larger limits increase memory per pane."))
		if sel.Changed() {
			d.scrollbackKB = scrollbackKBByLabel(curSB)
		}
	})

	hlLabels := a.highlightOptions(false)
	curHL := a.highlightSchemeLabel(d.highlightScheme)
	ui.Row(c).Gap(10).AlignItems(ui.End).Children(func() {
		ui.Box(c).Grow(1).Shrink(1).Children(func() {
			ui.Field(c, a.tr("默认语法高亮方案", "Syntax Highlight Scheme"), func() {
				if ui.Select(c.Key("term-pref-highlight"), &curHL, hlLabels).Changed() {
					d.highlightScheme = a.highlightSchemeIDByLabel(curHL)
				}
			})
		})
		if subtleButton(c.Key("term-pref-highlight-rules"), a.tr("自定义规则与标签绑定…", "Custom Rules & Tag Bindings..."), 6, 10).Clicked() {
			a.openHighlightRulesModal()
		}
	})

	ui.Row(c).Gap(16).Children(func() {
		ui.Checkbox(c.Key("term-pref-ligatures"), &d.fontLigatures, a.tr("字体连字", "Font Ligatures")).
			Tooltip(a.tr("关闭后禁用编程字体连字，逐字符精确对齐", "Disable programming ligatures for strict column alignment"))
		if a.isDarwin() {
			ui.Checkbox(c.Key("term-pref-thicken"), &d.fontThicken, a.tr("加粗笔画", "Thicken Strokes")).
				Tooltip(a.tr("增强高分屏暗色背景下的字体笔画清晰度", "Thicken font strokes on Retina dark backgrounds"))
		}
	})

	ui.Checkbox(c.Key("term-pref-highlight-alt"), &d.highlightAltScreen, a.tr("备用屏幕语法高亮", "Highlight in Alternate Screen")).
		Tooltip(a.tr("默认在 vim、htop、tmux 等全屏应用自动静音；按需开启以高亮 less 日志", "Muted in vim, htop, and tmux by default; enable to highlight less output"))
	ui.Checkbox(c.Key("term-pref-copy-on-select"), &d.copyOnSelect, a.tr("选中即复制", "Copy on Select"))
	ui.Checkbox(c.Key("term-pref-notify-long"), &d.notifyLongCmd, a.tr("后台命令完成提醒", "Notify on Background Command Completion")).
		Tooltip(a.tr("后台长命令完成或收到终端通知时提醒", "Notify when a background command runs for over 10 seconds and finishes, or the terminal sends an alert"))
	ui.Checkbox(c.Key("term-pref-auto-reconnect"), &d.autoReconnect, a.tr("异常断线自动重连", "Reconnect After Unexpected Disconnect")).
		Tooltip(a.tr("重试间隔逐次延长", "Wait longer between successive attempts"))
	ui.Checkbox(c.Key("term-pref-private"), &d.disableHistory, a.tr("停用命令历史与补全", "Disable Command History and Suggestions")).
		Tooltip(a.tr("暂停记录已保存主机的命令，保留已有历史。", "Stop saving commands for saved hosts. Existing history is retained."))
}
