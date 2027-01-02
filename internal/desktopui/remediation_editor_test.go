package desktopui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

func repairFileFixture(t *testing.T, content, modelURL string, exec func(string) string) (*App, *SessionTab, *ui.Tester, string) {
	t.Helper()
	root := agentTestDirectory(t)
	file, backup := filepath.Join(root, "nginx.conf"), filepath.Join(root, "private")
	if err := os.Mkdir(backup, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	server := newTestSSHServer(t, "fixture")
	server.execOutput = exec
	server.sftpHandler = func(ch ssh.Channel) {
		files, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(root))
		if err != nil {
			t.Error(err)
			return
		}
		_ = files.Serve()
	}
	app, pane := connectedFixture(t, server)
	enableTestAI(t, app, modelURL)
	view := ui.NewTester(app.View, 1280, 820)
	app.runUI(func() {
		panel := &remoteFilePanel{live: pane.conn.liveSession()}
		pane.remoteFiles = panel
		app.openRemoteTextEditorPath(pane, panel, file)
	})
	waitForDrawer(t, app, "loaded", func() bool { return pane.remoteFiles.editor != nil && pane.remoteFiles.editor.revision != nil })
	view.Frame()
	return app, pane, view, backup
}

func waitRepair(t *testing.T, app *App, p *SessionTab, phase repairPhase) *remediationSession {
	t.Helper()
	r := p.repair
	if r == nil {
		t.Fatal("task missing")
	}
	waitForDrawer(t, app, "remediation phase", func() bool { return r.job == nil && (r.phase == phase || r.err != "") })
	if r.phase != phase {
		t.Fatal(phase, r.phase, r.err)
	}
	return r
}

func TestRemediationEditorAndManualVerification(t *testing.T) {
	const prefix = "# private local context\nserver {\n"
	const selection = "  proxy_read_timeout 60s;\n  # example\n  client_max_body_size 1m;\n"
	const original = prefix + selection + "}\n"
	const replacement = "  proxy_read_timeout 90s;\n  # example\n  client_max_body_size 10m;\n"
	var calls atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var body aiTestPayload
		calls.Add(1)
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil || len(body.Messages) != 2 || body.Messages[1].Content != "increase limit\n\n"+selection || strings.Contains(body.Messages[0].Content, "nginx.conf") {
			t.Error("unexpected agent disclosure")
		}
		output, _ := json.Marshal(map[string]string{"replacement": replacement})
		replyAI(w, string(output))
	}))
	defer model.Close()
	app, p, view, backup := repairFileFixture(t, original, model.URL, nil)
	e := p.remoteFiles.editor
	e.view.Select(len(prefix), len(prefix)+len(selection))
	view.Frame()
	clickNavigation(t, view, "Agent 修订")
	view.Frame()
	if e.review == nil || !e.review.forRemediation || calls.Load() != 0 {
		t.Fatal(view.Texts())
	}
	clickNavigation(t, view, "要求")
	view.Type("increase limit")
	clickNavigation(t, view, "发送")
	waitCond(t, 4*time.Second, func() bool { view.Frame(); return e.review.diff != nil }, "revision diff")
	clickNavigation(t, view, "采纳第 2 处")
	view.Frame()
	clickNavigation(t, view, "采纳并交给任务")
	view.Frame()
	r := p.repair
	if r == nil || r.editor != e || p.remoteFiles.editor != nil || app.aiChat == nil || !app.aiChat.remediate || e.content.String() != strings.Replace(original, "1m;", "10m;", 1) {
		t.Fatal("missing handoff", view.Texts(), e.message)
	}
	clickNavigation(t, view, "返回编辑器")
	view.Frame()
	if e != p.remoteFiles.editor {
		t.Fatal("editor replaced")
	}
	e.content.Undo()
	if e.content.String() != original {
		t.Fatal("undo history lost")
	}
	e.content.Set(original + "# manual\n")
	view.Frame()
	clickNavigation(t, view, "交给任务")
	view.Frame()
	app.runUI(func() {
		r.form.backupDir = backup
		r.form.service = ""
		r.form.action = ""
		r.form.mainConfig = ""
		app.prepareRemediation(p)
	})
	waitRepair(t, app, p, repairReview)
	view.Frame()
	if r.diff == nil || string(r.plan.original) != original || string(r.plan.content) != e.content.String() || slices.Contains(r.approved, true) || calls.Load() != 1 {
		t.Fatal("missing full diff")
	}
	saveWorkspaceFrame(t, view, "remediation-review.png")
	before, _ := os.ReadFile(e.path)
	if string(before) != original {
		t.Fatal("wrote before approval")
	}
	clickNavigation(t, view, "编辑草稿")
	view.Frame()
	if r.plan != nil || e != p.remoteFiles.editor {
		t.Fatal("old preview live after editing")
	}
	clickNavigation(t, view, "保存并替换")
	waitForDrawer(t, app, "manual publication", func() bool { return r.manual && r.phase == repairResult && !p.remoteFiles.busy })
	view.Frame()
	clickNavigation(t, view, "验证当前状态")
	waitRepair(t, app, p, repairReview)
	if len(r.approved) != 1 || r.plan.Steps[0].Kind != "inspect" {
		t.Fatal("manual state replayable", r.plan.Steps)
	}
	approveRecoveryTwice(app, p)
	waitRepair(t, app, p, repairResult)
	data, err := os.ReadFile(e.path)
	entries, _ := os.ReadDir(backup)
	if err != nil || string(data) != original+"# manual\n" || len(entries) != 0 || calls.Load() != 1 || len(r.results) != 2 || r.results[1].status != "success" {
		t.Fatal(err, r.err, r.results)
	}
}

