package desktopui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/crypto"
	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"
)

// Keep the reviewed identity separate from mutable inventory and pane labels.
type aiSource struct {
	id, groupID                int64
	name, address, user, group string
	port                       int
}

type terminalAI struct {
	pane                        *SessionTab
	live                        *sshproxy.LiveSession
	fromHostSearch              bool
	fromFiles                   *remoteFilePanel
	syncInput                   bool
	epoch, attempt, localGen    uint64
	task                        ai.Task
	settings                    store.AISettings
	sources                     []aiSource
	text, reply, candidate, err string
	preview, focus, stopped     bool
	request                     *aiRequest
	nextCheck                   time.Time
	completion                  *aiCompletion
	attachments                 aiAttachments
}

// The worker publishes text to this request only. The UI samples it at most
// once per frame, and teardown never waits on a UI dispatch or a queued token.
type aiRequest struct {
	cancel context.CancelFunc
	mu     sync.Mutex
	output strings.Builder
	done   bool
	err    error
}

func (a *App) reloadAIEnabled() {
	settings, err := a.store.AISettings(context.Background(), a.vault)
	a.aiEnabled = err == nil && (settings.Policy == ai.Allow || settings.Policy == ai.LocalOnly)
}

func (a *App) canUseTerminalAI(pane *SessionTab) bool {
	return a.aiPaneAvailable(pane) && !(a.fileWorkspace && a.hasFileDrawer())
}

func (a *App) aiPaneAvailable(pane *SessionTab) bool {
	if !a.aiEnabled || !a.unlocked || pane == nil || pane != a.activeSessionTab() || pane.term == nil ||
		pane.closing || pane.status != "connected" || a.hasSecurityPromptOpen(pane) {
		return false
	}
	if pane.kind == tabKindLocal {
		return true
	}
	return pane.conn != nil && pane.conn.liveSession().TerminalContextReady()
}

func (a *App) currentAI(d *terminalAI) bool {
	if d == nil || a.aiTerminal != d || a.unlockEpoch.Load() != d.epoch || !a.canUseTerminalAI(d.pane) {
		return false
	}
	p := d.pane
	if d.task != ai.Generate && d.task != ai.Complete {
		// Only patched terminals can supply a selection. For such a snapshot,
		// losing the grid boundary invalidates even an already open preview.
		if reader, ok := any(p.term).(aiOutputReader); ok && !reader.OutputReady() {
			return false
		}
	}
	return p.dialAttempt == d.attempt && p.localGen == d.localGen && a.isSyncInputActive() == d.syncInput &&
		(p.kind == tabKindLocal || p.conn.liveSession() == d.live) && a.validAICompletion(d)
}

func (a *App) aiAccess(pane *SessionTab) (store.AISettings, []aiSource, string) {
	if !a.aiPaneAvailable(pane) {
		return store.AISettings{}, nil, a.aiSourceError()
	}
	if pane.kind == tabKindLocal {
		return a.aiModelForRoute(nil, true)
	}
	route, err := a.resolveAISources(pane.host)
	if err != nil || !pane.conn.liveSession().MatchesTerminalRoute(route) {
		return store.AISettings{}, nil, a.aiSourceError()
	}
	return a.aiModelForRoute(route, false)
}

func (a *App) aiSourceError() string {
	return a.tr("来源或设置已变更，请重新打开。", "Source or settings changed. Reopen the assistant.")
}

func (a *App) resolveAISources(target store.Host) ([]store.Host, error) {
	if target.ID > 0 {
		saved, err := a.store.GetHost(target.ID)
		if err != nil || !target.SameSSHRoute(*saved) {
			return nil, store.ErrAISettingsChanged
		}
		target = *saved
	}
	return a.store.ResolveRoute(context.Background(), target)
}

func (a *App) aiModelForRoute(route []store.Host, localTerminal bool) (store.AISettings, []aiSource, string) {
	if !a.unlocked || !a.aiEnabled {
		return store.AISettings{}, nil, a.aiSourceError()
	}
	settings, err := a.store.AISettings(context.Background(), a.vault)
	if err != nil {
		return store.AISettings{}, nil, a.aiSourceError()
	}
	var groups []store.HostLabel
	if !localTerminal {
		groups, err = a.store.ListHostLabels(store.GroupLabel)
		if err != nil {
			return settings, nil, a.aiSourceError()
		}
	}
	policy := ai.EffectivePolicy(settings, localTerminal, route, groups)
	if policy == ai.Disabled {
		return settings, nil, a.tr("当前来源已禁用 AI。", "AI is disabled for this source.")
	}
	canonical, local, err := ai.NormalizeBaseURL(settings.BaseURL)
	if err != nil || canonical != settings.BaseURL || settings.Model == "" {
		return settings, nil, a.tr("请检查 AI 设置。", "Check AI settings.")
	}
	if policy == ai.LocalOnly && !local {
		return settings, nil, a.tr("该来源仅允许使用本机模型。", "This source requires a local model.")
	}
	var sources []aiSource
	for _, h := range route {
		src := aiSource{id: h.ID, groupID: h.GroupID, name: h.Name, address: h.Address, user: h.Username, port: h.Port}
		for _, g := range groups {
			if g.ID == h.GroupID {
				src.group = g.Name
				break
			}
		}
		sources = append(sources, src)
	}
	return settings, sources, ""
}

