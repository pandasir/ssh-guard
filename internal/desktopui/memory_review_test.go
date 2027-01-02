package desktopui

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

func savedMemoryFixture(t *testing.T, a *App, p *SessionTab) *memoryFile {
	t.Helper()
	f, err := a.readMemory(p.host)
	if err != nil || !f.writable {
		t.Fatalf("not a trusted host: %v", err)
	}
	task := ai.MemoryCandidate("", []ai.MemoryCheck{{Name: "filesystem", Status: "success", Facts: map[string]int64{"disk_percent": 97}}}, nil)
	task.Source, task.Project, task.Note = "diagnose", "shop", "verify space after release"
	fact := ai.MemoryFact{MemoryMeta: ai.MemoryMeta{Project: "shop"}, Kind: "directory", Value: "/srv/shop-api"}
	if err := a.saveMemory(f, &memoryDraft{task: &task}, ai.HostMemory{Tasks: []ai.MemoryTask{task}, Facts: []ai.MemoryFact{fact}}, true); err != nil {
		t.Fatal(err)
	}
	next := f.clone()
	book := ai.NewRunbook(next.Tasks[0])
	book.DirectoryID = next.Facts[0].ID
	next.Runbooks = []ai.Runbook{book}
	if err := a.saveMemory(f, nil, next, true); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestMemoryReviewPayloadAndConsent(t *testing.T) {
	a, p, calls := agentDiskFixture(t)
	requests := make(chan aiTestPayload, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload aiTestPayload
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
			return
		}
		requests <- payload
		replyAI(w, "Review disk usage")
	}))
	defer server.Close()
	enableTestAI(t, a, server.URL)
	f := savedMemoryFixture(t, a, p)
	a.openAIChat(true)
	d := a.aiChat
	d.question = "上次那个问题又出现了"
	a.previewChat(d)
	if d.memory == nil || len(d.memory.items) != 2 || !strings.Contains(d.preview, "/srv/shop-api") || !strings.Contains(d.preview, "verify space") || len(requests) != 0 || calls.Load() != 0 {
		t.Fatalf("query was not local or matching: %s %s", d.preview, d.err)
	}
	view := ui.NewTester(a.View, 1280, 920)
	view.Frame()
	dir := d.memory.items[1]
	clickNavigation(t, view, dir.label)
	approved := d.preview
	if strings.Contains(approved, "/srv/shop-api") || !strings.Contains(approved, "verify space") || strings.Contains(approved, f.data.Tasks[0].ID) {
		t.Fatal("unselected data in preview", approved)
	}
	d.preview += " unseen change"
	a.sendChat(d)
	if d.request != nil {
		t.Fatal("changed preview accepted")
	}
	d.preview = approved
	clickNavigation(t, view, "发送")
	waitCond(t, 4*time.Second, func() bool { view.Frame(); return d.request == nil }, "memory model response")
	if len(requests) != 1 {
		t.Fatal("missing request", d.err)
	}
	sent := <-requests
	if len(sent.Messages) != 2 || sent.Messages[1].Content != approved || sent.Model != "test-model" {
		t.Fatal("wire message differs from preview", sent)
	}
	if len(p.conversation.turns) != 1 || p.conversation.turns[0].memory == nil || strings.Contains(p.conversation.turns[0].question, "verify space") {
		t.Fatal("memory copied into ordinary turn")
	}
	d.question = "上次那个问题又出现了"
	a.previewChat(d)
	if d.request != nil || len(requests) != 0 || !strings.Contains(d.preview, "/srv/shop-api") {
		t.Fatal("a new task must request confirmation again")
	}
	d.clearDraft()
	d.excerptPath = "/private/nginx.conf"
	d.attachments.items = []aiAttachment{{label: "config", text: "approved block"}}
	d.question = "shop disk"
	a.previewChat(d)
	if d.memory != nil || strings.Contains(d.preview, "/srv/shop-api") || !strings.Contains(d.preview, "approved block") {
		t.Fatal("expanded SFTP selection", d.preview)
	}
	d.clearDraft()
	d.question = "shop " + strings.Repeat("x", ai.MaxTextBytes-12)
	a.previewChat(d)
	if d.preview != "" || d.err == "" || d.memory == nil {
		t.Fatal("combined limit not enforced")
	}
	for i := range d.memory.items {
		d.memory.items[i].selected = false
	}
	a.refreshMemoryPreview(d)
	if d.preview != d.question || d.err != "" {
		t.Fatal("cannot remove over-budget references")
	}
	d.clearDraft()
	d.question = "上次那个问题又出现了"
	a.previewChat(d)
	if err := a.store.ClearHostMemory(t.Context(), a.vault, f.row); err != nil {
		t.Fatal(err)
	}
	a.sendChat(d)
	if d.request != nil || d.memory != nil || d.preview != "" || len(p.conversation.turns) != 0 || len(requests) != 0 {
		t.Fatal("deleted reference dispatched or retained")
	}
}

