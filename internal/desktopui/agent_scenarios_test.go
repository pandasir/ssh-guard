package desktopui

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ssh-guard/internal/sshproxy"

	"github.com/egoist/mygo/ui"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// In-process SSH, a read-only SFTP fixture and a loopback model exercise the
// same approval and background loop used from the desktop task panel.
func runFileDiagnosis(t *testing.T, root, goal string, scope sshproxy.AgentScope, commands map[string]string, actions ...string) agentSnapshot {
	t.Helper()
	model := agentTestModel(t, actions...)
	defer model.Close()
	server := newTestSSHServer(t, "fixture")
	pty := make(chan int64, 1)
	server.shellHandler = func(ch ssh.Channel) {
		n, _ := io.Copy(io.Discard, ch)
		pty <- n
	}
	var executions atomic.Int32
	server.execOutput = func(cmd string) string {
		executions.Add(1)
		output, allowed := commands[cmd]
		if !allowed {
			t.Errorf("unapproved exec: %q", cmd)
		}
		return output
	}
	server.sftpHandler = func(ch ssh.Channel) {
		files, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(root), sftp.ReadOnly())
		if err != nil {
			t.Error(err)
			return
		}
		_ = files.Serve()
	}
	app, pane := connectedFixture(t, server)
	enableTestAI(t, app, model.URL)
	app.runUI(func() {
		app.openAgent()
		d := app.aiChat
		if d == nil || !d.diagnose {
			t.Fatal("diagnosis did not open")
		}
		d.question = goal
		app.newAgentReview(d)
		if d.review == nil || d.review.auto {
			t.Fatalf("expected review with automatic sending off: %q", d.err)
		}
		d.review.plan.scope = scope
		d.review.refreshChecks()
		d.review.auto = true
	})
	view := ui.NewTester(app.View, 1280, 820)
	view.Frame()
	if pane.agent != nil || executions.Load() != 0 {
		t.Fatal("review executed the plan")
	}
	clickNavigation(t, view, "授权并发送")
	task := pane.agent
	if task == nil {
		t.Fatal("approval did not start the task", view.Texts())
	}
	select {
	case <-task.done:
	case <-time.After(8 * time.Second):
		t.Fatalf("task stalled after one approval: %+v", task.snapshot())
	}
	s := task.snapshot()
	if s.phase != agentFinished || len(s.steps) != len(actions)-1 || s.rounds != len(actions) || s.automatic != len(actions)-1 || s.answer == "" {
		t.Fatalf("incomplete task: %+v", s)
	}
	for i, step := range s.steps {
		if step.name != actions[i] || step.status != "success" || step.auditError || step.truncated {
			t.Fatalf("check %d: %+v", i, step)
		}
	}
	for _, sent := range s.sent {
		if strings.Contains(sent, root) || strings.Contains(sent, "private-evidence") {
			t.Fatalf("automatic request contained private data: %q", sent)
		}
	}
	view.Frame()
	if !view.HasText(s.answer) || !view.HasText(app.agentStatus(s)) {
		t.Fatal("missing result in task panel", view.Texts())
	}
	if finding := agentPortMismatch(s.steps, task.english); finding != "" && !view.HasText(finding) {
		t.Fatal("missing local port comparison", view.Texts())
	}
	if executions.Load() != int32(len(commands)) {
		t.Fatalf("unexpected exec count: %d", executions.Load())
	}
	app.runUI(func() { app.closeTabByID(pane.id) })
	select {
	case n := <-pty:
		if n != 0 {
			t.Fatalf("diagnosis wrote %d bytes to the PTY", n)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("fixture PTY did not close")
	}
	return s
}

