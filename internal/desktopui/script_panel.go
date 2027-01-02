package desktopui

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

var scriptVariable = regexp.MustCompile("[{][{][\\p{L}_][\\p{L}\\p{N}_-]*[}][}]")

func scriptNeedsPreview(command string) bool {
	return strings.ContainsAny(command, "\n\r\t") || scriptVariable.MatchString(command)
}

type scriptTarget struct {
	host        store.Host
	live        *sshproxy.LiveSession
	selected    bool
	plan        *sshproxy.ScriptPlan
	result      sshproxy.CommandResult
	done        bool
	finished    time.Time
	fleetOrigin *fleetTarget
}

type scriptPanel struct {
	command, preview, query     string
	params                      map[string]*string
	targets                     []*scriptTarget
	chosen                      []*scriptTarget
	selected                    *scriptTarget
	cancel                      context.CancelFunc
	preparing, running, started bool
}

func (p *snippetPanel) closeScript() {
	if p.script != nil && p.script.cancel != nil {
		p.script.cancel()
	}
	p.script = nil
	p.err = ""
}

func (a *App) openScriptPanel() {
	if !a.unlocked || a.hasSecurityPromptOpen(a.activeSessionTab()) {
		return
	}
	a.openSnippetPanel()
	a.beginScript(a.snippets, store.Snippet{Scope: store.SnippetGlobal}, "")
	if a.sidebar.selectedHosts != nil {
		visible := a.selectedInventoryHosts(a.filteredHosts())
		for _, t := range a.snippets.script.targets {
			t.selected = slices.Contains(visible, t.host.ID)
		}
	}
}

func (a *App) openSnippetScript(p *snippetPanel, item store.Snippet) {
	saved, cmd, err := a.store.ReadSnippet(context.Background(), a.vault, item.ID)
	if err != nil {
		p.err = err.Error()
		return
	}
	defer crypto.Zeroize(cmd)
	a.beginScript(p, saved, string(cmd))
}

func (a *App) scriptConnections(preferred *SessionTab) map[int64]*SessionTab {
	// A host can have several tabs. Execute once per host and prefer the
	// active tab's transport if it still points at the saved endpoint.
	online := make(map[int64]*SessionTab)
	for _, tab := range a.tabs {
		if tab.conn != nil && !tab.closing && tab.conn.liveSession() != nil && (online[tab.host.ID] == nil || tab == preferred) {
			online[tab.host.ID] = tab
		}
	}
	return online
}

func (a *App) beginScript(p *snippetPanel, item store.Snippet, command string) {
	p.closeScript()
	d := &scriptPanel{command: command, params: make(map[string]*string)}
	p.script = d
	online := a.scriptConnections(p.pane)
	for _, h := range a.hosts {
		if !supportsBackground(h) || !item.AppliesTo(h) {
			continue
		}
		t := &scriptTarget{host: h, selected: p.pane != nil && h.ID == p.pane.host.ID}
		if tab := online[h.ID]; tab != nil && tab.host.SameSSHRoute(h) {
			t.live = tab.conn.liveSession()
		}
		d.targets = append(d.targets, t)
	}
	if item.Scope == store.SnippetHost && len(d.targets) == 1 {
		d.targets[0].selected = true
	}
}

func (d *scriptPanel) variables() []string {
	if len(d.command) > store.MaxSnippetCommandBytes {
		return nil
	}
	var keys []string
	seen := make(map[string]bool)
	for _, key := range scriptVariable.FindAllString(d.command, -1) {
		if !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}
	return keys
}

