package desktopui

import (
	"encoding/base64"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"
)

func TestScriptPreviewAndHostResults(t *testing.T) {
	server := newTestSSHServer(t, "fixture")
	var executions atomic.Int32
	server.execOutput = func(command string) string {
		executions.Add(1)
		return command + "\ncomplete\n"
	}
	app, first := connectedFixture(t, server)
	second := first.host
	second.ID = 0
	second.Name = "worker2"
	second.Address = "127.0.0.2"
	id, err := testCredentialWriter(t, app).CreateHost(&second)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.store.UpsertKnownHost(&store.KnownHost{HostID: id, KeyType: server.pubKey.Type(), Fingerprint: ssh.FingerprintSHA256(server.pubKey), PublicKeyBase64: base64.StdEncoding.EncodeToString(server.pubKey.Marshal())}); err != nil {
		t.Fatal(err)
	}
	const script = "date\necho {{service}}"
	if _, err := app.store.SaveSnippet(t.Context(), app.vault, store.Snippet{Title: "check service", Scope: store.SnippetGlobal}, []byte(script)); err != nil {
		t.Fatal(err)
	}
	if err := app.store.SaveGuardRule(t.Context(), app.vault, store.GuardRule{Name: "review", Action: "confirm", Pattern: "^echo fixture-api$"}); err != nil {
		t.Fatal(err)
	}
	app.runUI(func() {
		if err := app.loadHosts(); err != nil {
			t.Error(err)
		}
		app.openSnippetPanel()
	})
	view := ui.NewTester(app.View, 960, 640)
	view.Frame()
	clickNavigation(t, view, "预览执行…")
	view.Frame()
	d := app.snippets.script
	if d == nil || len(d.targets) != 2 || d.command != script {
		t.Fatalf("script targets missing: %v", view.Texts())
	}
	clickNavigation(t, view, "填写 {{service}}")
	view.Type("fixture-api")
	view.Frame()
	clickNavigation(t, view, "worker2 · "+formatHostEndpoint(second))
	view.Frame()
	saveWorkspaceFrame(t, view, "script-targets.png")
	clickNavigation(t, view, "预览执行 (2)")
	waitForDrawer(t, app, "script review", func() bool { return !d.preparing })
	view.Frame()
	saveWorkspaceFrame(t, view, "script-preview.png")
	if executions.Load() != 0 || d.preview != "date\necho fixture-api" {
		t.Fatalf("unexpected preview %q: %v", d.preview, view.Texts())
	}
	clickNavigation(t, view, "确认放行并执行 (2)")
	waitForDrawer(t, app, "all script results", func() bool { return d.started && !d.running })
	view.Frame()
	saveWorkspaceFrame(t, view, "script-results.png")
	for _, target := range d.chosen {
		if target.result.Err != nil || !strings.Contains(target.result.Output, "complete") {
			t.Fatalf("%s: %+v", target.host.Name, target.result)
		}
	}
	if executions.Load() != 2 || len(app.tabs) != 1 {
		t.Fatal("batch did not execute once per host")
	}
	logs, err := app.store.ListAuditLogs(40)
	if err != nil {
		t.Fatal(err)
	}
	approvals := 0
	for _, log := range logs {
		if log.EventType == "OVERRIDE_CMD" {
			approvals++
		}
		if strings.Contains(log.Detail, "fixture-api") {
			t.Fatal("script input entered plaintext audit")
		}
	}
	if approvals != 2 {
		t.Fatalf("expected per-host approvals, got %d", approvals)
	}
	app.runUI(func() { app.LockVault("") })
	if app.snippets != nil {
		t.Fatal("script and results survived lock")
	}
}

func TestScriptGuardCoversEntireExpandedScript(t *testing.T) {
	app, tab := connectedFixture(t, newTestSSHServer(t, "fixture"))
	job := "rm -rf /"
	cmd := &scriptPanel{command: "echo ok\n{{job}}", params: map[string]*string{"{{job}}": &job}}
	text, err := cmd.expand()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sshproxy.PrepareScript(t.Context(), app.store, app.vault, tab.host, text); !errors.Is(err, sshproxy.ErrSnippetBlocked) {
		t.Fatalf("unsafe script accepted: %v", err)
	}
	if store.ValidateSnippetCommand([]byte(text)) == nil {
		t.Fatal("multi-line script was allowed as interactive input")
	}
	job = "printf '{{other}}'"
	if value, err := cmd.expand(); err != nil || value != "echo ok\nprintf '{{other}}'" {
		t.Fatalf("recursive replacement: %q %v", value, err)
	}
}