func TestMemoryRunbookModesVersionAndParameters(t *testing.T) {
	a, p, calls := agentDiskFixture(t)
	model := agentTestModel(t, "Current filesystem [E1]")
	defer model.Close()
	enableTestAI(t, a, model.URL)
	f := savedMemoryFixture(t, a, p)
	a.openAIChat(true)
	d := a.aiChat
	id := f.data.Runbooks[0].ID
	if err := a.useMemory(f, p, id, "ask"); err != nil || d.diagnose || d.review != nil || !strings.Contains(d.preview, "Disk") || calls.Load() != 0 {
		t.Fatal("Ask created a plan", err, d.preview)
	}
	if err := a.useMemory(f, p, id, "diagnose"); err != nil || d.review == nil || d.review.auto || d.review.plan.scope.Path != "/srv/shop-api" || calls.Load() != 0 {
		t.Fatal("missing scope review", err)
	}
	next := f.clone()
	next.Facts = nil
	// Simulate a second window. No notification is sent to the first App.
	raw, _ := json.Marshal(next)
	if _, err := a.store.WriteHostMemory(t.Context(), a.vault, f.row, true, raw); err != nil {
		t.Fatal(err)
	}
	a.approveAgent(d)
	if p.agent != nil || calls.Load() != 0 || d.review != nil {
		t.Fatal("stale path reached the live host")
	}
	f, err := a.readMemory(p.host)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.useMemory(f, p, id, "diagnose"); err != nil {
		t.Fatal(err)
	}
	if d.review == nil || d.review.plan.scope.Path != "" || a.runbookIssue(d.review.plan) == "" || strings.Contains(d.preview, "/srv/shop-api") {
		t.Fatal("deleted path did not pause plan")
	}
	a.approveAgent(d)
	if p.agent != nil || calls.Load() != 0 {
		t.Fatal("missing parameter accepted")
	}
	d.review.plan.scope.Path = "/"
	d.review.refreshChecks()
	a.approveAgent(d)
	task := p.agent
	if task == nil {
		t.Fatal(d.err)
	}
	s := waitAgentState(t, task, agentReviewSend)
	if s.checks != 1 || calls.Load() != 1 || s.rounds != 0 || len(s.input.Tools) != 0 || len(s.input.Results) != 1 || s.plan.repair {
		t.Fatal("runbook reused permissions or model tools", s)
	}
	if !task.accept(s.seq, s.input.Prompt) {
		t.Fatal("send rejected")
	}
	s = waitAgentState(t, task, agentFinished)
	if !s.verified || s.mayReviewChange(false) || s.rounds != 1 {
		t.Fatal("incorrect diagnose outcome", s)
	}
	a.openRemediation(p)
	if p.repair != nil {
		t.Fatal("Diagnose reused as repair approval")
	}
}

func TestMemoryScopeIsolationAndCancellation(t *testing.T) {
	a, p, calls := agentDiskFixture(t)
	var starts, stops atomic.Int32
	server := pendingModel(&starts, &stops)
	defer server.Close()
	cfg := enableTestAI(t, a, server.URL)
	f := savedMemoryFixture(t, a, p)
	a.openAIChat(true)
	d := a.aiChat
	d.question = "shop"
	p.ephemeral = true
	if a.matchMemory(d) != nil {
		t.Fatal("temporary pane matched")
	}
	p.ephemeral = false
	a.previewChat(d)
	first := d.memory.source
	a.runUI(func() { a.splitTerminalPane(p, p.host.ID, false) })
	waitForDrawer(t, a, "second pane", func() bool { return a.activeSessionTab() != p && a.activeSessionTab().status == "connected" })
	second := a.activeSessionTab()
	a.runUI(func() {
		if a.aiChat == nil {
			a.openAIChat(true)
		}
		if a.memoryCurrent(second, first) {
			t.Fatal("first pane approval transferred")
		}
		if err := a.useMemory(f, second, f.data.Runbooks[0].ID, "ask"); err != nil {
			t.Fatal(err)
		}
		a.sendChat(a.aiChat)
	})
	waitCond(t, time.Second*4, func() bool { return starts.Load() == 1 }, "Ask started")
	old := a.aiChat
	a.runUI(func() { a.LockVault("") })
	if a.hostMemory != nil || a.aiChat != nil || old.memory != nil || old.request != nil || old.preview != "" || second.conversation != nil || stops.Load() != 1 {
		t.Fatal("lock retained reference or request")
	}
	a.runUI(func() { a.unlockPass = "test-master-password"; a.submitUnlock() })
	if !a.unlocked || a.store.CheckHostMemory(t.Context(), a.vault, f.row) == nil || a.verifyFleetSources(t.Context(), first) == nil || calls.Load() != 0 {
		t.Fatal("old generation accepted", a.unlockErr)
	}
	next := f.clone()
	next.Tasks[0].Note = "discard late callback"
	if err := a.saveMemory(f, nil, next, true); err == nil {
		t.Fatal("old write after unlock")
	}
	fresh, err := a.readMemory(p.host)
	if err != nil || fresh.data.Tasks[0].Note == "discard late callback" {
		t.Fatal("late update persisted", err)
	}
	cfg.Policy = ai.Disabled
	if err := a.store.SaveAISettings(t.Context(), a.vault, cfg, nil, false); err != nil {
		t.Fatal(err)
	}
	if err := a.saveMemory(fresh, nil, next, true); !errors.Is(err, store.ErrHostMemoryChanged) {
		t.Fatal("concurrent source disable did not reject update", err)
	}
	page, err := a.store.ListAuditPage(t.Context(), store.AuditFilter{Keyword: "/srv/shop-api"}, nil)
	if err != nil || len(page.Entries) != 0 {
		t.Fatal("memory content logged", err)
	}
}

