package desktopui

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"ssh-guard/internal/ai"
)

func fleetLifecycleTask(t *testing.T, count int, output func(int, string) string) (*App, *fleetDialog) {
	t.Helper()
	app, targets, _ := fleetRunFixture(t, count, output)
	if err := app.loadHosts(); err != nil {
		t.Fatal(err)
	}
	ids := make([]int64, len(targets))
	for i, target := range targets {
		ids[i] = target.host.ID
	}
	app.openInventoryFleet(ids)
	if app.fleet == nil {
		t.Fatal("missing fleet task")
	}
	return app, app.fleet
}

func authorizeLifecycleChecks(t *testing.T, app *App, d *fleetDialog) {
	t.Helper()
	app.reviewFleetPlan(d, fleetRunPlan(d.targets, "kernel"), "")
	waitCond(t, 4*time.Second, func() bool {
		app.pollFleetReview(d)
		return d.review != nil && d.review.run != nil
	}, "preflight")
	for _, item := range d.review.run.items {
		item.authorized = true
	}
	app.authorizeFleet(d, d.review)
	if d.running == nil {
		t.Fatal("authorized review did not start", d.err)
	}
}

func TestFleetLifecyclePreflightDuringSecurityPrompt(t *testing.T) {
	app, d := fleetLifecycleTask(t, 1, func(int, string) string { t.Error("unexpected execution"); return "" })
	app.reviewFleetPlan(d, fleetRunPlan(d.targets, "kernel"), "")
	review := d.review
	waitCond(t, 4*time.Second, func() bool { return len(review.prepared) == 1 }, "preflight response")
	app.tofuOpen = true
	app.pollFleetReview(d)
	if review.prepared == nil && review.run == nil {
		t.Fatal("consumed preflight left authorization without a plan")
	}
	app.tofuOpen = false
	app.pollFleetReview(d)
	if d.review != review || review.run == nil || review.run.items[0].authorized || d.running != nil {
		t.Fatal("preflight lost on dismiss or approved implicitly")
	}
}

func TestFleetLifecycleStopPreservesCompletedResults(t *testing.T) {
	gate := make(chan struct{})
	defer close(gate)
	var waiting atomic.Bool
	app, d := fleetLifecycleTask(t, 2, func(index int, cmd string) string {
		if index == 0 {
			return "6.1.0"
		}
		waiting.Store(true)
		<-gate
		return "late"
	})
	authorizeLifecycleChecks(t, app, d)
	// One job has completed between UI frames but the view hasn't consumed it.
	waitCond(t, 4*time.Second, func() bool { return waiting.Load() && len(d.running.updates) == 1 }, "one finished result")
	app.stopFleet(d)
	waitCond(t, 4*time.Second, func() bool { app.pollFleetRun(d); return d.running == nil }, "stop")
	if !d.stopped || len(d.results) != 2 || d.report == "" {
		t.Fatal("missing stopped report")
	}
	for _, r := range d.results {
		if d.byHost[r.Host].Name == "worker-0" {
			if r.Status != "success" || r.Output != "6.1.0" {
				t.Fatal("discarded a result completed before stop", r)
			}
		} else if r.Status != "unknown" || r.Output != "" {
			t.Fatal("accepted a late result", r)
		}
	}
}

