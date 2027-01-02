package desktopui

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"github.com/pkg/sftp"
	sshfx "github.com/pkg/sftp/v2/encoding/ssh/filexfer"
	"golang.org/x/crypto/ssh"
)

// Each verified peer serves the same two absolute names from an independent
// in-memory filesystem. No fixture can access the workstation's filesystem.
func observationFleetFiles(t *testing.T, scope sshproxy.ObservationScope, configPort int, access string) sftp.Handlers {
	t.Helper()
	files := sftp.InMemHandler()
	config := fmt.Sprintf("upstream api {\n server 127.0.0.1:%d; # service=%s\n}\n# private-config\n", configPort, scope.Service)
	for name, data := range map[string]string{scope.ConfigPath: config, scope.LogPath: access} {
		req := sftp.NewRequest("Put", name)
		req.Flags = uint32(sshfx.FlagWrite | sshfx.FlagCreate | sshfx.FlagExclusive)
		file, err := files.FilePut.Filewrite(req)
		if err != nil {
			t.Fatal(err)
		}
		if n, err := file.WriteAt([]byte(data), 0); err != nil || n != len(data) {
			t.Fatalf("fixture %s: %d, %v", name, n, err)
		}
	}
	return files
}

func TestObservationFleetReleaseAndInvestigation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("in-memory SFTP server needs POSIX file identities")
	}
	if err := terminal.Load(); err != nil {
		t.Fatal(err)
	}
	app := newUnlockedTestApp(t)
	var modelCalls, dials, commands, reads atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		modelCalls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer model.Close()
	settings := enableTestAI(t, app, model.URL)
	secret, err := app.vault.EncryptSecret([]byte("fixture"))
	if err != nil {
		t.Fatal(err)
	}
	writer := testCredentialWriter(t, app)
	start := time.Now().UTC().Truncate(time.Second).Add(-2 * time.Minute)
	scope := sshproxy.ObservationScope{Service: "api-b", Route: "/api/orders", ConfigPath: "/upstreams.conf", LogPath: "/access.log"}
	line := func(second, status int) string {
		return fmt.Sprintf("%s status=%d service=api-b route=/api/orders upstream=127.0.0.1:8102 message=private-log\n", start.Add(time.Duration(second)*time.Second).Format(time.RFC3339), status)
	}
	servers := make(map[string]*testSSHServer)
	var hosts []store.Host
	for i := range 4 {
		server := newTestSSHServer(t, "fixture")
		version, configPort := "1.4.2", 8102
		log := line(3, 200) + line(35, 200)
		switch i {
		case 1:
			log = line(36, 200) // no requests during this host's first interval
		case 2:
			version, configPort = "1.3.9", 8002
			log = strings.Replace(line(5, 502), ":8102", ":8002", 1) + line(12, 200) + line(37, 200)
		case 3:
			log = strings.Repeat(line(36, 200), 1000) // cannot bound either window
		}
		files := observationFleetFiles(t, scope, configPort, log)
		server.sftpHandler = func(ch ssh.Channel) {
			reads.Add(1)
			rs := sftp.NewRequestServer(ch, files)
			_ = rs.Serve()
		}
		server.execOutput = func(cmd string) string {
			commands.Add(1)
			if !strings.Contains(cmd, "systemctl show") || !strings.Contains(cmd, "unit='api-b.service'") || strings.Contains(cmd, "reload --") || strings.Contains(cmd, "restart --") {
				t.Errorf("unexpected service check %q", cmd)
			}
			return "Id=api-b.service\nLoadState=loaded\nActiveState=active\nMainPID=422\nListenPort=8102\nVersion=" + version + "\n"
		}
		h := store.Host{Name: fmt.Sprintf("api-%c", 'A'+i), Address: fmt.Sprintf("node-%d.example", i), Port: 22, Username: "ops", AuthType: store.AuthPassword, EncSecretDEK: secret.EncDEK, EncSecretData: secret.EncSecret}
		servers[net.JoinHostPort(h.Address, "22")] = server
		h.ID, err = writer.CreateHost(&h)
		if err != nil {
			t.Fatal(err)
		}
		h.KnownHostFP = ssh.FingerprintSHA256(server.pubKey)
		pin := &store.KnownHost{HostID: h.ID, KeyType: server.pubKey.Type(), Fingerprint: h.KnownHostFP, PublicKeyBase64: base64.StdEncoding.EncodeToString(server.pubKey.Marshal())}
		if err := app.store.UpsertKnownHost(pin); err != nil {
			t.Fatal(err)
		}
		hosts = append(hosts, h)
	}
	app.dialConnFn = func(ctx context.Context, addr string) (net.Conn, error) {
		server := servers[addr]
		if server == nil {
			return nil, errors.New("unrecognized observation target")
		}
		dials.Add(1)
		return server.dial(ctx, addr)
	}
	if err := app.loadHosts(); err != nil {
		t.Fatal(err)
	}
	// Start on A; C already has its own interactive session. B and D are
	// sampled through verified background transports without a terminal.
	var paneA, paneC *SessionTab
	for _, i := range []int{2, 0} {
		app.runUI(func() { app.connectHost(hosts[i].ID) })
		waitForDrawer(t, app, "connected fleet pane", func() bool {
			p := app.activeSessionTab()
			return p != nil && p.host.ID == hosts[i].ID && p.status == "connected"
		})
		if i == 0 {
			paneA = app.activeSessionTab()
		} else {
			paneC = app.activeSessionTab()
		}
	}
	var targets []fleetTarget
	for i, h := range hosts {
		var live *sshproxy.LiveSession
		if i == 0 {
			live = paneA.conn.liveSession()
		} else if i == 2 {
			live = paneC.conn.liveSession()
		}
		target, err := app.bindFleetTarget(fmt.Sprintf("H%d", i+1), h, live)
		if err != nil {
			t.Fatal(err)
		}
		targets = append(targets, target)
	}
	source, err := app.observationSources(targets, settings.Revision)
	if err != nil {
		t.Fatal(err)
	}
	form := defaultObservationForm("观察 1 分钟的服务版本、上游配置和 HTTP 错误率")
	form.scope, form.minimum, form.consecutive = scope, "1", "1"
	d := app.newObservation(source, settings, form)
	app.previewObservation(d)
	if d.review == nil || d.review.count != 24 || commands.Load() != 0 || reads.Load() != 0 || dials.Load() != 2 || modelCalls.Load() != 0 {
		t.Fatalf("unexpected preflight: %+v, %s", d.review, d.err)
	}
	// Advance only the scheduler clock. The actual SSH and SFTP calls use
	// fresh real deadlines and the same reviewed plan and quota as the UI.
	task := app.newObservationTask(source, *d.review, "observation-release", start)
	d.task, d.review = task, nil
	app.observations = append(app.observations, d)
	defer app.closeObservation(d)
	var cursors [4]map[string]*sshproxy.ObservationCursor
	for i := range cursors {
		cursors[i] = make(map[string]*sshproxy.ObservationCursor)
	}
	collect := func(now time.Time) ai.ObservationReport {
		t.Helper()
		point, reason := task.timeline.take(now, false)
		if point.skip != "" || point.number == 0 || reason != "" {
			t.Fatalf("bad slot %+v %s", point, reason)
		}
		groups := task.rowsLocked(point)
		ctx, cancel := context.WithTimeout(task.ctx, observationTimeout)
		defer cancel()
		var workers sync.WaitGroup
		for i, rows := range groups {
			workers.Go(func() { task.collectHost(ctx, i, point, rows, cursors[i]) })
		}
		workers.Wait()
		return task.snapshot(now).report
	}
	compare := func(report ai.ObservationReport, metric string) ai.ObservationComparison {
		t.Helper()
		for _, c := range report.Comparisons() {
			if c.Metric == metric {
				return c
			}
		}
		t.Fatalf("missing %s comparison", metric)
		return ai.ObservationComparison{}
	}
	collect(start)
	second := start.Add(30 * time.Second)
	first := compare(collect(second), "http")
	if first.Valid != 2 || first.Total != 4 || first.Rows[1].Reason != "no_traffic" || !strings.Contains(first.Rows[1].Text(false), "待验证") || first.Rows[3].Reason != "truncated" {
		t.Fatalf("bad initial coverage: %+v", first)
	}
	end := start.Add(time.Minute)
	collect(end)
	task.finishLocked(end, "completed")
	report := task.snapshot(end).report
	traffic := compare(report, "http")
	c := traffic.Rows[2]
	if traffic.Valid != 3 || traffic.Total != 4 || traffic.Requests != 6 || traffic.Errors != 1 || traffic.HTTP502 != 1 || c.After.HTTP502 != 1 || c.After.Requests != 3 || !c.After.FirstError.Equal(start.Add(5*time.Second)) {
		t.Fatalf("wrong traffic attribution: %+v", traffic)
	}
	if len(c.Evidence) != 2 || c.FirstID != first.Rows[2].FirstID || c.LastID == c.FirstID || !slices.ContainsFunc(report.Samples, func(s ai.ObservationSample) bool {
		return s.ID == c.FirstID && s.Host == "H3" && s.Check == "http" && s.Facts["http_502"] == 1 && s.Start.Equal(start) && s.End.Equal(second)
	}) {
		t.Fatal("a later result replaced C's first failure")
	}
	for metric, want := range map[string][3]string{"version": {"1.4.2", "1.4.2", "1.3.9"}, "config_port": {"8102", "8102", "8002"}, "listen_port": {"8102", "8102", "8102"}} {
		comparison := compare(report, metric)
		for i, value := range want {
			if comparison.Rows[i].After.Value != value || comparison.Rows[i].FirstID == "" {
				t.Fatalf("%s missing or wrong: %+v", metric, comparison)
			}
		}
	}
	// C only has evidence before this narrower comparison period, D is
	// still truncated. The remaining two hosts are directly comparable.
	narrow := report
	narrow.Start, narrow.Release = second, second
	narrow.Samples = slices.DeleteFunc(slices.Clone(report.Samples), func(s ai.ObservationSample) bool { return s.Host == "H3" && !s.Start.Before(second) })
	partial := compare(narrow, "http")
	if partial.Valid != 2 || partial.Rows[2].Reason != "window" || partial.Rows[3].Reason != "truncated" || partial.Requests != 2 || partial.Errors != 0 {
		t.Fatalf("cross-window evidence counted: %+v", partial)
	}
	if commands.Load() != 8 || reads.Load() != 16 || modelCalls.Load() != 0 || strings.Contains(report.Markdown(false), "private-") {
		t.Fatal("unexpected collection or raw data in summary", commands.Load(), reads.Load())
	}
	before := dials.Load()
	d.host, d.reference, d.selected = "H3", "H1", c.FirstID
	view := ui.NewTester(app.View, 1280, 870)
	view.Frame()
	if _, ok := view.Find(c.FirstID); !ok {
		t.Fatal("failed to locate C evidence", view.Texts())
	}
	clickNavigation(t, view, "深入排查")
	view.Frame()
	chat := app.aiChat
	if chat == nil || !chat.diagnose || chat.pane != paneC || app.activeSessionTab() != paneC || chat.request != nil || chat.review != nil || len(chat.attachments.items) != 1 || paneC.agent != nil || paneC.repair != nil {
		t.Fatal("investigate should open only a single-host draft", d.err, view.Texts())
	}
	reference := chat.attachments.items[0]
	if reference.comparison != source || !strings.Contains(reference.text, "H3") || !strings.Contains(reference.text, "H1") || !strings.Contains(reference.text, "502 1") || strings.Contains(reference.text, "H2") || strings.Contains(reference.text, "private-") {
		t.Fatal("lost target or reference scope", reference.text)
	}
	if dials.Load() != before || commands.Load() != 8 || reads.Load() != 16 || modelCalls.Load() != 0 {
		t.Fatal("investigate dispatched a remote operation")
	}
}
