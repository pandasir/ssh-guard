package desktopui

import (
	"fmt"
	"strings"
	"time"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
	codeeditor "github.com/egoist/mygo/ui/editor"
)

func (a *App) pollRemediation(p *SessionTab) {
	r := p.repair
	if r == nil {
		return
	}
	if !a.aiEnabled || !a.unlocked || !a.fleetAttemptCurrent(r.source.live[0]) || !r.source.live[0].live.TransportOpen() {
		p.closeRemediation()
		return
	}
	if time.Now().After(r.nextCheck) {
		r.nextCheck = time.Now().Add(time.Second)
		a.recheckAgent(p)
		if p.repair != r {
			return
		}
	}
	if r.phase == repairReview && r.plan != nil && !time.Now().Before(r.plan.expires) {
		r.phase = r.reviewOrigin()
		r.invalidateReview()
		r.err = a.repairError(errRepairExpired)
	}
}

func (r *remediationSession) reviewOrigin() repairPhase {
	if len(r.records) > 0 && r.plan.prior.OperationID != "" {
		return repairHistory
	}
	if r.saved.OperationID != "" || r.plan.prior.OperationID != "" || r.manual {
		return repairResult
	}
	return repairSettings
}

func (a *App) stopRemediation(p *SessionTab) {
	if r := p.repair; r != nil && r.job != nil {
		r.stopping = true
		r.job.cancel()
		r.guard = nil
	}
}

func (a *App) showRemediationHistory(p *SessionTab) {
	r := p.repair
	if !a.repairCurrent(p, r) || r.job != nil {
		return
	}
	r.invalidateReview()
	r.err = ""
	r.phase = repairPreparing
	job := a.newRepairJob(p, r, 5*time.Second)
	a.trackTeardown(func() {
		var rows []store.RemediationAudit
		err := job.validate()
		if err == nil {
			rows, err = a.store.ListRemediations(job.ctx, job.target.host.ID)
		}
		if err == nil {
			err = job.validate()
		}
		job.complete(func() {
			r.phase = repairHistory
			if err != nil {
				r.err = a.repairError(err)
				return
			}
			r.records = rows
		}, nil)
	})
}

func (a *App) repairStepTitle(kind string) string {
	switch kind {
	case "save":
		return a.tr("备份并保存", "Back up and save")
	case "rollback":
		return a.tr("备份并恢复", "Back up and restore")
	case "cleanup":
		return a.tr("删除备份", "Delete backup")
	case "inspect":
		return a.tr("核对文件版本", "Check file version")
	case "validate":
		return a.tr("校验 Nginx 配置", "Test Nginx config")
	case "reload":
		return a.tr("重载服务", "Reload service")
	case "restart":
		return a.tr("重启服务", "Restart service")
	case "status":
		return a.tr("核对服务状态", "Check service status")
	case "verify":
		return a.tr("验证业务请求", "Verify traffic")
	case "manual":
		return a.tr("用户已保存", "Saved manually")
	case "deploy":
		return a.tr("部署制品", "Deploy artifact")
	case "install":
		return a.tr("安装或升级软件", "Install or upgrade")
	case "delete":
		return a.tr("删除或清理文件", "Remove files")
	default:
		return a.tr("仅保存", "Save only")
	}
}

// The three operations below have no executable adapter. Selecting one
// pauses dependent actions until manual work is independently verified.
func (a *App) manualRepair(kind string) string {
	switch kind {
	case "deploy":
		return a.tr("请人工核对制品、目标版本和回退版本，再单独批准部署。完成后核对实际版本。", "Manually check the artifact, target and rollback versions. Approve deployment separately and verify the installed version.")
	case "install", "upgrade":
		return a.tr("请人工核对软件来源、版本、依赖、安装脚本和回退包，再单独批准安装或升级。", "Manually check the package source, version, dependencies, scripts and rollback package before separate approval.")
	case "delete", "clean":
		return a.tr("请人工核对逐项文件清单、版本和恢复副本，再单独批准清理。", "Manually verify each file, version and recovery copy before approving deletion separately.")
	default:
		return ""
	}
}