// Substitute only original placeholders. A value containing another placeholder
// remains literal. Preview and execution share exactly the same expanded text.
func (d *scriptPanel) expand() (string, error) {
	command := strings.ReplaceAll(d.command, "\r\n", "\n")
	if err := store.ValidateScript([]byte(command)); err != nil {
		return "", err
	}
	var out strings.Builder
	offset := 0
	for _, at := range scriptVariable.FindAllStringIndex(command, -1) {
		param := d.params[command[at[0]:at[1]]]
		if param == nil {
			return "", store.ErrInvalidSnippet
		}
		value := *param
		if strings.TrimSpace(value) == "" || strings.ContainsAny(value, "\n\r") || len(value) > store.MaxSnippetCommandBytes || out.Len()+len(value) > store.MaxSnippetCommandBytes {
			return "", store.ErrInvalidSnippet
		}
		out.WriteString(command[offset:at[0]])
		out.WriteString(value)
		offset = at[1]
	}
	out.WriteString(command[offset:])
	expanded := out.String()
	return expanded, store.ValidateScript([]byte(expanded))
}

func (a *App) previewScript(p *snippetPanel, d *scriptPanel) {
	command, err := d.expand()
	if err != nil {
		p.err = a.tr("请检查脚本和必填参数，展开后最多 16 KiB。", "Check the script and required values. Maximum expanded size is 16 KiB.")
		return
	}
	var inventory *store.RouteInventory
	if a.aiEnabled {
		// Failure to bind diagnostic sources never blocks an ordinary batch.
		inventory, _ = a.fleetInventory(d.targets)
	}
	var targets []*scriptTarget
	for _, t := range d.targets {
		if t.selected {
			target := &scriptTarget{host: t.host, live: t.live}
			if inventory != nil {
				if bound, err := a.bindFleetSource(inventory, "batch", t.host, t.live); err == nil {
					target.fleetOrigin = &bound
				}
			}
			targets = append(targets, target)
		}
	}
	if len(targets) == 0 {
		p.err = a.tr("请选择目标主机", "Select target hosts.")
		return
	}
	p.err = ""
	// Loading per-host exceptions and decrypting custom rules may take time
	// for a large group. Publish the preview only once every check is complete.
	ctx, cancel := context.WithCancel(context.Background())
	d.preparing, d.cancel = true, cancel
	epoch := a.unlockEpoch.Load()
	a.trackTeardown(func() {
		defer cancel()
		for _, target := range targets {
			if ctx.Err() != nil {
				return
			}
			target.plan, target.result.Err = sshproxy.PrepareScript(ctx, a.store, a.vault, target.host, command)
			target.done = target.result.Err != nil
		}
		a.runUIEpoch(epoch, func() {
			if p.script != d {
				return
			}
			d.preparing = false
			d.preview = command
			d.chosen = targets
			d.selected = targets[0]
		})
	})
}