func TestMemoryOriginAndAgentInvalidation(t *testing.T) {
	a, p, calls := agentDiskFixture(t)
	var starts, stops atomic.Int32
	server := pendingModel(&starts, &stops)
	defer server.Close()
	cfg := enableTestAI(t, a, server.URL)
	f := savedMemoryFixture(t, a, p)
	meta := f.data.Tasks[0].MemoryMeta
	meta.Policy = ai.LocalOnly
	permits := func(cfg store.AISettings, groups []store.HostLabel) bool {
		return a.memoryPolicy(t.Context(), meta, p.host.ID, cfg, groups, map[int64]store.Host{}, map[string]string{})
	}
	if !permits(cfg, nil) {
		t.Fatal("trusted local model rejected")
	}
	cfg.BaseURL = "https://example.org/v1"
	if permits(cfg, nil) {
		t.Fatal("original local-only limit lost")
	}
	meta.Policy = ai.Allow
	meta.Groups = []int64{99}
	cfg.Groups[99] = ai.LocalOnly
	if permits(cfg, []store.HostLabel{{ID: 99, Name: "private"}}) || permits(cfg, nil) {
		t.Fatal("missing or restricted original group accepted")
	}
	meta.Groups = []int64{0}
	meta.Origin = strings.Repeat("0", 64)
	if permits(cfg, nil) {
		t.Fatal("changed original identity accepted")
	}
	a.openAgent()
	d := a.aiChat
	d.question = "shop disk"
	a.newAgentReview(d)
	d.review.auto = true
	a.approveAgent(d)
	task := p.agent
	if task == nil {
		t.Fatal(d.err)
	}
	waitCond(t, 4*time.Second, func() bool { return starts.Load() == 1 }, "model started")
	// A revision from another client must cancel the generation before
	// another tool is dispatched or a late response reaches the UI.
	next := f.clone()
	next.Runbooks[0].Verification = "confirm free space"
	data, _ := json.Marshal(next)
	if _, err := a.store.WriteHostMemory(t.Context(), a.vault, f.row, true, data); err != nil {
		t.Fatal(err)
	}
	waitCond(t, 4*time.Second, func() bool { return chanReady(task.done) && stops.Load() == 1 }, "cancelled stale generation")
	if s := task.snapshot(); s.phase != agentInvalid || s.answer != "" || len(s.sent) != 0 || calls.Load() != 0 {
		t.Fatal("retained stale task")
	}
	if !slices.Contains(ai.MatchMemory(f.data, "shop"), meta.ID) {
		t.Fatal("local summary lost")
	}
}

func TestMemoryRemovedRunbookAndStoppedFollowUp(t *testing.T) {
	a, p, calls := agentDiskFixture(t)
	enableTestAI(t, a, "http://127.0.0.1:11434/v1")
	f := savedMemoryFixture(t, a, p)
	a.openAIChat(true)
	d := a.aiChat
	open := func() {
		t.Helper()
		if err := a.useMemory(f, p, f.data.Runbooks[0].ID, "diagnose"); err != nil {
			t.Fatal(err)
		}
	}
	open()
	view := ui.NewTester(a.View, 1280, 1200)
	view.Frame()
	clickNavigation(t, view, d.memory.items[1].label)
	if d.review.plan.scope.Path != "" || strings.Contains(d.preview, "/srv/shop-api") || d.review.plan.runbookReady() == nil {
		t.Fatal("removed directory still available")
	}
	clickNavigation(t, view, d.memory.items[0].label)
	a.approveAgent(d)
	if d.review != nil || d.memory != nil || p.agent != nil || calls.Load() != 0 {
		t.Fatal("unselected runbook still executable")
	}
	open()
	a.approveAgent(d)
	if p.agent == nil {
		t.Fatal(d.err)
	}
	task := p.agent
	waitAgentState(t, task, agentReviewSend)
	task.stop(false)
	s := task.snapshot()
	if candidate := a.memoryCandidate(p, false); candidate == nil || len(candidate.facts) != 0 {
		t.Fatal("imported directory offered under a new policy")
	}
	a.followAgent(d, s, true)
	if d.priorMemory == nil || d.previousScope.Path != "/srv/shop-api" {
		t.Fatal("missing source for follow-up")
	}
	if err := a.store.ClearHostMemory(t.Context(), a.vault, f.row); err != nil {
		t.Fatal(err)
	}
	a.newAgentReview(d)
	if d.review != nil || d.previousScope.Path != "" || d.priorMemory != nil || calls.Load() != 1 {
		t.Fatal("expired task scope reused")
	}
}

