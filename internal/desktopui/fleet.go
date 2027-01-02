package desktopui

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

const fleetThreshold = 90

type fleetPage int

const (
	fleetOverview fleetPage = iota
	fleetMessage
	fleetAuthorization
	fleetProgress
	fleetDetails
	fleetSuggestions
	fleetReportPage
)

// A task is independent of the selected tab. Host aliases, raw results and
// approvals are never added to terminal history or another task's context.
type fleetDialog struct {
	open                 bool
	id                   string
	epoch, vaultRevision uint64
	ctx                  context.Context
	cancel               context.CancelFunc
	started, nextCheck   time.Time
	sources              *fleetSources
	checking             <-chan error
	script               *scriptPanel
	page                 fleetPage
	targets              []fleetTarget
	hosts                []string
	redact               func(string) (string, error)
	settings             store.AISettings
	restricted, err      string

	results     []ai.FleetResult
	latest      []ai.FleetResult
	comparisons []ai.FleetComparison
	list        ui.ListState
	metric      int
	succeeded   int
	byID        map[string]ai.FleetResult
	byHost      map[string]store.Host
	include     map[string]bool
	detail      ai.FleetResult
	line        int
	raw         string
	outputLines []string
	outputList  ui.ListState
	revealLine  bool

	question            string
	message             *fleetMessageReview
	advice              []ai.FleetAdvice
	modelError, stopped bool
	version             int
	plans               map[int]ai.FleetPlan
	review              *fleetReview
	running             *fleetProgressState
	report              string
	export              *fleetExport
}

func (a *App) openInventoryFleet(ids []int64) {
	if len(ids) == 0 || a.hasBlockingModal(a.activeSessionTab()) {
		return
	}
	selected := make(map[int64]bool, len(ids))
	for _, id := range ids {
		selected[id] = true
	}
	online := a.scriptConnections(a.activeSessionTab())
	var targets []*scriptTarget
	for _, h := range a.hosts {
		if !selected[h.ID] {
			continue
		}
		delete(selected, h.ID)
		t := &scriptTarget{host: h, selected: true}
		if pane := online[h.ID]; pane != nil && pane.host.SameSSHRoute(h) {
			t.live = pane.conn.liveSession()
		}
		targets = append(targets, t)
	}
	if len(selected) > 0 {
		a.pushToast(a.tr("AI 排障", "AI Diagnostics"), a.aiSourceError(), "error")
		return
	}
	a.openFleet(nil, targets)
}

func (a *App) openScriptFleet(script *scriptPanel) {
	if script == nil || a.snippets == nil || a.snippets.script != script || script.running || !script.started {
		return
	}
	a.openFleet(script, script.chosen)
}

func (a *App) openFleet(script *scriptPanel, selection []*scriptTarget) {
	if !a.unlocked || !a.aiEnabled || a.fleet != nil || a.hasSecurityPromptOpen(a.activeSessionTab()) {
		return
	}
	revision, err := a.vault.Revision()
	if err != nil {
		return
	}
	inventory, err := a.fleetInventory(selection)
	if err != nil {
		a.pushToast(a.tr("AI 排障", "AI Diagnostics"), a.aiSourceError(), "error")
		return
	}
	d := &fleetDialog{open: true, id: rand.Text(), epoch: a.unlockEpoch.Load(), vaultRevision: revision, started: time.Now(), script: script,
		plans: make(map[int]ai.FleetPlan), include: make(map[string]bool)}
	seen := make(map[int64]bool)
	var route []store.Host
	for _, selected := range selection {
		if !selected.selected || seen[selected.host.ID] {
			continue
		}
		var target fleetTarget
		if script == nil {
			target, err = a.bindFleetSource(inventory, "inventory", selected.host, selected.live)
		} else if selected.done && selected.fleetOrigin != nil && a.fleetAttemptCurrent(selected.fleetOrigin) {
			target = *selected.fleetOrigin
		} else {
			err = sshproxy.ErrDiagnosticInvalid
		}
		if err != nil {
			a.pushToast(a.tr("AI 排障", "AI Diagnostics"), a.aiSourceError(), "error")
			return
		}
		seen[target.host.ID] = true
		d.targets = append(d.targets, target)
		route = append(route, target.route...)
		if script != nil {
			r := ai.FleetResult{TaskID: d.id, ID: fmt.Sprintf("E%d", len(d.results)+1), Check: ai.FleetBatchCheck(script.preview),
				Status: batchStatus(selected.result.Err), Attempt: 1, At: selected.finished, Output: selected.result.Output, Truncated: selected.result.Truncated}
			d.results = append(d.results, r)
		}
	}
	if len(d.targets) == 0 {
		return
	}
	if script != nil && !a.currentFleetRoutes(d.targets, inventory) {
		a.pushToast(a.tr("AI 排障", "AI Diagnostics"), a.aiSourceError(), "error")
		return
	}
	d.settings, _, d.restricted = a.aiModelForRoute(route, false)
	if d.settings.Policy == ai.Disabled || d.settings.Revision == 0 {
		return
	}
	d.indexAliases()
	d.sources = newFleetSources(d.targets, d.settings.Revision)
	d.sources.localComparison = d.restricted != ""
	d.sources.inventory.Store(inventory.Revision)
	d.nextCheck = time.Now().Add(time.Second)
	d.ctx, d.cancel = context.WithCancel(context.Background())
	if script == nil {
		a.closeSiblingModals()
	}
	a.fleet = d
	a.touchActivity()
	if len(d.results) > 0 {
		a.updateFleetResults(d)
	}
}

func batchStatus(err error) string {
	switch {
	case err == nil:
		return "success"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, sshproxy.ErrSnippetBlocked):
		return "blocked"
	default:
		return "failed"
	}
}

