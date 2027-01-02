package ai

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func confirmedMeta(id, project string, when int64) MemoryMeta {
	return MemoryMeta{ID: id, Project: project, Source: "diagnose", Revision: 1, At: time.Unix(when, 0).UTC(), Policy: LocalOnly,
		Origin: strings.Repeat("a", 64), Route: []int64{5, 8}, Groups: []int64{3, 0}}
}

func TestMemoryCandidatePreservesOnlyConfirmedFields(t *testing.T) {
	checks := []MemoryCheck{
		{Name: "log", Status: "success", Facts: map[string]int64{"http_502": 5, "upstream_port": 8002, "instance_match": 1, "first_502_unix": 55, "raw_log": 1}},
		{Name: "config", Status: "success", Facts: map[string]int64{"config_port": 8002, "instance_match": 1, "/etc/nginx/nginx.conf": 1}},
		{Name: "service", Status: "success", Facts: map[string]int64{"service_active": 1, "listen_port": 8102, "started_unix": 40, "instance_match": 1, "token=value": 1}},
		{Name: "resources", Status: "failed", Facts: map[string]int64{"cpu_percent": 75}},
		{Name: "history", Status: "success"}, {Name: "cat /etc/private", Status: "success"},
	}
	actions := []MemoryAction{{"save", "success"}, {"reload", "unknown"}, {"verify", "failed"}, {"/var/private/.ssh-guard-test.bak", "success"}}
	task := MemoryCandidate("api-b", checks, actions)
	task.MemoryMeta = confirmedMeta("t1", "orders", 50)
	checks[0].Facts["upstream_port"] = 80
	actions[0].Kind = "cancelled"
	if task.Symptom != "HTTP 502" || task.Hypothesis == "" || task.Note != "" || task.Verification != "failed" {
		t.Fatalf("incorrect historical summary: %+v", task)
	}
	if len(task.Checks) != 4 || task.Checks[0].Facts["upstream_port"] != 8002 || len(task.Checks[3].Facts) != 0 {
		t.Fatalf("unexpected checks: %+v", task.Checks)
	}
	if len(task.Actions) != 3 || task.Actions[1].Status != "unknown" || task.Actions[0].Kind != "save" {
		t.Fatalf("unexpected remediation actions: %+v", task.Actions)
	}
	m := HostMemory{Tasks: []MemoryTask{task}}
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"raw_log", "nginx.conf", "token=value", "/var/private", ".bak", "cat /etc", "history"} {
		if strings.Contains(string(data), secret) {
			t.Error("unexpected original data in summary", secret)
		}
	}
	m.Tasks[0].Verification = "success"
	if err := m.Validate(); !errors.Is(err, ErrMemory) {
		t.Fatal("edited verification contradicted the actual result")
	}
	if fresh := MemoryCandidate("api-b", checks, nil); fresh.Verification != "unverified" || fresh.Hypothesis != "" {
		t.Fatal("conflicting ports or absent verification promoted to prior result")
	}
	for _, status := range []string{"failed", "unknown", "unverified", "success"} {
		if got := MemoryCandidate("", nil, []MemoryAction{{Kind: "verify", Status: status}}); got.Verification != status {
			t.Errorf("verification %q became %q", status, got.Verification)
		}
	}
}

