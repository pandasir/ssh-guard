package desktopui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ssh-guard/internal/ai"

	"github.com/egoist/mygo/ui"
)

// Use the real host inventory and policy checks, but drive the observations
// directly: opening an interpretation must never sample the remote host.
func observationModelFixture(t *testing.T, hosts int, baseURL string) (*App, *observationView, ai.ObservationReport) {
	t.Helper()
	a, targets, _ := fleetRunFixture(t, hosts, func(int, string) string { t.Error("model review started SSH work"); return "" })
	settings := enableTestAI(t, a, baseURL)
	sources, err := a.observationSources(targets, settings.Revision)
	if err != nil {
		t.Fatal(err)
	}
	form := defaultObservationForm("CPU")
	start := time.Now().Add(-time.Minute)
	d := a.newObservation(sources, settings, form)
	d.task = a.newObservationTask(sources, observationPlan{form: form, interval: time.Minute, duration: 10 * time.Minute}, "fixture", start)
	a.observations = append(a.observations, d)
	t.Cleanup(func() { a.closeObservation(d) })
	d.task.report.Checks = []string{"resources"}
	for i, target := range targets {
		d.task.report.Samples = append(d.task.report.Samples, ai.ObservationSample{ID: fmt.Sprintf("E%d", i+1), Host: target.alias, Start: start, End: start.Add(time.Minute), At: start, Check: "resources", Status: "success", Source: "private-log-source", Definition: "private-scope", Facts: map[string]int64{"cpu_percent": int64(30 + i), "memory_percent": 52, "private-key": 123}})
	}
	return a, d, d.task.snapshot(time.Now()).report
}

func observationModelServer(t *testing.T) (*httptest.Server, chan string) {
	t.Helper()
	prompts := make(chan string, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload aiTestPayload
		if json.NewDecoder(r.Body).Decode(&payload) != nil || len(payload.Messages) != 2 || !payload.Stream {
			t.Error("malformed observation request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		prompts <- payload.Messages[1].Content
		replyAI(w, "Review CPU usage on worker-0.example")
	}))
	t.Cleanup(server.Close)
	return server, prompts
}

func waitForInterpretation(t *testing.T, a *App, d *observationView, r ai.ObservationReport) {
	t.Helper()
	waitCond(t, 4*time.Second, func() bool { a.pollObservationModel(d, r); return d.model.request == nil }, "interpretation")
	if d.model.err != "" || d.model.answer == "" || strings.Contains(d.model.answer, "worker-0") {
		t.Fatalf("unavailable or unredacted answer: %q %q %q", d.model.answer, d.model.err, d.err)
	}
}

func addObservationIncident(r *ai.ObservationReport, id, metric string) {
	s := r.Samples[0]
	s.ID = id
	s.Facts = map[string]int64{"cpu_percent": 98, "memory_percent": 95, "private": 42}
	r.Samples = append(r.Samples, s)
	r.Events = append(r.Events, ai.ObservationEvent{Host: s.Host, Metric: metric, FirstID: id, LastID: id, Active: true, Started: s.Start, Ended: s.End})
}

func TestObservationModelSelectedMetricsAndQuota(t *testing.T) {
	server, prompts := observationModelServer(t)
	a, d, r := observationModelFixture(t, 1, server.URL)
	addObservationIncident(&r, "E2", "cpu_percent")
	a.pollObservationModel(d, r)
	a.reviewObservationModel(d, r)
	if !d.model.open || d.model.auto || d.model.granted || len(prompts) != 0 || d.model.preview == "" {
		t.Fatal("premature send or missing review", d.err)
	}
	view := ui.NewTester(func(c *ui.Context) { a.renderObservationModel(c, d, r) }, 680, 490)
	view.Frame()
	clickNavigation(t, view, "后续异常自动解读")
	view.Frame()
	clickNavigation(t, view, "CPU %")
	d.model.limit = 1
	draftFields := d.model.fields
	first := d.model.preview
	if strings.Contains(first, "private") || strings.Contains(first, "worker-0") {
		t.Fatal("private data in review", first)
	}
	clickNavigation(t, view, "发送")
	delete(draftFields, "cpu_percent")
	draftFields["memory_percent"] = true
	waitForInterpretation(t, a, d, r)
	if len(prompts) != 1 || <-prompts != first || !d.model.granted {
		t.Fatal("manual send or grant mismatch")
	}
	a.hideObservation()
	addObservationIncident(&r, "E3", "memory_percent")
	a.pollObservationModel(d, r)
	if d.model.request != nil || len(prompts) != 0 {
		t.Fatal("sent an unselected or pre-approval event")
	}
	addObservationIncident(&r, "E4", "cpu_percent")
	// A streak starting before approval can only use its new observation.
	r.Events[len(r.Events)-1].FirstID = "E1"
	a.pollObservationModel(d, r)
	waitForInterpretation(t, a, d, r)
	if d.model.used != 1 || d.model.granted || len(prompts) != 1 {
		t.Fatal("incorrect quota", d.model.used, len(prompts))
	}
	if got := <-prompts; got != `{"evidence":"E4","values":{"cpu_percent":98}}` {
		t.Fatal("automatic data outside the reviewed scope", got)
	}
	addObservationIncident(&r, "E5", "cpu_percent")
	a.pollObservationModel(d, r)
	if d.model.request != nil || len(d.model.sent) != 2 {
		t.Fatal("exhausted quota reused")
	}
}

