package desktopui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"ssh-guard/internal/ai"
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
	script           *scriptPanel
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
	ai     bool
}

func (a *App) hasSecurityPromptOpen(pane *SessionTab) bool {
	return a.vaultDialog != nil || a.tofuOpen || a.jumpServerAuthPrompt() != nil || (pane != nil && (pane.authPrompt != nil || pane.guardPrompt != nil))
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
		if a.fleet != nil && a.fleet.script == p.script {
			a.closeFleet()
		}
		p.closeScript()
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
	a.loadSnippetPreview(p, item.ID)
	if p.previewID != item.ID {
		return
	}
	if scriptNeedsPreview(p.previewCmd) {
		a.openSnippetScript(p, item)
		return
	}
	pane, live := p.pane, p.live
	if !a.unlocked || live == nil || pane != a.activeSessionTab() || pane.conn.liveSession() != live ||
		!item.AppliesTo(pane.host) || !live.SnippetReady() {
		return
	}
	host := pane.host
	started := a.runPaneSnippet(pane, live, false, func(ctx context.Context) error {
		saved, command, err := a.store.ReadSnippet(ctx, a.vault, item.ID)
		defer crypto.Zeroize(command)
		if err != nil {
			return err
		}
		if !saved.AppliesTo(host) {
			return store.ErrInvalidSnippet
		}
		return live.ApplySnippet(ctx, command, execute)
	})
	if !started {
		p.err = a.tr("上一条命令片段正在取消，请稍后重试。", "The previous snippet is being cancelled. Try again shortly.")
		return
	}
	a.closeSnippetPanel()
}

func (a *App) canStartAICommandDraft(pane *SessionTab, live *sshproxy.LiveSession) bool {
	if !a.unlocked || pane == nil || pane != a.activeSessionTab() || pane.kind != tabKindSSH ||
		pane.closing || pane.status != "connected" || pane.conn == nil || live == nil ||
		pane.conn.liveSession() != live || a.hasSecurityPromptOpen(pane) {
		return false
	}
	if pane.workspace != nil && pane.workspace.syncInput.Load() {
		return false
	}
	if pane.snippet != nil && !chanReady(pane.snippet.done) || pane.snippetDone != nil && !chanReady(pane.snippetDone) {
		return false
	}
	return live.SnippetReady()
}

// An AI candidate can only enter the local draft editor. Enter and any guard
// confirmation are handled by the original SSH session, like a saved snippet.
func (a *App) startAICommandDraft(pane *SessionTab, live *sshproxy.LiveSession, command string) bool {
	if !a.canStartAICommandDraft(pane, live) || !ai.ValidCommand(command) {
		return false
	}
	revision, primary, ok := live.CompletionContext()
	if !ok || !primary {
		return false
	}
	if d := a.aiTerminal; d != nil && d.completion != nil && d.completion.revision != revision {
		return false
	}
	return a.runPaneSnippet(pane, live, true, func(ctx context.Context) error {
		candidate := []byte(command)
		defer crypto.Zeroize(candidate)
		return live.ApplyCommandDraft(ctx, candidate, revision)
	})
}

func (a *App) runPaneSnippet(pane *SessionTab, live *sshproxy.LiveSession, fromAI bool, apply func(context.Context) error) bool {
	a.cancelPaneSnippet(pane)
	if pane.snippetDone != nil && !chanReady(pane.snippetDone) {
		return false
	}
	pane.snippetDone = nil
	epoch, attempt := a.unlockEpoch.Load(), pane.dialAttempt
	ctx, cancel := context.WithCancel(context.Background())
	op := &paneSnippetOperation{cancel: cancel, done: make(chan struct{}), live: live, ai: fromAI}
	pane.snippet = op
	a.terminalFocus = pane.term
	a.touchActivity()
	go func() {
		err := apply(ctx)
		close(op.done)
		a.runUIEpoch(epoch, func() {
			if ctx.Err() != nil || pane.snippet != op {
				return
			}
			if a.activeSessionTab() != pane || pane.dialAttempt != attempt || pane.conn.liveSession() != live ||
				fromAI && pane.workspace != nil && pane.workspace.syncInput.Load() {
				a.cancelPaneSnippet(pane)
				return
			}
			if err != nil {
				a.cancelPaneSnippet(pane)
				a.pushToast(a.tr("无法应用命令片段", "Cannot apply command snippet"), err.Error(), "error")
			}
		})
	}()
	return true
}