func TestRemediationApprovalExpiresAndEditsInvalidate(t *testing.T) {
	a, p, view, backup := repairFileFixture(t, "initial\n", "http://127.0.0.1:11434/v1", nil)
	e := p.remoteFiles.editor
	e.content.Set("next\n")
	view.Frame()
	clickNavigation(t, view, "交给任务")
	view.Frame()
	r := p.repair
	a.runUI(func() { r.form.backupDir = backup; a.prepareRemediation(p) })
	waitRepair(t, a, p, repairReview)
	a.runUI(func() {
		r.approved[0] = true
		r.plan.expires = time.Now().Add(-time.Minute)
		a.approveRemediation(p)
		if r.job != nil || r.err == "" {
			t.Fatal("expired plan accepted")
		}
		a.pollRemediation(p)
		a.prepareRemediation(p)
	})
	waitRepair(t, a, p, repairReview)
	a.runUI(func() {
		if slices.Contains(r.approved, true) {
			t.Fatal("inherited approvals")
		}
		r.approved[0] = true
		e.content.Set("third\n")
		a.approveRemediation(p)
		if r.job != nil || r.err == "" {
			t.Fatal("modified draft accepted")
		}
		r.form.service = "new"
		a.approveRemediation(p)
		if r.job != nil {
			t.Fatal("modified service accepted")
		}
	})
	if got, _ := os.ReadFile(e.path); string(got) != "initial\n" {
		t.Fatal("target changed")
	}
}