func (a *App) openTerminalAI(task ai.Task, selection string) {
	pane := a.activeSessionTab()
	if !a.canUseTerminalAI(pane) || a.hasBlockingModal(pane) || (task != ai.Generate && task != ai.Complete && selection == "") {
		return
	}
	settings, sources, reason := a.aiAccess(pane)
	if reason != "" {
		a.pushToast(a.tr("AI 助手", "AI Assistant"), reason, "error")
		return
	}
	d := &terminalAI{
		pane: pane, task: task, settings: settings, sources: sources, focus: true,
		epoch: a.unlockEpoch.Load(), attempt: pane.dialAttempt, localGen: pane.localGen,
		fromHostSearch: a.hostSearchFocused(), syncInput: a.isSyncInputActive(),
	}
	if pane.kind == tabKindSSH {
		d.live = pane.conn.liveSession()
	}
	if task == ai.Complete && !a.initAICompletion(d) {
		return
	}
	if selection != "" {
		d.text = selection
		a.previewAI(d)
		if d.err != "" {
			a.pushToast(a.aiTitle(task), d.err, "error")
			return
		}
	}
	a.touchActivity()
	a.closeAIChat()
	a.dismissSidebarOverlay()
	a.releaseHostSearchFocus()
	if pane.remoteFiles.keyboardFocused() {
		d.fromFiles = pane.remoteFiles
		pane.remoteFiles.releaseKeyboardFocus()
	}
	a.terminalFocus = nil
	a.aiTerminal = d
}

func (a *App) dismissTerminalAI(d *terminalAI) {
	if a.aiTerminal != d {
		return
	}
	pane, fromSearch, files := d.pane, d.fromHostSearch, d.fromFiles
	a.closeTerminalAI()
	a.restoreAIFocus(pane, fromSearch, files)
}

func (a *App) restoreAIFocus(pane *SessionTab, fromSearch bool, files *remoteFilePanel) {
	if pane == nil || pane != a.activeSessionTab() {
		return
	}
	if fromSearch {
		a.showHostInventory()
	} else if files != nil && pane.remoteFiles == files {
		a.terminalFocus = nil
		files.requestListFocus()
	} else {
		a.terminalFocus = pane.term
	}
}

func (a *App) closeTerminalAI() {
	d := a.aiTerminal
	if d == nil {
		return
	}
	if d.request != nil {
		d.request.cancel()
	}
	if d.pane == a.activeSessionTab() {
		a.terminalFocus = d.pane.term
	}
	a.aiTerminal = nil
	*d = terminalAI{}
}

func (a *App) closePaneAI(pane *SessionTab) {
	a.closePaneObservations(pane)
	if a.hostMemory != nil && a.hostMemory.pane == pane {
		a.closeHostMemory()
	}
	a.leaveAIPane(pane)
	pane.closeAgent()
	pane.forgetConversation()
}

func (a *App) leaveAIPane(pane *SessionTab) {
	if d := a.aiFailure; d != nil && d.pane == pane {
		a.closeAIFailure()
	}
	if d := a.aiChat; d != nil && d.pane == pane {
		a.closeAIChat()
	}
	if d := a.aiTerminal; d != nil && d.pane == pane {
		a.closeTerminalAI()
	}
}

func (a *App) checkAIReview(d *terminalAI) bool {
	if !a.currentAI(d) {
		return false
	}
	s, sources, reason := a.aiAccess(d.pane)
	if reason != "" || d.settings.Revision != s.Revision || d.settings.BaseURL != s.BaseURL || d.settings.Model != s.Model ||
		!slices.Equal(sources, d.sources) || !a.validAIAttachments(d.pane, &d.attachments) {
		a.closeTerminalAI()
		a.pushToast(a.tr("AI 助手", "AI Assistant"), a.aiSourceError(), "error")
		return false
	}
	d.nextCheck = time.Now().Add(time.Second)
	return true
}

func (a *App) aiRedact(text string, sources []aiSource) (string, error) {
	var identities []string
	for _, s := range sources {
		identities = append(identities, s.name, s.address)
	}
	return ai.Redact(text, identities)
}