func TestObservationModelRevocationAndStop(t *testing.T) {
	var started, stopped atomic.Int32
	model := pendingModel(&started, &stopped)
	t.Cleanup(model.Close)
	a, d, r := observationModelFixture(t, 1, model.URL)
	a.reviewObservationModel(d, r)
	d.model.auto = true
	d.model.fields["cpu_percent"] = true
	a.sendObservationModel(d, r)
	waitCond(t, 3*time.Second, func() bool { return started.Load() == 1 }, "manual request")
	d.task.stop()
	a.pollObservationModel(d, d.task.snapshot(time.Now()).report)
	waitCond(t, 3*time.Second, func() bool { return stopped.Load() == 1 }, "stop cancelled model")
	if d.model.request != nil || d.model.granted || d.model.answer != "" {
		t.Fatal("stop retained response or send lease")
	}
	r = d.task.snapshot(time.Now()).report
	a.reviewObservationModel(d, r)
	if !d.model.open || d.model.live {
		t.Fatal("stopped task unavailable for manual review")
	}
	a.sendObservationModel(d, r)
	waitCond(t, 3*time.Second, func() bool { return started.Load() == 2 }, "post-stop review")
	d.model.close()
	waitCond(t, 3*time.Second, func() bool { return stopped.Load() == 2 }, "close cancelled review")
}

func TestObservationModelRevokeLastAutomaticRequest(t *testing.T) {
	var starts, stops atomic.Int32
	model := pendingModel(&starts, &stops)
	t.Cleanup(model.Close)
	a, d, r := observationModelFixture(t, 1, model.URL)
	a.reviewObservationModel(d, r)
	m := &d.model
	m.fields["cpu_percent"] = true
	m.limit, m.granted = 1, true
	addObservationIncident(&r, "E2", "cpu_percent")
	a.pollObservationModel(d, r)
	waitCond(t, 3*time.Second, func() bool { return starts.Load() == 1 }, "automatic request")
	m.revoke()
	waitCond(t, 3*time.Second, func() bool { return stops.Load() == 1 }, "last automatic request cancelled")
	if m.request != nil || m.granted || m.used != 1 || d.task.ctx.Err() != nil {
		t.Fatal("revocation affected sampling or failed")
	}
	m.used = 0
	m.granted = true
	m.expires = time.Now().Add(-time.Second)
	addObservationIncident(&r, "E3", "cpu_percent")
	a.pollObservationModel(d, r)
	if m.request != nil || m.granted || starts.Load() != 1 {
		t.Fatal("expired permission reused")
	}
}

func TestObservationModelAllSourcesAndExplicitReview(t *testing.T) {
	model, prompts := observationModelServer(t)
	a, d, r := observationModelFixture(t, 2, model.URL)
	d.selected = "E1"
	a.reviewObservationModel(d, r)
	if !strings.Contains(d.model.preview, "E1") || strings.Contains(d.model.preview, "E2") {
		t.Fatal("selected evidence mismatch", d.model.preview)
	}
	d.model.auto = true
	d.model.fields["cpu_percent"] = true
	a.sendObservationModel(d, r)
	if d.model.request != nil || d.model.granted {
		t.Fatal("multiple sources enabled auto-send")
	}
	d.model.auto = false
	d.reference = "H2"
	a.reviewObservationModel(d, r)
	preview := d.model.preview
	if !strings.Contains(preview, "E2") {
		t.Fatal("missing aligned reference", preview)
	}
	a.sendObservationModel(d, r)
	waitForInterpretation(t, a, d, r)
	if len(prompts) != 1 || <-prompts != preview {
		t.Fatal("send differs from preview")
	}
	d.model.close()
	a.reviewObservationModel(d, r)
	settings := d.settings
	settings.Model = "another-model"
	if err := a.store.SaveAISettings(t.Context(), a.vault, settings, nil, false); err != nil {
		t.Fatal(err)
	}
	a.sendObservationModel(d, r)
	if d.model.request != nil || len(prompts) > 0 || d.task.ctx.Err() != nil {
		t.Fatal("stale model review submitted or interrupted the observer")
	}
}

func TestObservationModelLocalOnlyReference(t *testing.T) {
	a, targets, _ := fleetRunFixture(t, 2, func(int, string) string { t.Error("unapproved host access"); return "" })
	settings := enableTestAI(t, a, "https://model.example/v1")
	settings.Hosts[targets[1].host.ID] = ai.LocalOnly
	if err := a.store.SaveAISettings(t.Context(), a.vault, settings, nil, false); err != nil {
		t.Fatal(err)
	}
	settings, err := a.store.AISettings(context.Background(), a.vault)
	if err != nil {
		t.Fatal(err)
	}
	sources, err := a.observationSources(targets, settings.Revision)
	if err != nil {
		t.Fatal(err)
	}
	d := a.newObservation(sources, settings, observationForm{})
	d.task = a.newObservationTask(sources, observationPlan{duration: time.Minute}, "fixture", time.Now())
	defer a.closeObservation(d)
	d.selected = "E1"
	report := ai.ObservationReport{Hosts: []string{"H1", "H2"}, Checks: []string{"resources"}, Samples: []ai.ObservationSample{{ID: "E1", Host: "H1", Start: time.Now(), End: time.Now().Add(time.Minute), Check: "resources", Status: "success", Facts: map[string]int64{"cpu_percent": 95}}}}
	a.reviewObservationModel(d, report)
	if d.model.open || d.err == "" || d.task.ctx.Err() != nil || report.Comparisons()[0].Valid != 1 {
		t.Fatal("selection bypassed policy or blocked local comparison")
	}
}
