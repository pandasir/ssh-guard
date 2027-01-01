package desktopui

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
)

// terminalModeSearcher is supplied by the patch to the pinned MyGo module.
type terminalModeSearcher interface {
	SearchWithMode(query, mode string) error
}

type terminalFind struct {
	tab       *SessionTab
	term      *terminal.Terminal
	searcher  terminalModeSearcher
	query     string
	mode      string
	sentQuery string
	sentMode  string
	err       string
	refocus   bool
}

func (a *App) canFindTerminal(tab *SessionTab) bool {
	if !a.unlocked || tab == nil || tab.term == nil || tab.closing || a.hasOtherBlockingModal(tab) {
		return false
	}
	if panel := tab.remoteFiles; panel != nil && panel.hasActiveInput() {
		return false
	}
	_, ok := any(tab.term).(terminalModeSearcher)
	return ok
}

func (a *App) openTerminalFind() {
	tab := a.activeSessionTab()
	if !a.canFindTerminal(tab) {
		return
	}
	if a.terminalFind != nil && a.terminalFind.tab == tab && a.terminalFind.term == tab.term {
		a.terminalFind.refocus = true
		a.touchActivity()
		return
	}
	a.closeTerminalFind()
	a.touchActivity()
	a.terminalFind = &terminalFind{
		tab: tab, term: tab.term, searcher: any(tab.term).(terminalModeSearcher), mode: "ignore-case",
	}
}

func (a *App) closeTerminalFind() {
	if f := a.terminalFind; f != nil {
		a.terminalFind = nil
		f.term.EndSearch()
		f.query, f.sentQuery, f.err = "", "", ""
	}
}

func (a *App) closeFindForTab(tab *SessionTab) {
	if f := a.terminalFind; f != nil && f.tab == tab {
		a.closeTerminalFind()
	}
}

func (a *App) dismissTerminalFind() {
	if f := a.terminalFind; f != nil {
		a.terminalFocus = f.term
		a.closeTerminalFind()
	}
}

func (a *App) renderTerminalFind(c *ui.Context, f *terminalFind) {
	if !a.canFindTerminal(f.tab) {
		return
	}
	navMod := ui.Ctrl
	navTipSuffix := " (Ctrl+G)"
	prevTipSuffix := " (Ctrl+Shift+G)"
	if a.isDarwin() {
		navMod = ui.Super
		navTipSuffix = " (⌘G)"
		prevTipSuffix = " (⌘⇧G)"
	}

	palette := colors(c)
	bar := ui.Row(c.Key("terminal-find")).Absolute().ZIndex(1).Top(8).Right(12).MaxWidth(440).
		Height(38).Padding(4, 8).Gap(4).AlignItems(ui.Center).
		Background(palette.ModalBg).Border(1, palette.BorderStrong).Radius(8).
		Shadow(0, 8, 24, 0, ui.RGBA(0, 0, 0, 0.45)).
		OnShortcut(0, ui.KeyEscape, a.dismissTerminalFind)
	bar.Children(func() {
		input := ui.TextInput(c.Key("terminal-find-input"), &f.query).
			Label(a.tr("查找终端内容", "Find in terminal")).Placeholder(a.tr("查找…", "Find...")).Height(28).MinWidth(130).Grow(1).AutoFocus()
		if f.refocus {
			f.refocus = false
			input.Focus()
		}

		toggleMode := func(key, text, label, tip, targetMode string) {
			active := f.mode == targetMode
			btn := subtleButton(c.Key(key), text, 3, 6).Label(label).Tooltip(tip)
			if active {
				btn.Background(palette.Selection).Border(1, palette.Accent.Alpha(0.55))
			}
			if btn.Clicked() {
				if active {
					f.mode = "ignore-case"
				} else {
					f.mode = targetMode
				}
				input.Focus()
			}
		}
		toggleMode("literal", "Aa", a.tr("区分大小写", "Match Case"), a.tr("区分大小写", "Match Case"), "literal")
		toggleMode("regex", ".*", a.tr("正则", "Regex"), a.tr("正则表达式", "Regular Expression"), "regex")

		if f.query != f.sentQuery || f.mode != f.sentMode {
			a.touchActivity()
			f.sentQuery, f.sentMode, f.err = f.query, f.mode, ""
			if err := f.searcher.SearchWithMode(f.query, f.mode); err != nil {
				f.err = a.tr("无效正则", "Invalid regex")
			}
			c.After(20 * time.Millisecond)
		}

		status := f.term.SearchStatus()
		result := ""
		resultColor := palette.TextSecondary
		switch {
		case f.err != "":
			result = f.err
			resultColor = palette.Danger
		case f.query == "":
		case status.Searching:
			result = a.tr("搜索中…", "Searching...")
			c.After(20 * time.Millisecond)
		case status.Total == 0:
			result = a.tr("无匹配", "No matches")
			resultColor = palette.TextMuted
		default:
			result = fmt.Sprintf("%d / %d", status.Selected, status.Total)
		}
		if result != "" {
			ui.Text(c, result).FontSize(11.5).TextColor(resultColor).SingleLine()
		}

		noMatches := f.query == "" || f.err != "" || status.Total == 0
		prevBtn := applyDisabledButton(subtleButton(c.Key("terminal-find-previous"), "↑", 3, 6).Label(a.tr("上一处", "Previous")).Tooltip(a.tr("上一处", "Previous")+prevTipSuffix), noMatches)
		if (prevBtn.Clicked() || input.Shortcut(ui.Shift, ui.KeyEnter) || bar.Shortcut(navMod|ui.Shift, ui.KeyG)) && !noMatches {
			f.term.SearchPrevious()
			input.Focus()
			a.touchActivity()
			c.After(20 * time.Millisecond)
		}
		nextBtn := applyDisabledButton(subtleButton(c.Key("terminal-find-next"), "↓", 3, 6).Label(a.tr("下一处", "Next")).Tooltip(a.tr("下一处", "Next")+navTipSuffix), noMatches)
		if (nextBtn.Clicked() || input.Submitted() || bar.Shortcut(navMod, ui.KeyG)) && !noMatches {
			f.term.SearchNext()
			input.Focus()
			a.touchActivity()
			c.After(20 * time.Millisecond)
		}
		if subtleButton(c.Key("terminal-find-close"), "×", 3, 6).Label(a.tr("关闭搜索", "Close")).Tooltip(a.tr("关闭搜索 (Esc)", "Close (Esc)")).Clicked() {
			a.dismissTerminalFind()
		}
	})
}
