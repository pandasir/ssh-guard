package sshproxy

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"ssh-guard/internal/store"
)

const testNginxConfig = "/etc/nginx/nginx.conf"

func TestRemediationCommandReview(t *testing.T) {
	for _, args := range [][3]string{
		{"unregistered", "nginx", testNginxConfig}, {"validate", "nginx", "../conf"}, {"validate", "nginx", "/etc/../etc/nginx.conf"},
		{"validate", "nginx", "/etc/nginx/*.conf"}, {"reload", "nginx", "/etc/nginx;id"}, {"restart", "nginx", ""},
		{"status", "--host=remote", ""}, {"status", "nginx.service sshd.service", ""}, {"reload", "nginx*", testNginxConfig},
		{"restart", "nginx\n", testNginxConfig}, {"status", "nginx:foo", ""},
	} {
		if command, err := RemediationCommand(args[0], args[1], args[2]); err == nil || command != "" {
			t.Errorf("invalid operation accepted: %q", args)
		}
	}
	for _, kind := range []string{"validate", "reload", "restart", "status"} {
		command, err := RemediationCommand(kind, "nginx.service", testNginxConfig)
		if err != nil || strings.Contains(command, "sudo") || strings.Contains(command, "nginx.service.service") || !strings.Contains(command, "'nginx.service'") {
			t.Fatalf("unexpected command for %s: %s, %v", kind, command, err)
		}
		if kind == "reload" && strings.Contains(command, "restart") {
			t.Fatal("automatic restart")
		}
	}
}

// Exercise only the read-only predicate with local shell functions and a
// synthetic proc tree. The operation itself is never run by this test.
func TestRemediationNginxBinding(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("target predicate uses a POSIX shell")
	}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "17"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "nginx"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(dir, "nginx"), filepath.Join(dir, "17", "exe")); err != nil {
		t.Fatal(err)
	}
	const mock = `unit=nginx.service
config=/etc/nginx/nginx.conf
systemctl() { printf '%s\n' 'Id=nginx.service' 'LoadState=loaded' 'ActiveState=active' 'MainPID=17'; }
nginx() { printf '%s\n' 'configure arguments: --prefix=/etc/nginx --conf-path=/etc/nginx/nginx.conf' >&2; }
`
	for _, tc := range []struct {
		title string
		ok    bool
	}{
		{"nginx: master process /usr/sbin/nginx -c /etc/nginx/nginx.conf", true},
		{"nginx: master process nginx -c/etc/nginx/nginx.conf", true},
		{"nginx: master process /usr/sbin/nginx -g daemon on; master_process on;", true},
		{"nginx: master process /usr/sbin/nginx -c /etc/nginx/other.conf", false},
		{"nginx: master process nginx -c default", false},
		{"nginx: master process nginx -c /etc/nginx/nginx.conf -c /other", false},
		{"nginx: master process nginx -p /elsewhere", false},
		{"nginx: worker process", false},
	} {
		if err := os.WriteFile(filepath.Join(dir, "17", "cmdline"), []byte(tc.title+"\x00\x00"), 0600); err != nil {
			t.Fatal(err)
		}
		check := strings.ReplaceAll(nginxBinding, "/proc/$pid/", "./$pid/")
		cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", mock+check)
		cmd.Dir = dir
		output, err := cmd.CombinedOutput()
		if (err == nil) != tc.ok {
			t.Fatalf("binding %q: %v %q", tc.title, err, output)
		}
	}
}

func remediationApprovalFor(t *testing.T, cfg BridgeConfig, live *LiveSession, kind, id string) DiagnosticApproval {
	t.Helper()
	approval := diagnosticApproval(id)
	approval.TaskID, approval.Step, approval.SessionID = "task-"+id, 12, live.SessionID()
	audit := store.RemediationAudit{TaskID: approval.TaskID, SessionID: approval.SessionID, OperationID: id,
		Step: approval.Step, Version: approval.Version, Kind: kind, Service: "nginx", ConfigPath: testNginxConfig}
	if err := cfg.Store.BeginRemediation(t.Context(), *cfg.Host, audit); err != nil {
		t.Fatal(err)
	}
	return approval
}