func agentTestDirectory(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("in-process SFTP server requires POSIX absolute paths")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestAgentIntermittent502Scenario(t *testing.T) {
	for _, scenario := range []string{"confirmed", "missing coverage", "unrelated instance", "service restarted"} {
		t.Run(scenario, func(t *testing.T) {
			root := agentTestDirectory(t)
			now := time.Now().UTC()
			scope := sshproxy.AgentScope{Service: "api-b", LogPath: filepath.Join(root, "access.log"), ConfigPath: filepath.Join(root, "nginx.conf")}
			logs := now.Add(-11*time.Minute).Format(time.RFC3339) + " status=200\n"
			if scenario == "missing coverage" {
				logs = ""
			}
			owner := "api-b"
			if scenario == "unrelated instance" {
				owner = "api-c"
			}
			logs += now.Add(-time.Minute).Format(time.RFC3339) + " status=502 upstream=127.0.0.1:8002 service=" + owner + " trace=private-evidence\n"
			logs += now.Add(-30*time.Second).Format(time.RFC3339) + " status=200 upstream=127.0.0.1:8001 service=api-a\n"
			config := "upstream site {\n server 127.0.0.1:8001; # service=api-a\n server 127.0.0.1:8002; # service=api-b\n}\n"
			files := map[string]string{scope.LogPath: logs, scope.ConfigPath: config}
			for file, data := range files {
				if err := os.WriteFile(file, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			start := now.Add(-time.Hour)
			if scenario == "service restarted" {
				start = now.Add(-10 * time.Second)
			}
			service := fmt.Sprintf("Id=api-b.service\nLoadState=loaded\nActiveState=active\nMainPID=99\nNRestarts=0\nActiveEnterTimestamp=%s\nListenPort=8102\n", start.Format("Mon 2006-01-02 15:04:05 UTC"))
			checks, err := sshproxy.AgentChecks(scope)
			if err != nil {
				t.Fatal(err)
			}
			commands := map[string]string{}
			for _, check := range checks {
				if check.Name == "service" {
					commands[check.Operation] = service
				}
			}
			s := runFileDiagnosis(t, root, "发布后偶发 502", scope, commands, "log", "config", "service", "请核对上游和服务的状态。[E1] [E2] [E3]")
			if s.steps[0].facts["http_502"] != 1 || s.steps[1].facts["config_port"] != 8002 || s.steps[2].facts["listen_port"] != 8102 {
				t.Fatalf("unexpected evidence: %+v", s.steps)
			}
			finding := agentPortMismatch(s.steps, false)
			if scenario == "confirmed" {
				if !s.verified || !strings.Contains(finding, "8002") || !strings.Contains(finding, "8102") || !strings.Contains(finding, "确认") {
					t.Fatalf("missing business decision: %q", finding)
				}
			} else if finding != "" || s.verified {
				t.Fatalf("insufficient evidence was promoted to a finding: %q", finding)
			}
			for file, want := range files {
				if got, err := os.ReadFile(file); err != nil || string(got) != want {
					t.Fatalf("diagnosis changed %s: %v", file, err)
				}
			}
		})
	}
}

func TestAgentDiskUsageScenario(t *testing.T) {
	root := agentTestDirectory(t)
	if err := os.Mkdir(filepath.Join(root, "logs"), 0700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"logs/private-evidence.log": strings.Repeat("x", 8192), "state": "ready"}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	disk := "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/root 1000 100 900 10% /\n/dev/data 1000 960 40 96% " + root + "\n"
	inodes := "Filesystem Inodes IUsed IFree IUse% Mounted on\n/dev/root 1000 100 900 10% /\n/dev/data 1000 160 840 16% " + root + "\n"
	commands := map[string]string{"LC_ALL=C /bin/df -Pk && LC_ALL=C /bin/df -Pi": disk + inodes, "LC_ALL=C /bin/df -aPk": disk}
	s := runFileDiagnosis(t, root, "磁盘空间去哪了", sshproxy.AgentScope{Path: root}, commands, "filesystem", "directory", "分区使用率 96%，请检查目录占用。[E1] [E2]")
	usage, tree := s.steps[0], s.steps[1]
	if !s.verified || usage.facts["disk_percent"] != 96 || usage.facts["inode_percent"] != 16 || tree.facts["bytes"] != 8197 || tree.facts["files"] != 2 {
		t.Fatalf("unexpected filesystem result: %+v", s.steps)
	}
	if first, next := strings.Index(tree.output, "/logs"), strings.Index(tree.output, "/state"); first < 0 || first >= next {
		t.Fatalf("missing local size ranking: %q", tree.output)
	}
	for name, want := range files {
		if got, err := os.ReadFile(filepath.Join(root, name)); err != nil || string(got) != want {
			t.Fatalf("diagnosis changed %s: %v", name, err)
		}
	}
}
