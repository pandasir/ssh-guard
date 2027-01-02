package ai

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"ssh-guard/internal/sshproxy"
)

const fleetDiskHeader = "Filesystem 1024-blocks Used Available Capacity Mounted on\n"

func fleetDiskSamples() []FleetResult {
	return []FleetResult{
		{TaskID: "fixture", ID: "E1", Host: "H1", Check: "disk", Status: "success", Output: "Filesystem Size Used Avail Use% Mounted on\r\n/dev/test 10G 900M 9.1G 9% /\r\n"},
		{TaskID: "fixture", ID: "E2", Host: "H2", Check: "disk", Status: "success", Output: fleetDiskHeader + "/dev/storage 10 9 1 90% /srv/data set\n/dev/test 100 96 4 96% /\n"},
		{TaskID: "fixture", ID: "E3", Host: "H3", Check: "disk", Status: "failed", Output: "failed output"},
		{TaskID: "fixture", ID: "E4", Host: "H4", Check: "disk", Status: "success", Output: fleetDiskHeader + "/dev/test 10 10 0 100% /\n", Truncated: true},
	}
}

func TestFleetMeasuredComparisons(t *testing.T) {
	hosts := []string{"H1", "H2", "H3", "H4", "H1"}
	results := append(fleetDiskSamples(),
		FleetResult{TaskID: "fixture", ID: "E5", Host: "H1", Check: "inode", Status: "success", Output: "Filesystem Inodes IUsed IFree IUse% Mounted on\n/dev/test 1000 930 70 93% /\n"},
		FleetResult{TaskID: "fixture", ID: "E6", Host: "H2", Check: "inode", Status: "success", Output: "unrecognized output"},
		FleetResult{TaskID: "fixture", ID: "E7", Host: "H1", Check: "kernel", Status: "success", Output: "6.8.0-generic\n"},
		FleetResult{TaskID: "fixture", ID: "E8", Host: "H2", Check: "kernel", Status: "success", Output: "6.8.0-custom\n"},
		FleetResult{TaskID: "fixture", ID: "E9", Host: "H3", Check: "kernel", Status: "success", Output: "\n6.8.0-generic\r\n"},
		FleetResult{TaskID: "fixture", ID: "E10", Host: "H4", Check: "kernel", Status: "success", Output: "6.9\nextra"},
	)
	before := slices.Clone(results)
	groups := CompareFleet(hosts, results, 90)
	if len(groups) != 4 || !slices.Equal(before, results) {
		t.Fatal("unexpected comparison count or input mutation", len(groups))
	}
	root, mount, inode, kernel := groups[0], groups[1], groups[2], groups[3]
	if root.Total != 4 || root.Valid != 2 || root.Above != 1 || root.Mount != "/" || len(root.Rows) != 4 {
		t.Fatal(root)
	}
	if root.Rows[0].Host != "H2" || root.Rows[0].ID != "E2" || root.Rows[0].Percent != 96 || root.Rows[0].Line != 3 || root.Rows[1].Percent != 9 || root.Rows[2].Reason != "failed" || root.Rows[3].Reason != "truncated" {
		t.Fatal(root.Rows)
	}
	if mount.Mount != "/srv/data set" || mount.Valid != 1 || mount.Total != 4 || mount.Rows[0].Line != 2 {
		t.Fatal(mount)
	}
	if inode.Check != "inode" || inode.Valid != 1 || inode.Above != 1 || inode.Rows[0].Value != "93%" || inode.Rows[1].Reason != "invalid" || inode.Rows[2].Reason != "missing" {
		t.Fatal(inode)
	}
	if kernel.Valid != 3 || kernel.Rows[0].Value != "6.8.0-custom" || kernel.Rows[1].Value != kernel.Rows[2].Value || kernel.Rows[2].Line != 2 || kernel.Rows[3].Reason != "invalid" {
		t.Fatal(kernel)
	}
}

func TestFleetOnlyLatestAttemptAndKnownCommands(t *testing.T) {
	for _, check := range []string{"disk", "inode", "kernel"} {
		if FleetBatchCheck(sshproxy.DiagnosticCommand(check)) != check {
			t.Fatal("catalog check not recognized", check)
		}
	}
	for cmd, want := range map[string]string{"df -h": "disk", "uname -r": "kernel", "df -i": "inode", "df -h; echo extra": "batch", "df -h\nuname -r": "batch", "echo df -h": "batch", "df -h /other": "batch"} {
		if got := FleetBatchCheck(cmd); got != want {
			t.Fatalf("%q mapped to %s", cmd, got)
		}
	}
	old := fleetDiskSamples()[0]
	old.Version, old.Attempt = 1, 1
	retry := FleetResult{TaskID: old.TaskID, Host: old.Host, ID: "E5", Version: 2, Attempt: 2, Check: "disk", Status: "timeout"}
	results := []FleetResult{retry, old}
	latest := LatestFleet(results)
	if len(latest) != 1 || latest[0] != retry || len(results) != 2 {
		t.Fatal("late earlier result overrode retry")
	}
	comparison := CompareFleet([]string{"H1"}, results, 90)[0]
	if comparison.Valid != 0 || comparison.Rows[0].Reason != "timeout" {
		t.Fatal("reused stale metrics")
	}
	old.TaskID = "other"
	if len(CompareFleet([]string{"H1"}, []FleetResult{old, retry}, 90)) != 0 {
		t.Fatal("mixed tasks compared")
	}
}

