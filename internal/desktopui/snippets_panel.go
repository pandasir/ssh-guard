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
	selectedID       int64
	previewID        int64
	previewCmd       string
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

func (a *App) hasSecurityPromptOpen(pane *SessionTab) bool {
	return a.vaultDialog != nil || a.tofuOpen || (pane != nil && (pane.authPrompt != nil || pane.guardPrompt != nil))
}

func (a *App) openSnippetPanel() {
	pane := a.activeSessionTab()
	if !a.unlocked || a.hasSecurityPromptOpen(pane) {
		return
	}
	a.touchActivity()
	a.closeSiblingModals()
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
	p.previewID = 0
	p.previewCmd = ""
}

func (p *snippetPanel) clearPreview() {
	p.previewID = 0
	p.previewCmd = ""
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
		p.clearPreview()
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

func (a *App) loadSnippetPreview(p *snippetPanel, id int64) {
	if !a.unlocked || id == 0 {
		return
	}
	if p.previewID == id && p.previewCmd != "" {
		return
	}
	p.clearPreview()
	_, command, err := a.store.ReadSnippet(context.Background(), a.vault, id)
	if err != nil {
		p.err = err.Error()
		return
	}
	p.previewID = id
	p.previewCmd = string(command)
	crypto.Zeroize(command)
}

func (a *App) filteredSnippets(p *snippetPanel) []store.Snippet {
	query := strings.ToLower(strings.TrimSpace(p.query))
	var out []store.Snippet
	for _, item := range p.entries {
		scope := a.snippetScopeLabel(item)
		applies := p.pane != nil && item.AppliesTo(p.pane.host)
		if p.applicable && !applies {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(item.Title+" "+strings.Join(item.Tags, " ")+" "+scope), query) {
			continue
		}
		out = append(out, item)
	}
	return out
}

func (a *App) saveSnippetForm(p *snippetPanel) {
	form := p.form
	if form == nil {
		return
	}
	form.item.Tags = strings.FieldsFunc(form.tags, func(r rune) bool { return r == ',' || r == '，' })
	command := []byte(form.command)
	_, err := a.store.SaveSnippet(context.Background(), a.vault, form.item, command)
	crypto.Zeroize(command)
	if err != nil {
		p.err = err.Error()
		return
	}
	p.closeForm()
	a.reloadSnippets(p)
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
		modalHeader(c, "命令片段", func() { p.open = false })
		errorBanner(c, p.err)
		if p.form != nil {
			a.renderSnippetForm(c, p)
			return
		}
		ready := p.live != nil && p.live.SnippetReady()
		if p.live != nil {
			ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, "目标："+p.pane.promptTarget(p.pane.host.Name)).FontSize(12).TextColor(colTextSecondary).SingleLine().Shrink(1)
				if !ready {
					ui.Text(c, "Shell 尚未就绪").FontSize(11.5).TextColor(colWarn).
						Tooltip("请在远端 Bash 或 Zsh 启用 shell 集成，重连后回到空闲提示符即可插入或执行。")
					c.After(200 * time.Millisecond)
				}
			})
		} else {
			ui.Text(c, "当前无已连接的 SSH 窗格，仅支持管理片段。").FontSize(12).TextColor(colTextDim)
		}

		filtered := a.filteredSnippets(p)
		if len(filtered) > 0 && p.selectedID == 0 {
			p.selectedID = filtered[0].ID
			if p.live != nil {
				a.loadSnippetPreview(p, p.selectedID)
			}
		} else if len(filtered) == 0 {
			p.selectedID = 0
			p.clearPreview()
		}

		moveSelection := func(delta int) {
			if len(filtered) == 0 {
				return
			}
			curIdx := -1
			for i, item := range filtered {
				if item.ID == p.selectedID {
					curIdx = i
					break
				}
			}
			nextIdx := curIdx + delta
			if nextIdx < 0 {
				nextIdx = len(filtered) - 1
			} else if nextIdx >= len(filtered) {
				nextIdx = 0
			}
			p.selectedID = filtered[nextIdx].ID
			a.loadSnippetPreview(p, p.selectedID)
		}

		panel.OnShortcut(0, ui.KeyDown, func() { moveSelection(1) }).
			OnShortcut(0, ui.KeyUp, func() { moveSelection(-1) })

		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			inp := ui.TextInput(c.Key("snippet-query"), &p.query).Label("查找片段").Placeholder("搜索标题、标签、主机或分组").Grow(1).AutoFocus()
			if inp.Changed() && len(filtered) > 0 {
				p.selectedID = filtered[0].ID
				if p.live != nil {
					a.loadSnippetPreview(p, p.selectedID)
				}
			}
			if len(filtered) > 0 && inp.Submitted() && ready {
				for _, item := range filtered {
					if item.ID == p.selectedID && p.pane != nil && item.AppliesTo(p.pane.host) {
						a.startPaneSnippet(p, item, false)
						break
					}
				}
			}
			if glowPrimaryButton(c, "新建片段", 5, 10).Clicked() {
				p.clearPreview()
				p.form = &snippetForm{item: store.Snippet{Scope: store.SnippetGlobal}}
				p.err = ""
			}
		})
		if p.live != nil {
			ui.Checkbox(c.Key("snippet-applicable"), &p.applicable, "仅显示当前目标可用的片段")
		}
		ui.Scroll(c.Key("snippet-list")).MaxHeight(370).Gap(5).Children(func() {
			for _, item := range filtered {
				scope := a.snippetScopeLabel(item)
				applies := p.pane != nil && item.AppliesTo(p.pane.host)
				a.renderSnippetRow(c.Key(item.ID), p, item, scope, ready && applies)
			}
			if len(filtered) == 0 {
				emptyMsg := "没有匹配的片段"
				if len(p.entries) == 0 {
					emptyMsg = "暂无命令片段，点击右上角「新建片段」添加"
				}
				ui.Box(c).Padding(18, 12).Center().Children(func() {
					ui.Text(c, emptyMsg).FontSize(12).TextColor(colTextMuted)
				})
			}
		})
	})
	if dialog.Dismissed() || !p.open {
		a.closeSnippetPanel()
	}
}