func (a *App) repairStatus(status string) string {
	switch status {
	case "pending":
		return a.tr("处理中", "Pending")
	case "success":
		return a.tr("成功", "Succeeded")
	case "failed":
		return a.tr("失败", "Failed")
	case "blocked":
		return a.tr("已拦截", "Blocked")
	case "expired":
		return a.tr("已过期", "Expired")
	case "timeout":
		return a.tr("超时", "Timed out")
	case "invalid":
		return a.tr("已失效", "Invalidated")
	case "unavailable":
		return a.tr("不可用", "Unavailable")
	case "cancelled":
		return a.tr("已取消", "Cancelled")
	case "unknown":
		return a.tr("结果未知", "Unknown outcome")
	case "unverified":
		return a.tr("待验证", "Unverified")
	default:
		return a.tr("未执行", "Skipped")
	}
}

func (a *App) renderRemediation(c *ui.Context, d *aiChatPanel, r *remediationSession) {
	p := d.pane
	target := r.source.live[0].host
	ui.Text(c, formatHostEndpoint(target)).FillWidth().SingleLine().TruncateMiddle().Tooltip(formatHostEndpoint(target)).TextColor(colors(c).TextPrimary)
	if r.job != nil || r.phase == repairReview {
		c.After(250 * time.Millisecond)
	}
	ui.Scroll(c.Key(struct {
		session *remediationSession
		phase   repairPhase
	}{r, r.phase})).Grow(1).MinHeight(0).Basis(0).Gap(9).Children(func() {
		switch r.phase {
		case repairIntent:
			ui.Text(c, r.evidence).FillWidth().TextColor(colors(c).TextPrimary)
			for _, port := range []int{r.livePort, r.oldPort} {
				if subtleButton(c.Key(port), a.trf("预期端口 %d", "Expected port %d", port), 6, 8).Clicked() {
					a.chooseRemediationPort(p, port)
					return
				}
			}
		case repairSettings:
			a.renderRepairSettings(c, p, r)
		case repairPreparing:
			ui.Text(c, a.tr("正在核对版本和权限…", "Checking versions and access…")).TextColor(colors(c).TextSecondary)
		case repairReview:
			a.renderRepairReview(c, r)
		case repairHistory:
			a.renderRepairHistory(c, p, r)
		case repairResult, repairRunning:
			a.renderRepairResults(c, p, r)
		}
	})
	if p.repair != r {
		return
	}
	errorBanner(c, r.err)
	ui.Row(c.Key(r.phase)).Gap(6).Wrap().FillWidth().AlignItems(ui.Center).Children(func() {
		if r.job != nil {
			if applyDisabledButton(subtleButton(c, a.tr("停止任务", "Stop task"), 5, 9), r.stopping).Clicked() {
				a.stopRemediation(p)
			}
			if g := r.guard; g != nil {
				ui.Spacer(c)
				if subtleButton(c, a.tr("拒绝", "Deny"), 5, 9).Clicked() {
					a.confirmRemediation(p, r, g, false)
				}
				if glowPrimaryButton(c, a.tr("仅放行本次", "Allow once"), 5, 10).Clicked() {
					a.confirmRemediation(p, r, g, true)
				}
			}
			return
		}
		switch r.phase {
		case repairReview:
			if subtleButton(c, a.tr("返回修改", "Edit"), 5, 8).Clicked() {
				r.phase = r.reviewOrigin()
				r.invalidateReview()
				r.err = ""
				return
			}
			if r.plan.Steps[0].Kind == "save" && subtleButton(c, a.tr("编辑草稿", "Edit draft"), 5, 8).Clicked() {
				a.editRepairDraft(p)
				return
			}
			ui.Spacer(c)
			if applyDisabledButton(glowPrimaryButton(c, a.tr("批准所选", "Approve selected"), 5, 9), len(r.approved) == 0 || !r.approved[0]).Clicked() {
				a.approveRemediation(p)
			}
		case repairHistory:
			if subtleButton(c, a.tr("返回", "Back"), 5, 8).Clicked() {
				r.phase = repairSettings
				r.err = ""
				r.records = nil
				if len(r.results) > 0 {
					r.phase = repairResult
				}
			}
		default:
			closeTitle := a.tr("关闭任务", "Close task")
			if r.discard {
				closeTitle = a.tr("放弃草稿并关闭", "Discard and close")
			}
			if subtleButton(c, closeTitle, 5, 8).Clicked() {
				if r.editor != nil && r.editor.dirty() && !r.discard {
					r.discard = true
					return
				}
				p.closeRemediation()
				d.remediate = false
				return
			}
			if r.editor == nil && r.phase != repairIntent && subtleButton(c, a.tr("变更记录", "History"), 5, 8).Clicked() {
				a.showRemediationHistory(p)
				return
			}
			ui.Spacer(c)
			if r.phase == repairSettings && r.form.file != "" && !r.applicationIntent() && a.manualRepair(r.form.action) == "" {
				if glowPrimaryButton(c, a.tr("预览方案", "Preview plan"), 5, 10).Clicked() {
					a.prepareRemediation(p)
				}
			}
		}
	})
}

