package desktopui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/sshproxy"

	"github.com/egoist/mygo/ui"
)

type agentReview struct {
	plan                         agentPlan
	source                       *fleetSources
	prior                        *agentTask
	seq                          uint64
	showObjects, showLimit, auto bool
	expanded                     string
	invalid                      bool
}

type agentDetails struct {
	seq              uint64
	selected, prompt string
	showRequests     bool
}

type agentExcerpt struct {
	path        string
	version     uint64
	text, label string
	live        *sshproxy.LiveSession
}

func (a *App) attachAgentExcerpt(p *SessionTab, panel *remoteFilePanel, editor *remoteTextEditor, d *sftpAIReview) {
	clean, err := a.aiRedact(d.text, d.sources)
	if err != nil {
		d.err = a.aiRequestError(err)
		return
	}
	label := a.tr("配置选区", "Config selection")
	if editor.dirty() || !d.canRevise() {
		label = a.tr("本地草稿选区", "Local draft selection")
	}
	p.agentExcerpt = &agentExcerpt{path: editor.path, version: d.version, text: clean, label: label + " · " + time.Now().Format("15:04:05"), live: d.live}
	question := d.task
	editor.closeAIReview()
	if editor.dirty() {
		a.pushToast(a.tr("已选取草稿快照", "Draft selected"), a.tr("关闭编辑器后打开 AI 排查。", "Open AI Diagnosis after closing the editor."), "info")
		return
	}
	a.closeRemoteTextEditor(panel)
	a.fileWorkspace = false
	a.openAgent()
	if a.aiChat != nil && a.aiChat.pane == p {
		a.aiChat.question = question
	}
}

func (a *App) agentFileChanged(p *SessionTab, path string) {
	for _, pane := range a.tabs {
		if pane.host.ID != p.host.ID {
			continue
		}
		if r := pane.repair; r != nil && (r.form.file == path || r.form.mainConfig == path) && r.job == nil && r.phase == repairReview {
			r.invalidateReview()
			r.phase = repairSettings
			r.err = a.repairError(errRepairVersion)
		}
		if e := pane.agentExcerpt; e != nil && e.path == path {
			pane.agentExcerpt = nil
		}
		if t := pane.agent; t != nil {
			s := t.snapshot()
			if s.plan.scope.ConfigPath == path || s.plan.scope.LogPath == path || t.excerptPath == path {
				t.staleFile()
			}
		}
	}
}

func (a *App) openAgent() {
	p := a.activeSessionTab()
	if !a.canDiagnose(p) || a.hasBlockingModal(p) {
		return
	}
	if d := a.aiChat; d != nil && d.diagnose {
		if p.repair != nil && !d.remediate {
			a.openRemediation(p)
			return
		}
		a.dismissAIChat()
		return
	}
	if a.aiChat == nil {
		a.openAIChat(true)
	}
	if d := a.aiChat; d != nil && d.request == nil {
		a.selectAgentMode(d, true)
		d.remediate = p.repair != nil
	}
}

func (a *App) selectAgentMode(d *aiChatPanel, diagnose bool) {
	d.comparison = nil
	d.memory = nil
	d.diagnose = diagnose
	d.remediate = false
	d.preview, d.reviewedQuestion, d.err = "", "", ""
	d.details, d.review = agentDetails{}, nil
	d.focus = true
	if e := d.pane.agentExcerpt; diagnose && e != nil && d.pane.agent == nil {
		if e.live == d.pane.conn.liveSession() {
			a.addAIAttachment(d.pane, &d.attachments, aiAttachment{label: e.label, text: e.text})
			d.excerptPath = e.path
		}
		d.pane.agentExcerpt = nil
	}
	a.touchActivity()
}

func (a *App) expandInline(d *terminalAI, diagnose bool) {
	if d.request != nil || d.completion != nil || !a.checkAIReview(d) {
		return
	}
	text, reply, cmd, task := d.text, d.reply, d.candidate, d.task
	if d.stopped || d.err != "" {
		reply, cmd = "", ""
	}
	search, files := d.fromHostSearch, d.fromFiles
	a.closeTerminalAI()
	a.openAIChat(true)
	chat := a.aiChat
	if chat == nil {
		return
	}
	chat.fromHostSearch, chat.fromFiles = search, files
	a.selectAgentMode(chat, diagnose)
	h := chat.pane.conversation
	if reply != "" || cmd != "" {
		answer := strings.TrimSpace(reply + "\n" + cmd)
		redacted, err := a.aiRedact(answer, h.sources)
		if err != nil {
			chat.err = a.aiRequestError(err)
			return
		}
		if task != ai.Generate {
			// A terminal selection is a one-turn attachment, not a stored question.
			a.addAIAttachment(chat.pane, &chat.attachments, aiAttachment{label: a.tr("终端选区", "Terminal selection"), text: text})
			text = a.aiTitle(task)
		}
		h.remember(text, redacted)
		i := len(h.turns) - 1
		if cmd != "" && redacted == answer && ai.ValidCommand(cmd) {
			h.turns[i].command = cmd
		}
		chat.useTurn[i] = true
	} else if task == ai.Generate {
		chat.question = text
	} else if text != "" {
		a.addAIAttachment(chat.pane, &chat.attachments, aiAttachment{label: a.tr("终端选区", "Terminal selection"), text: text})
		chat.question = a.aiTitle(task)
	}
}

