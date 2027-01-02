package desktopui

import (
	"context"
	"crypto/rand"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"
)

const (
	observationLimit    = 30 * time.Minute
	observationTimeout  = 10 * time.Second
	observationMaxBytes = 64 << 20
)

type observationForm struct {
	scope                                             sshproxy.ObservationScope
	port, minutes, seconds, waiting, budget           string
	cpu, memory, rate, minimum, consecutive, recovery string
	resources, service, config, http                  bool
	manual, finalRead, notifyEnd                      bool
}

type observationPlan struct {
	form                     observationForm
	checks                   []sshproxy.AgentCheck
	scope                    sshproxy.ObservationScope
	rules                    ai.ObservationRules
	duration, interval, wait time.Duration
	release, expires         time.Time
	count, bytes             int
}

var observationDuration = regexp.MustCompile("([0-9]+|[一二两三四五六七八九十]+)\\s*(分钟|分|minutes?|mins?|m\\b)")

func observationIntent(text string) bool {
	q := strings.ToLower(text)
	return mentions(q, "观察", "持续监控", "监测", "盯着", "盯一下", "watch ", "observe ", "monitor for ") || strings.Contains(q, "monitor") && observationDuration.MatchString(q)
}

func mentions(text string, phrases ...string) bool {
	for _, s := range phrases {
		if strings.Contains(text, s) {
			return true
		}
	}
	return false
}

func observationMinutes(s string) string {
	if _, err := strconv.Atoi(s); err == nil {
		return s
	}
	s = strings.ReplaceAll(s, "两", "二")
	tens, ones, hasTen := strings.Cut(s, "十")
	digit := func(n string) int {
		if n == "" {
			return 0
		}
		for i, digit := range []rune("一二三四五六七八九") {
			if n == string(digit) {
				return i + 1
			}
		}
		return 100 // malformed numeral, rejected in the editable duration
	}
	if !hasTen {
		return strconv.Itoa(digit(s))
	}
	return strconv.Itoa(max(1, digit(tens))*10 + digit(ones))
}

// The question selects editable defaults only. Names and paths always come
// from explicit inputs or a confirmed deployment on this very host.
func defaultObservationForm(question string) observationForm {
	q := strings.ToLower(question)
	f := observationForm{minutes: "10", seconds: "30", waiting: "5", budget: "8", cpu: "90", memory: "90", rate: "5", minimum: "10", consecutive: "2", recovery: "2", finalRead: true}
	if match := observationDuration.FindStringSubmatch(q); match != nil {
		f.minutes = observationMinutes(match[1])
	}
	f.manual = mentions(q, "发布后", "上线后", "部署后", "after deploy", "after release", "post-release")
	f.service = mentions(q, "服务", "service", "version", "版本")
	f.http = mentions(q, "错误率", "请求", "502", "5xx", "http", "error rate")
	f.config = mentions(q, "上游", "配置", "upstream", "config")
	f.resources = mentions(q, "内存", "cpu", "memory", "负载", "资源", "load") || !f.service && !f.http && !f.config
	if f.http {
		f.scope.LogPath = "/var/log/nginx/access.log"
	}
	if f.config {
		f.scope.ConfigPath = "/etc/nginx/nginx.conf"
	}
	return f
}

func (f observationForm) enabled(check string) bool {
	switch check {
	case "resources":
		return f.resources
	case "service":
		return f.service
	case "http":
		return f.http
	case "config":
		return f.config
	}
	return false
}

