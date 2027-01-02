package ai

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func observationTick(slot int) time.Time {
	return time.Date(2027, 1, 2, 11, 0, 0, 0, time.UTC).Add(time.Duration(slot) * time.Minute)
}

func observedSlot(id, host, check string, slot int, facts map[string]int64) ObservationSample {
	return ObservationSample{ID: id, Host: host, Check: check, Definition: check, Start: observationTick(slot), End: observationTick(slot + 1), At: observationTick(slot).Add(10 * time.Second), Status: "success", Facts: facts}
}

func observationTraffic(id, host string, slot int, requests, errors int64) ObservationSample {
	s := observedSlot(id, host, "http", slot, map[string]int64{"requests": requests, "http_5xx": errors, "http_502": errors})
	s.At = s.End
	if errors > 0 {
		s.FirstError = s.Start.Add(4 * time.Second)
	}
	return s
}

func TestObservationReleaseWindows(t *testing.T) {
	r := ObservationReport{Hosts: []string{"H1"}, Checks: []string{"http"}, Start: observationTick(0), Release: observationTick(1), End: observationTick(3), Reason: "completed"}
	before := observationTraffic("E1", "H1", 0, 100, 1)
	first := observationTraffic("E2", "H1", 1, 10, 2)
	last := observationTraffic("E3", "H1", 2, 190, 8)
	duplicate := first
	duplicate.ID = "E4"
	r.Samples = []ObservationSample{last, first, before, duplicate, first}
	comparison := r.Comparisons()[0]
	row := comparison.Rows[0]
	if comparison.Valid != 1 || row.Before.Percent != 1 || row.After.Percent != 5 || row.After.Requests != 200 || row.After.HTTP502 != 10 || row.After.Count != 2 {
		t.Fatalf("incorrect weighted change: %+v", comparison)
	}
	if row.FirstID != "E2" || row.LastID != "E3" || !row.After.FirstError.Equal(first.FirstError) || r.Samples[0].ID != "E3" {
		t.Fatal("lost chronological association", row)
	}
	for _, part := range []string{"1/100", "10/200", "+4 个百分点", "2027-01-02T11:01:04Z"} {
		if !strings.Contains(row.Text(false), part) {
			t.Errorf("missing %q in %q", part, row.Text(false))
		}
	}
	if !strings.Contains(r.Markdown(true), "+4 pp") {
		t.Fatal("missing percentage point change")
	}
	for _, reason := range []string{"clock_skew", "truncated", "rotated", "reset", "paused", "audit_incomplete"} {
		bad := last
		bad.Status = reason
		r.Samples = []ObservationSample{before, first, bad}
		c := r.Comparisons()[0]
		if c.Valid != 0 || c.Rows[0].After.Requests != 10 || c.Rows[0].Reason != reason || c.Rows[0].After.Gaps != 1 {
			t.Errorf("lost gap %s: %+v", reason, c)
		}
	}
	first.EndOffset, last.EndOffset = 150, 200
	last.Offset = 50
	r.Samples = []ObservationSample{before, first, last}
	if got := r.Comparisons()[0].Rows[0]; got.Reason != "reset" || got.After.Requests != 10 {
		t.Fatal("overlapping byte window was counted twice", got)
	}
}

func TestObservationFleetCoverageAndRedaction(t *testing.T) {
	r := ObservationReport{Hosts: []string{"H1", "H2", "H3", "H4"}, Checks: []string{"http", "service", "config"}, Start: observationTick(0), Release: observationTick(0), End: observationTick(1), Reason: "stopped"}
	for i, h := range r.Hosts {
		traffic := observationTraffic(fmt.Sprintf("E%d", i+1), h, 0, 190, 8)
		switch i {
		case 0:
			traffic = observationTraffic("E1", h, 0, 10, 2)
		case 2:
			traffic.Status = "truncated"
		case 3:
			traffic = observationTraffic("E4", h, -1, 500, 30)
		}
		traffic.Source = "/private/log/" + h
		service := observedSlot(fmt.Sprintf("E%d", i+5), h, "service", 0, map[string]int64{"service_active": 1, "listen_port": 8102})
		service.Version = "1.0.0"
		config := observedSlot(fmt.Sprintf("E%d", i+9), h, "config", 0, map[string]int64{"config_port": 8102})
		if i == 1 {
			service.Version = "v1.2.3-rc1"
			config.Facts["config_port"] = 8002
		}
		if i == 3 {
			service.Version = "raw-secret"
			config.Status = "arbitrary private text"
		}
		r.Samples = append(r.Samples, traffic, service, config)
	}
	groups := r.Comparisons()
	http := groups[0]
	if http.Total != 4 || http.Valid != 2 || http.Percent != 5 || http.Requests != 200 || http.Errors != 10 || http.Rows[2].Reason != "truncated" || http.Rows[3].Reason != "window" {
		t.Fatalf("wrong fleet coverage: %+v", http)
	}
	if groups[1].Valid != 4 || groups[2].Valid != 3 || groups[2].Rows[1].After.Value != "v1.2.3-rc1" || groups[4].Rows[1].After.Value != "8002" || groups[4].Rows[1].FirstID != "E10" {
		t.Fatalf("lost comparison: %+v", groups)
	}
	r.Samples = append(r.Samples, observationTraffic("E99", "H99", 0, 1000, 100))
	output := r.Markdown(false)
	for _, part := range []string{"可比 2/4", "用户已停止", "缺少基线", "E10", "8002", "v1.2.3-rc1", "时段不符"} {
		if !strings.Contains(output, part) {
			t.Errorf("missing %q", part)
		}
	}
	for _, part := range []string{"raw-secret", "/private", "H99", "E99", "arbitrary private text"} {
		if strings.Contains(output, part) {
			t.Errorf("non-exportable field present: %q", part)
		}
	}
	r.Samples[3].Source = r.Samples[0].Source
	if got := r.Comparisons()[0]; got.Valid != 1 || got.Requests != 10 || got.Rows[1].Reason != "duplicate_source" {
		t.Fatalf("double counting a shared feed: %+v", got)
	}
	r.Samples[3].Definition = "other service"
	if got := r.Comparisons()[0]; got.Valid != 1 || got.Rows[1].Reason != "definition" {
		t.Fatal("mixed measurement definitions", got)
	}
}