func (a *App) recheckAgent(p *SessionTab) {
	if r := p.repair; r != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
		if !a.fleetAttemptCurrent(r.source.live[0]) || a.verifyFleetSources(ctx, r.source) != nil {
			a.returnMemoryDraft(p)
			p.closeRemediation()
		}
		cancel()
	}
	if t := p.agent; t != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
		defer cancel()
		if !a.fleetAttemptCurrent(t.sources.live[0]) || t.validate(ctx) != nil {
			a.returnMemoryDraft(p)
			p.closeAgent()
		}
	}
}

func (a *App) checkAgentViews(c *ui.Context) {
	for _, p := range a.tabs {
		if r := p.repair; r != nil {
			a.pollRemediation(p)
			if r.job != nil {
				c.After(100 * time.Millisecond)
			}
		}
		t := p.agent
		if t == nil {
			continue
		}
		s := t.snapshot()
		if (t.sources.memory != nil || len(t.sources.comparisons) > 0) && s.phase == agentFinished {
			c.After(500 * time.Millisecond)
			if time.Now().After(t.nextMemoryCheck) {
				t.nextMemoryCheck = time.Now().Add(500 * time.Millisecond)
				if t.validate(context.Background()) != nil {
					if len(t.sources.comparisons) > 0 {
						a.returnMemoryDraft(p)
						p.closeAgent()
					} else {
						a.invalidateMemory(p.host.ID)
					}
					continue
				}
			}
		}
		target := t.sources.live[0]
		if s.phase == agentInvalid || !a.aiEnabled || p.conn != target.conn || p.dialAttempt != target.attempt || p.conn.liveSession() != target.live || !target.live.TransportOpen() {
			a.returnMemoryDraft(p)
			p.closeAgent()
			if d := a.aiChat; d != nil && d.pane == p && d.diagnose {
				d.clearDraft()
				d.details = agentDetails{}
				d.err = a.aiSourceError()
			}
			continue
		}
		if s.phase < agentFinished {
			c.After(250 * time.Millisecond)
		}
	}
}

func (a *App) newAgentReview(d *aiChatPanel) {
	if d.diagnose && d.memory == nil && d.excerptPath == "" && observationIntent(d.question) && a.checkAIChat(d) {
		a.openObservation(d.pane, d.question, nil)
		return
	}
	a.previewChat(d)
	if (d.preview == "" || d.err != "") && (d.memory == nil || d.memory.base == "") {
		return
	}
	sources, err := a.bindAgent(d.pane, d.settings)
	if err != nil {
		d.err = a.aiSourceError()
		d.preview = ""
		d.memory = nil
		return
	}
	mask := ai.AliasRedactor(agentAliases(sources.live[0]))
	if d.memory == nil {
		d.preview, err = mask(d.preview)
	}
	if err == nil {
		d.reviewedQuestion, err = mask(d.reviewedQuestion)
	}
	if err != nil {
		d.err = a.aiRequestError(err)
		d.preview = ""
		return
	}
	plan := agentPlan{goal: d.reviewedQuestion, expires: time.Now().Add(agentLifetime), limit: agentMaxTools, autoLimit: agentMaxRounds - 1}
	q := strings.ToLower(plan.goal)
	if strings.Contains(q, "502") || strings.Contains(q, "nginx") {
		plan.scope.LogPath = "/var/log/nginx/access.log"
		plan.scope.ConfigPath = "/etc/nginx/nginx.conf"
	}
	if strings.Contains(q, "磁盘") || strings.Contains(q, "空间") || strings.Contains(q, "容量") || strings.Contains(q, "disk") || strings.Contains(q, "space") || strings.Contains(q, "inode") {
		plan.scope.Path = "/"
	}
	if d.previousScope != (sshproxy.AgentScope{}) {
		plan.scope = d.previousScope
	}
	if m := d.memory; m != nil && m.book != nil {
		plan.book = m.book
		plan.repair = m.mode == "agent"
		plan.scope = sshproxy.AgentScope{Path: m.initialPath()}
	}
	if d.comparison != nil {
		sources = d.comparison
		plan.autoLimit = 0
	}
	r := &agentReview{plan: plan, source: sources, showObjects: plan.book != nil || plan.scope != (sshproxy.AgentScope{})}
	r.refreshChecks()
	d.review = r
}

