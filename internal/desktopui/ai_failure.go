package desktopui

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"
)

// Derive a category while the dial error is live. Never re-read the terminal,
// error text, endpoint, proxy arguments or host keys into the model message.
func dialFailureClass(err error) string {
	var dns *net.DNSError
	var timeout net.Error
	var unknown *sshproxy.HostKeyUntrustedError
	var changed *sshproxy.HostKeyMismatchError
	var channel *ssh.OpenChannelError
	switch {
	case err == nil:
		return ""
	case errors.As(err, &unknown):
		return "host_key_untrusted"
	case errors.As(err, &changed):
		return "host_key_changed"
	case errors.As(err, &dns):
		return "dns"
	case errors.As(err, &channel) && channel.Reason == ssh.Prohibited:
		return "forwarding_denied"
	case errors.Is(err, context.DeadlineExceeded) || errors.As(err, &timeout) && timeout.Timeout():
		return "timeout"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connection_refused"
	case errors.Is(err, syscall.ENETUNREACH) || errors.Is(err, syscall.EHOSTUNREACH):
		return "network_unreachable"
	case errors.Is(err, sshproxy.ErrAuthenticationSetup):
		return "authentication_setup"
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "unable to authenticate"), strings.Contains(msg, "authentication failed"):
		return "authentication"
	case strings.Contains(msg, "handshake failed"):
		return "handshake"
	default:
		return "unknown"
	}
}

func hopStatus(value string, allowed ...string) string {
	if slices.Contains(allowed, value) {
		return value
	}
	return "unknown"
}

func routeEvidence(result sshproxy.RouteDiagResult) string {
	var lines []string
	if result.TCPForwardingDenied {
		lines = append(lines, "failure=forwarding_denied")
	} else if class := dialFailureClass(result.Err); class != "" {
		lines = append(lines, "failure="+class)
	}
	for _, hop := range result.Hops {
		lines = append(lines, fmt.Sprintf("hop=%d dns=%s tcp=%s ssh=%s host_key=%s forwarding=%s", hop.HopIndex+1,
			hopStatus(hop.DNSStatus, "ok", "skipped", "error"), hopStatus(hop.TCPStatus, "ok", "error"),
			hopStatus(hop.HandshakeStatus, "ok", "error"), hopStatus(hop.TOFUStatus, "trusted", "untrusted", "mismatch", "error"),
			hopStatus(hop.ForwardStatus, "ok", "denied", "skipped", "error")))
	}
	return strings.Join(lines, "\n")
}

type aiFailureReview struct {
	open                 bool
	epoch, attempt       uint64
	pane                 *SessionTab
	diag                 *routeDiagState
	settings             store.AISettings
	sources              []aiSource
	evidence, reply, err string
	request              *aiRequest
	nextCheck            time.Time
}

func (a *App) canExplainFailure(p *SessionTab) bool {
	return a.unlocked && a.aiEnabled && p != nil && p == a.activeSessionTab() && p.kind == tabKindSSH && p.status == "error" &&
		p.failureClass != "" && !p.closing && !a.hasSecurityPromptOpen(p)
}

func (a *App) failureAccess(d *aiFailureReview) (store.AISettings, []aiSource, string) {
	invalid := a.aiSourceError()
	if !a.unlocked || !a.aiEnabled || d.epoch != a.unlockEpoch.Load() || a.hasSecurityPromptOpen(a.activeSessionTab()) {
		return store.AISettings{}, nil, invalid
	}
	if p := d.pane; p != nil {
		if !a.canExplainFailure(p) || p.dialAttempt != d.attempt || d.evidence != "failure="+p.failureClass {
			return store.AISettings{}, nil, invalid
		}
		route, err := a.resolveAISources(p.host)
		if err != nil {
			return store.AISettings{}, nil, invalid
		}
		return a.aiModelForRoute(route, false)
	}
	st := d.diag
	if st == nil || a.routeDiag != st || st.running || !st.open || st.form == nil || d.evidence != routeEvidence(st.result) {
		return store.AISettings{}, nil, invalid
	}
	target, err := a.buildDiagCandidateHost(st.form)
	if err != nil || target.ID != st.form.editingID || !target.SameSSHRoute(st.target) {
		return store.AISettings{}, nil, invalid
	}
	route, err := a.store.ResolveRoute(context.Background(), *target)
	if err != nil {
		return store.AISettings{}, nil, invalid
	}
	for _, hop := range st.result.Hops {
		if hop.HopIndex < 0 || hop.HopIndex >= len(route) {
			return store.AISettings{}, nil, invalid
		}
		source := route[hop.HopIndex]
		if source.ID != hop.HostID || net.JoinHostPort(source.Address, strconv.Itoa(source.Port)) != hop.Endpoint {
			return store.AISettings{}, nil, invalid
		}
	}
	// Apply both saved and newly selected group limits to an unsaved edit.
	if st.form.groupID != target.GroupID && st.form.groupID > 0 {
		route = append(route, store.Host{ID: target.ID, GroupID: st.form.groupID})
	}
	return a.aiModelForRoute(route, false)
}