func (a *App) compileObservation(f observationForm, hosts int, release, now time.Time) (*observationPlan, string) {
	if hosts < 1 || !(f.resources || f.service || f.http || f.config) {
		return nil, a.tr("请选择检查项。", "Select a check.")
	}
	number := func(value string, lo, hi int) int {
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || n < lo || n > hi {
			return -1
		}
		return n
	}
	minutes, seconds := number(f.minutes, 1, 30), number(f.seconds, 10, 1800)
	if minutes < 0 || seconds < 0 || seconds > minutes*60 {
		return nil, a.tr("时长为 1–30 分钟，间隔至少 10 秒且不超过时长。", "Use 1–30 minutes and an interval from 10 seconds to the window length.")
	}
	p := &observationPlan{form: f, duration: time.Duration(minutes) * time.Minute, interval: time.Duration(seconds) * time.Second, release: release, expires: now.Add(time.Minute)}
	if !release.IsZero() && (f.manual || release.After(now) || !release.Add(p.duration).After(now)) {
		return nil, a.tr("发布时间超出当前观察窗口，请核对时长或改为立即开始。", "Release outside this window. Check the duration or start now.")
	}
	if f.manual {
		n := number(f.waiting, 1, 30)
		if n < 1 {
			return nil, a.tr("等待发布上限为 1–30 分钟。", "Set a release wait of 1–30 minutes.")
		}
		p.wait = time.Duration(n) * time.Minute
	}
	if f.service || f.http || f.config {
		p.scope.Service = strings.TrimSpace(f.scope.Service)
		if p.scope.Service == "" {
			return nil, a.tr("请填写服务名。", "Enter a service name.")
		}
	}
	if f.config {
		p.scope.ConfigPath = strings.TrimSpace(f.scope.ConfigPath)
	}
	if f.http {
		p.scope.LogPath, p.scope.Route = strings.TrimSpace(f.scope.LogPath), strings.TrimSpace(f.scope.Route)
		if f.port != "" {
			p.scope.Port = number(f.port, 1, 65535)
		}
	}
	checks, err := sshproxy.ObservationChecks(p.scope)
	if err != nil || f.config && p.scope.ConfigPath == "" || f.http && (p.scope.LogPath == "" || p.scope.Port < 0 || !store.ValidRemediationRoute(p.scope.Route)) {
		return nil, a.tr("请核对服务、绝对路径、业务路由和端口。", "Check the service, absolute paths, route and port.")
	}
	for _, check := range checks {
		if f.enabled(check.Name) {
			p.checks = append(p.checks, check)
		}
	}
	if len(p.checks) == 0 {
		return nil, a.tr("检查不可用。", "Check unavailable.")
	}
	rules := ai.ObservationRules{Interval: p.interval, Consecutive: number(f.consecutive, 1, 180), Recovery: number(f.recovery, 1, 180), MinRequests: 1}
	if f.http {
		rules.ErrorPercent = number(f.rate, 1, 100)
		rules.MinRequests = number(f.minimum, 1, 1000000)
	}
	if f.resources {
		rules.CPU = number(f.cpu, 1, 100)
		rules.Memory = number(f.memory, 1, 100)
	}
	mb := number(f.budget, 1, observationMaxBytes>>20)
	if min(rules.Consecutive, rules.Recovery, rules.CPU, rules.Memory, rules.ErrorPercent, rules.MinRequests, mb) < 0 {
		return nil, a.tr("阈值 1–100%，连续次数 1–180，最少请求量 1–1000000，总量 1–64 MiB。", "Use 1–100%, 1–180 intervals, 1–1000000 requests and 1–64 MiB.")
	}
	p.rules = rules
	slots := func(d time.Duration) int { return int((d + p.interval - 1) / p.interval) }
	remaining := p.duration
	if !p.release.IsZero() {
		remaining = p.release.Add(p.duration).Sub(now)
	}
	p.count = (slots(p.wait) + slots(remaining)) * len(p.checks)
	if f.http {
		// Immediate start has no interval to read at T. A marked release
		// has one last baseline read. A known release may already have traffic.
		if release.IsZero() {
			p.count--
		}
		if f.finalRead {
			p.count++
		}
	}
	p.count *= hosts
	if p.count < 1 {
		return nil, a.tr("请授权收尾读取或缩短间隔。", "Include a final read or shorten the interval.")
	}
	p.bytes = min(mb<<20, p.count*fleetItemLimit)
	return p, ""
}

func validRelease(r store.RemediationAudit) bool {
	return (r.Kind == "reload" || r.Kind == "restart") && r.Status == "success" && !r.FinishedAt.IsZero()
}

