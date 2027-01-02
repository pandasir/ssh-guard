package ai

import (
	"cmp"
	"slices"
	"strconv"
	"time"
)

type observationStream struct{ host, check string }

// Validate the fixed list of aliases before looking at evidence. Keep one
// copy of each attempt across all streams, including failed attempts.
func (r ObservationReport) selected() ([]string, []string, []ObservationSample) {
	var hosts, checks []string
	selected := make(map[string]bool)
	for _, host := range r.Hosts {
		if !selected[host] && fleetHost.MatchString(host) {
			hosts = append(hosts, host)
			selected[host] = true
		}
	}
	for _, check := range r.Checks {
		if observationMetrics(check) != nil && !slices.Contains(checks, check) {
			checks = append(checks, check)
		}
	}
	seen := make(map[string]bool)
	var samples []ObservationSample
	for _, s := range r.Samples {
		if !selected[s.Host] || !fleetEvidence.MatchString(s.ID) || seen[s.ID] || !slices.Contains(checks, s.Check) {
			continue
		}
		seen[s.ID] = true
		samples = append(samples, s)
	}
	slices.SortStableFunc(samples, func(a, b ObservationSample) int { return cmp.Or(a.Start.Compare(b.Start), a.End.Compare(b.End)) })
	return hosts, checks, samples
}

func (r ObservationReport) Comparisons() []ObservationComparison {
	hosts, checks, samples := r.selected()
	streams := make(map[observationStream][]ObservationSample)
	for _, s := range samples {
		key := observationStream{s.Host, s.Check}
		streams[key] = append(streams[key], s)
	}
	if r.Release.IsZero() {
		r.Release = r.Start
	}
	var comparisons []ObservationComparison
	for _, check := range checks {
		for _, metric := range observationMetrics(check) {
			group := ObservationComparison{Metric: metric, Total: len(hosts)}
			for _, host := range hosts {
				series := streams[observationStream{host, check}]
				group.Rows = append(group.Rows, r.compareHost(host, metric, series))
			}
			group.summarize()
			comparisons = append(comparisons, group)
		}
	}
	return comparisons
}

type observationPeriod struct {
	ObservationStats
	definition, source            string
	firstID, firstErrorID, lastID string
	cursor                        time.Time
	offset                        int64
}

func (p *observationPeriod) gap(reason string) {
	p.Gaps++
	if p.Reason == "" {
		p.Reason = reason
	}
}

// Only non-overlapping half-open intervals contribute to totals. Repeated
// cursor data under a different evidence ID must not count as new traffic.
func (p *observationPeriod) add(metric string, s ObservationSample) {
	if !s.End.After(s.Start) {
		p.gap("window")
		return
	}
	if !p.cursor.IsZero() {
		if !s.End.After(p.cursor) {
			return
		}
		if s.Start.Before(p.cursor) {
			p.gap("overlap")
			return
		}
		if s.Start.After(p.cursor) {
			p.gap("incomplete")
		}
	}
	p.cursor = s.End
	if issue := s.issue(metric); issue != "" {
		// The first resource read establishes the CPU counter. Its memory
		// reading remains usable, as do subsequent complete CPU intervals.
		if metric == "cpu_percent" && p.Count == 0 && (issue == "missing" || issue == "no_baseline") && s.issue("memory_percent") == "" {
			p.Reason = "no_baseline"
			return
		}
		p.gap(issue)
		return
	}
	if p.Count > 0 && (p.definition != s.Definition || p.source != s.Source) {
		p.gap("definition")
		return
	}
	if metric == "http" && s.EndOffset > 0 {
		if s.Offset < p.offset {
			p.gap("reset")
			return
		}
		p.offset = s.EndOffset
	}
	if p.Count == 0 {
		if p.Reason == "no_baseline" && p.Gaps == 0 {
			p.Reason = ""
		}
		p.Start, p.firstID, p.definition, p.source = s.Start, s.ID, s.Definition, s.Source
	}
	p.End, p.lastID = s.End, s.ID
	p.Count++
	switch metric {
	case "http":
		p.Requests += s.Facts["requests"]
		p.Errors += s.Facts["http_5xx"]
		p.HTTP502 += s.Facts["http_502"]
		if s.Facts["http_5xx"] > 0 && p.FirstError.IsZero() {
			p.FirstError, p.firstErrorID = s.firstErrorAt(), s.ID
		}
	case "cpu_percent", "memory_percent":
		p.Percent += float64(s.Facts[metric])
	default:
		value := strconv.FormatInt(s.Facts[metric], 10)
		if metric == "version" {
			value = s.Version
		}
		if p.Count > 1 && p.Value != value {
			p.Changed = true
		}
		p.Value = value
		if metric == "service_active" && value == "0" && p.FirstError.IsZero() {
			p.FirstError, p.firstErrorID = s.firstErrorAt(), s.ID
		}
	}
}