func TestMemoryRevocationWhileAsking(t *testing.T) {
	a, p, calls := agentDiskFixture(t)
	var starts, stops atomic.Int32
	model := pendingModel(&starts, &stops)
	defer model.Close()
	enableTestAI(t, a, model.URL)
	f := savedMemoryFixture(t, a, p)
	a.openAIChat(true)
	d := a.aiChat
	d.question = "shop"
	a.previewChat(d)
	a.sendChat(d)
	waitCond(t, 4*time.Second, func() bool { return starts.Load() == 1 }, "memory request")
	if _, err := a.store.WriteHostMemory(t.Context(), a.vault, f.row, false, nil); err != nil {
		t.Fatal(err)
	}
	waitCond(t, 4*time.Second, func() bool { _, done, _ := d.request.snapshot(); return done && stops.Load() == 1 }, "revocation while minimized")
	a.pollChat(d)
	if d.request != nil || d.memory != nil || d.partial != "" || len(p.conversation.turns) != 0 || calls.Load() != 0 {
		t.Fatal("stale reply retained")
	}
}

func TestMemoryOneSendAndDistinctHostRecords(t *testing.T) {
	a, p, calls := agentDiskFixture(t)
	model := agentTestModel(t, "filesystem", "Current usage [E1]")
	defer model.Close()
	enableTestAI(t, a, model.URL)
	f := savedMemoryFixture(t, a, p)
	a.openAgent()
	d := a.aiChat
	d.question = "shop"
	a.newAgentReview(d)
	d.review.plan.scope.Path = "/"
	d.review.refreshChecks()
	d.review.auto = true
	a.approveAgent(d)
	if p.agent == nil {
		t.Fatal(d.err)
	}
	s := waitAgentState(t, p.agent, agentFinished)
	if len(s.sent) != 2 || !strings.Contains(s.sent[0], "/srv/shop-api") || strings.Contains(s.sent[1], "/srv/shop-api") || strings.Contains(s.sent[1], "verify space") || calls.Load() != 1 {
		t.Fatal("automatic round repeated historical text", s.sent)
	}
	old := p.agent.sources
	a.runUI(func() { a.reconnectTab(p) })
	waitForDrawer(t, a, "reconnect after reviewed task", func() bool { return p.status == "connected" })
	if p.agent != nil || a.memoryCurrent(p, old) {
		t.Fatal("original authorization survived reconnect")
	}
	a.openAIChat(true)
	d = a.aiChat
	d.question = "shop"
	a.previewChat(d)
	if d.memory == nil || !strings.Contains(d.preview, "/srv/shop-api") {
		t.Fatal("same saved host lost confirmed records")
	}
	current := d.memory.source
	other := p.host
	other.Name = "second record"
	id, err := testCredentialWriter(t, a).CreateHost(&other)
	if err != nil {
		t.Fatal(err)
	}
	pin, err := a.store.GetKnownHost(p.host.ID)
	if err != nil {
		t.Fatal(err)
	}
	pin.HostID = id
	if err := a.store.UpsertKnownHost(pin); err != nil {
		t.Fatal(err)
	}
	if !a.memoryCurrent(p, current) {
		t.Fatal("unrelated host change revoked valid references")
	}
	a.runUI(func() { a.connectHost(id) })
	waitForDrawer(t, a, "separate saved connection", func() bool { return a.activeSessionTab() != p && a.activeSessionTab().status == "connected" })
	second := a.activeSessionTab()
	a.openAIChat(true)
	d = a.aiChat
	d.question = "shop"
	a.previewChat(d)
	if d.memory != nil || d.preview != "shop" || a.useMemory(f, second, f.data.Tasks[0].ID, "ask") == nil || calls.Load() != 1 {
		t.Fatal("memory crossed saved host IDs")
	}
}