func (r *agentReview) refreshChecks() {
	checks, err := sshproxy.AgentChecks(r.plan.scope)
	r.invalid = err != nil
	if err != nil {
		return
	}
	previous := r.plan.tools
	r.plan.tools = make([]agentPermission, 0, len(checks))
	for _, check := range checks {
		permission := agentPermission{AgentCheck: check, allowed: true, share: true}
		if r.plan.book != nil {
			permission.allowed = r.plan.hasCheck(check.Name)
		}
		for _, old := range previous {
			if old.Name == check.Name {
				permission.allowed = old.allowed
				permission.share = old.share
				permission.excluded = old.excluded
				break
			}
		}
		r.plan.tools = append(r.plan.tools, permission)
	}
}

func (a *App) reviewAgentAgain(d *aiChatPanel, t *agentTask, s agentSnapshot) {
	plan := s.plan.clone()
	if plan.autoLimit <= s.automatic && len(t.sources.comparisons) == 0 {
		plan.autoLimit = agentMaxRounds - 1
	}
	d.review = &agentReview{plan: plan, source: t.sources, prior: t, seq: s.seq, showObjects: true}
	d.preview = plan.goal
	d.err = ""
	d.details = agentDetails{}
}

func (a *App) approveAgent(d *aiChatPanel) {
	r := d.review
	if r == nil || r.invalid || !a.canDiagnose(d.pane) || a.hasBlockingModal(d.pane) {
		return
	}
	plan := r.plan
	if !r.auto || len(r.source.comparisons) > 0 {
		plan.autoLimit = 0
	}
	if issue := a.runbookIssue(plan); issue != "" {
		d.err = issue
		return
	}
	if !validAgentPlan(plan, time.Now()) {
		d.err = a.tr("请选择检查项并核对有效期。", "Select checks and review the expiry.")
		return
	}
	if r.prior == nil {
		if err := a.startAgent(d, r.source, plan); err != nil {
			if d.preview == "" {
				d.review = nil
			}
			if d.err == "" {
				d.err = a.aiSourceError()
			}
		}
		return
	}
	if d.pane.agent != r.prior || !a.checkAIChat(d) || !a.fleetAttemptCurrent(r.source.live[0]) {
		return
	}
	cleaned, err := r.prior.redact(d.preview)
	if err != nil {
		d.err = a.aiRequestError(err)
		return
	}
	if cleaned != d.preview {
		d.preview = cleaned
		d.err = a.tr("脱敏内容已更新，请核对。", "Review the updated redactions.")
		return
	}
	plan.goal = cleaned
	if !r.prior.resume(r.seq, plan, cleaned) {
		d.err = a.tr("任务已变化或预算不足。", "Task changed or budget exhausted.")
		return
	}
	d.clearDraft()
	a.touchActivity()
}

func (a *App) agentCheckTitle(name string) string {
	switch name {
	case "resources":
		return a.tr("资源负载", "Resources")
	case "processes":
		return a.tr("进程占用", "Processes")
	case "filesystem":
		return a.tr("容量和 inode", "Capacity and inodes")
	case "directory":
		return a.tr("目录占用", "Directory sizes")
	case "service":
		return a.tr("服务与监听端口", "Service and listener")
	case "container":
		return a.tr("容器状态", "Container status")
	case "log":
		return a.tr("近 10 分钟日志", "Last 10 min of logs")
	case "config":
		return a.tr("上游配置", "Upstream config")
	}
	return name
}

