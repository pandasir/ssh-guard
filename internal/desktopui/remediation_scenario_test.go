package desktopui

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"ssh-guard/internal/sshproxy"

	"github.com/egoist/mygo/ui"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// The normal suite uses deterministic SSH responses. Set SSH_GUARD_TEST_NGINX
// to an absolute nginx executable for the same scenario with real HTTP traffic.
// The service manager is always simulated. Only the child we started receives
// reload signals, and its config, pid, log and temp files live in the fixture.
type remediationSite struct {
	root, config, log, backup string
	bin, proxy                string
	process                   *exec.Cmd
	loads                     atomic.Int32
}

func newRemediationSite(t *testing.T) *remediationSite {
	t.Helper()
	root := agentTestDirectory(t)
	site := &remediationSite{
		root: root, bin: os.Getenv("SSH_GUARD_TEST_NGINX"),
		config: filepath.Join(root, "nginx.conf"),
		log:    filepath.Join(root, "access.log"),
		backup: filepath.Join(root, "private"),
	}
	for _, dir := range []string{site.backup, filepath.Join(root, "logs")} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	first := 8001
	site.proxy = "127.0.0.1:8080"
	if site.bin != "" {
		if !filepath.IsAbs(site.bin) {
			t.Fatal("SSH_GUARD_TEST_NGINX must be an absolute executable path")
		}
		// Own both fixed ports for the whole test. A collision stops the test
		// before any request could reach a service outside this fixture.
		for _, port := range []int{8002, 8102, 0} {
			listener, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
			if err != nil {
				t.Fatal(err)
			}
			if port == 8002 {
				// Reserve the obsolete address and close its connections without
				// replying. Nginx itself must generate the intermittent 502.
				t.Cleanup(func() { _ = listener.Close() })
				go func() {
					for {
						conn, err := listener.Accept()
						if err != nil {
							return
						}
						_ = conn.Close()
					}
				}()
				continue
			}
			if port == 0 {
				first = listener.Addr().(*net.TCPAddr).Port
			}
			backend := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
			})}
			go func() { _ = backend.Serve(listener) }()
			t.Cleanup(func() { _ = backend.Close() })
		}
		proxy, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		site.proxy = proxy.Addr().String()
		_ = proxy.Close()
	}
	config := fmt.Sprintf(`daemon off;
worker_processes 1;
pid nginx.pid;
error_log logs/error.log;
events { worker_connections 64; }
http {
    upstream site {
        server 127.0.0.1:%d max_fails=0; # service=api-a
        server 127.0.0.1:8002 max_fails=0; # service=api-b
    }
    map $upstream_addr $backend {
        127.0.0.1:%d api-a;
        default api-b;
    }
    log_format business '$time_iso8601 status=$status route=$uri upstream=$upstream_addr service=$backend';
    access_log access.log business;
    server {
        listen %s;
        location /api/orders {
            proxy_next_upstream off;
            proxy_pass http://site;
        }
    }
}
`, first, first, site.proxy)
	if err := os.WriteFile(site.config, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	baseline := time.Now().UTC().Add(-11*time.Minute).Format(time.RFC3339) + " status=200 route=/api/orders\n"
	if err := os.WriteFile(site.log, []byte(baseline), 0600); err != nil {
		t.Fatal(err)
	}
	if site.bin != "" {
		site.process = exec.Command(site.bin, "-p", root+"/", "-c", site.config, "-e", "stderr")
		site.process.Dir = root
		site.process.Stderr = os.Stderr
		if err := site.process.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- site.process.Wait() }()
		t.Cleanup(func() {
			_ = site.process.Process.Signal(syscall.Signal(15))
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				_ = site.process.Process.Kill()
				<-done
			}
		})
		waitCond(t, 3*time.Second, func() bool {
			select {
			case err := <-done:
				done <- err
				t.Fatalf("nginx exited early: %v", err)
			default:
			}
			conn, err := net.DialTimeout("tcp4", site.proxy, 100*time.Millisecond)
			if err != nil {
				return false
			}
			_ = conn.Close()
			return true
		}, "private nginx")
	}
	return site
}