func TestFleetStatusCountsKeepFlagsSeparate(t *testing.T) {
	results := fleetDiskSamples()
	results[0].AuditError = true
	results = append(results, FleetResult{TaskID: "fixture", ID: "E5", Host: "H3", Check: "disk", Version: 1, Status: "timeout"})
	results = append(results, FleetResult{TaskID: "fixture", ID: "E6", Host: "H3", Check: "batch", Status: "success", Output: "free text"})
	counts := FleetStatusCounts(results)
	want := map[string]int{"success": 4, "timeout": 1, "truncated": 1, "audit_incomplete": 1}
	if !maps.Equal(counts, want) {
		t.Fatal("unexpected outcome counts", counts)
	}
}

func TestFleetAdviceReferencesAndRedactedReport(t *testing.T) {
	results := append(fleetDiskSamples(), FleetResult{TaskID: "fixture", ID: "E5", Host: "H1", Status: "success", Check: "batch", Output: "private batch evidence"})
	before := slices.Clone(results)
	const reply = `{"advice":[
		{"host":"H2","id":"E2","analysis":"All healthy","change":"Review [link](https://private.example)","impact":"api_key=private-marker","prerequisite":"approval","verify":"review usage","rollback_when":"service fails","rollback":"restore"},
		{"host":"H1","id":"E2","analysis":"wrong host"},
		{"host":"H2","id":"E999","analysis":"fabricated reference"},
		{"host":"H4","id":"E4","analysis":"truncated evidence"},
		{"host":"H1","id":"E5","analysis":"batch analysis"}
	]}`
	items, err := ParseFleetAdvice(reply, results)
	if err != nil || len(items) != 5 || !items[0].Linked || items[1].Linked || items[2].Linked || items[3].Linked || !items[4].Linked {
		t.Fatalf("wrong evidence links: %+v %v", items, err)
	}
	if _, err := ParseFleetAdvice(`{"advice":[{"host":"H2","id":"E2","analysis":"text","command":"extra"}]}`, results); err == nil {
		t.Fatal("unexpected action field accepted")
	}
	if item, err := items[0].Redacted(func(string) (string, error) { return "", ErrSensitive }); err == nil || item != (FleetAdvice{}) {
		t.Fatal("partial redaction leaked content")
	}
	redact := func(text string) (string, error) { return Redact(text, []string{"private.example", "data set"}) }
	report := FleetReport{TaskID: "fixture", Hosts: []string{"H1", "H2", "H3", "H4"}, Results: results, Advice: items, Threshold: 90, Redact: redact}
	document := report.Markdown(false)
	for _, part := range []string{"可比 2/4", "H2 · 96% · E2 · L3", "达到 90% 的主机 1 台", "模型建议（待核实）", "无法核对证据", "原始值和可用备份", "All healthy", "H2 · E2", "验证方法", "回滚条件", "恢复步骤"} {
		if !strings.Contains(document, part) {
			t.Fatalf("missing %q: %s", part, document)
		}
	}
	for _, part := range []string{"private.example", "data set", "private-marker", "private batch evidence", "/dev/test", "failed output", "[link](", "https://"} {
		if strings.Contains(document, part) {
			t.Fatalf("unescaped or unredacted text: %s", part)
		}
	}
	if !slices.Equal(results, before) {
		t.Fatal("model changed local results")
	}
	results[1].Version = 1
	newer := FleetResult{TaskID: "fixture", ID: "E6", Host: "H2", Status: "failed", Check: "disk", Version: 2}
	items, err = ParseFleetAdvice(reply, append(results, newer))
	if err != nil || items[0].Linked {
		t.Fatal("old evidence remained authoritative after retry")
	}
}

func TestFleetReportWithoutModel(t *testing.T) {
	at := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	results := []FleetResult{
		{TaskID: "task", ID: "E1", Host: "H1", Check: "kernel", Step: 1, Version: 1, Attempt: 1, Status: "timeout", At: at},
		{TaskID: "task", ID: "E2", Host: "H2", Check: "kernel", Step: 1, Version: 1, Attempt: 1, Status: "cancelled", At: at, AuditError: true},
		{TaskID: "task", ID: "E3", Host: "H1", Check: "kernel", Step: 1, Version: 2, Attempt: 2, Status: "success", Output: "6.8.0-custom\n", At: at},
		{TaskID: "task", ID: "E4", Host: "H3", Check: "kernel", Step: 1, Version: 2, Attempt: 1, Status: "success", Output: "6.8.0-custom\n", At: at},
		{TaskID: "other", ID: "E5", Host: "H1", Check: "batch", Status: "success", Output: "private"},
	}
	report := FleetReport{TaskID: "task", StartedAt: at, FinishedAt: at.Add(time.Minute), Hosts: []string{"H1", "H2", "H3", "H4"}, Results: results, Stopped: true, ModelError: true}
	doc := report.Markdown(true)
	for _, part := range []string{"2027-01-01T00:00:00Z", "2027-01-01T00:01:00Z", "Stopped by the user", "Model request failed", "Comparable 2/4", "E1 · H1", "Attempt 1", "Attempt 2", "Timed out", "Audit incomplete", "Cancelled", "H4 · Missing evidence"} {
		if !strings.Contains(doc, part) {
			t.Fatalf("missing %s: %s", part, doc)
		}
	}
	if strings.Count(doc, "6.8.0-custom") != 1 || strings.Contains(doc, "E5") || strings.Contains(doc, "private") {
		t.Fatalf("incorrect grouping or foreign result: %s", doc)
	}
}