func (a *App) renderAgentObjects(c *ui.Context, r *agentReview) {
	fields := []struct {
		check, label, hint string
		value              *string
	}{
		{"service", a.tr("服务", "Service"), "api.service", &r.plan.scope.Service},
		{"container", a.tr("容器", "Container"), "Docker", &r.plan.scope.Container},
		{"directory", a.tr("目标目录", "Directory"), "/var", &r.plan.scope.Path},
		{"log", a.tr("日志文件", "Log file"), "/var/log/nginx/access.log", &r.plan.scope.LogPath},
		{"config", a.tr("配置文件", "Config file"), "/etc/nginx/nginx.conf", &r.plan.scope.ConfigPath},
	}
	for _, f := range fields {
		if r.plan.book != nil && !r.plan.hasCheck(f.check) && !(f.check == "directory" && r.plan.hasCheck("filesystem")) {
			continue
		}
		ui.Row(c.Key(f.value)).AlignItems(ui.Center).Gap(5).Children(func() {
			ui.Text(c, f.label).Width(72).FontSize(12).TextColor(colors(c).TextSecondary)
			if ui.TextInput(c, f.value).Grow(1).MinWidth(0).Placeholder(f.hint).Label(f.label).Changed() {
				r.refreshChecks()
				a.touchActivity()
			}
		})
	}
	if r.invalid {
		errorBanner(c, a.tr("请核对服务名称和绝对路径。", "Check names and absolute paths."))
	}
}

// The registry has a fixed order for validation. Present authorizations in
// execution order without moving the registered checks or copying grants.
func (p *agentPlan) reviewOrder() []*agentPermission {
	ordered := make([]*agentPermission, 0, len(p.tools))
	if p.book == nil {
		for i := range p.tools {
			ordered = append(ordered, &p.tools[i])
		}
		return ordered
	}
	for _, step := range p.book.Steps {
		for i := range p.tools {
			if p.tools[i].Name == step.Check {
				ordered = append(ordered, &p.tools[i])
				break
			}
		}
	}
	return ordered
}

