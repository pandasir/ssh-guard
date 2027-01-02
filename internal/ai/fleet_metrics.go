package ai

import (
	"cmp"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// FleetBatchCheck recognizes only a complete invocation in an already finished
// batch. The result selects a parser and never supplies executable text.
func FleetBatchCheck(command string) string {
	command = strings.TrimSpace(command)
	if strings.ContainsAny(command, "\r\n") {
		return "batch"
	}
	args := strings.Fields(command)
	if len(args) == 3 && args[0] == "LC_ALL=C" {
		args = args[1:]
	}
	if len(args) != 2 {
		return "batch"
	}
	switch args[0] {
	case "df", "/bin/df", "/usr/bin/df":
		switch args[1] {
		case "-h", "-P", "-Pk", "-Ph":
			return "disk"
		case "-i", "-Pi":
			return "inode"
		}
	case "uname", "/bin/uname", "/usr/bin/uname":
		if args[1] == "-r" {
			return "kernel"
		}
	}
	return "batch"
}

// LatestFleet preserves stable order and prevents a late callback for an old
// attempt from superseding a newer failure with stale measurements.
func LatestFleet(results []FleetResult) []FleetResult {
	type key struct{ task, host, check string }
	positions := make(map[key]int)
	var latest []FleetResult
	for _, result := range results {
		k := key{result.TaskID, result.Host, result.Check}
		pos, found := positions[k]
		if !found {
			positions[k] = len(latest)
			latest = append(latest, result)
			continue
		}
		prior := latest[pos]
		if cmp.Or(cmp.Compare(result.Version, prior.Version), cmp.Compare(result.Attempt, prior.Attempt), result.At.Compare(prior.At)) > 0 {
			latest[pos] = result
		}
	}
	return latest
}

// FleetStatusCounts counts each host/check once. Truncation and incomplete
// auditing are additional flags independent of the terminal status.
func FleetStatusCounts(results []FleetResult) map[string]int {
	counts := make(map[string]int)
	for _, result := range LatestFleet(results) {
		counts[result.Status]++
		if result.Truncated {
			counts["truncated"]++
		}
		if result.AuditError {
			counts["audit_incomplete"]++
		}
	}
	return counts
}

var (
	// GNU df -h and POSIX -Pk/-Pi all place the percentage immediately
	// before the absolute mount point. Keep embedded spaces in the path.
	usageRow      = regexp.MustCompile(`^\S+[ \t]+(?:[0-9]+(?:\.[0-9]+)?(?:[KMGTPEZY]i?B?|B)?[ \t]+){3}([0-9]{1,3}%|-)[ \t]+(/.*)$`)
	kernelRelease = regexp.MustCompile(`^[0-9]+\.[0-9]+[A-Za-z0-9+._~-]*$`)
)

func usageHeader(check, line string) bool {
	header := strings.Join(strings.Fields(line), " ")
	if check == "inode" {
		return header == "Filesystem Inodes IUsed IFree IUse% Mounted on" ||
			header == "Filesystem Inodes IUsed IFree Capacity Mounted on" ||
			header == "Filesystem Inodes Used Available Capacity Mounted on"
	}
	switch header {
	case "Filesystem Size Used Avail Use% Mounted on", "Filesystem Size Used Avail Capacity Mounted on",
		"Filesystem 1K-blocks Used Available Use% Mounted on", "Filesystem 1024-blocks Used Available Capacity Mounted on",
		"Filesystem 512-blocks Used Available Capacity Mounted on":
		return true
	}
	return false
}

func fleetUsage(result FleetResult) map[string]FleetMetric {
	if !utf8.ValidString(result.Output) || len(result.Output) > MaxTextBytes {
		return nil
	}
	rows := make(map[string]FleetMetric)
	header, lineNo := false, 0
	for line := range strings.SplitSeq(result.Output, "\n") {
		lineNo++
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.ContainsFunc(line, func(r rune) bool { return r != '\t' && unsafeRune(r) }) {
			return nil
		}
		if !header {
			if !usageHeader(result.Check, line) {
				return nil
			}
			header = true
			continue
		}
		match := usageRow.FindStringSubmatch(line)
		if match == nil || strings.ContainsFunc(match[2], unsafeRune) {
			return nil
		}
		mount := match[2]
		percent, err := strconv.Atoi(strings.TrimSuffix(match[1], "%"))
		metric := FleetMetric{Host: result.Host, ID: result.ID, Line: lineNo}
		if _, duplicate := rows[mount]; duplicate || err != nil || percent > 100 {
			metric.Reason = "invalid"
		} else {
			metric.Percent = percent
			metric.Value = strconv.Itoa(percent) + "%"
		}
		rows[mount] = metric
	}
	return rows
}

func resultIssue(r FleetResult) string {
	switch {
	case r.Status == "":
		return "missing"
	case r.Status != "success":
		return r.Status
	case r.Truncated:
		return "truncated"
	case r.AuditError:
		return "audit_incomplete"
	case len(r.Output) > MaxTextBytes || !utf8.ValidString(r.Output):
		return "invalid"
	case strings.TrimSpace(r.Output) == "":
		return "missing"
	}
	return ""
}

func kernelMetric(r FleetResult) FleetMetric {
	row := FleetMetric{Host: r.Host, ID: r.ID}
	for line := range strings.SplitSeq(r.Output, "\n") {
		if row.Value == "" {
			row.Line++
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if row.Value != "" || !kernelRelease.MatchString(line) {
			row.Value, row.Reason = "", "invalid"
			return row
		}
		row.Value = line
	}
	return row
}

func usageMetrics(hosts []string, results map[string]FleetResult) map[string][]FleetMetric {
	metrics := make(map[string][]FleetMetric)
	for _, host := range hosts {
		r := results[host]
		reason := resultIssue(r)
		if reason == "" {
			usage := fleetUsage(r)
			for mount, value := range usage {
				metrics[mount] = append(metrics[mount], value)
			}
			if _, root := usage["/"]; root {
				continue
			}
			reason = "missing"
			if len(usage) == 0 {
				reason = "invalid"
			}
		}
		metrics["/"] = append(metrics["/"], FleetMetric{Host: host, ID: r.ID, Reason: reason})
	}
	return metrics
}

func kernelMetrics(hosts []string, results map[string]FleetResult) []FleetMetric {
	rows := make([]FleetMetric, 0, len(hosts))
	for _, host := range hosts {
		r := results[host]
		row := FleetMetric{Host: host, ID: r.ID, Reason: resultIssue(r)}
		if row.Reason == "" {
			row = kernelMetric(r)
		}
		rows = append(rows, row)
	}
	return rows
}

func (group *FleetComparison) summarize(threshold int) {
	for _, row := range group.Rows {
		if row.Reason != "" {
			continue
		}
		group.Valid++
		if group.Check != "kernel" && row.Percent >= threshold {
			group.Above++
		}
	}
	slices.SortStableFunc(group.Rows, func(a, b FleetMetric) int {
		return cmp.Or(cmp.Compare(a.Reason, b.Reason), cmp.Compare(b.Percent, a.Percent), cmp.Compare(a.Value, b.Value))
	})
}

// CompareFleet operates on one task. Root and kernel rows account for all
// selected hosts. Other mounts are sparse so that unrelated mount names from
// different machines cannot force a hosts-by-mounts matrix into memory.
func CompareFleet(hosts []string, results []FleetResult, threshold int) []FleetComparison {
	selected := make(map[string]bool, len(hosts))
	var ordered []string
	for _, host := range hosts {
		if !selected[host] && fleetHost.MatchString(host) {
			ordered = append(ordered, host)
			selected[host] = true
		}
	}
	byCheck := make(map[string]map[string]FleetResult)
	for _, r := range LatestFleet(results) {
		if r.TaskID != results[0].TaskID {
			return nil
		}
		if !selected[r.Host] {
			continue
		}
		if byCheck[r.Check] == nil {
			byCheck[r.Check] = make(map[string]FleetResult)
		}
		byCheck[r.Check][r.Host] = r
	}
	var comparisons []FleetComparison
	for _, check := range []string{"disk", "inode", "kernel"} {
		if len(byCheck[check]) == 0 {
			continue
		}
		var metrics map[string][]FleetMetric
		if check == "kernel" {
			metrics = map[string][]FleetMetric{"": kernelMetrics(ordered, byCheck[check])}
		} else {
			metrics = usageMetrics(ordered, byCheck[check])
		}
		for _, mount := range slices.Sorted(maps.Keys(metrics)) {
			group := FleetComparison{Check: check, Mount: mount, Total: len(ordered), Rows: metrics[mount]}
			group.summarize(threshold)
			comparisons = append(comparisons, group)
		}
	}
	return comparisons
}