func (a *App) observationSourceCurrent(s *fleetSources) bool {
	if !a.aiEnabled || !a.unlocked || s == nil {
		return false
	}
	for _, live := range s.live {
		if !a.fleetAttemptCurrent(live) {
			return false
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	return a.verifyFleetSources(ctx, s) == nil
}

// A frozen inventory permits local comparison even when a participating
// host only permits a local model and the configured provider is remote.
func (a *App) observationSources(targets []fleetTarget, revision int64) (*fleetSources, error) {
	ctx := context.Background()
	fixed := make([]fleetTarget, 0, len(targets))
	seen := make(map[int64]bool)
	var route []store.Host
	for _, target := range targets {
		if seen[target.host.ID] {
			continue
		}
		if !supportsBackground(target.host) || target.host.KnownHostFP == "" || !a.fleetAttemptCurrent(&target) {
			return nil, sshproxy.ErrDiagnosticUnavailable
		}
		seen[target.host.ID] = true
		fixed = append(fixed, target)
		route = append(route, target.route...)
	}
	s := newFleetSources(fixed, revision)
	s.localComparison = true
	if !a.observationSourceCurrent(s) {
		return nil, sshproxy.ErrDiagnosticInvalid
	}
	cfg, groups, err := a.store.AISettingsForRoute(ctx, a.vault, route)
	if err != nil || cfg.Revision != revision || ai.EffectivePolicy(cfg, false, route, groups) == ai.Disabled {
		return nil, store.ErrAISettingsChanged
	}
	return s, nil
}

func (a *App) openObservation(p *SessionTab, question string, record *store.RemediationAudit) {
	if !a.canDiagnose(p) || a.hasBlockingModal(p) {
		return
	}
	settings, _, reason := a.aiAccess(p)
	source, err := a.bindAgent(p, settings)
	if reason != "" || err != nil {
		a.pushToast(a.tr("限时观察", "Observation"), a.aiSourceError(), "error")
		return
	}
	f := defaultObservationForm(question)
	if record != nil {
		if !validRelease(*record) || record.HostID != p.host.ID {
			return
		}
		f.service = true
		f.scope.Service = record.Upstream
		if f.scope.Service == "" {
			f.scope.Service = record.Service
		}
		f.scope.LogPath, f.scope.Route = record.LogPath, record.Route
		f.http = record.LogPath != "" && record.Route != ""
		if record.Port > 0 {
			f.port = strconv.Itoa(record.Port)
		}
		f.scope.ConfigPath = record.Path
		f.config = record.Path != "" && record.Upstream != ""
		f.manual = false
	}
	d := a.newObservation(source, settings, f)
	if record != nil {
		d.record = *record
		d.useRelease = true
	}
}

func (a *App) openFleetObservation(fleet *fleetDialog) {
	if fleet.script != nil || !a.checkFleet(fleet) || a.hasSecurityPromptOpen(a.activeSessionTab()) {
		return
	}
	sources, err := a.observationSources(fleet.targets, fleet.settings.Revision)
	if err != nil {
		fleet.err = a.aiSourceError()
		return
	}
	settings, form := fleet.settings, defaultObservationForm(fleet.question)
	// Keep a completed one-shot report mounted behind the independent
	// review. Returning from the review must not destroy its evidence.
	if len(fleet.results) == 0 {
		a.closeFleet()
	}
	a.newObservation(sources, settings, form)
}

func (a *App) openRunbookObservation(m *hostMemoryDialog, book ai.Runbook) {
	d := a.aiChat
	if d == nil || d.pane != m.pane || !a.checkAIChat(d) {
		return
	}
	source, err := a.bindAgent(m.pane, d.settings)
	if err == nil {
		_, err = a.newMemoryReview(d, m.file, source, book.ID, "diagnose")
	}
	if err != nil {
		m.err = a.memoryError(err)
		return
	}
	form := defaultObservationForm(book.AppliesTo + " " + book.Verification)
	form.resources, form.config, form.service, form.http = false, false, false, false
	for _, step := range book.Steps {
		switch step.Check {
		case "resources":
			form.resources = true
		case "service":
			form.service = true
		case "config":
			form.config = true
		case "log":
			form.http = true
		}
	}
	if !form.resources && !form.config && !form.service && !form.http {
		m.err = a.tr("流程缺少可观察的检查项。", "No supported observation checks in this runbook.")
		return
	}
	a.closeHostMemory()
	o := a.newObservation(source, d.settings, form)
	o.template = book.Name
	if book.Verification != "" {
		o.template += " · " + book.Verification
	}
}

func (a *App) previewObservation(d *observationView) {
	if a.observation != d || d.task != nil || !a.observationSourceCurrent(d.sources) {
		return
	}
	var release time.Time
	if d.useRelease {
		release = d.record.FinishedAt
	}
	d.review, d.err = a.compileObservation(d.form, len(d.sources.targets), release, time.Now())
}

func (a *App) approveObservation(d *observationView) {
	if d == nil || d != a.observation || d.task != nil || d.review == nil || a.hasSecurityPromptOpen(a.activeSessionTab()) {
		return
	}
	approved := d.review
	if approved.form != d.form || !time.Now().Before(approved.expires) || !a.observationSourceCurrent(d.sources) {
		d.review = nil
		d.err = a.aiSourceError()
		return
	}
	if !approved.release.IsZero() {
		rows, err := a.store.ListRemediations(context.Background(), d.record.HostID)
		if err != nil || approved.release != d.record.FinishedAt || !approved.release.Add(approved.duration).After(time.Now()) || !slices.ContainsFunc(rows, func(row store.RemediationAudit) bool { return row == d.record && validRelease(row) }) {
			d.err = a.tr("发布记录或观察时窗已失效。", "Release record or window expired.")
			d.review = nil
			return
		}
	}
	t := a.newObservationTask(d.sources, *approved, rand.Text(), time.Now())
	d.task = t
	a.observations = append(a.observations, d)
	d.review = nil
	d.err = ""
	a.touchActivity()
	a.trackTeardown(t.run)
}

func observationCheckTitle(a *App, name string) string {
	if name == "http" {
		return a.tr("HTTP 请求与 5xx", "HTTP requests and 5xx")
	}
	if name == "service" {
		return a.tr("服务状态与版本", "Service and version")
	}
	if name == "config" {
		return a.tr("Nginx 上游端口", "Nginx upstream port")
	}
	return a.agentCheckTitle(name)
}

func (p observationPlan) windowLabel(a *App, now time.Time) string {
	start := p.release
	if start.IsZero() {
		start = now
	}
	end := start.Add(p.duration + p.wait)
	tail := ""
	if p.form.http && p.form.finalRead {
		tail = fmt.Sprintf(a.tr(" · 收尾 %s 前", " · Final read by %s"), end.Add(observationTimeout).Local().Format("15:04:05"))
	}
	return a.trf("%s 至 %s%s", "%s to %s%s", start.Local().Format("15:04:05"), end.Local().Format("15:04:05"), tail)
}