func mustPrepareRemediation(t *testing.T, cfg BridgeConfig, kind string) *ScriptPlan {
	t.Helper()
	p, err := PrepareRemediationCommand(t.Context(), cfg.Store, cfg.Vault, *cfg.Host, kind, "nginx", testNginxConfig)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRemediationGuardAndSessionBinding(t *testing.T) {
	cfg, server := diagnosticFixture(t)
	for _, rule := range []store.GuardRule{
		{Name: "review", Pattern: " reload -- ", Action: "confirm"},
		{Name: "blocked", Pattern: " restart -- ", Action: "block"},
	} {
		if err := cfg.Store.SaveGuardRule(t.Context(), cfg.Vault, rule); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := PrepareRemediationCommand(t.Context(), cfg.Store, cfg.Vault, *cfg.Host, "restart", "nginx", testNginxConfig); !errors.Is(err, ErrSnippetBlocked) {
		t.Fatalf("hard block ignored: %v", err)
	}
	live, err := DialSession(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	for _, tc := range []struct {
		id, want   string
		auditError bool
	}{
		{"deny", "blocked", false}, {"wrong-session", "invalid", false}, {"missing-audit", "failed", true},
		{"override-failed", "failed", true}, {"expired", "expired", false}, {"changed-version", "invalid", false},
	} {
		plan := mustPrepareRemediation(t, cfg, "reload")
		if plan.Confirmation() != "review" {
			t.Fatal("missing guard", plan.Confirmation())
		}
		approval := diagnosticApproval(tc.id)
		if tc.id != "missing-audit" {
			approval = remediationApprovalFor(t, cfg, live, "reload", tc.id)
		}
		approval.Confirmed, approval.SessionID = true, live.SessionID()
		switch tc.id {
		case "deny":
			approval.Confirmed = false
		case "wrong-session":
			approval.SessionID = "other"
		case "override-failed":
			if err := cfg.Store.RecordDiagnosticSkip(t.Context(), *cfg.Host, "other", tc.id+":guard", "kernel", 1, 1, 1, "skipped"); err != nil {
				t.Fatal(err)
			}
		case "expired":
			approval.Expires = time.Now().Add(-time.Second)
		case "changed-version":
			approval.Validate = func(ctx context.Context) error {
				rows, err := cfg.Store.ListAuditLogs(10)
				if err != nil {
					return err
				}
				for _, row := range rows {
					if row.OperationID == tc.id+":guard" {
						return ErrRemoteTextChanged
					}
				}
				return nil
			}
		}
		got := plan.RunRemediation(t.Context(), cfg, live, approval)
		if got.Status != tc.want || got.AuditError != tc.auditError || len(server.exec) != 0 {
			t.Fatalf("%s: %+v", tc.id, got)
		}
		if tc.id != "missing-audit" {
			if err := cfg.Store.FinishRemediation(t.Context(), tc.id, got.Status); err != nil {
				t.Fatal(err)
			}
		}
	}
	approval := remediationApprovalFor(t, cfg, live, "reload", "once")
	approval.Confirmed = true
	plan := mustPrepareRemediation(t, cfg, "reload")
	if plan.Run(t.Context(), cfg, live, true).Err == nil || plan.RunDiagnostic(t.Context(), cfg, live, approval).Status != "invalid" {
		t.Fatal("wrong runner used service command")
	}
	competing := mustPrepareRemediation(t, cfg, "reload")
	results := make(chan DiagnosticResult, 2)
	for _, p := range []*ScriptPlan{plan, competing} {
		go func() { results <- p.RunRemediation(t.Context(), cfg, live, approval) }()
	}
	a, b := <-results, <-results
	if a.Status != "success" {
		a, b = b, a
	}
	if a.Status != "success" || a.AuditError || b.Status == "success" || len(server.exec) != 1 || <-server.exec != plan.command || a.Output != "" {
		t.Fatalf("duplicate approval: %+v / %+v", a, b)
	}
	if err := cfg.Store.FinishRemediation(t.Context(), approval.OperationID, a.Status); err != nil {
		t.Fatal(err)
	}
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case input := <-server.input:
		if len(input) > 0 {
			t.Fatal("command reached PTY")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("shell not closed")
	}
	rows, err := cfg.Store.ListAuditLogs(50)
	if err != nil {
		t.Fatal(err)
	}
	var correlated bool
	for _, row := range rows {
		if strings.Contains(row.Detail, "systemctl") || strings.Contains(row.Detail, "private-output") {
			t.Fatal("raw command or output entered audit")
		}
		if row.OperationID == "once:guard" && row.BatchID == approval.TaskID && row.SessionID == live.SessionID() && row.ItemID == "12" && row.Result == "confirmed" {
			correlated = true
		}
	}
	if !correlated {
		t.Fatal("unlinked guard audit")
	}
}

func TestRemediationServiceResults(t *testing.T) {
	cfg, server := diagnosticFixture(t)
	const success = "nginx: configuration file /etc/nginx/nginx.conf test is successful\n"
	responses := make(chan struct {
		body string
		code uint32
	}, 1)
	server.run = func(ch ssh.Channel) { reply := <-responses; writeAgentResult(ch, reply.body, reply.code) }
	live, err := DialSession(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	for _, tc := range []struct {
		id, kind, body string
		code           uint32
		want           string
	}{
		{"checked", "validate", success, 0, "success"},
		{"wrong-file", "validate", "nginx: configuration file /etc/other.conf test is successful\n", 0, "failed"},
		{"warning", "validate", "private-output", 1, "failed"},
		{"truncated", "validate", success + strings.Repeat("x", 65536), 0, "failed"},
		{"mismatch", "reload", "", 126, "unavailable"},
		{"reload-failed", "reload", "private-output", 1, "failed"},
		{"restart-approved", "restart", "", 0, "success"},
		{"online", "status", "active\n", 0, "success"},
		{"inactive", "status", "inactive\n", 3, "failed"},
	} {
		plan := mustPrepareRemediation(t, cfg, tc.kind)
		approval := remediationApprovalFor(t, cfg, live, tc.kind, tc.id)
		responses <- struct {
			body string
			code uint32
		}{tc.body, tc.code}
		got := plan.RunRemediation(t.Context(), cfg, live, approval)
		if got.Status != tc.want || got.AuditError || strings.Contains(got.Output, "private-output") || len(server.exec) != 1 || <-server.exec != plan.command {
			t.Fatalf("%s: %+v", tc.id, got)
		}
		if err := cfg.Store.FinishRemediation(t.Context(), tc.id, got.Status); err != nil {
			t.Fatal(err)
		}
		if got := plan.RunRemediation(t.Context(), cfg, live, approval); got.Status != "invalid" || len(server.exec) != 0 {
			t.Fatal("replayed service request")
		}
	}
}
