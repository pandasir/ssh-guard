package desktopui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

type snippetPanel struct {
	open, applicable bool
	pane             *SessionTab
	live             *sshproxy.LiveSession
	query, err       string
	entries          []store.Snippet
	form             *snippetForm
	deleteID         int64
}

type snippetForm struct {
	item          store.Snippet
	tags, command string
}

type paneSnippetOperation struct {
	cancel context.CancelFunc
	done   chan struct{}
	live   *sshproxy.LiveSession
}

func (a *App) openSnippetPanel() {
	pane := a.activeSessionTab()
	if !a.unlocked || a.hasOtherBlockingModal(pane) {
		return
	}
	a.touchActivity()
	a.closeTerminalFind()
	a.cancelPaneSnippet(pane)
	p := &snippetPanel{open: true, pane: pane}
	if pane != nil && pane.kind == tabKindSSH && pane.conn != nil {
		p.live = pane.conn.liveSession()
	}
	a.snippets = p
	a.reloadSnippets(p)
}

func (a *App) reloadSnippets(p *snippetPanel) {
	p.err = ""
	entries, err := a.store.ListSnippets(context.Background(), a.vault)
	if err != nil {
		p.err = err.Error()
		return
	}
	p.entries = entries
}

func (p *snippetPanel) closeForm() {
	if p.form != nil {
		p.form.command = ""
		p.form = nil
	}
}

func (a *App) closeSnippetPanel() {
	if p := a.snippets; p != nil {
		p.closeForm()
		p.query, p.err = "", ""
		p.entries = nil
		a.snippets = nil
	}
}

func (a *App) cancelPaneSnippet(pane *SessionTab) {
	if pane == nil || pane.snippet == nil {
		return
	}
	op := pane.snippet
	pane.snippet = nil
	pane.snippetDone = op.done
	op.cancel()
	if pane.guardPrompt != nil && pane.guardPrompt.request.Snippet {
		pane.clearGuardPrompt()
	}
}

