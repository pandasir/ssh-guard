package desktopui

import (
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// A connection that lost its publication receipt has already gone away by
// the time the user opens history. Only the saved audit can cross reconnect.
func recoveryReview(t *testing.T, kind string) (*App, *SessionTab, store.RemediationAudit, *atomic.Int32) {
	t.Helper()
	root := agentTestDirectory(t)
	private := filepath.Join(root, "backup")
	if err := os.Mkdir(private, 0700); err != nil {
		t.Fatal(err)
	}
	file, backup := filepath.Join(root, "nginx.conf"), filepath.Join(private, ".ssh-guard-"+rand.Text()+".bak")
	before, after := []byte("# before\n"), []byte("# after\n")
	if err := os.WriteFile(file, after, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(backup, before, 0600); err != nil {
		t.Fatal(err)
	}
	server := newTestSSHServer(t, "fixture")
	server.sftpHandler = func(ch ssh.Channel) {
		files, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(root), sftp.ReadOnly())
		if err != nil {
			t.Error(err)
			return
		}
		_ = files.Serve()
	}
	status, err := sshproxy.RemediationCommand("status", "nginx", file)
	if err != nil {
		t.Fatal(err)
	}
	calls := new(atomic.Int32)
	server.execOutput = func(command string) string {
		calls.Add(1)
		if command != status {
			t.Error("recovery attempted a service change")
		}
		return "active\n"
	}
	a, p := connectedFixture(t, server)
	enableTestAI(t, a, "http://127.0.0.1:11434/v1")
	live := p.conn.liveSession()
	content, revision, err := live.OpenRemediationText(t.Context(), file)
	clear(content)
	if err != nil {
		t.Fatal(err)
	}
	mode, uid, gid := revision.Metadata()
	old := store.RemediationAudit{TaskID: "old-task", OperationID: "old-change", SessionID: live.SessionID(), HostID: p.host.ID, Step: 1, Version: 1, Kind: kind,
		Path: file, BackupPath: backup, BeforeDigest: fmt.Sprintf("%x", sha256.Sum256(before)), AfterDigest: revision.Digest(), Mode: uint32(mode.Perm()), UID: uid, GID: gid,
		Service: "nginx", ConfigPath: file, Upstream: "api-b", PreviousPort: 8002, Port: 8102}
	if err := a.store.BeginRemediation(t.Context(), p.host, old); err != nil {
		t.Fatal(err)
	}
	if err := a.store.FinishRemediation(t.Context(), old.OperationID, "unknown"); err != nil {
		t.Fatal(err)
	}
	a.runUI(func() { a.reconnectTab(p) })
	waitForDrawer(t, a, "replacement session", func() bool { return p.status == "connected" && p.conn.liveSession() != live })
	a.runUI(func() {
		a.openRemediation(p)
		if p.repair == nil || p.repair.id == old.TaskID {
			t.Fatal("new session reused a prior task")
		}
		a.showRemediationHistory(p)
	})
	r := p.repair
	waitForDrawer(t, a, "recovery history", func() bool { return r.job == nil && r.phase == repairHistory })
	a.runUI(func() {
		if len(r.records) != 1 || r.records[0].OperationID != old.OperationID || r.records[0].Status != "unknown" || r.records[0].SessionID != live.SessionID() {
			t.Fatal("missing unresolved operation", r.records, r.err)
		}
		old = r.records[0]
		a.prepareRepairPlan(p, "inspect", old)
	})
	waitForDrawer(t, a, "review read-only recovery plan", func() bool { return r.job == nil && (r.phase == repairReview || r.err != "") })
	a.runUI(func() {
		if r.plan == nil || r.phase != repairReview || r.err != "" || len(r.approved) != 2 || slices.Contains(r.approved, true) || calls.Load() != 0 {
			t.Fatalf("unexpected recovery plan: %v, %q", r.approved, r.err)
		}
		if r.plan.Steps[0].Kind != "inspect" || r.plan.Steps[1].Kind != "status" {
			t.Fatalf("unexpected recovery actions: %+v", r.plan.Steps)
		}
	})
	return a, p, old, calls
}

func approveRecoveryTwice(a *App, p *SessionTab) {
	a.runUI(func() {
		for i := range p.repair.approved {
			p.repair.approved[i] = true
		}
		a.approveRemediation(p)
		a.approveRemediation(p)
	})
}

func TestRemediationRecoveryAfterReconnect(t *testing.T) {
	for _, kind := range []string{"save", "reload"} {
		t.Run(kind, func(t *testing.T) {
			a, p, old, calls := recoveryReview(t, kind)
			r := p.repair
			approveRecoveryTwice(a, p)
			waitForDrawer(t, a, "read-only recovery", func() bool { return r.job == nil && r.phase == repairResult })
			a.runUI(func() {
				if len(r.results) != 2 || calls.Load() != 1 || r.err != "" {
					t.Fatalf("recovery replayed or failed: %d %s %+v", calls.Load(), r.err, r.results)
				}
				for _, step := range r.results {
					if step.status != "success" || step.record.SessionID != p.conn.liveSession().SessionID() || step.record.TaskID == old.TaskID || step.record.OperationID == old.OperationID {
						t.Fatalf("wrong recovery scope: %+v", step)
					}
				}
			})
			records, err := a.store.ListRemediations(t.Context(), p.host.ID)
			if err != nil || len(records) != 3 || records[2].OperationID != old.OperationID {
				t.Fatal("wrong history after inspection", records, err)
			}
			if kind == "save" {
				if records[2].Status != "success" {
					t.Fatalf("verified file did not settle: %+v", records[2])
				}
			} else {
				if records[2].Status != "unknown" {
					t.Fatal("service status promoted an unconfirmed reload")
				}
				retry := old
				retry.TaskID, retry.OperationID, retry.SessionID, retry.Status = "new-task", "new-attempt", p.conn.liveSession().SessionID(), ""
				if err := a.store.BeginRemediation(t.Context(), p.host, retry); !errors.Is(err, store.ErrRemediationUnresolved) {
					t.Fatal("unresolved reload replayed", err)
				}
			}
			logs, err := a.store.ListAuditLogs(100)
			if err != nil {
				t.Fatal(err)
			}
			readTarget, readBackup := false, false
			for _, row := range logs {
				if strings.HasPrefix(row.EventType, "SFTP_") && row.EventType != "SFTP_DOWNLOAD" {
					t.Fatal("recovery wrote a file", row)
				}
				if row.EventType != "SFTP_DOWNLOAD" || row.BatchID != r.id || row.SessionID != p.conn.liveSession().SessionID() {
					continue
				}
				readTarget = readTarget || row.RemotePath == old.Path
				readBackup = readBackup || row.RemotePath == old.BackupPath
			}
			if !readTarget || kind == "save" && !readBackup {
				t.Fatal("missing live resource evidence", readTarget, readBackup)
			}
		})
	}
}

func TestRemediationRecoveryRevokesWaitingGuard(t *testing.T) {
	for _, event := range []string{"stop", "reconnect", "disable", "lock"} {
		t.Run(event, func(t *testing.T) {
			a, p, _, calls := recoveryReview(t, "reload")
			if err := a.store.SaveGuardRule(t.Context(), a.vault, store.GuardRule{Name: "review service", Pattern: "is-active", Action: "confirm"}); err != nil {
				t.Fatal(err)
			}
			r := p.repair
			approveRecoveryTwice(a, p)
			waitForDrawer(t, a, "service guard decision", func() bool { return r.guard != nil })
			live := p.conn.liveSession()
			a.runUI(func() {
				guard := r.guard
				switch event {
				case "stop":
					a.stopRemediation(p)
				case "reconnect":
					a.reconnectTab(p)
				case "disable":
					a.openAISettings()
					if a.aiSettings == nil {
						t.Fatal("AI settings did not open")
					}
					a.aiSettings.settings.Policy = ai.Disabled
					a.saveAISettings(a.aiSettings)
					if a.aiEnabled || p.repair != nil {
						t.Fatal("disabled AI retained a service approval")
					}
				case "lock":
					a.LockVault("test")
					if a.unlocked || p.repair != nil || r.id != "" || r.guard != nil || r.plan != nil || r.job != nil {
						t.Fatal("locked vault retained an operation")
					}
					a.unlockPass = "test-master-password"
					a.submitUnlock()
					if !a.unlocked || a.aiChat != nil || p.repair != nil {
						t.Fatal("unlock restored a task or retained its authority", a.unlockErr)
					}
				}
				a.confirmRemediation(p, r, guard, true)
			})
			if event == "stop" {
				waitForDrawer(t, a, "stopped verification", func() bool { return r.phase == repairResult && r.job == nil })
			} else if event == "reconnect" {
				waitForDrawer(t, a, "new connection cleared approval", func() bool { return p.status == "connected" && p.conn.liveSession() != live && p.repair == nil })
			}
			waitCond(t, 5*time.Second, func() bool {
				rows, err := a.store.ListRemediations(t.Context(), p.host.ID)
				return err == nil && len(rows) == 3 && rows[0].Status != "pending"
			}, "interrupted step audit")
			if calls.Load() != 0 {
				t.Fatal("stale approval submitted a command")
			}
			records, err := a.store.ListRemediations(t.Context(), p.host.ID)
			if err != nil || len(records) != 3 || records[0].Kind != "status" || records[0].Status == "pending" || records[0].Status == "success" || records[2].Status != "unknown" {
				t.Fatalf("cancelled step did not settle: %+v, %v", records, err)
			}
		})
	}
}

func TestRemediationRecoveryRequiresMatchingFiles(t *testing.T) {
	for _, change := range []string{"target", "backup"} {
		t.Run(change, func(t *testing.T) {
			a, p, old, calls := recoveryReview(t, "save")
			file := old.Path
			if change == "backup" {
				file = old.BackupPath
			}
			// An external edit after the review preserves both length and mtime.
			info, err := os.Stat(file)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte(strings.Repeat("x", int(info.Size()))), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(file, info.ModTime(), info.ModTime()); err != nil {
				t.Fatal(err)
			}
			r := p.repair
			approveRecoveryTwice(a, p)
			waitForDrawer(t, a, "conflicting recovery files", func() bool { return r.job == nil && r.phase == repairResult })
			records, err := a.store.ListRemediations(t.Context(), p.host.ID)
			if err != nil || len(records) != 2 || records[0].Kind != "inspect" || records[0].Status == "success" || records[1].Status != "unknown" || calls.Load() != 0 {
				t.Fatalf("conflict settled a write or continued the plan: %+v, %v", records, err)
			}
		})
	}
}