func (a *App) repairField(c *ui.Context, label string, value *string, hint string) {
	ui.Row(c.Key(value)).AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Text(c, label).FontSize(12).TextColor(colors(c).TextSecondary).Width(100)
		if ui.TextInput(c, value).Label(label).Placeholder(hint).Grow(1).MinWidth(0).Changed() {
			a.touchActivity()
		}
	})
}

func (a *App) renderRepairSettings(c *ui.Context, p *SessionTab, r *remediationSession) {
	f := &r.form
	if r.applicationIntent() {
		ui.Text(c, a.trf("保留端口 %d，先核对应用服务 %s 的监听配置。", "Keep port %d. Check the listener configuration for %s.", r.oldPort, f.upstream)).FillWidth().TextColor(colors(c).TextPrimary)
		if r.editor != nil && subtleButton(c, a.tr("返回编辑器", "Back to Editor"), 5, 8).Clicked() {
			a.editRepairDraft(p)
			return
		}
		if r.editor == nil && subtleButton(c, a.tr("核对应用服务", "Check application"), 5, 8).Clicked() {
			source := r.source
			scope := sshproxy.AgentScope{Service: f.upstream}
			question := a.trf("核对应用预期监听端口 %d 和实际服务状态。", "Check service state and expected listener %d.", r.oldPort)
			p.closeAgent()
			d := a.aiChat
			d.clearDraft()
			a.selectAgentMode(d, true)
			d.question = question
			d.previousScope = scope
			if source.memory != nil {
				d.priorMemory = source
			}
		}
		if subtleButton(c, a.tr("重新选择端口", "Choose port again"), 5, 8).Clicked() {
			r.phase = repairIntent
		}
		return
	}
	if f.file == "" {
		ui.Text(c, a.tr("请在远程文本编辑器中选择配置并使用「Agent 修订」，或将已修改的草稿交给任务。", "Select configuration in the remote editor for Agent revision or send an edited draft for review.")).FillWidth().TextColor(colors(c).TextPrimary)
		if subtleButton(c, a.tr("打开远程文件", "Open remote files"), 5, 9).Clicked() {
			a.dismissAIChat()
			if p.remoteFiles == nil || a.monitor != nil {
				a.toggleRemoteFiles(p)
			}
		}
		return
	}
	ui.Text(c, f.file).FillWidth().TextColor(colors(c).TextPrimary)
	if r.editor != nil {
		if subtleButton(c, a.tr("返回编辑器", "Back to Editor"), 5, 9).Clicked() {
			a.editRepairDraft(p)
			return
		}
	} else if r.oldPort != 0 && r.saved.OperationID == "" {
		if subtleButton(c, a.trf("端口 %d → %d", "Port %d → %d", r.oldPort, r.livePort), 5, 9).Clicked() {
			r.phase = repairIntent
			return
		}
	}
	if !r.manual && r.saved.OperationID == "" {
		a.repairField(c, a.tr("私有备份目录", "Backup folder"), &f.backupDir, a.tr("已有的 0700 目录", "Existing 0700 directory"))
	}
	if !r.manual {
		ui.PopoverMenuButton(c.Key("service-operation"), a.repairStepTitle(f.action), func(m *ui.Menu) {
			for _, kind := range []string{"", "validate", "reload", "restart"} {
				if m.Item(a.repairStepTitle(kind)).Radio(f.action == kind).Chosen() {
					f.action = kind
					r.err = ""
					f.checkTraffic = kind == "reload" || kind == "restart"
				}
			}
			m.Submenu(a.tr("人工处理", "Manual actions"), func(sub *ui.Menu) {
				for _, kind := range []string{"deploy", "install", "delete"} {
					if sub.Item(a.repairStepTitle(kind)).Chosen() {
						f.action = kind
						r.err = ""
					}
				}
			})
		})
	}
	if guidance := a.manualRepair(f.action); guidance != "" {
		ui.Text(c, guidance).FillWidth().TextColor(colors(c).Warn)
		return
	}
	if f.action != "" || r.manual {
		a.repairField(c, a.tr("代理服务", "Proxy service"), &f.service, "nginx")
		if !r.manual {
			a.repairField(c, a.tr("主配置", "Main config"), &f.mainConfig, "/etc/nginx/nginx.conf")
		}
	}
	if f.action == "reload" || f.action == "restart" || r.manual {
		ui.Checkbox(c, &f.checkTraffic, a.tr("验证业务请求", "Verify traffic"))
		if f.checkTraffic {
			a.repairField(c, a.tr("访问日志", "Access log"), &f.logPath, "/var/log/nginx/access.log")
			a.repairField(c, a.tr("业务路由", "Route"), &f.route, "/api/orders")
			if r.evidence == "" {
				a.repairField(c, a.tr("上游实例", "Upstream"), &f.upstream, "api-b")
				a.repairField(c, a.tr("上游端口", "Upstream port"), &f.port, "8102")
			} else {
				ui.Text(c, f.upstream+" · "+f.port).FillWidth().TextColor(colors(c).TextPrimary)
			}
			a.repairField(c, a.tr("观察秒数", "Window (s)"), &f.window, "60")
			a.repairField(c, a.tr("最少请求数", "Min. requests"), &f.minimum, "3")
		}
	}
}

