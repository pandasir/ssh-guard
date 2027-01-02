package ai

import (
	"slices"
	"time"

	"ssh-guard/internal/sshproxy"
)

// One authorized time slot. Host and ID are task-local aliases, At records
// collection time, and [Start, End) describes the data interval or the
// scheduled slot for a point measurement. Source and Definition stay local.
type ObservationSample struct {
	ID, Host, Check, Status     string
	Version, Source, Definition string
	CPUReason                   string // missing first rate or reset, independent of memory
	At, Start, End, FirstError  time.Time
	Offset, EndOffset           int64
	Facts                       map[string]int64
}

type ObservationRules struct {
	CPU, Memory, ErrorPercent, MinRequests, Consecutive, Recovery int
	Interval                                                      time.Duration
}

type ObservationEvent struct {
	Host, Metric, FirstID, LastID string
	Started, Ended                time.Time
	Active                        bool
}

// One report is scoped to a single approved plan revision. Start precedes
// Release only when the user explicitly authorized a pre-release baseline.
type ObservationReport struct {
	Hosts, Checks       []string
	Samples             []ObservationSample
	Events              []ObservationEvent
	Start, Release, End time.Time
	Reason              string
}

type ObservationStats struct {
	Requests, Errors, HTTP502 int64
	Percent                   float64
	Count, Gaps               int
	Start, End, FirstError    time.Time
	Value, Reason             string
	Changed                   bool
}

type ObservationRow struct {
	Host, Metric, Reason, FirstID, LastID string
	Evidence                              []string
	Before, After                         ObservationStats
	definition, source                    string
}

type ObservationComparison struct {
	Metric                    string
	Valid, Total              int
	Rows                      []ObservationRow
	Requests, Errors, HTTP502 int64
	Percent                   float64
}

func observationMetrics(check string) []string {
	switch check {
	case "resources":
		return []string{"cpu_percent", "memory_percent"}
	case "service":
		return []string{"service_active", "version", "listen_port"}
	case "config":
		return []string{"config_port"}
	case "http":
		return []string{"http"}
	}
	return nil
}

func (s ObservationSample) issue(metric string) string {
	if s.Status == "" {
		return "missing"
	}
	if s.Status != "success" {
		return s.Status
	}
	if s.Facts["partial"] != 0 {
		return "incomplete"
	}
	if metric == "cpu_percent" && s.CPUReason != "" {
		return s.CPUReason
	}
	switch metric {
	case "version":
		if s.Version == "" {
			return "missing"
		}
		if !sshproxy.ValidObservationVersion(s.Version) || tokenValue.MatchString(s.Version) {
			return "invalid"
		}
	case "http":
		requests, ok := s.Facts["requests"]
		failures, hasErrors := s.Facts["http_5xx"]
		badGateway, has502 := s.Facts["http_502"]
		if !ok || !hasErrors || !has502 {
			return "incomplete"
		}
		if requests < 0 || requests > 1<<40 || failures < 0 || failures > requests || badGateway < 0 || badGateway > failures || s.Offset < 0 || s.EndOffset < s.Offset {
			return "invalid"
		}
		if !s.FirstError.IsZero() && (failures == 0 || s.FirstError.Before(s.Start) || !s.FirstError.Before(s.End)) {
			return "clock_skew"
		}
	default:
		value, ok := s.Facts[metric]
		if !ok {
			return "missing"
		}
		if !sshproxy.AgentFactAllowed(s.Check, metric, value) {
			return "invalid"
		}
	}
	return ""
}

func (s ObservationSample) firstErrorAt() time.Time {
	if s.Check == "http" && !s.FirstError.IsZero() {
		return s.FirstError
	}
	if s.Check != "http" && !s.At.Before(s.Start) && s.At.Before(s.End) {
		return s.At
	}
	return s.Start
}

// IncidentValues returns only the numeric fields that established this
// incident. A caller must also apply the user's per-field send selection.
func (s ObservationSample) IncidentValues(metric string) map[string]int64 {
	if !fleetHost.MatchString(s.Host) || !fleetEvidence.MatchString(s.ID) || !slices.Contains(observationMetrics(s.Check), metric) || s.issue(metric) != "" {
		return nil
	}
	switch metric {
	case "cpu_percent", "memory_percent", "service_active":
		return map[string]int64{metric: s.Facts[metric]}
	case "http":
		return map[string]int64{"requests": s.Facts["requests"], "http_5xx": s.Facts["http_5xx"], "http_502": s.Facts["http_502"]}
	}
	return nil
}