func TestMemoryRejectsUnsafeEdits(t *testing.T) {
	meta := confirmedMeta("f1", "orders", 20)
	for _, tc := range []struct{ kind, value string }{
		{"environment", "Authorization: Bearer example"}, {"environment", "sk-abcdefghijklmnop"},
		{"convention", "first\nsecond"}, {"convention", "-----BEGIN PRIVATE KEY-----"}, {"deployment", "docker compose up"},
		{"deployment", "sudo systemctl reload nginx"}, {"deployment", "git pull && make"}, {"convention", "echo ok"},
		{"environment", "+ server 127.0.0.1:8002;"}, {"deployment", "status=200 route=/api"},
		{"convention", "/srv/api"}, {"directory", "/tmp/../private"}, {"directory", "/backups/.ssh-guard-ABC.bak"},
		{"convention", "\x1b[31m"}, {"convention", strings.Repeat("文", 257)}, {"environment", "\xff"}, {"other", "unspecified"},
	} {
		m := HostMemory{Facts: []MemoryFact{{MemoryMeta: meta, Kind: tc.kind, Value: tc.value}}}
		if err := m.Validate(); err == nil {
			t.Errorf("accepted unsafe %s field", tc.kind)
		}
	}
	for _, tc := range []struct{ kind, value string }{{"directory", "/srv/app data"}, {"environment", "Ubuntu 24.04"}, {"deployment", "Docker Compose"}, {"convention", "发布后先检查上游健康"}} {
		m := HostMemory{Facts: []MemoryFact{{MemoryMeta: meta, Kind: tc.kind, Value: tc.value}}}
		if err := m.Validate(); err != nil {
			t.Fatalf("safe %s: %v", tc.kind, err)
		}
	}
	task := MemoryCandidate("", []MemoryCheck{{Name: "resources", Status: "success", Facts: map[string]int64{"cpu_percent": 35}}}, nil)
	task.MemoryMeta = meta
	for _, edit := range []func(*MemoryTask){
		func(t *MemoryTask) { t.Source = "shell" }, func(t *MemoryTask) { t.Policy = "invalid" },
		func(t *MemoryTask) { t.Route = nil }, func(t *MemoryTask) { t.Origin = "unknown" },
		func(t *MemoryTask) { t.Note = "token: private" }, func(t *MemoryTask) { t.Hypothesis = "cat /tmp/file" },
		func(t *MemoryTask) { t.Project = "dc\u202eprivate" }, func(t *MemoryTask) { t.Symptom = "a\x00b" },
		func(t *MemoryTask) {
			t.Checks = []MemoryCheck{{Name: "resources", Status: "success", Facts: map[string]int64{"cpu_percent": 110}}}
		},
	} {
		item := task
		edit(&item)
		m := HostMemory{Tasks: []MemoryTask{item}}
		if m.Validate() == nil {
			t.Fatalf("accepted unsafe metadata or edit: %+v", item)
		}
	}
	duplicate := HostMemory{Tasks: []MemoryTask{task, task}}
	if duplicate.Validate() == nil {
		t.Fatal("duplicate record IDs")
	}
}

func TestMatchMemoryProjectServiceSymptomAndRecency(t *testing.T) {
	m := HostMemory{
		Tasks: []MemoryTask{
			{MemoryMeta: confirmedMeta("t1", "orders", 10), Service: "api.service", Symptom: "HTTP 502"},
			{MemoryMeta: confirmedMeta("t2", "orders", 40), Service: "api.service", Symptom: "HTTP 502"},
			{MemoryMeta: confirmedMeta("t3", "portal", 25), Service: "api-v2", Symptom: "HTTP 502"},
		},
		Facts: []MemoryFact{
			{MemoryMeta: confirmedMeta("f1", "orders", 18), Kind: "directory", Value: "/srv/orders"},
			{MemoryMeta: confirmedMeta("f2", "unrelated", 98), Kind: "environment", Value: "Ubuntu"},
		},
	}
	for _, tc := range []struct {
		query string
		want  []string
	}{
		{"上次那个问题又出现了", []string{"t2", "t3", "f1"}},
		{"same issue again", []string{"t2", "t3", "f1"}},
		{"上次 DNS 异常又出现了", nil},
		{"API-v2 502 Ubuntu", []string{"t3"}},
		{"Orders 又出现 502", []string{"t2", "f1"}},
		{"API-v2 502", []string{"t3"}},
		{"HTTP 502", []string{"t2", "t3", "t1", "f1"}},
		{"检查本机的 Ubuntu 版本", []string{"f2"}},
		{"磁盘空间不足", nil}, {"", nil},
	} {
		if got := MatchMemory(m, tc.query); !slices.Equal(got, tc.want) {
			t.Errorf("%q: %v, want %v", tc.query, got, tc.want)
		}
	}
	if got := MatchMemory(HostMemory{}, "same problem again"); len(got) > 0 {
		t.Fatal("empty host matched another document")
	}
}