func (p *observationPeriod) finish(metric string, start, end time.Time, absent string) {
	if p.Count == 0 {
		if p.Reason == "" {
			p.Reason = absent
		}
		return
	}
	if p.Gaps == 0 && ((!start.IsZero() && p.Start.After(start) && metric != "cpu_percent") || !end.IsZero() && p.End.Before(end)) {
		p.gap("incomplete")
	}
	switch metric {
	case "http":
		if p.Requests > 0 {
			p.Percent = 100 * float64(p.Errors) / float64(p.Requests)
		} else if p.Reason == "" {
			p.Reason = "no_traffic"
		}
	case "cpu_percent", "memory_percent":
		p.Percent /= float64(p.Count)
	}
}

func (r ObservationReport) compareHost(host, metric string, samples []ObservationSample) ObservationRow {
	row := ObservationRow{Host: host, Metric: metric}
	var before, after observationPeriod
	absent := "missing"
	for _, s := range samples {
		if s.Status == "baseline" {
			continue
		}
		if s.Start.Before(r.Start) || !r.End.IsZero() && s.End.After(r.End) {
			absent = "window"
			continue
		}
		row.Evidence = append(row.Evidence, s.ID)
		switch {
		case !s.End.After(r.Release):
			before.add(metric, s)
		case !s.Start.Before(r.Release):
			after.add(metric, s)
		default:
			// Counts spanning a release cannot be proportionally divided.
			before.gap("window")
			after.gap("window")
		}
	}
	before.finish(metric, r.Start, r.Release, "no_baseline")
	end := r.End
	if r.Reason == "" && metric == "http" {
		// The open HTTP interval will only be measured at the next tick.
		end = time.Time{}
	}
	after.finish(metric, r.Release, end, absent)
	if before.Count > 0 && after.Count > 0 && (before.definition != after.definition || before.source != after.source) {
		before.Reason = "definition"
	}
	if metric == "http" && before.offset > 0 && after.Count > 0 && before.source == after.source && after.offset > 0 && after.offset <= before.offset && after.Requests > 0 {
		after.gap("reset")
	}
	row.Before, row.After = before.ObservationStats, after.ObservationStats
	row.definition, row.source = after.definition, after.source
	row.Reason = after.Reason
	row.FirstID = cmp.Or(after.firstErrorID, after.firstID)
	row.LastID = after.lastID
	for _, event := range r.Events {
		if event.Host == host && event.Metric == metric && !event.Started.Before(r.Release) && (row.After.FirstError.IsZero() || event.Started.Before(row.After.FirstError)) && slices.Contains(row.Evidence, event.FirstID) {
			row.FirstID = event.FirstID
			row.After.FirstError = event.Started
		}
	}
	if len(row.Evidence) > 0 && row.FirstID == "" {
		row.FirstID = row.Evidence[0]
		row.LastID = row.Evidence[len(row.Evidence)-1]
	}
	return row
}

// A comparison only includes hosts with the same definition and coverage.
// Choose the largest comparable set; ties follow the original host order.
func (c *ObservationComparison) summarize() {
	type coverage struct {
		definition string
		start, end time.Time
	}
	key := func(row ObservationRow) coverage {
		return coverage{row.definition, row.After.Start.UTC(), row.After.End.UTC()}
	}
	counts := make(map[coverage]int)
	for _, row := range c.Rows {
		if row.Reason == "" {
			counts[key(row)]++
		}
	}
	var chosen coverage
	for _, row := range c.Rows {
		if counts[key(row)] > counts[chosen] {
			chosen = key(row)
		}
	}
	used := make(map[string]bool)
	for i := range c.Rows {
		row := &c.Rows[i]
		switch {
		case row.Reason != "":
			continue
		case row.definition != chosen.definition:
			row.Reason = "definition"
		case key(*row) != chosen:
			row.Reason = "window"
		case c.Metric == "http" && row.source != "" && used[row.source]:
			row.Reason = "duplicate_source"
		default:
			c.Valid++
			used[row.source] = true
			c.Requests += row.After.Requests
			c.Errors += row.After.Errors
			c.HTTP502 += row.After.HTTP502
		}
	}
	if c.Requests > 0 {
		c.Percent = 100 * float64(c.Errors) / float64(c.Requests)
	}
}