func (a *App) startPaneSnippet(p *snippetPanel, item store.Snippet, execute bool) {
	pane, live := p.pane, p.live
	if !a.unlocked || live == nil || pane != a.activeSessionTab() || pane.conn.liveSession() != live ||
		!item.AppliesTo(pane.host) || !live.SnippetReady() {
		return
	}
	a.cancelPaneSnippet(pane)
	if pane.snippetDone != nil {
		select {
		case <-pane.snippetDone:
			pane.snippetDone = nil
		default:
			p.err = "上一条命令片段正在取消，请稍后重试。"
			return
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	op := &paneSnippetOperation{cancel: cancel, done: make(chan struct{}), live: live}
	pane.snippet = op
	a.closeSnippetPanel()
	a.terminalFocus = pane.term
	a.touchActivity()
	host := pane.host
	go func() {
		saved, command, err := a.store.ReadSnippet(ctx, a.vault, item.ID)
		if err == nil {
			if saved.AppliesTo(host) {
				err = live.ApplySnippet(ctx, command, execute)
			} else {
				err = store.ErrInvalidSnippet
			}
		}
		crypto.Zeroize(command)
		close(op.done)
		a.runUI(func() {
			if ctx.Err() == nil && pane.snippet == op && a.activeSessionTab() == pane && err != nil {
				a.cancelPaneSnippet(pane)
				a.pushToast("无法应用命令片段", err.Error(), "error")
			}
		})
	}()
}

func (a *App) renderSnippetDraft(c *ui.Context, pane *SessionTab) {
	if pane.snippet == nil || a.terminalFind != nil || a.hasOtherBlockingModal(pane) {
		return
	}
	if text, ok := pane.snippet.live.SnippetDraft(); ok {
		ui.Row(c.Key("snippet-command-draft")).Absolute().ZIndex(1).Bottom(8).Left(12).Right(12).
			Padding(7, 10).Gap(10).AlignItems(ui.Center).Radius(6).Background(colTopBarBg).Border(1, colBorder).
			Children(func() {
				ui.Text(c, "命令草稿").TextColor(colTextSecondary).FontSize(12)
				ui.Text(c, text).SingleLine().Grow(1).TextColor(colTextPrimary)
				ui.Text(c, "Enter 提交 · Esc 取消").TextColor(colTextDim).FontSize(11)
			})
		c.OnWindowShortcut(0, ui.KeyEscape, func() { a.cancelPaneSnippet(pane) })
	}
}

func (a *App) renderSnippetPanel(c *ui.Context) {
	p := a.snippets
	if p == nil {
		return
	}
	if !a.unlocked || p.pane != a.activeSessionTab() {
		a.closeSnippetPanel()
		return
	}
	dialog := ui.DialogBase(c.Key(p), &p.open, func(backdrop, panel ui.Element) {
		styleModalPanel(backdrop, panel, 680)
		panel.MaxHeight(610)
		ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "离线命令片段").Bold().FontSize(16).TextColor(colTextPrimary)
			if subtleButton(c, "关闭片段面板", 5, 8).Clicked() {
				p.open = false
			}
		})
		if p.err != "" {
			ui.Text(c, p.err).TextColor(colDanger)
		}
		if p.form != nil {
			a.renderSnippetForm(c, p)
			return
		}
		ready := p.live != nil && p.live.SnippetReady()
		if p.live != nil {
			ui.Text(c, "目标："+p.pane.promptTarget(p.pane.host.Name+" · "+p.pane.host.Address)).TextColor(colTextSecondary)
			if !ready {
				ui.Text(c, "请在远端 Bash 或 Zsh 启动配置中启用支持 OSC 133 A/B 的 shell 集成，然后重连并返回空闲的主提示符。").TextColor(colTextMuted)
				c.After(200 * time.Millisecond)
			}
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.TextInput(c.Key("snippet-query"), &p.query).Label("查找片段").Placeholder("搜索标题、标签、主机或分组").Grow(1).AutoFocus()
			if glowPrimaryButton(c, "新建片段", 5, 10).Clicked() {
				p.form = &snippetForm{item: store.Snippet{Scope: store.SnippetGlobal}}
				p.err = ""
			}
		})
		if p.live != nil {
			ui.Checkbox(c.Key("snippet-applicable"), &p.applicable, "仅显示当前目标可用的片段")
		}
		ui.Scroll(c.Key("snippet-list")).MaxHeight(370).Gap(5).Children(func() {
			query := strings.ToLower(strings.TrimSpace(p.query))
			count := 0
			for _, item := range p.entries {
				scope := a.snippetScopeLabel(item)
				applies := p.pane != nil && item.AppliesTo(p.pane.host)
				if p.applicable && !applies || !strings.Contains(strings.ToLower(item.Title+" "+strings.Join(item.Tags, " ")+" "+scope), query) {
					continue
				}
				count++
				a.renderSnippetRow(c.Key(item.ID), p, item, scope, ready && applies)
			}
			if count == 0 {
				ui.Text(c, "没有匹配的片段").TextColor(colTextMuted)
			}
		})
	})
	if dialog.Dismissed() || !p.open {
		a.closeSnippetPanel()
	}
}