func (s *remediationSite) orders(t *testing.T, port int) {
	t.Helper()
	code := http.StatusOK
	if port == 8002 {
		code = http.StatusBadGateway
	}
	if s.bin == "" {
		file, err := os.OpenFile(s.log, os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		for range 3 {
			at := time.Now().UTC().Format(time.RFC3339Nano)
			if _, err := fmt.Fprintf(file, "%s status=200 route=/api/orders upstream=127.0.0.1:8001 service=api-a\n%s status=%d route=/api/orders upstream=127.0.0.1:%d service=api-b\n", at, at, code, port); err != nil {
				t.Fatal(err)
			}
		}
		return
	}
	// Disable environment proxies and keep-alives so no stale worker or
	// external proxy can issue or satisfy a request for this test.
	client := http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: time.Second}
	counts := map[int]int{}
	for range 6 {
		response, err := client.Get("http://" + s.proxy + "/api/orders")
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()
		counts[response.StatusCode]++
	}
	if code == 200 && counts[200] != 6 || code == 502 && (counts[200] != 3 || counts[502] != 3) {
		t.Fatalf("unexpected proxy responses: %v", counts)
	}
	t.Logf("private nginx /api/orders status counts: %v", counts)
}

func (s *remediationSite) fixture(t *testing.T) (*App, *SessionTab) {
	t.Helper()
	server := newTestSSHServer(t, "fixture")
	pty := make(chan int64, 2) // The recurrence scenario reconnects after a restart.
	server.shellHandler = func(ch ssh.Channel) {
		n, _ := io.Copy(io.Discard, ch)
		pty <- n
	}
	server.sftpHandler = func(ch ssh.Channel) {
		files, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(s.root))
		if err != nil {
			t.Error(err)
			return
		}
		_ = files.Serve()
	}
	allowed := map[string]string{}
	for _, kind := range []string{"validate", "reload", "status"} {
		cmd, err := sshproxy.RemediationCommand(kind, "nginx", s.config)
		if err != nil {
			t.Fatal(err)
		}
		allowed[cmd] = kind
	}
	scope := sshproxy.AgentScope{LogPath: s.log, ConfigPath: s.config, Service: "api-b"}
	checks, err := sshproxy.AgentChecks(scope)
	if err != nil {
		t.Fatal(err)
	}
	for _, check := range checks {
		if check.Name == "service" {
			allowed[check.Operation] = "service"
		}
	}
	server.execOutput = func(cmd string) string {
		switch allowed[cmd] {
		case "service":
			start := time.Now().UTC().Add(-time.Hour).Format("Mon 2006-01-02 15:04:05 UTC")
			return "Id=api-b.service\nLoadState=loaded\nActiveState=active\nMainPID=99\nNRestarts=0\nActiveEnterTimestamp=" + start + "\nListenPort=8102\n"
		case "validate":
			if s.bin != "" {
				ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
				defer cancel()
				verify := exec.CommandContext(ctx, s.bin, "-t", "-p", s.root+"/", "-c", s.config, "-e", "stderr")
				verify.Dir = s.root
				out, err := verify.CombinedOutput()
				if err != nil {
					t.Errorf("nginx -t: %v %s", err, out)
				}
				return string(out)
			}
			return "nginx: configuration file " + s.config + " test is successful\n"
		case "reload":
			s.loads.Add(1)
			if s.bin != "" {
				if err := s.process.Process.Signal(syscall.Signal(1)); err != nil {
					t.Error(err)
				}
			}
			return ""
		case "status":
			return "active"
		default:
			t.Errorf("unexpected command: %q", cmd)
			return ""
		}
	}
	app, pane := connectedFixture(t, server)
	t.Cleanup(func() {
		app.runUI(func() { app.closeTabByID(pane.id) })
		select {
		case n := <-pty:
			if n != 0 {
				t.Errorf("wrote %d bytes to PTY", n)
			}
		case <-time.After(3 * time.Second):
			t.Error("PTY not closed")
		}
	})
	model := agentTestModel(t, "log", "config", "service", "确认当前服务的期望端口。[E1] [E2] [E3]")
	t.Cleanup(model.Close)
	enableTestAI(t, app, model.URL)
	app.runUI(func() {
		app.openAgent()
		d := app.aiChat
		if d == nil {
			t.Fatal("diagnosis unavailable")
		}
		d.question = "为什么间歇出现 502？"
		app.newAgentReview(d)
		if d.review == nil {
			t.Fatal(d.err)
		}
		d.review.plan.scope = scope
		d.review.refreshChecks()
		d.review.auto = true
		app.approveAgent(d)
	})
	if pane.agent == nil {
		t.Fatal("diagnosis did not start")
	}
	diagnosis := waitAgentState(t, pane.agent, agentFinished)
	if agentPortMismatch(diagnosis.steps, false) == "" {
		t.Fatalf("missing diagnosis: %+v", diagnosis)
	}
	return app, pane
}