func (a *App) renderRepairReview(c *ui.Context, r *remediationSession) {
	plan := r.plan
	palette := colors(c)
	ui.Text(c, plan.Path).FillWidth().Bold().TextColor(palette.TextPrimary)
	if r.evidence != "" && plan.Steps[0].Kind == "save" {
		ui.Text(c, r.evidence).FillWidth().TextColor(palette.TextSecondary)
	}
	if r.diff != nil {
		codeeditor.DiffView(c.Key(r.diff), &r.diff.view).FillWidth().Height(180)
	}
	if plan.Steps[0].Kind == "inspect" && plan.prior.BackupPath != "" {
		ui.Text(c, a.tr("原备份 · ", "Original backup · ")+plan.prior.BackupPath).FillWidth().TextColor(palette.TextSecondary)
	}
	if plan.Backup != "" {
		ui.Text(c, a.tr("备份 · ", "Backup · ")+plan.Backup).FillWidth().TextColor(palette.TextPrimary)
		if plan.publication != nil {
			ui.Text(c, a.tr("备份保留至手动清理，可从变更记录回滚。", "Backup retained until manual cleanup. Restore from History.")).FillWidth().FontSize(12).TextColor(palette.TextSecondary)
		}
	}
	if plan.prior.OperationID != "" && plan.Steps[0].Kind == "rollback" {
		ui.Text(c, a.tr("恢复来源 · ", "Restore from · ")+plan.prior.BackupPath).FillWidth().TextColor(palette.TextSecondary)
	}
	if plan.prior.OperationID != "" && plan.Steps[0].Kind == "validate" {
		ui.Text(c, a.tr("已保存，重新校验后继续 · ", "Saved. Revalidate to continue · ")+plan.After[:12]).Tooltip(plan.After).FillWidth().TextColor(palette.TextSecondary)
	}
	for i, step := range plan.Steps {
		label := a.repairStepTitle(step.Kind)
		ui.Checkbox(c.Key(i), &r.approved[i], label).Label(a.tr("批准 · ", "Approve · ") + label)
		switch step.Kind {
		case "validate", "reload", "restart", "status":
			if step.Kind == "restart" {
				ui.Text(c, a.tr("重启会中断现有连接。", "Restart interrupts existing connections.")).TextColor(palette.Warn).FillWidth()
			}
			command, _ := sshproxy.RemediationCommand(step.Kind, plan.Service, plan.MainConfig)
			ui.Text(c, command[strings.LastIndex(command, "\n")+1:]).Font("monospace").FontSize(12).TextColor(palette.TextSecondary).FillWidth()
			if strings.Contains(command, "\n") {
				if subtleButton(c.Key(step.Kind), a.tr("查看完整命令", "Full command"), 3, 7).Clicked() {
					r.expanded = toggleRepairDetail(r.expanded, step.Kind)
				}
				if r.expanded == step.Kind {
					ui.TextArea(c.Key(step.Kind+"-cmd"), &command).ReadOnly(true).Height(124).FillWidth().Font("monospace").Label(label)
				}
			}
		case "verify":
			s := plan.traffic
			ui.Text(c, fmt.Sprintf("%s\n%s · %s · %d", s.Path, s.Route, s.Service, s.Port)).FillWidth().TextColor(palette.TextPrimary)
			ui.Text(c, a.trf("%d 秒内至少 %d 个真实请求，全部为 2xx。", "%d s window, %d real requests minimum, all 2xx.", int(s.Window.Seconds()), s.MinRequests)).FillWidth().TextColor(palette.TextSecondary)
		case "cleanup":
			ui.Text(c, a.tr("删除后失去此备份的恢复能力。", "Deleting this backup removes its recovery option.")).FillWidth().TextColor(palette.Warn)
		}
	}
	ui.Text(c, a.trf("%s 截止 · 按顺序执行，失败即停。", "Until %s · In order, stop on failure.", plan.expires.Local().Format("15:04:05"))).FillWidth().FontSize(12).TextColor(palette.TextSecondary)
}