func TestFleetLifecycleRejectsUnrelatedRetryAndUpdates(t *testing.T) {
	app, d := fleetLifecycleTask(t, 1, func(int, string) string { t.Error("retry requires new approval"); return "" })
	prior := ai.FleetResult{TaskID: d.id, ID: "E1", Host: "H1", Check: "kernel", Status: "failed", Step: 1, Attempt: 1, Version: 1, SourceVersion: 1, At: time.Now()}
	d.version = 1
	d.plans[1] = fleetRunPlan(d.targets, "kernel")
	d.results = []ai.FleetResult{prior}
	app.updateFleetResults(d)
	unrelated := prior
	unrelated.TaskID = "other-task"
	app.retryFleetItem(d, unrelated)
	if d.review != nil || d.version != 1 {
		t.Fatal("unrelated E1 entered retry review")
	}

	// A retry's execution version and source plan version are both part of
	// its identity. Keep the pending slot open until the exact result arrives.
	current := prior
	current.ID, current.Version, current.Attempt, current.Status = "E2", 2, 2, ""
	d.version, d.page = 2, fleetProgress
	d.results = append(d.results, current)
	updates := make(chan ai.FleetResult, 3)
	_, cancel := context.WithCancel(d.ctx)
	defer cancel()
	d.running = &fleetProgressState{cancel: cancel, updates: updates, slots: map[string]int{"E2": 1}, first: 1}
	stale := current
	stale.Status, stale.Output, stale.SourceVersion = "success", "stale", 2
	updates <- stale
	stale = current
	stale.Status, stale.Output, stale.TaskID = "success", "other", "other-task"
	updates <- stale
	app.pollFleetRun(d)
	if d.results[1] != current || len(d.running.slots) != 1 {
		t.Fatal("stale callback claimed the retry slot")
	}
	current.Status, current.Output = "success", "6.2.0"
	updates <- current
	close(updates)
	app.pollFleetRun(d)
	if d.running != nil || d.results[1] != current || d.results[0] != prior {
		t.Fatal("wrong attempt updated")
	}
}

func TestFleetLifecycleBatchUsesOriginalCredentials(t *testing.T) {
	app, _, _ := fleetRunFixture(t, 1, func(int, string) string { return "6.1.0" })
	if err := app.loadHosts(); err != nil {
		t.Fatal(err)
	}
	app.openScriptPanel()
	panel := app.snippets
	script := panel.script
	script.targets[0].selected = true
	script.command = "uname -r"
	app.previewScript(panel, script)
	waitForDrawer(t, app, "batch preview", func() bool { return !script.preparing })
	app.startScript(panel, script)
	waitForDrawer(t, app, "batch complete", func() bool { return !script.running })
	app.openScriptFleet(script)
	if app.fleet == nil || app.fleet.results[0].Output != "6.1.0" {
		t.Fatal("original evidence unavailable")
	}
	app.closeFleet()
	host, err := app.store.GetHost(script.chosen[0].host.ID)
	if err != nil {
		t.Fatal(err)
	}
	replacement, err := app.vault.EncryptSecret([]byte("changed-fixture"))
	if err != nil {
		t.Fatal(err)
	}
	host.EncSecretDEK, host.EncSecretData = replacement.EncDEK, replacement.EncSecret
	if err := testCredentialWriter(t, app).UpdateHost(host); err != nil {
		t.Fatal(err)
	}
	app.openScriptFleet(script)
	if app.fleet != nil || app.snippets != panel || !script.chosen[0].done {
		t.Fatal("old batch result rebound to new credentials or removed from original panel")
	}
}

func TestFleetLifecycleLockDrainsWithoutPolling(t *testing.T) {
	gate := make(chan struct{})
	defer close(gate)
	var started atomic.Int32
	app, d := fleetLifecycleTask(t, 5, func(int, string) string {
		started.Add(1)
		<-gate
		return "late"
	})
	authorizeLifecycleChecks(t, app, d)
	waitCond(t, 4*time.Second, func() bool { return started.Load() == 4 }, "active diagnostics")
	app.runUI(func() { app.LockVault("fixture") })
	if app.unlocked || app.fleet != nil || d.running != nil || d.targets != nil || d.results != nil || started.Load() != 4 {
		t.Fatal("lock retained work or dispatched another item")
	}
	app.unlockPass = "test-master-password"
	app.submitUnlock()
	if !app.unlocked || app.fleet != nil || len(d.results) != 0 {
		t.Fatal("unlock restored a closed task")
	}
}