func (a *App) renderSnippetRow(c *ui.Context, p *snippetPanel, item store.Snippet, scope string, canApply bool) {
	ui.Row(c).Padding(5, 7).Gap(6).AlignItems(ui.Center).Background(colCardBg).Radius(5).Children(func() {
		ui.Column(c).Grow(1).Children(func() {
			ui.Text(c, item.Title).TextColor(colTextPrimary).SingleLine()
			ui.Text(c, scope+" · "+strings.Join(item.Tags, "、")).FontSize(11).TextColor(colTextMuted).SingleLine()
		})
		if subtleButton(c, "填入", 5, 7).Disabled(!canApply).Clicked() {
			a.startPaneSnippet(p, item, false)
		}
		if subtleButton(c, "执行", 5, 7).Disabled(!canApply).Clicked() {
			a.startPaneSnippet(p, item, true)
		}
		if subtleButton(c, "编辑", 5, 7).Clicked() {
			meta, command, err := a.store.ReadSnippet(context.Background(), a.vault, item.ID)
			if err != nil {
				p.err = err.Error()
			} else {
				p.form = &snippetForm{item: meta, tags: strings.Join(meta.Tags, ", "), command: string(command)}
				p.err = ""
			}
			crypto.Zeroize(command)
		}
		if p.deleteID == item.ID {
			if dangerActionButton(c, "确认删除", 5, 7).Clicked() {
				p.deleteID = 0
				if err := a.store.DeleteSnippet(context.Background(), a.vault, item.ID); err != nil {
					p.err = err.Error()
				} else {
					a.reloadSnippets(p)
				}
			}
			if subtleButton(c, "取消", 5, 7).Clicked() {
				p.deleteID = 0
			}
		} else if subtleButton(c, "删除", 5, 7).Clicked() {
			p.deleteID = item.ID
		}
	})
}

func (a *App) renderSnippetForm(c *ui.Context, p *snippetPanel) {
	form := p.form
	ui.TextInput(c.Key("snippet-title"), &form.item.Title).Label("片段标题").Placeholder("标题").FillWidth().AutoFocus()
	ui.TextInput(c.Key("snippet-tags"), &form.tags).Label("片段标签").Placeholder("标签，用逗号分隔").FillWidth()
	ui.TextInput(c.Key("snippet-command"), &form.command).Label("片段命令").Placeholder("单行命令").FillWidth()
	ui.PopoverMenuButton(c.Key("snippet-scope"), a.snippetScopeLabel(form.item), func(menu *ui.Menu) {
		if menu.Item("所有主机").Chosen() {
			form.item.Scope, form.item.HostID, form.item.GroupID = store.SnippetGlobal, 0, 0
		}
		menu.Submenu("限定主机", func(sub *ui.Menu) {
			for _, host := range a.hosts {
				if sub.Item(host.Name).ID(fmt.Sprint(host.ID)).Chosen() {
					form.item.Scope, form.item.HostID, form.item.GroupID = store.SnippetHost, host.ID, 0
				}
			}
		})
		menu.Submenu("限定分组", func(sub *ui.Menu) {
			for _, group := range a.hostGroups {
				if sub.Item(group.Name).ID(fmt.Sprint(group.ID)).Chosen() {
					form.item.Scope, form.item.HostID, form.item.GroupID = store.SnippetGroup, 0, group.ID
				}
			}
		})
	})
	ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
		if subtleButton(c, "取消编辑", 5, 9).Clicked() {
			p.closeForm()
			p.err = ""
		} else if glowPrimaryButton(c, "保存片段", 5, 10).Clicked() {
			form.item.Tags = strings.FieldsFunc(form.tags, func(r rune) bool { return r == ',' || r == '，' })
			command := []byte(form.command)
			_, err := a.store.SaveSnippet(context.Background(), a.vault, form.item, command)
			crypto.Zeroize(command)
			if err != nil {
				p.err = err.Error()
			} else {
				p.closeForm()
				a.reloadSnippets(p)
			}
		}
	})
}

func (a *App) snippetScopeLabel(item store.Snippet) string {
	switch item.Scope {
	case store.SnippetGlobal:
		return "所有主机"
	case store.SnippetHost:
		for _, host := range a.hosts {
			if item.HostID == host.ID {
				return "主机：" + host.Name
			}
		}
	case store.SnippetGroup:
		for _, group := range a.hostGroups {
			if item.GroupID == group.ID {
				return "分组：" + group.Name
			}
		}
	}
	return "待重新关联"
}