func toggleRepairDetail(current, next string) string {
	if current == next {
		return ""
	}
	return next
}

func (a *App) renderRepairResults(c *ui.Context, p *SessionTab, r *remediationSession) {
	palette := colors(c)
	if r.guard != nil {
		ui.Text(c, a.tr("命令守卫 · ", "Command guard · ")+r.guard.rule).FillWidth().TextColor(palette.Warn)
		ui.TextArea(c.Key(r.guard), &r.guard.command).Font("monospace").ReadOnly(true).Height(156).FillWidth().Label(a.tr("实际命令", "Actual command"))
	}
	for i, item := range r.results {
		ui.Row(c.Key(i)).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, a.repairStepTitle(item.kind)).Grow(1).TextColor(palette.TextPrimary)
			color := palette.Warn
			if item.status == "success" {
				color = palette.Success
			}
			ui.Text(c, a.repairStatus(item.status)).TextColor(color)
		})
		if item.kind == "inspect" && item.detail != "" {
			ui.Text(c, a.tr("原操作 · ", "Original operation · ")+a.repairStatus(item.detail)).FillWidth().TextColor(palette.Warn)
		} else if item.detail != "" {
			ui.Text(c, item.detail).FillWidth().TextColor(palette.TextSecondary)
		}
		if item.kind == "verify" && !item.traffic.Started.IsZero() {
			result := item.traffic
			ui.Text(c, fmt.Sprintf("%s – %s · %s · %d", result.Started.Local().Format("15:04:05"), result.Ended.Local().Format("15:04:05"), item.record.Upstream, item.record.Port)).FillWidth().TextColor(palette.TextPrimary)
			ui.Text(c, a.trf("有效 %d · 异常 %d · 排除 %d", "Requests %d · Failures %d · Excluded %d", result.Requests, result.Failures, result.Excluded)).FillWidth().TextColor(palette.TextSecondary)
			if result.Reason != "" {
				ui.Text(c, a.trafficReason(result.Reason)).FillWidth().TextColor(palette.Warn)
			}
		}
	}
	if r.phase == repairRunning {
		if r.stopping {
			ui.Text(c, a.tr("正在停止…", "Stopping…")).TextColor(palette.Warn)
		} else if r.current != "" {
			ui.Text(c, a.repairStepTitle(r.current)+"…").TextColor(palette.TextPrimary)
		}
		return
	}
	if r.saved.OperationID != "" {
		ui.Text(c, r.saved.BackupPath).FillWidth().TextColor(palette.TextSecondary)
	}
	if r.form.file != "" && subtleButton(c, a.tr("验证当前状态", "Verify current state"), 5, 9).Clicked() {
		a.prepareRepairPlan(p, "inspect", store.RemediationAudit{})
		return
	}
	if r.saved.OperationID != "" {
		if r.reloadFailed() && r.canResume() && subtleButton(c, a.tr("单独审阅重启", "Review restart separately"), 5, 9).Clicked() {
			a.prepareRepairPlan(p, "restart", store.RemediationAudit{})
			return
		}
		if r.canResume() && subtleButton(c, a.tr("重新审阅剩余步骤", "Review remaining steps"), 5, 9).Clicked() {
			a.prepareRepairPlan(p, "continue", store.RemediationAudit{})
			return
		}
		if subtleButton(c, a.tr("审阅回滚", "Review rollback"), 5, 9).Clicked() {
			a.prepareRollback(p, r.saved)
			return
		}
	} else if subtleButton(c, a.tr("重新审阅", "Review again"), 5, 9).Clicked() {
		r.phase = repairSettings
		r.err = ""
	}
}