func (a *App) aiRequestError(err error) string {
	switch {
	case errors.Is(err, ai.ErrPreviewSize):
		return a.tr("内容超过 64 KiB，请缩小范围。", "Limit exceeded (64 KiB). Select less text.")
	case errors.Is(err, ai.ErrSensitive):
		return a.tr("请检查选区、密钥边界或控制字符。", "Check the selection, key boundaries and control characters.")
	case errors.Is(err, store.ErrAISettingsChanged):
		return a.aiSourceError()
	}
	return ai.ErrorText(err, a.isEnglish())
}

// Recheck edits so the approved text matches the exact request.
func (a *App) previewAI(d *terminalAI) bool {
	if d.task == ai.Complete && !a.prepareAICompletion(d) {
		return false
	}
	redacted, err := a.aiRedact(d.text, d.sources)
	if err != nil {
		if d.completion != nil && !d.preview {
			d.text = d.completion.prefix
		}
		d.err = a.aiRequestError(err)
		return false
	}
	unchanged := d.preview && d.text == redacted
	d.text, d.preview, d.err = redacted, true, ""
	if !unchanged {
		d.focus = true
	}
	return unchanged
}

func (a *App) sendAI(d *terminalAI) {
	if d.request != nil || !a.checkAIReview(d) || !a.previewAI(d) {
		return
	}
	req, err := a.startModelRequest(d.settings, d.task.SystemPrompt(a.isEnglish()), d.text)
	if err != nil {
		d.err = a.aiRequestError(err)
		return
	}
	d.request, d.reply, d.candidate, d.err, d.stopped = req, "", "", "", false
}

func (a *App) startModelRequest(s store.AISettings, system, prompt string) (*aiRequest, error) {
	return a.startReviewedRequest(s, system, prompt, nil)
}

func (a *App) startReviewedRequest(s store.AISettings, system, prompt string, source *fleetSources) (*aiRequest, error) {
	return a.startScopedRequest(context.Background(), s, system, prompt, source, true)
}

// Background interpretations inherit the task's cancellation and send lease.
// They must not postpone the vault's idle lock.
func (a *App) startScopedRequest(parent context.Context, s store.AISettings, system, prompt string, source *fleetSources, activity bool) (*aiRequest, error) {
	if !a.unlocked || !a.aiEnabled || s.Policy == ai.Disabled || system == "" {
		return nil, store.ErrAISettingsChanged
	}
	ctx, cancel := context.WithCancel(parent)
	key, err := a.store.AIKey(ctx, a.vault, s)
	if err != nil {
		cancel()
		return nil, store.ErrAISettingsChanged
	}
	if activity {
		a.touchActivity()
	}
	req := &aiRequest{cancel: cancel}
	url, model := s.BaseURL, s.Model
	a.trackTeardown(func() {
		defer cancel()
		var err error
		if source != nil {
			err = a.verifyFleetSources(ctx, source)
			if err == nil && source.localComparison {
				// Local statistics may involve hosts with stricter model policies.
				err = a.validateFleetPolicy(ctx, source)
			}
			// Closing a window or changing a record elsewhere must also stop
			// a streaming reply while this window is not drawing frames.
			if err == nil {
				watchDone := make(chan struct{})
				go func() {
					defer close(watchDone)
					a.watchMemory(ctx, source, cancel)
				}()
				defer func() { cancel(); <-watchDone }()
			}
		}
		if err == nil {
			err = ai.Stream(ctx, url, model, key, system, prompt, func(delta string) {
				req.mu.Lock()
				req.output.WriteString(delta)
				req.mu.Unlock()
			})
		}
		crypto.Zeroize(key)
		req.mu.Lock()
		req.err, req.done = err, true
		req.mu.Unlock()
	})
	return req, nil
}

func (r *aiRequest) snapshot() (string, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.output.String(), r.done, r.err
}

func (a *App) pollAI(d *terminalAI) {
	req := d.request
	if req == nil {
		return
	}
	raw, done, err := req.snapshot()
	if (done || time.Now().After(d.nextCheck)) && !a.checkAIReview(d) {
		return
	}
	if !done {
		d.reply = ai.VisibleText(raw)
		return
	}
	d.request = nil
	if err != nil {
		d.reply = ai.VisibleText(raw)
		d.err = ai.ErrorText(err, a.isEnglish())
		d.stopped = true
		return
	}
	d.reply, d.candidate = ai.ParseReply(raw)
	a.checkAICompletionReply(d, raw)
}

func (a *App) saveAICommand(d *terminalAI) {
	if !ai.ValidCommand(d.candidate) || !a.checkAIReview(d) {
		return
	}
	command := d.candidate
	item := store.Snippet{Scope: store.SnippetGlobal}
	if d.pane.kind == tabKindSSH && !d.pane.ephemeral {
		item.Scope, item.HostID = store.SnippetHost, d.pane.host.ID
	}
	a.closeTerminalAI()
	a.openSnippetPanel()
	if p := a.snippets; p != nil {
		p.form = &snippetForm{item: item, command: command}
	}
}