func TestRemediationNginxScenario(t *testing.T) {
	site := newRemediationSite(t)
	site.orders(t, 8002)
	app, pane := site.fixture(t)
	read := func(file string) string {
		t.Helper()
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	original := read(site.config)
	revised := strings.Replace(original, "127.0.0.1:8002", "127.0.0.1:8102", 1)
	view := ui.NewTester(app.View, 1280, 1360)
	click := func(label string) {
		t.Helper()
		view.Frame()
		clickNavigation(t, view, label)
		view.Frame()
	}
	click("Agent")
	click("预期端口 8102")
	app.runUI(func() {
		r := pane.repair
		if r == nil || r.phase != repairSettings || r.livePort != 8102 || r.oldPort != 8002 || r.form.port != "8102" {
			t.Fatal("intent was not requested")
		}
		r.form.backupDir, r.form.route = site.backup, "/api/orders"
		r.form.window, r.form.minimum = "3", "3"
	})
	click("预览方案")
	r := pane.repair
	for _, tc := range []struct {
		kind, before, after, want string
		port                      int
		loads                     int32
	}{
		{"save", original, revised, "success", 8102, 1},
		{"inspect", revised, revised, "unverified", 0, 1},
		{"rollback", revised, original, "failed", 8002, 2},
	} {
		switch tc.kind {
		case "inspect":
			click("验证当前状态")
		case "rollback":
			click("审阅回滚")
		}
		waitForDrawer(t, app, "review "+tc.kind, func() bool { return r.phase == repairReview || r.err != "" })
		if read(site.config) != tc.before {
			t.Fatal("preflight wrote a file")
		}
		var offset int
		var permissions []string
		app.runUI(func() {
			if r.err != "" || r.plan == nil || r.plan.Steps[0].Kind != tc.kind || len(r.approved) == 0 || slices.Contains(r.approved, true) {
				t.Fatalf("invalid review %s: %s", tc.kind, r.err)
			}
			if tc.kind != "inspect" && (r.diff == nil || string(r.plan.original) != tc.before || string(r.plan.content) != tc.after) {
				t.Fatal("reviewed diff does not match intended port change")
			}
			offset = len(r.results)
			for _, step := range r.plan.Steps {
				permissions = append(permissions, "批准 · "+app.repairStepTitle(step.Kind))
			}
		})
		for _, label := range permissions {
			click(label)
		}
		click("批准所选")
		app.runUI(func() {
			if r.phase != repairRunning {
				t.Fatalf("approval failed: %s, %v", r.err, r.approved)
			}
			app.approveRemediation(pane) // duplicate submission
		})
		if tc.port != 0 {
			waitForDrawer(t, app, "service applied", func() bool { return r.current == "verify" || r.phase == repairResult || r.err != "" })
			if site.bin != "" {
				// Nginx logs second-resolution timestamps. Wait through one full
				// tick after service application before generating new orders.
				time.Sleep(time.Second)
			}
			site.orders(t, tc.port)
		}
		waitCond(t, 12*time.Second, func() bool {
			app.uiMu.Lock()
			defer app.uiMu.Unlock()
			return r.phase == repairResult || r.err != ""
		}, "verification "+tc.kind)
		app.runUI(func() {
			steps := r.results[offset:]
			want := []string{tc.kind, "validate", "reload", "status", "verify"}
			if tc.kind == "inspect" {
				want = []string{"inspect", "status", "verify"}
			}
			if r.err != "" || len(steps) != len(want) {
				t.Fatalf("%s results: %s %+v", tc.kind, r.err, steps)
			}
			for i, step := range steps {
				if step.kind != want[i] || step.kind != "verify" && step.status != "success" {
					t.Fatalf("unexpected operation: %+v", steps)
				}
			}
			verify := steps[len(steps)-1]
			if verify.status != tc.want || tc.kind == "save" && verify.traffic.Requests != 3 || tc.kind == "inspect" && verify.traffic.Requests != 0 || tc.kind == "rollback" && verify.traffic.Failures == 0 {
				t.Fatalf("unexpected traffic: %+v", verify)
			}
			t.Logf("%s verified: %+v", tc.kind, verify.traffic)
			if tc.kind != "inspect" {
				info, err := os.Stat(r.saved.BackupPath)
				if err != nil || info.Mode().Perm() != 0600 || read(r.saved.BackupPath) != tc.before {
					t.Fatal("private recovery backup missing or incorrect")
				}
			}
		})
		if read(site.config) != tc.after || site.loads.Load() != tc.loads {
			t.Fatalf("%s: wrong config or repeated service operation", tc.kind)
		}
	}
}