func (r *remediationSession) canResume() bool {
	if r.manual || r.form.action == "" || r.saved.OperationID == "" {
		return false
	}
	for i := len(r.results) - 1; i >= 0; i-- {
		step := r.results[i]
		if step.record.OperationID == r.saved.OperationID {
			return true
		}
		if step.status == "unknown" || ((step.kind == r.form.action || step.kind == "restart") && step.status == "success") {
			return false
		}
	}
	return false
}

func (r *remediationSession) reloadFailed() bool {
	for i := len(r.results) - 1; i >= 0; i-- {
		item := r.results[i]
		if item.kind == "reload" {
			return item.status == "failed"
		}
		if item.kind == "save" || item.kind == "rollback" || item.kind == "restart" {
			return false
		}
	}
	return false
}

func (a *App) trafficReason(code string) string {
	switch code {
	case "no_traffic":
		return a.tr("尚无业务请求", "No business traffic")
	case "insufficient":
		return a.tr("有效样本不足", "Insufficient samples")
	case "excluded":
		return a.tr("缺少可归属该实例的请求", "No requests attributable to this instance")
	case "rotated":
		return a.tr("日志已轮转", "Log rotated")
	case "truncated":
		return a.tr("日志覆盖不完整", "Incomplete log coverage")
	case "unexpected_status":
		return a.tr("业务响应异常", "Unexpected response status")
	default:
		return a.tr("无法完成验证", "Verification incomplete")
	}
}

func (a *App) renderRepairHistory(c *ui.Context, p *SessionTab, r *remediationSession) {
	if len(r.records) == 0 {
		ui.Text(c, a.tr("暂无变更记录", "No changes recorded")).TextColor(colors(c).TextSecondary)
	}
	removed := make(map[string]bool)
	for _, entry := range r.records {
		if entry.Kind == "cleanup" && entry.Status == "success" {
			removed[entry.BackupPath] = true
		}
		ui.Column(c.Key(entry.OperationID)).FillWidth().Gap(5).Children(func() {
			ui.Text(c, entry.StartedAt.Local().Format("01-02 15:04")+" · "+a.repairStepTitle(entry.Kind)+" · "+a.repairStatus(entry.Status)).FillWidth().TextColor(colors(c).TextPrimary)
			ui.Text(c, entry.Path).FillWidth().FontSize(12).TextColor(colors(c).TextSecondary)
			if entry.BackupPath != "" && (entry.Kind == "save" || entry.Kind == "rollback") {
				ui.Text(c, entry.BackupPath).FillWidth().TextColor(colors(c).TextSecondary)
			}
			ui.Row(c).Gap(5).Wrap().Children(func() {
				if validRelease(entry) && subtleButton(c, a.tr("限时观察", "Observe"), 4, 8).Clicked() {
					a.openObservation(p, "", &entry)
					return
				}
				if entry.Path != "" && subtleButton(c, a.tr("核对", "Inspect"), 4, 8).Clicked() {
					a.prepareRepairPlan(p, "inspect", entry)
					return
				}
				if (entry.Kind == "save" || entry.Kind == "rollback") && entry.Status != "pending" && entry.Status != "unknown" && !removed[entry.BackupPath] {
					if entry.Status == "success" && subtleButton(c, a.tr("回滚", "Rollback"), 4, 8).Clicked() {
						a.prepareRollback(p, entry)
						return
					}
					if subtleButton(c, a.tr("清理备份", "Delete backup"), 4, 8).Clicked() {
						a.prepareRepairPlan(p, "cleanup", entry)
						return
					}
				}
			})
		})
		if r.phase != repairHistory {
			return
		}
	}
}