func (a *App) renderSnippetRow(c *ui.Context, p *snippetPanel, item store.Snippet, scope string, canApply bool) {
	selected := p.selectedID == item.ID
	rowBg, rowBorder := colCardBg, colBorder
	if selected {
		rowBg = colCardBgHover
		rowBorder = ui.RGBA(96, 165, 250, 0.45)
	}
	row := ui.Column(c).FillWidth().Padding(7, 9).Gap(4).Radius(6).Background(rowBg).Border(1, rowBorder)
	row.Children(func() {
		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			infoBtn := ui.ButtonBase(c.Key("select")).Grow(1).Shrink(1).Cursor(ui.CursorPointer)
			infoBtn.Children(func() {
				ui.Column(c).FillWidth().Gap(2).Children(func() {
					ui.Text(c, item.Title).FontSize(12.5).Bold().TextColor(colTextPrimary).SingleLine()
					meta := scope
					if len(item.Tags) > 0 {
						meta += " · " + strings.Join(item.Tags, "、")
					}
					ui.Text(c, meta).FontSize(11).TextColor(colTextMuted).SingleLine()
				})
			})
			if infoBtn.Clicked() {
				p.selectedID = item.ID
				a.loadSnippetPreview(p, item.ID)
			}

			if p.previewID != item.ID {
				if subtleButton(c, "预览", 4, 7).Clicked() {
					p.selectedID = item.ID
					a.loadSnippetPreview(p, item.ID)
				}
			}
			if applyDisabledButton(subtleButton(c, "填入", 4, 8), !canApply).Tooltip("插入命令草稿到终端提示符（需手动回车）").Clicked() {
				a.startPaneSnippet(p, item, false)
			}
			if applyDisabledButton(glowPrimaryButton(c, "执行", 4, 8), !canApply).Tooltip("立即发送并执行命令").Clicked() {
				a.startPaneSnippet(p, item, true)
			}
			if subtleButton(c, "编辑", 4, 7).Clicked() {
				meta, command, err := a.store.ReadSnippet(context.Background(), a.vault, item.ID)
				if err != nil {
					p.err = err.Error()
				} else {
					p.clearPreview()
					p.form = &snippetForm{item: meta, tags: strings.Join(meta.Tags, ", "), command: string(command)}
					p.err = ""
				}
				crypto.Zeroize(command)
			}
			if p.deleteID == item.ID {
				if dangerActionButton(c, "确认删除", 4, 7).Clicked() {
					p.deleteID = 0
					if err := a.store.DeleteSnippet(context.Background(), a.vault, item.ID); err != nil {
						p.err = err.Error()
					} else {
						a.reloadSnippets(p)
					}
				}
				if subtleButton(c, "取消", 4, 7).Clicked() {
					p.deleteID = 0
				}
			} else if subtleButton(c, "删除", 4, 7).Clicked() {
				p.deleteID = item.ID
			}
		})
		if p.previewID == item.ID && p.previewCmd != "" {
			ui.Box(c).FillWidth().Padding(5, 8).Radius(5).Background(colInputBg).Border(1, colBorder).Children(func() {
				ui.Text(c, p.previewCmd).FontSize(11.5).TextColor(colAccentText).SingleLine()
			})
		}
	})
}