func TestRemediationIntentAndPartialRelease(t *testing.T) {
	var validates, reloads, restarts atomic.Int32
	var ready atomic.Bool
	var file string
	a, p, view, backup := repairFileFixture(t, "initial\n", "http://127.0.0.1:11434/v1", func(cmd string) string {
		switch {
		case strings.Contains(cmd, "nginx -t -c"):
			validates.Add(1)
			if ready.Load() {
				return "nginx: configuration file " + file + " test is successful\n"
			}
			return "test failed"
		case strings.Contains(cmd, " reload --"):
			reloads.Add(1)
		case strings.Contains(cmd, " restart --"):
			restarts.Add(1)
		case strings.Contains(cmd, "is-active"):
			return "active"
		default:
			t.Error("unsupported command")
		}
		return ""
	})
	e := p.remoteFiles.editor
	file = e.path
	e.content.Set("next\n")
	view.Frame()
	clickNavigation(t, view, "交给任务")
	r := p.repair
	a.runUI(func() { r.form.action = "reload"; r.form.backupDir = backup; a.prepareRemediation(p) })
	waitRepair(t, a, p, repairReview)
	a.runUI(func() {
		r.approved[2] = true
		a.approveRemediation(p)
		if r.job != nil || validates.Load() != 0 || reloads.Load() != 0 {
			t.Fatal("skipped prerequisite")
		}
		r.approved[2] = false
		r.approved[0] = true
		a.approveRemediation(p)
		a.approveRemediation(p)
	})
	waitRepair(t, a, p, repairResult)
	if !r.canResume() || r.saved.OperationID == "" || len(r.results) != 1 || validates.Load() != 0 {
		t.Fatal("partial approval widened", r.err, r.results)
	}
	a.runUI(func() { a.prepareRepairPlan(p, "continue", store.RemediationAudit{}) })
	waitRepair(t, a, p, repairReview)
	if r.plan.Steps[0].Kind != "validate" || slices.Contains(r.approved, true) {
		t.Fatal("save would be repeated")
	}
	approveRecoveryTwice(a, p)
	waitRepair(t, a, p, repairResult)
	if !r.canResume() || validates.Load() != 1 || reloads.Load() != 0 || restarts.Load() != 0 || r.results[1].status != "failed" {
		t.Fatal("service changed despite validation failure", r.err, r.results)
	}
	ready.Store(true)
	a.runUI(func() { a.prepareRepairPlan(p, "continue", store.RemediationAudit{}) })
	waitRepair(t, a, p, repairReview)
	if r.plan.After != r.saved.AfterDigest || r.plan.Steps[0].Kind != "validate" || slices.Contains(r.approved, true) {
		t.Fatal("resumed without checking the target version")
	}
	approveRecoveryTwice(a, p)
	waitRepair(t, a, p, repairResult)
	backups, _ := os.ReadDir(backup)
	if len(backups) != 1 || validates.Load() != 2 || reloads.Load() != 1 || restarts.Load() != 0 || r.canResume() {
		t.Fatal(r.err, r.results)
	}
	a.runUI(func() { a.prepareRollback(p, r.saved) })
	waitRepair(t, a, p, repairReview)
	if got := string(r.plan.content); got != "initial\n" {
		t.Fatal(got)
	}
	if err := os.WriteFile(file, []byte("third-party change\n"), 0600); err != nil {
		t.Fatal(err)
	}
	approveRecoveryTwice(a, p)
	waitRepair(t, a, p, repairResult)
	if got, _ := os.ReadFile(file); string(got) != "third-party change\n" || reloads.Load() != 1 || len(r.results) == 0 || r.results[len(r.results)-1].status == "success" {
		t.Fatal("rollback overwrote outside work")
	}
}

func TestRemediationRejectsUnsupportedServices(t *testing.T) {
	if _, err := sshproxy.RemediationCommand("validate", "nginx --extra", "/etc/nginx/nginx.conf"); err == nil {
		t.Fatal("free parameters")
	}
	if !backupIncluded([]byte("include private/*;\n"), "/etc/private/secret.bak", "/etc/nginx.conf") {
		t.Fatal("relative backup include")
	}
}

func TestRemediationKeepOriginalPort(t *testing.T) {
	site := newRemediationSite(t)
	site.orders(t, 8002)
	app, pane := site.fixture(t)
	view := ui.NewTester(app.View, 960, 640)
	view.Frame()
	clickNavigation(t, view, "Agent")
	view.Frame()
	clickNavigation(t, view, "预期端口 8002")
	view.Frame()
	if !pane.repair.applicationIntent() || view.HasText("预览方案") || !view.HasText("核对应用服务") {
		t.Fatal(view.Texts())
	}
	app.runUI(func() { app.prepareRemediation(pane) })
	if pane.repair.job != nil || pane.repair.plan != nil {
		t.Fatal("port decision started a publication")
	}
	clickNavigation(t, view, "核对应用服务")
	view.Frame()
	if pane.repair != nil || pane.agent != nil || app.aiChat.previousScope.Service != "api-b" || site.loads.Load() != 0 {
		t.Fatal("wrong next task")
	}
	if entries, err := os.ReadDir(site.backup); err != nil || len(entries) != 0 {
		t.Fatal("port confirmation mutated remote files", err)
	}
}