func (a *App) renderAgentScope(c *ui.Context, d *aiChatPanel) {
	r := d.review
	palette := colors(c)
	s := r.source.live[0]
	target := s.host.Username + "@" + s.host.Name
	ui.Scroll(c.Key(r)).Grow(1).MinHeight(0).Basis(0).Gap(8).Children(func() {
		ui.Text(c, target).SingleLine().TruncateMiddle().Tooltip(formatHostEndpoint(s.host)).TextColor(palette.TextPrimary).Bold()
		if r.prior == nil {
			a.renderMemoryReferences(c, d)
			if d.review != r {
				return
			}
		}
		if r.plan.book != nil {
			errorBanner(c, a.runbookIssue(r.plan))
		}
		if r.prior != nil {
			old := r.prior.snapshot()
			ui.Text(c, old.notice).TextColor(palette.Warn).FillWidth()
			ui.Text(c, a.trf("已检查 %d 次 · 已自动发送 %d 次", "Checks used: %d · Auto-sends used: %d", old.checks, old.automatic)).FontSize(12).TextColor(palette.TextSecondary)
		}
		if r.plan.book == nil && subtleButton(c, a.tr("检查对象", "Resources to inspect"), 4, 9).Expanded(r.showObjects).Clicked() {
			r.showObjects = !r.showObjects
		}
		if r.showObjects {
			a.renderAgentObjects(c, r)
		}
		if !r.invalid {
			for _, grant := range r.plan.reviewOrder() {
				label := a.agentCheckTitle(grant.Name)
				if r.prior != nil && grant.allowed {
					old, ok := r.prior.snapshot().plan.permission(grant.Name)
					if !ok || old.Operation != grant.Operation {
						label = a.tr("新增 · ", "New · ") + label
					}
				}
				ui.Row(c.Key(grant.Name)).Gap(4).AlignItems(ui.Center).Children(func() {
					check := ui.Checkbox(c, &grant.allowed, label).Grow(1)
					if r.plan.book != nil {
						check.Tooltip(a.memoryBookText(*r.plan.book))
					}
					if r.auto && grant.allowed {
						ui.Checkbox(c, &grant.share, a.tr("共享指标", "Metrics")).Label(a.tr("共享指标 ", "Metrics ") + label).Tooltip(sshproxy.AgentFactFields(grant.Name))
					}
					icon := iconChevronRightSVG
					if r.expanded == grant.Name {
						icon = iconChevronDownSVG
					}
					if iconToolButton(c, icon, a.tr("核对 ", "Review ")+label, false).Clicked() {
						if r.expanded == grant.Name {
							r.expanded = ""
						} else {
							r.expanded = grant.Name
						}
					}
				})
				if r.expanded == grant.Name {
					text := grant.Operation
					ui.TextArea(c.Key(grant.Name+"-operation"), &text).ReadOnly(true).FillWidth().Height(85).Font("monospace").Label(a.tr("实际操作", "Operation"))
					if r.auto && grant.allowed && grant.share {
						for _, key := range sshproxy.AgentFieldNames(grant.Name) {
							include := !grant.excluded[key]
							if ui.Checkbox(c.Key(grant.Name+"-"+key), &include, key).Tooltip(sshproxy.AgentFactFields(grant.Name)).Changed() {
								if grant.excluded == nil {
									grant.excluded = make(map[string]bool)
								}
								if include {
									delete(grant.excluded, key)
								} else {
									grant.excluded[key] = true
								}
							}
						}
					}
				}
			}
		}
		ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, a.trf("最多 %d 次检查 · %s 截止", "%d checks max · until %s", r.plan.limit, r.plan.expires.Format("15:04:05"))).Grow(1).FontSize(12).TextColor(palette.TextSecondary)
			if subtleButton(c, a.tr("限额", "Limits"), 3, 8).Clicked() {
				r.showLimit = !r.showLimit
			}
		})
		if r.showLimit {
			a.renderAgentLimits(c, r)
		}
		ui.Text(c, d.settings.Model+" · "+d.settings.BaseURL).FontSize(12).TextColor(palette.TextSecondary).FillWidth()
		previewHeight := float32(68)
		if d.memory != nil {
			previewHeight = 150
		}
		ui.TextArea(c.Key("review"), &d.preview).ReadOnly(r.prior == nil).FillWidth().Height(previewHeight).Label(a.tr("发送内容", "Message to send"))
		if r.prior != nil {
			old := r.prior.snapshot()
			input, _, err := r.plan.nextInput(old.remainingEvidence(r.plan), r.prior.english)
			if err == nil && len(input.Results) > 0 {
				input.Prompt = ""
				text := strings.TrimSpace(agentPreview(input))
				ui.TextArea(c.Key("approved-evidence"), &text).ReadOnly(true).FillWidth().Height(76).Label(a.tr("沿用证据", "Retained evidence"))
			}
		}
		if len(r.source.comparisons) == 0 {
			ui.Checkbox(c, &r.auto, a.tr("本次自动发送所选指标", "Auto-send selected metrics")).Tooltip(a.tr("只复用本次目标、检查代号、状态和选定数值。原文逐次确认。", "Reuse only the goal, check IDs, status and selected values. Text is reviewed each time."))
		}
		if r.auto && r.plan.book == nil {
			ui.Text(c, a.trf("复用目标，最多 %d 次", "Reuse goal · up to %d sends", r.plan.autoLimit)).FontSize(12).TextColor(palette.TextSecondary)
			if r.prior == nil && d.preview != r.plan.goal {
				ui.Text(c, r.plan.goal).FillWidth().TextColor(palette.TextPrimary)
			}
		}
	})
	if d.review != r {
		return
	}
	errorBanner(c, d.err)
	ui.Row(c).Gap(8).AlignItems(ui.Center).Justify(ui.End).Children(func() {
		if subtleButton(c, a.tr("返回", "Back"), 5, 9).Clicked() {
			d.review = nil
			d.memory = nil
			d.comparison = nil
			d.preview, d.err = "", ""
			d.focus = true
			return
		}
		label := a.tr("授权并发送", "Approve and send")
		if r.plan.book != nil && !r.auto {
			label = a.tr("授权检查", "Approve checks")
		}
		if applyDisabledButton(glowPrimaryButton(c, label, 5, 12), r.invalid || d.preview == "" || r.plan.runbookReady() != nil).Clicked() {
			a.approveAgent(d)
		}
	})
}

func (a *App) renderAgentLimits(c *ui.Context, r *agentReview) {
	option := func(label string, n *int, upper int) {
		ui.Row(c.Key(n)).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, fmt.Sprintf("%s · %d", label, *n)).TextColor(colors(c).TextPrimary).Grow(1)
			if subtleButton(c, "−", 3, 8).Label(a.tr("减少", "Reduce ")+label).Clicked() && *n > 1 {
				*n--
			}
			if subtleButton(c, "+", 3, 8).Label(a.tr("增加", "Increase ")+label).Clicked() && *n < upper {
				*n++
			}
		})
	}
	option(a.tr("检查次数", "Checks"), &r.plan.limit, agentMaxTools)
	option(a.tr("自动发送次数", "Automatic sends"), &r.plan.autoLimit, agentMaxRounds-1)
	ui.Row(c).Gap(6).Children(func() {
		for _, mins := range []int{1, 3, 5} {
			if subtleButton(c, a.trf("%d 分钟", "%d min", mins), 3, 8).Clicked() {
				until := time.Now().Add(time.Duration(mins) * time.Minute)
				if r.prior != nil && until.After(r.prior.deadline) {
					until = r.prior.deadline
				}
				r.plan.expires = until
			}
		}
	})
}