func (d *fleetDialog) indexAliases() {
	// Reserve every identity before assigning H numbers. A later host, jump
	// or username named h1 must not be mistaken for an earlier host's alias.
	owners := make(map[string]*fleetTarget)
	add := func(value string, owner *fleetTarget) {
		value = strings.ToLower(strings.TrimSpace(value))
		if value == "" {
			return
		}
		if prior, ok := owners[value]; ok && owner != prior {
			owner = nil // Ambiguous identities stay masked.
		}
		owners[value] = owner
	}
	for i := range d.targets {
		t := &d.targets[i]
		for _, h := range t.route {
			var owner *fleetTarget
			if h.ID == t.host.ID {
				owner = t
			}
			add(h.Name, owner)
			add(h.Address, owner)
			add(h.Username, nil)
			add(t.groupNames[h.GroupID], nil)
		}
	}
	d.hosts = make([]string, len(d.targets))
	d.byHost = make(map[string]store.Host, len(d.targets))
	next := 1
	for i := range d.targets {
		t := &d.targets[i]
		for {
			t.alias = fmt.Sprintf("H%d", next)
			next++
			if _, reserved := owners[strings.ToLower(t.alias)]; !reserved {
				break
			}
		}
		d.hosts[i] = t.alias
		d.byHost[t.alias] = t.host
		if d.script != nil {
			// Initial batch results are collected in target order.
			d.results[i].Host = t.alias
		}
	}
	aliases := make(map[string]string, len(owners))
	for value, owner := range owners {
		if owner == nil {
			aliases[value] = ""
		} else {
			aliases[value] = owner.alias
		}
	}
	d.redact = ai.AliasRedactor(aliases)
}

func (a *App) closeFleet() {
	d := a.fleet
	if d == nil {
		return
	}
	a.fleet = nil
	d.cancel()
	d.discardMessage()
	d.cancelExport()
	if d.review != nil {
		d.review.cancel()
	}
	if d.running != nil {
		d.running.cancel()
	}
	// Workers own private copies of their inputs. Release all view references
	// even if a native file picker returns after the vault is locked.
	*d = fleetDialog{}
}

func (a *App) fleetOpen(d *fleetDialog) bool {
	if d == nil || a.fleet != d {
		return false
	}
	if !a.unlocked || !a.aiEnabled || a.unlockEpoch.Load() != d.epoch || d.ctx.Err() != nil ||
		d.script != nil && (a.snippets == nil || a.snippets.script != d.script) {
		a.closeFleet()
		return false
	}
	return true
}

func (a *App) acceptFleetCheck(d *fleetDialog, err error) bool {
	if err != nil || slices.ContainsFunc(d.sources.live, func(t *fleetTarget) bool { return !a.fleetAttemptCurrent(t) }) {
		a.closeFleet()
		a.pushToast(a.tr("AI 排障", "AI Diagnostics"), a.aiSourceError(), "error")
		return false
	}
	d.nextCheck = time.Now().Add(time.Second)
	return true
}

// A preview, send, authorization or publication needs a fresh decision. Wait
// only briefly for a busy store and fail closed if the sources cannot be read.
func (a *App) checkFleet(d *fleetDialog) bool {
	if !a.fleetOpen(d) {
		return false
	}
	ctx, cancel := context.WithTimeout(d.ctx, 250*time.Millisecond)
	defer cancel()
	return a.acceptFleetCheck(d, a.verifyFleetSources(ctx, d.sources))
}

// Background polling cannot hold up Stop or vault lock while SQLite is busy.
// The worker has an immutable source snapshot and never touches the dialog.
func (a *App) pollFleetSources(d *fleetDialog) bool {
	if !a.fleetOpen(d) {
		return false
	}
	if d.checking != nil {
		select {
		case err := <-d.checking:
			d.checking = nil
			return a.acceptFleetCheck(d, err)
		default:
			return true
		}
	}
	if time.Now().After(d.nextCheck) {
		checked := make(chan error, 1)
		d.checking = checked
		ctx, sources := d.ctx, d.sources
		a.trackTeardown(func() { checked <- a.verifyFleetSources(ctx, sources) })
	}
	return true
}

func (a *App) fleetAccess(d *fleetDialog) bool {
	return a.checkFleet(d) && d.restricted == "" && !a.hasSecurityPromptOpen(a.activeSessionTab())
}

func (a *App) updateFleetResults(d *fleetDialog) {
	d.latest = ai.LatestFleet(d.results)
	d.succeeded = ai.FleetStatusCounts(d.results)["success"]
	d.comparisons = ai.CompareFleet(d.hosts, d.results, fleetThreshold)
	d.metric = 0
	d.list = ui.ListState{}
	d.byID = make(map[string]ai.FleetResult, len(d.results))
	for _, r := range d.results {
		d.byID[r.ID] = r
	}
	clear(d.include)
	for _, r := range d.latest {
		d.include[r.ID] = true
	}
	a.updateFleetReport(d)
}

func (d *fleetDialog) latestID(r ai.FleetResult) string {
	for _, other := range d.latest {
		if other.Host == r.Host && other.Check == r.Check {
			return other.ID
		}
	}
	return ""
}

func (a *App) updateFleetReport(d *fleetDialog) {
	report := ai.FleetReport{TaskID: d.id, Hosts: d.hosts, Results: d.results, Advice: d.advice, StartedAt: d.started, FinishedAt: time.Now(),
		Threshold: fleetThreshold, Stopped: d.stopped, ModelError: d.modelError, Redact: d.redact}
	d.report = report.Markdown(a.isEnglish())
}