func (a *App) renderSnippetDraft(c *ui.Context, pane *SessionTab) {
	if pane.snippet == nil || a.terminalFind != nil || a.hasOtherBlockingModal(pane) {
		return
	}
	palette := colors(c)
	if text, ok := pane.snippet.live.SnippetDraft(); ok {
		ui.Row(c.Key("snippet-command-draft")).Absolute().ZIndex(1).Bottom(8).Left(12).Right(12).
			Padding(7, 10).Gap(10).AlignItems(ui.Center).Radius(6).Background(palette.TopBarBg).Border(1, palette.Border).
			Children(func() {
				ui.Text(c, a.tr("命令草稿", "Command draft")).TextColor(palette.TextSecondary).FontSize(12).
					Tooltip(a.tr("Enter 提交 · Esc 取消", "Enter to submit · Esc to cancel"))
				ui.Text(c, text).SingleLine().Grow(1).TextColor(palette.TextPrimary)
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
	command := []byte(strings.ReplaceAll(form.command, "\r\n", "\n"))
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
	if a.fleet != nil && a.fleet.script == p.script {
		return
	}
	if !a.unlocked || p.pane != a.activeSessionTab() {
		a.closeSnippetPanel()
		return
	}
	palette := colors(c)
	dialog := ui.DialogBase(c.Key(p), &p.open, func(backdrop, panel ui.Element) {
		styleModalPanel(c, backdrop, panel, 680)
		panel.MaxHeight(610)
		if p.script != nil {
			a.renderScriptPanel(c, p, p.script)
			return
		}
		modalHeader(c, a.tr("命令片段", "Snippets"), func() { p.open = false })
		errorBanner(c, p.err)
		if p.form != nil {
			a.renderSnippetForm(c, p)
			return
		}
		ready := p.live != nil && p.live.SnippetReady()
		if p.live != nil {
			ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, a.tr("目标：", "Target: ")+p.pane.promptTarget(p.pane.host.Name)).FontSize(12).TextColor(palette.TextSecondary).SingleLine().Shrink(1)
				if !ready {
					ui.Text(c, a.tr("Shell 尚未就绪", "Shell not ready")).FontSize(11.5).TextColor(palette.Warn).
						Tooltip(a.tr("请在远端 Bash 或 Zsh 启用 shell 集成，重连后回到空闲提示符即可插入或执行。", "Enable shell integration (OSC 133) in remote Bash/Zsh to insert or run snippets at an idle prompt."))
					c.After(200 * time.Millisecond)
				}
			})
		} else {
			if len(a.hosts) == 0 {
				ui.Text(c, a.tr("当前无已连接的 SSH 窗格，仅支持管理片段。", "No connected SSH pane. Managing snippets only.")).FontSize(12).TextColor(palette.TextDim)
			}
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
			inp := ui.TextInput(c.Key("snippet-query"), &p.query).Label(a.tr("查找片段", "Find snippets")).Placeholder(a.tr("搜索标题、标签、主机或分组", "Search title, tags, host, or group")).Grow(1).AutoFocus()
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
			if subtleButton(c, a.tr("批量执行…", "Run on Hosts..."), 5, 10).Clicked() {
				a.beginScript(p, store.Snippet{Scope: store.SnippetGlobal}, "")
			}
			if glowPrimaryButton(c, a.tr("新建片段", "New Snippet"), 5, 10).Clicked() {
				p.clearPreview()
				p.form = &snippetForm{item: store.Snippet{Scope: store.SnippetGlobal}}
				p.err = ""
			}
		})
		if p.live != nil {
			ui.Checkbox(c.Key("snippet-applicable"), &p.applicable, a.tr("仅显示当前目标可用的片段", "Only show snippets for current host"))
		}
		ui.Scroll(c.Key("snippet-list")).MaxHeight(370).Gap(5).Children(func() {
			for _, item := range filtered {
				scope := a.snippetScopeLabel(item)
				applies := p.pane != nil && item.AppliesTo(p.pane.host)
				a.renderSnippetRow(c.Key(item.ID), p, item, scope, ready && applies)
			}
			if len(filtered) == 0 {
				emptyMsg := a.tr("没有匹配的片段", "No matching snippets")
				if len(p.entries) == 0 {
					emptyMsg = a.tr("暂无命令片段，点击右上角「新建片段」添加", "No snippets yet. Click \"New Snippet\" to add one.")
				}
				ui.Box(c).Padding(18, 12).Center().Children(func() {
					ui.Text(c, emptyMsg).FontSize(12).TextColor(palette.TextMuted)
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
	palette := colors(c)
	rowBg, rowBorder := palette.CardBg, palette.Border
	if selected {
		rowBg = palette.CardBgHover
		rowBorder = palette.Accent.Alpha(0.45)
	}
	row := ui.Column(c).FillWidth().Padding(7, 9).Gap(4).Radius(6).Background(rowBg).Border(1, rowBorder)
	row.Children(func() {
		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			infoBtn := ui.ButtonBase(c.Key("select")).Grow(1).Shrink(1).Cursor(ui.CursorPointer)
			infoBtn.Children(func() {
				ui.Column(c).FillWidth().Gap(2).Children(func() {
					ui.Text(c, item.Title).FontSize(12.5).Bold().TextColor(palette.TextPrimary).SingleLine()
					meta := scope
					if len(item.Tags) > 0 {
						meta += " · " + strings.Join(item.Tags, "、")
					}
					ui.Text(c, meta).FontSize(11).TextColor(palette.TextMuted).SingleLine()
				})
			})
			if infoBtn.Clicked() {
				p.selectedID = item.ID
				a.loadSnippetPreview(p, item.ID)
			}

			if p.previewID != item.ID {
				if subtleButton(c, a.tr("预览", "Preview"), 4, 7).Clicked() {
					p.selectedID = item.ID
					a.loadSnippetPreview(p, item.ID)
				}
			}
			if p.previewID == item.ID && scriptNeedsPreview(p.previewCmd) {
				if glowPrimaryButton(c, a.tr("预览执行…", "Preview Run..."), 4, 8).Tooltip(a.tr("选择主机、填写参数并预览脚本", "Choose hosts, fill parameters and preview")).Clicked() {
					a.openSnippetScript(p, item)
				}
			} else {
				if subtleButton(c, a.tr("多机…", "Hosts..."), 4, 7).Clicked() {
					a.openSnippetScript(p, item)
				}
				if applyDisabledButton(subtleButton(c, a.tr("填入", "Insert"), 4, 8), !canApply).Tooltip(a.tr("插入命令草稿到终端提示符（需手动回车）", "Insert command draft at prompt (manual Enter)")).Clicked() {
					a.startPaneSnippet(p, item, false)
				}
				if applyDisabledButton(glowPrimaryButton(c, a.tr("执行", "Run"), 4, 8), !canApply).Tooltip(a.tr("立即发送并执行命令", "Send and execute immediately")).Clicked() {
					a.startPaneSnippet(p, item, true)
				}
			}
			if subtleButton(c, a.tr("编辑", "Edit"), 4, 7).Clicked() {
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
				if dangerActionButton(c, a.tr("确认删除", "Delete"), 4, 7).Clicked() {
					p.deleteID = 0
					if err := a.store.DeleteSnippet(context.Background(), a.vault, item.ID); err != nil {
						p.err = err.Error()
					} else {
						a.reloadSnippets(p)
					}
				}
				if subtleButton(c, a.tr("取消", "Cancel"), 4, 7).Clicked() {
					p.deleteID = 0
				}
			} else if subtleButton(c, a.tr("删除", "Delete"), 4, 7).Clicked() {
				p.deleteID = item.ID
			}
		})
		if p.previewID == item.ID && p.previewCmd != "" {
			ui.Box(c).FillWidth().Padding(5, 8).Radius(5).Background(palette.InputBg).Border(1, palette.Border).Children(func() {
				ui.Text(c, p.previewCmd).FontSize(11.5).TextColor(palette.AccentText).SingleLine()
			})
		}
	})
}

func (a *App) renderSnippetForm(c *ui.Context, p *snippetPanel) {
	form := p.form
	heading := a.tr("新建片段", "New Snippet")
	if form.item.ID != 0 {
		heading = a.tr("编辑片段", "Edit Snippet")
	}
	ui.Column(c).Gap(8).OnShortcut(0, ui.KeyEscape, func() {
		p.closeForm()
		p.err = ""
	}).Children(func() {
		ui.Text(c, heading).FontSize(13).Bold().TextColor(colors(c).TextSecondary)
		ui.Field(c, a.tr("标题 *", "Title *"), func() {
			if ui.TextInput(c.Key("snippet-title"), &form.item.Title).Label(a.tr("片段标题", "Title")).Placeholder(a.tr("例如：查看磁盘占用", "e.g. Check disk usage")).FillWidth().AutoFocus().Submitted() {
				a.saveSnippetForm(p)
			}
		})
		ui.Field(c, a.tr("标签（逗号分隔）", "Tags (comma-separated)"), func() {
			if ui.TextInput(c.Key("snippet-tags"), &form.tags).Label(a.tr("片段标签", "Tags")).Placeholder(a.tr("例如：ops, disk", "e.g. ops, disk")).FillWidth().Submitted() {
				a.saveSnippetForm(p)
			}
		})
		ui.Field(c, a.tr("命令 *", "Command *"), func() {
			ui.TextArea(c.Key("snippet-command"), &form.command).Label(a.tr("片段命令", "Command")).Placeholder(a.tr("支持多行，例如 journalctl -u {{service}}", "Multi-line script, e.g. journalctl -u {{service}}")).FillWidth().Height(112)
		})
		ui.Field(c, a.tr("适用范围", "Scope"), func() {
			ui.PopoverMenuButton(c.Key("snippet-scope"), a.snippetScopeLabel(form.item), func(menu *ui.Menu) {
				if menu.Item(a.tr("所有主机", "All Hosts")).Chosen() {
					form.item.Scope, form.item.HostID, form.item.GroupID = store.SnippetGlobal, 0, 0
				}
				menu.Submenu(a.tr("限定主机", "Specific Host"), func(sub *ui.Menu) {
					if len(a.hosts) == 0 {
						sub.Item(a.tr("暂无主机", "No hosts")).Disabled(true)
						return
					}
					for _, host := range a.hosts {
						if sub.Item(host.Name).ID(fmt.Sprint(host.ID)).Chosen() {
							form.item.Scope, form.item.HostID, form.item.GroupID = store.SnippetHost, host.ID, 0
						}
					}
				})
				menu.Submenu(a.tr("限定分组", "Specific Group"), func(sub *ui.Menu) {
					if len(a.hostGroups) == 0 {
						sub.Item(a.tr("暂无分组", "No groups")).Disabled(true)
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
			if subtleButton(c, a.tr("取消编辑", "Cancel"), 5, 9).Clicked() {
				p.closeForm()
				p.err = ""
			} else if glowPrimaryButton(c, a.tr("保存片段", "Save"), 5, 10).Clicked() {
				a.saveSnippetForm(p)
			}
		})
	})
}

func (a *App) snippetScopeLabel(item store.Snippet) string {
	switch item.Scope {
	case store.SnippetGlobal:
		return a.tr("所有主机", "All Hosts")
	case store.SnippetHost:
		for _, host := range a.hosts {
			if item.HostID == host.ID {
				return a.tr("主机：", "Host: ") + host.Name
			}
		}
	case store.SnippetGroup:
		for _, group := range a.hostGroups {
			if item.GroupID == group.ID {
				return a.tr("分组：", "Group: ") + group.Name
			}
		}
	}
	return a.tr("待重新关联", "Unlinked")
}