func (a *App) explainConnectionFailure(p *SessionTab, st *routeDiagState) {
	if a.aiFailure != nil {
		return
	}
	d := &aiFailureReview{open: true, pane: p, diag: st, epoch: a.unlockEpoch.Load()}
	switch {
	case p != nil && a.canExplainFailure(p) && !a.hasBlockingModal(p):
		d.attempt, d.evidence = p.dialAttempt, "failure="+p.failureClass
	case st != nil && st == a.routeDiag && !st.running:
		d.evidence = routeEvidence(st.result)
	default:
		return
	}
	settings, sources, reason := a.failureAccess(d)
	if reason != "" || d.evidence == "" {
		a.pushToast(a.tr("连接分析", "Connection Analysis"), reason, "error")
		return
	}
	d.settings, d.sources = settings, sources
	a.touchActivity()
	a.aiFailure = d
}

func (a *App) closeAIFailure() {
	if d := a.aiFailure; d != nil {
		if d.request != nil {
			d.request.cancel()
		}
		a.aiFailure = nil
		*d = aiFailureReview{}
	}
}

func (a *App) currentAIFailure(d *aiFailureReview) bool {
	if d == nil || a.aiFailure != d {
		return false
	}
	s, sources, reason := a.failureAccess(d)
	if reason != "" || s.Revision != d.settings.Revision || !slices.Equal(sources, d.sources) {
		a.closeAIFailure()
		return false
	}
	d.nextCheck = time.Now().Add(time.Second)
	return true
}

func (a *App) sendAIFailure(d *aiFailureReview) {
	if d.request != nil || !a.currentAIFailure(d) {
		return
	}
	system := "Explain these SSH connection observations. Separate the observed hop and stage from hypotheses and suggested checks. Unknown or skipped fields have no evidence. Never recommend disabling host key verification. Reply concisely in " + a.tr("Simplified Chinese.", "English.")
	request, err := a.startModelRequest(d.settings, system, d.evidence)
	d.request, d.reply, d.err = request, "", a.aiRequestError(err)
}

func (a *App) renderAIFailure(c *ui.Context) {
	d := a.aiFailure
	if d == nil {
		return
	}
	if a.hasSecurityPromptOpen(a.activeSessionTab()) {
		a.closeAIFailure()
		return
	}
	if time.Now().After(d.nextCheck) && !a.currentAIFailure(d) {
		return
	}
	if d.request != nil {
		raw, done, err := d.request.snapshot()
		if done {
			if !a.currentAIFailure(d) {
				return
			}
			d.request = nil
			d.err = a.aiRequestError(err)
		} else {
			c.After(40 * time.Millisecond)
		}
		if err == nil {
			d.reply = ai.VisibleText(raw)
		} else {
			d.reply = ""
		}
	}
	modal := ui.DialogBase(c.Key(d), &d.open, func(backdrop, panel ui.Element) {
		styleModalPanel(c, backdrop, panel, 560)
		panel.MaxHeightPercent(92)
		a.modalHeader(c, a.tr("SSH 连接分析", "SSH Connection Analysis"), a.closeAIFailure)
		if a.aiFailure != d {
			return
		}
		target := d.settings.Model + " · " + d.settings.BaseURL
		ui.Text(c, target).SingleLine().TruncateMiddle().Tooltip(target).TextColor(colors(c).TextSecondary).FontSize(12)
		ui.TextArea(c.Key("observed"), &d.evidence).ReadOnly(true).Label(a.tr("观测结果", "Observations")).Font("monospace").
			FillWidth().MinHeight(40).Height(min(130, 40+float32(len(d.evidence)/56)*20))
		errorBanner(c, d.err)
		if d.reply != "" {
			ui.TextArea(c.Key("inference"), &d.reply).ReadOnly(true).Label(a.tr("分析建议", "Suggested checks")).FillWidth().Height(175).Shrink(1)
		}
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if d.request != nil {
				if subtleButton(c, a.tr("停止生成", "Stop"), 6, 10).Clicked() {
					d.request.cancel()
					d.request = nil
					d.reply = ""
				}
			} else if d.reply == "" {
				if glowPrimaryButton(c, a.tr("发送", "Send"), 6, 14).Clicked() {
					a.sendAIFailure(d)
					c.After(time.Millisecond)
				}
			} else if subtleButton(c, a.tr("完成", "Done"), 6, 14).Clicked() {
				a.closeAIFailure()
			}
		})
	})
	if modal.Dismissed() {
		a.closeAIFailure()
	}
}
