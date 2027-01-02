package desktopui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
)

func failureModel(t *testing.T) (*httptest.Server, <-chan string) {
	t.Helper()
	messages := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload aiTestPayload
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || len(payload.Messages) != 2 {
			t.Error("invalid payload")
			return
		}
		messages <- payload.Messages[1].Content
		replyAI(w, "Check the route.")
	}))
	t.Cleanup(srv.Close)
	return srv, messages
}

func TestAIConnectionFailureBoundToAttempt(t *testing.T) {
	if err := terminal.Load(); err != nil {
		t.Fatal(err)
	}
	app := newUnlockedTestApp(t)
	srv, messages := failureModel(t)
	enableTestAI(t, app, srv.URL)
	var dials atomic.Int32
	app.dialConnFn = func(ctx context.Context, addr string) (net.Conn, error) {
		dials.Add(1)
		return nil, fmt.Errorf("raw error for %s: %w", addr, context.DeadlineExceeded)
	}
	app.openAddHostModal()
	app.hostModal.name, app.hostModal.address = "server-a", "private.example"
	app.hostModal.username, app.hostModal.port = "personal", "22"
	app.hostModal.authType, app.hostModal.password = store.AuthPassword, "fixture"
	app.saveHostForm()
	app.runUI(func() { app.connectHost(app.hosts[0].ID) })
	p := app.activeSessionTab()
	waitForDrawer(t, app, "failed dial", func() bool { return p.status == "error" })
	view := ui.NewTester(app.View, 960, 640)
	clickNavigation(t, view, "分析连接失败")
	review := app.aiFailure
	if review == nil || review.evidence != "failure=timeout" || len(messages) != 0 {
		t.Fatal("missing restricted preview", view.Texts())
	}
	saveWorkspaceFrame(t, view, "ai-failed-connection.png")
	clickNavigation(t, view, "发送")
	waitCond(t, 4*time.Second, func() bool { view.Frame(); return review.request == nil }, "answer")
	if len(messages) != 1 || <-messages != "failure=timeout" || review.reply != "Check the route." || dials.Load() != 1 {
		t.Fatal("analysis changed the connection or leaked raw state", review.err)
	}
	app.runUI(func() { app.reconnectTab(p) })
	waitForDrawer(t, app, "retry completed", func() bool { return p.status == "error" })
	if app.aiFailure != nil || review.reply != "" || review.evidence != "" || dials.Load() != 2 {
		t.Fatal("retry did not invalidate old analysis")
	}
	app.runUI(func() {
		app.tofuOpen = true
		app.explainConnectionFailure(p, nil)
		if app.aiFailure != nil {
			t.Fatal("analysis stole the trust prompt")
		}
		app.tofuOpen = false
	})
}

func TestAIRouteFailureFieldsAndAccess(t *testing.T) {
	app := newUnlockedTestApp(t)
	srv, messages := failureModel(t)
	settings := enableTestAI(t, app, srv.URL)
	writer, err := app.store.NewCredentialWriter(app.vault)
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for i := range 2 {
		host := store.Host{Name: fmt.Sprintf("hidden-%d", i), Address: fmt.Sprintf("jump%d.test", i), Port: 22, Username: "private", AuthType: store.AuthInteractive}
		id, err := writer.CreateHost(&host)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	form := &hostFormState{name: "db", address: "db.private", port: "22", username: "user", jumpIDs: ids, authType: store.AuthInteractive}
	h, err := app.buildDiagCandidateHost(form)
	if err != nil {
		t.Fatal(err)
	}
	result := sshproxy.RouteDiagResult{Err: errors.New("private raw exception"), Summary: "private summary", TCPForwardingDenied: true, DeniedHopName: "hidden-1", Hops: []sshproxy.HopDiagStep{
		{HopIndex: 0, HostID: ids[0], Endpoint: "jump0.test:22", DNSStatus: "ok", TCPStatus: "ok", HandshakeStatus: "ok", TOFUStatus: "trusted", ForwardStatus: "ok"},
		{HopIndex: 1, HostID: ids[1], Endpoint: "jump1.test:22", DNSStatus: "skipped", TCPStatus: "ok", HandshakeStatus: "ok", TOFUStatus: "private fingerprint", ForwardStatus: "denied", Error: "private proxy arguments"},
	}}
	st := &routeDiagState{open: true, form: form, target: *h, result: result}
	app.routeDiag = st
	view := ui.NewTester(app.View, 960, 640)
	clickNavigation(t, view, "AI 分析")
	d := app.aiFailure
	if d == nil || !strings.Contains(d.evidence, "hop=2") || !strings.Contains(d.evidence, "forwarding=denied") || !strings.Contains(d.evidence, "host_key=unknown") || strings.ContainsAny(d.evidence, ".:") || strings.Contains(d.evidence, "private") || strings.Contains(d.evidence, "hidden") || len(messages) != 0 {
		t.Fatal("unexpected source", view.Texts())
	}
	clickNavigation(t, view, "发送")
	waitCond(t, 4*time.Second, func() bool { view.Frame(); return d.request == nil }, "route answer")
	if len(messages) != 1 || <-messages != d.evidence || d.reply == "" || app.routeDiag != st {
		t.Fatal("analysis changed route or sent unreviewed content", d.err)
	}
	app.cancelRouteDiagnostics()
	if app.aiFailure != nil || d.reply != "" || d.evidence != "" {
		t.Fatal("cancel retained the analysis")
	}

	// A saved destination permits remote use, but one of its jump hosts does not.
	h.ID, err = writer.CreateHost(h)
	if err != nil {
		t.Fatal(err)
	}
	form.editingID = h.ID
	st.target = *h
	app.routeDiag = st
	settings.BaseURL = "https://model.example/v1"
	settings.Hosts[ids[0]] = ai.LocalOnly
	if err := app.store.SaveAISettings(t.Context(), app.vault, settings, nil, false); err != nil {
		t.Fatal(err)
	}
	app.explainConnectionFailure(nil, st)
	if app.aiFailure != nil || len(messages) != 0 {
		t.Fatal("jump restriction ignored")
	}
	delete(settings.Hosts, ids[0])
	settings.Revision++
	if err := app.store.SaveAISettings(t.Context(), app.vault, settings, nil, false); err != nil {
		t.Fatal(err)
	}
	app.explainConnectionFailure(nil, st)
	if app.aiFailure == nil {
		t.Fatal("eligible destination blocked")
	}
	form.address = "changed.example"
	if app.currentAIFailure(app.aiFailure) || app.aiFailure != nil {
		t.Fatal("changed target retained authorization")
	}
}
