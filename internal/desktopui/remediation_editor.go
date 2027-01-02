package desktopui

import (
	"context"
	"strings"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
	codeeditor "github.com/egoist/mygo/ui/editor"
)

// Transfer the original editor, preserving undo history and unsaved edits.
func (a *App) handOffRepairEditor(p *SessionTab, panel *remoteFilePanel, e *remoteTextEditor) {
	if !a.remoteEditorCurrent(p, panel, e) || e.saving || e.loading || e.confirmDiscard || e.needsReopen || e.revision == nil || e.review != nil || !e.dirty() || e.size() > sshproxy.MaxRemoteTextBytes {
		return
	}
	if !supportsBackground(p.host) || p.ephemeral || !a.aiPaneAvailable(p) {
		return
	}
	if r := p.repair; r != nil && (r.job != nil || r.editor != nil || r.form.file != "" && r.form.file != e.path || r.applicationIntent()) {
		e.message = a.tr("请先处理当前变更任务。", "Finish the current change first.")
		return
	}
	panel.editor = nil
	oldWorkspace := a.fileWorkspace
	a.fileWorkspace = false
	a.openRemediation(p)
	if p.repair != nil && p.repair.phase == repairIntent && p.repair.form.file != e.path {
		// A detached editor may belong to an independent project. Never apply
		// an earlier diagnosis or its service defaults to that draft.
		p.repair.phase = repairSettings
		p.repair.form = remediationForm{window: "60", minimum: "3"}
		p.repair.oldPort, p.repair.livePort = 0, 0
		p.repair.evidence, p.repair.configRevision = "", ""
	}
	if p.repair == nil || a.aiChat == nil || !a.aiChat.remediate {
		panel.editor = e
		a.fileWorkspace = oldWorkspace
		e.message = a.tr("请先结束正在进行的排查或核对模型权限。", "Finish active checks or review model permissions.")
		return
	}
	r := p.repair
	r.invalidateReview()
	r.editor = e
	r.form.file = e.path
	r.manual = false
	r.discard = false
	r.goalDigest = ""
	r.goalForm = remediationForm{}
	r.saved = store.RemediationAudit{}
	r.err = ""
	if r.phase != repairIntent {
		r.phase = repairSettings
	}
	if strings.HasSuffix(e.path, "/nginx.conf") && r.form.service == "" {
		r.form.service = "nginx"
		r.form.mainConfig = e.path
		r.form.action = "validate"
	}
}

func (a *App) editRepairDraft(p *SessionTab) {
	r := p.repair
	if !a.repairCurrent(p, r) || r.job != nil {
		return
	}
	panel := p.remoteFiles
	if panel == nil {
		panel = &remoteFilePanel{live: r.source.live[0].live}
		p.remoteFiles = panel
	}
	if panel.live != r.source.live[0].live || panel.busy || panel.pending != nil || panel.editor != nil {
		r.err = a.repairError(errRepairBusy)
		return
	}
	e := r.editor
	if e == nil && r.plan != nil && r.plan.publication != nil && r.plan.Steps[0].Kind == "save" {
		ctx, cancel := context.WithCancel(context.Background())
		e = &remoteTextEditor{open: true, ctx: ctx, cancel: cancel, path: r.plan.Path, revision: r.plan.base}
		e.content = codeeditor.NewBuffer(string(r.plan.original))
		e.initialVersion = e.content.Version()
		e.view.Buffer = e.content
		e.view.NoAutoClose, e.view.NoFolding = true, true
		// Edit against the normalized text while preserving the original EOLs.
		original := e.content.String()
		candidate := codeeditor.NewBuffer(string(r.plan.content)).String()
		first := 0
		for first < len(original) && first < len(candidate) && original[first] == candidate[first] {
			first++
		}
		last, tail := len(original), len(candidate)
		for last > first && tail > first && original[last-1] == candidate[tail-1] {
			last--
			tail--
		}
		e.content.Edit(codeeditor.Edit{Start: first, End: last, Text: candidate[first:tail]})
	}
	if e == nil {
		return
	}
	r.invalidateReview()
	r.phase = repairSettings
	r.editor = nil
	panel.closePreview()
	panel.releaseKeyboardFocus()
	panel.editor = e
	if a.monitor != nil {
		a.stopMonitor()
	}
	a.closeAIChat()
	a.touchActivity()
}

func (a *App) repairAfterManualSave(p *SessionTab, name string) {
	r := p.repair
	if r == nil || r.form.file != name || r.job != nil {
		return
	}
	r.invalidateReview()
	r.manual = true
	r.phase = repairResult
	r.results = append(r.results, remediationResult{kind: "manual", status: "success"})
	a.fileWorkspace = false
	a.openRemediation(p)
}

func (a *App) reviewForRemediation(p *SessionTab, panel *remoteFilePanel, e *remoteTextEditor) {
	if e.view.Selection().Empty() {
		return
	}
	a.openSFTPAIReview(p, panel, e)
	if review := e.review; review != nil {
		if !review.canRevise() {
			e.closeAIReview()
			e.message = a.tr("请缩小选区，排除已脱敏字段。", "Narrow the selection to exclude redacted fields.")
			return
		}
		review.action = ai.ReviseConfig
		review.forRemediation = true
	}
}

func (a *App) renderEditorRemediation(c *ui.Context, p *SessionTab, panel *remoteFilePanel, e *remoteTextEditor) {
	if !a.aiEnabled || !supportsBackground(p.host) || p.ephemeral || e.saving || e.confirmDiscard || e.needsReopen {
		return
	}
	if e.dirty() && subtleButton(c, a.tr("交给任务", "Review in Agent"), 4, 9).KeepFocus().Clicked() {
		a.handOffRepairEditor(p, panel, e)
		return
	}
	if !e.view.Selection().Empty() && subtleButton(c, a.tr("Agent 修订", "Agent revision"), 4, 9).KeepFocus().Clicked() {
		a.reviewForRemediation(p, panel, e)
	}
}