func TestRemediationManualOnlyAndVersionDrift(t *testing.T) {
	a, p, view, backup := repairFileFixture(t, "before\n", "http://127.0.0.1:11434/v1", nil)
	e := p.remoteFiles.editor
	file := e.path
	e.content.Set("after\n")
	view.Frame()
	clickNavigation(t, view, "交给任务")
	view.Frame()
	r := p.repair
	a.runUI(func() {
		for _, action := range []string{"deploy", "install", "upgrade", "delete"} {
			r.form.action = action
			a.prepareRemediation(p)
			if r.phase != repairSettings || r.job != nil || r.err == "" {
				t.Fatal("unregistered adapter was executable", action)
			}
		}
		r.form.action = "reload"
		r.form.backupDir = backup
		a.prepareRemediation(p)
	})
	waitRepair(t, a, p, repairReview)
	a.runUI(func() { r.approved[0] = true; a.approveRemediation(p) })
	waitRepair(t, a, p, repairResult)
	originalGoal := r.saved.AfterDigest
	if err := os.WriteFile(file, []byte("other\n"), 0600); err != nil {
		t.Fatal(err)
	}
	a.runUI(func() { a.prepareRepairPlan(p, "continue", store.RemediationAudit{}) })
	waitForDrawer(t, a, "changed version", func() bool { return r.job == nil })
	if r.err == "" || r.plan != nil || r.saved.AfterDigest != originalGoal || len(r.results) != 1 {
		t.Fatal("version drift allowed", r.err, r.results)
	}
	a.runUI(func() {
		r.form.route = "/changed"
		a.prepareRepairPlan(p, "continue", store.RemediationAudit{})
		if r.job != nil || r.err == "" || r.plan != nil {
			t.Fatal("changed acceptance criteria")
		}
	})
	if entries, err := os.ReadDir(backup); err != nil || len(entries) != 1 {
		t.Fatal("repeated file publication")
	}
}

func TestRemediationCleanupRequiresSeparateApproval(t *testing.T) {
	a, p, view, backup := repairFileFixture(t, "before\n", "http://127.0.0.1:11434/v1", nil)
	e := p.remoteFiles.editor
	file := e.path
	e.content.Set("after\n")
	view.Frame()
	clickNavigation(t, view, "交给任务")
	view.Frame()
	r := p.repair
	a.runUI(func() {
		r.form.action = ""
		r.form.service = ""
		r.form.mainConfig = ""
		r.form.backupDir = backup
		a.prepareRemediation(p)
	})
	waitRepair(t, a, p, repairReview)
	approveRecoveryTwice(a, p)
	waitRepair(t, a, p, repairResult)
	saved := r.saved
	a.runUI(func() { a.showRemediationHistory(p) })
	waitRepair(t, a, p, repairHistory)
	view.Frame()
	clickNavigation(t, view, "清理备份")
	waitRepair(t, a, p, repairReview)
	if len(r.approved) != 1 || r.approved[0] || r.plan.Steps[0].Kind != "cleanup" {
		t.Fatal("bad cleanup plan")
	}
	if got, err := os.ReadFile(saved.BackupPath); err != nil || string(got) != "before\n" {
		t.Fatal("premature deletion", err)
	}
	approveRecoveryTwice(a, p)
	waitRepair(t, a, p, repairResult)
	if _, err := os.Stat(saved.BackupPath); !os.IsNotExist(err) {
		t.Fatal("cleanup incomplete", err, r.err, r.results)
	}
	if got, err := os.ReadFile(file); err != nil || string(got) != "after\n" {
		t.Fatal("cleanup touched target", err)
	}
}