func (a *App) renderSnippetForm(c *ui.Context, p *snippetPanel) {
	form := p.form
	heading := "新建片段"
	if form.item.ID != 0 {
		heading = "编辑片段"
	}
	ui.Column(c).Gap(8).OnShortcut(0, ui.KeyEscape, func() {
		p.closeForm()
		p.err = ""
	}).Children(func() {
		ui.Text(c, heading).FontSize(13).Bold().TextColor(colTextSecondary)
		ui.Field(c, "标题 *", func() {
			if ui.TextInput(c.Key("snippet-title"), &form.item.Title).Label("片段标题").Placeholder("例如：查看磁盘占用").FillWidth().AutoFocus().Submitted() {
				a.saveSnippetForm(p)
			}
		})
		ui.Field(c, "标签（逗号分隔）", func() {
			if ui.TextInput(c.Key("snippet-tags"), &form.tags).Label("片段标签").Placeholder("例如：ops, disk").FillWidth().Submitted() {
				a.saveSnippetForm(p)
			}
		})
		ui.Field(c, "命令 *", func() {
			if ui.TextInput(c.Key("snippet-command"), &form.command).Label("片段命令").Placeholder("单行命令，如 df -h").FillWidth().Submitted() {
				a.saveSnippetForm(p)
			}
		})
		ui.Field(c, "适用范围", func() {
			ui.PopoverMenuButton(c.Key("snippet-scope"), a.snippetScopeLabel(form.item), func(menu *ui.Menu) {
				if menu.Item("所有主机").Chosen() {
					form.item.Scope, form.item.HostID, form.item.GroupID = store.SnippetGlobal, 0, 0
				}
				menu.Submenu("限定主机", func(sub *ui.Menu) {
					if len(a.hosts) == 0 {
						sub.Item("暂无主机").Disabled(true)
						return
					}
					for _, host := range a.hosts {
						if sub.Item(host.Name).ID(fmt.Sprint(host.ID)).Chosen() {
							form.item.Scope, form.item.HostID, form.item.GroupID = store.SnippetHost, host.ID, 0
						}
					}
				})
				menu.Submenu("限定分组", func(sub *ui.Menu) {
					if len(a.hostGroups) == 0 {
						sub.Item("暂无分组").Disabled(true)
						return
					}
					for _, group := range a.hostGroups {
						if sub.Item(group.Name).ID(fmt.Sprint(group.ID)).Chosen() {
							form.item.Scope, form.item.HostID, form.item.GroupID = store.SnippetGroup, 0, group.ID
						}
					}
				})
			})
		})
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if subtleButton(c, "取消编辑", 5, 9).Clicked() {
				p.closeForm()
				p.err = ""
			} else if glowPrimaryButton(c, "保存片段", 5, 10).Clicked() {
				a.saveSnippetForm(p)
			}
		})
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