func (a *App) startScript(p *snippetPanel, d *scriptPanel) {
	if !a.unlocked || a.snippets != p || p.script != d || d.preview == "" || d.started {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	d.running, d.started = true, true
	a.touchActivity()
	epoch := a.unlockEpoch.Load()
	type task struct {
		target *scriptTarget
		cfg    sshproxy.BridgeConfig
	}
	tasks := make(chan task, len(d.chosen))
	for _, t := range d.chosen {
		if t.plan != nil {
			tasks <- task{t, a.backgroundConfig(&t.host)}
		}
	}
	close(tasks)
	a.trackTeardown(func() {
		defer cancel()
		var workers sync.WaitGroup
		for range min(4, len(tasks)) {
			workers.Go(func() {
				for job := range tasks {
					if ctx.Err() != nil {
						return
					}
					t := job.target
					result := t.plan.Run(ctx, job.cfg, t.live, true)
					a.runUIEpoch(epoch, func() {
						if p.script == d {
							t.done = true
							t.finished = time.Now()
							t.result = result
						}
					})
				}
			})
		}
		workers.Wait()
		a.runUIEpoch(epoch, func() {
			if p.script != d {
				return
			}
			d.running = false
			for _, t := range d.chosen {
				if !t.done {
					t.done = true
					t.result.Err = context.Canceled
				}
				if t.finished.IsZero() {
					t.finished = time.Now()
				}
				t.selected = true
			}
		})
	})
}

func (a *App) renderScriptPanel(c *ui.Context, p *snippetPanel, d *scriptPanel) {
	a.modalHeader(c, a.tr("批量执行", "Run on Hosts"), func() { p.open = false })
	errorBanner(c, p.err)
	if d.preparing {
		ui.Text(c, a.tr("正在检查命令守卫规则…", "Checking command guard rules…")).TextColor(colors(c).TextSecondary)
		return
	}
	if d.preview != "" {
		a.renderScriptPreview(c, p, d)
		return
	}
	ui.TextArea(c.Key("script-source"), &d.command).FillWidth().Height(108).AutoFocus().Label(a.tr("脚本", "Script")).Placeholder(a.tr("输入命令或多行脚本，可用 {{service}} 等参数", "Command or script with optional {{service}} parameters"))
	if keys := d.variables(); len(keys) > 0 {
		ui.Scroll(c.Key("script-params")).MaxHeight(84).Gap(5).Children(func() {
			for _, key := range keys {
				if d.params[key] == nil {
					d.params[key] = new(string)
				}
				ui.Row(c.Key(key)).AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Text(c, key).Width(125).SingleLine().TruncateMiddle()
					ui.TextInput(c.Key(key), d.params[key]).Label(a.tr("填写 ", "Value for ") + key).Grow(1)
				})
			}
		})
	}
	ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
		ui.SearchField(c.Key("script-host-search"), &d.query).Placeholder(a.tr("筛选主机", "Filter hosts")).Grow(1).Height(29)
		ui.PopoverMenuButton(c.Key("script-group"), a.tr("选择分组", "Select Group"), func(m *ui.Menu) {
			if m.Item(a.tr("全部主机", "All Hosts")).Chosen() {
				for _, t := range d.targets {
					t.selected = true
				}
			}
			if m.Item(a.tr("所有已连接主机", "All Connected Hosts")).Chosen() {
				for _, t := range d.targets {
					t.selected = t.live != nil
				}
			}
			for _, g := range a.hostGroups {
				if m.Item(g.Name).Chosen() {
					for _, t := range d.targets {
						t.selected = slices.ContainsFunc(a.hostGroups, func(candidate store.HostLabel) bool {
							return candidate.ID == t.host.GroupID && store.GroupContains(g.Name, candidate.Name)
						})
					}
				}
			}
		})
		if subtleButton(c, a.tr("清空选择", "Clear"), 4, 7).Clicked() {
			for _, t := range d.targets {
				t.selected = false
			}
		}
	})
	count := 0
	ui.Scroll(c.Key("script-hosts")).MaxHeight(168).Gap(6).Children(func() {
		query := strings.ToLower(strings.TrimSpace(d.query))
		for _, t := range d.targets {
			label := t.host.Name + " · " + formatHostEndpoint(t.host)
			if strings.Contains(strings.ToLower(label), query) {
				ui.Row(c.Key(t.host.ID)).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Checkbox(c.Key(t.host.ID), &t.selected, label).Grow(1)
					if t.live != nil {
						ui.Text(c, a.tr("已连接", "Connected")).FontSize(11).TextColor(colors(c).Success)
					}
				})
			}
			if t.selected {
				count++
			}
		}
		if len(d.targets) == 0 {
			ui.Text(c, a.tr("没有适用的 SSH 主机", "No eligible SSH hosts")).TextColor(colors(c).TextMuted)
		}
	})
	ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
		if subtleButton(c, a.tr("命令片段", "Snippets"), 5, 10).Clicked() {
			p.closeScript()
		}
		if applyDisabledButton(glowPrimaryButton(c, a.trf("预览执行 (%d)", "Preview (%d)", count), 5, 11), count == 0).Clicked() {
			a.previewScript(p, d)
		}
	})
}