func TestObservationResourcesAndNoTraffic(t *testing.T) {
	r := ObservationReport{Hosts: []string{"H1"}, Checks: []string{"resources", "http"}, Start: observationTick(0), Release: observationTick(0), End: observationTick(2), Reason: "completed"}
	first := observedSlot("E1", "H1", "resources", 0, map[string]int64{"memory_percent": 40})
	first.CPUReason = "no_baseline"
	second := observedSlot("E2", "H1", "resources", 1, map[string]int64{"memory_percent": 60, "cpu_percent": 89})
	r.Samples = []ObservationSample{first, second, observationTraffic("E3", "H1", 0, 0, 0), observationTraffic("E4", "H1", 1, 0, 0)}
	groups := r.Comparisons()
	if groups[0].Valid != 1 || groups[0].Rows[0].After.Percent != 89 || groups[1].Rows[0].After.Percent != 50 || groups[2].Valid != 0 || !strings.Contains(groups[2].Rows[0].Text(false), "待验证") {
		t.Fatal(groups)
	}
	r.Samples[1].CPUReason = "reset"
	groups = r.Comparisons()
	if groups[0].Valid != 0 || groups[1].Valid != 1 || !strings.Contains(r.Samples[1].Text(true), "Counter reset") {
		t.Fatal("counter reset erased independent memory", groups)
	}
}

func TestObservationAlertsRecoveryAndPause(t *testing.T) {
	var tracker ObservationAlerts
	rules := ObservationRules{Interval: time.Minute, CPU: 90, Memory: 90, Consecutive: 2, Recovery: 2}
	var notifications []string
	for i, value := range []int64{98, 99, 97, -1, 98, 70, 97, 80, 50, 100, 98} {
		s := observedSlot(fmt.Sprintf("E%d", i+1), "H1", "resources", i, map[string]int64{"cpu_percent": value, "memory_percent": 90})
		if value < 0 {
			s.Status = "missed"
		}
		if i == 4 {
			tracker.Break()
		}
		for _, event := range tracker.Add(s, rules) {
			if event.Metric == "cpu_percent" {
				notifications = append(notifications, event.FirstID)
			}
		}
		if len(tracker.Add(s, rules)) != 0 {
			t.Fatal("duplicate alert")
		}
	}
	events := tracker.Events()
	if !slices.Equal(notifications, []string{"E1", "E10"}) || len(events) != 3 || events[0].Active || !events[1].Active || events[0].LastID != "E9" || events[2].LastID != "E11" {
		t.Fatalf("unexpected incidents: %+v", events)
	}
	events[0].Active = true
	if tracker.Events()[0].Active {
		t.Fatal("published events are mutable")
	}
}

func TestObservationAlertThresholds(t *testing.T) {
	var tracker ObservationAlerts
	rules := ObservationRules{Interval: time.Minute, ErrorPercent: 5, MinRequests: 10, Consecutive: 2, Recovery: 1}
	for i, n := range []int64{1, 20, 20, 20, 20} {
		if i == 2 {
			tracker.Break()
		}
		slot := i
		if i >= 3 {
			slot++
		}
		newEvents := tracker.Add(observationTraffic(fmt.Sprintf("E%d", i+1), "H1", slot, n, 1), rules)
		if i < 4 && len(newEvents) != 0 {
			t.Fatalf("threshold crossed at %d", i)
		}
	}
	if events := tracker.Events(); len(events) != 1 || events[0].FirstID != "E4" || !events[0].Started.Equal(observationTick(4).Add(4*time.Second)) {
		t.Fatal(events)
	}
	tracker.Add(observationTraffic("E7", "H1", 6, 0, 0), rules)
	if !tracker.Events()[0].Active {
		t.Fatal("zero traffic claimed recovery")
	}
	for i := range 2 {
		tracker.Add(observedSlot(fmt.Sprintf("E%d", i+8), "H2", "service", i, map[string]int64{"service_active": 0}), rules)
	}
	if events := tracker.Events(); len(events) != 2 || events[1].Metric != "service_active" || events[1].Host != "H2" {
		t.Fatal(events)
	}
}
