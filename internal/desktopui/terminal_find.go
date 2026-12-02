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
		return
	}
	a.closeTerminalFind()
	a.touchActivity()
	a.terminalFind = &terminalFind{
		tab: tab, term: tab.term, searcher: any(tab.term).(terminalModeSearcher), mode: "literal",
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
	ui.Row(c.Key("terminal-find")).Absolute().ZIndex(1).Top(9).Right(12).Left(12).
		Height(40).Padding(4, 8).Gap(5).AlignItems(ui.Center).
		Background(colSurfaceBtnHover).Border(1, colBorderStrong).Radius(7).
		OnShortcut(0, ui.KeyEscape, a.dismissTerminalFind).
		Children(func() {
			input := ui.TextInput(c.Key("terminal-find-input"), &f.query).
				Label("查找终端内容").Placeholder("搜索终端输出").Height(30).Grow(1).AutoFocus()
			for _, mode := range []struct{ name, label string }{
				{"literal", "区分大小写"},
				{"ignore-case", "忽略大小写"},
				{"regex", "正则"},
			} {
				button := subtleButton(c.Key(mode.name), mode.label, 4, 6)
				if f.mode == mode.name {
					button.Border(1, colTextSecondary)
				}
				if button.Clicked() {
					f.mode = mode.name
					input.Focus()
				}
			}
			if f.query != f.sentQuery || f.mode != f.sentMode {
				a.touchActivity()
				f.sentQuery, f.sentMode, f.err = f.query, f.mode, ""
				if err := f.searcher.SearchWithMode(f.query, f.mode); err != nil {
					f.err = "无效正则"
				}
				c.After(time.Millisecond)
			}

			status := f.term.SearchStatus()
			result := ""
			switch {
			case f.err != "":
				result = f.err
			case f.query == "":
			case status.Searching:
				result = "搜索中…"
				c.After(time.Millisecond)
			case status.Total == 0:
				result = "无匹配"
			default:
				result = fmt.Sprintf("%d / %d", status.Selected, status.Total)
			}
			if result != "" {
				ui.Text(c, result).FontSize(12).TextColor(colTextSecondary).SingleLine()
			}
			if subtleButton(c.Key("terminal-find-previous"), "上一处", 4, 6).Clicked() || input.Shortcut(ui.Shift, ui.KeyEnter) {
				f.term.SearchPrevious()
				input.Focus()
				a.touchActivity()
				c.After(time.Millisecond)
			}
			if subtleButton(c.Key("terminal-find-next"), "下一处", 4, 6).Clicked() || input.Submitted() {
				f.term.SearchNext()
				input.Focus()
				a.touchActivity()
				c.After(time.Millisecond)
			}
			if subtleButton(c.Key("terminal-find-close"), "关闭搜索", 4, 6).Clicked() {
				a.dismissTerminalFind()
			}
		})
}