func (a *App) renderScriptPreview(c *ui.Context, p *snippetPanel, d *scriptPanel) {
	canAnalyze := a.aiEnabled && d.started && !d.running
	ui.TextArea(c.Key("script-preview"), &d.preview).Label(a.tr("执行预览", "Preview")).ReadOnly(true).Height(105).FillWidth()
	confirm := false
	ready := 0
	ui.Scroll(c.Key("script-review")).MaxHeight(174).Gap(4).Children(func() {
		for _, t := range d.chosen {
			status := a.tr("就绪", "Ready")
			fg := colors(c).TextMuted
			if t.plan != nil {
				ready++
			}
			switch {
			case errors.Is(t.result.Err, context.Canceled):
				status = a.tr("已取消", "Cancelled")
			case t.result.Err != nil:
				status = t.result.Err.Error()
				fg = colors(c).Danger
			case t.done:
				status = a.tr("成功", "Succeeded")
				fg = colors(c).Success
			case d.running:
				status = a.tr("执行中…", "Running…")
			case t.plan.Confirmation() != "":
				status = a.tr("需确认 · ", "Confirm · ") + t.plan.Confirmation()
				fg = colors(c).Warn
				confirm = true
			}
			ui.Row(c.Key(t.host.ID)).AlignItems(ui.Center).Gap(6).Children(func() {
				if canAnalyze {
					ui.Checkbox(c.Key("include"), &t.selected, "").Label(a.tr("纳入排障 ", "Include in diagnostics ") + t.host.Name).Tooltip(a.tr("纳入排障", "Include in diagnostics"))
				}
				btn := ui.ButtonBase(c.Key("output")).Grow(1).MinWidth(0).Padding(5, 7).Radius(5).Cursor(ui.CursorPointer)
				if d.selected == t {
					btn.Background(colors(c).Selection)
				}
				btn.Children(func() {
					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, t.host.Name+" · "+formatHostEndpoint(t.host)).FontSize(12).Grow(1).SingleLine().TruncateMiddle()
						ui.Text(c, status).SingleLine().TruncateMiddle().Shrink(1).FontSize(12).TextColor(fg).Tooltip(status)
					})
				})
				if btn.Clicked() {
					d.selected = t
				}
			})
		}
	})
	if d.started {
		result := &d.selected.result
		ui.TextArea(c.Key(d.selected), &result.Output).Label(a.tr("主机输出", "Host output")).ReadOnly(true).FillWidth().Height(132)
		if result.Truncated {
			ui.Text(c, a.tr("仅保留前 64 KiB", "First 64 KiB shown")).FontSize(11).TextColor(colors(c).Warn)
		}
	}
	ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
		if d.running {
			c.After(200 * time.Millisecond)
			if subtleButton(c, a.tr("取消执行", "Cancel Run"), 5, 10).Clicked() {
				d.cancel()
			}
			return
		}
		if subtleButton(c, a.tr("返回编辑", "Back to Edit"), 5, 10).Clicked() {
			d.preview = ""
			d.started = false
			d.chosen = nil
			d.selected = nil
			return
		}
		if d.started {
			if canAnalyze {
				empty := !slices.ContainsFunc(d.chosen, func(t *scriptTarget) bool { return t.selected })
				if applyDisabledButton(subtleButton(c, a.tr("AI 排障", "AI Diagnostics"), 5, 10), empty).Clicked() {
					a.openScriptFleet(d)
				}
			}
			if glowPrimaryButton(c, a.tr("完成", "Done"), 5, 10).Clicked() {
				p.open = false
			}
			return
		}
		if confirm {
			if dangerActionButton(c, a.trf("确认放行并执行 (%d)", "Approve and Run (%d)", ready), 5, 10).Clicked() {
				a.startScript(p, d)
			}
		} else if applyDisabledButton(glowPrimaryButton(c, a.trf("执行 (%d)", "Run (%d)", ready), 5, 10), ready == 0).Clicked() {
			a.startScript(p, d)
		}
	})
}
