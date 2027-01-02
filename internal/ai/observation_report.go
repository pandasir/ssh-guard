package ai

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

func ObservationMetricName(metric string, english bool) string {
	switch metric {
	case "resources":
		return fleetText(english, "资源", "Resources")
	case "cpu_percent":
		return "CPU"
	case "memory_percent":
		return fleetText(english, "内存", "Memory")
	case "service", "service_active":
		return fleetText(english, "服务状态", "Service status")
	case "version":
		return fleetText(english, "运行版本", "Running version")
	case "listen_port":
		return fleetText(english, "监听端口", "Listener port")
	case "config", "config_port":
		return fleetText(english, "上游配置端口", "Upstream port")
	case "http":
		return fleetText(english, "HTTP 错误率", "HTTP error rate")
	default:
		return fleetText(english, "未知指标", "Unknown metric")
	}
}

func ObservationStatusText(status string, english bool) string {
	switch status {
	case "complete", "completed", "finished":
		return fleetText(english, "观察结束", "Completed")
	case "stopped":
		return fleetText(english, "用户已停止", "Stopped by user")
	case "paused":
		return fleetText(english, "已暂停", "Paused")
	case "missed":
		return fleetText(english, "错过采样", "Missed sample")
	case "baseline":
		return fleetText(english, "已建立基线", "Baseline captured")
	case "no_baseline":
		return fleetText(english, "缺少基线", "No baseline")
	case "no_release", "waiting_expired":
		return fleetText(english, "未标记发布", "Release not marked")
	case "waiting":
		return fleetText(english, "等待发布", "Waiting for release")
	case "pending":
		return fleetText(english, "待采样", "Pending")
	case "running":
		return fleetText(english, "观察中", "Observing")
	case "no_traffic":
		return fleetText(english, "无请求，待验证", "No requests, unverified")
	case "rotated":
		return fleetText(english, "日志已轮转", "Log rotated")
	case "clock_skew":
		return fleetText(english, "时钟偏差", "Clock skew")
	case "incomplete":
		return fleetText(english, "覆盖不完整", "Incomplete coverage")
	case "reset", "counter_reset":
		return fleetText(english, "计数器重置", "Counter reset")
	case "duplicate_source":
		return fleetText(english, "重复流量来源", "Duplicate traffic source")
	case "window":
		return fleetText(english, "时段不符", "Different time window")
	case "definition":
		return fleetText(english, "采集口径不符", "Different measurement basis")
	case "overlap":
		return fleetText(english, "时段重叠", "Overlapping intervals")
	default:
		return FleetStatusText(status, english)
	}
}

func observationPercent(value float64) string {
	return strings.TrimRight(strings.TrimRight(strconv.FormatFloat(value, 'f', 2, 64), "0"), ".")
}

func trafficText(errors, requests, badGateway int64, english bool) string {
	if requests == 0 {
		return ObservationStatusText("no_traffic", english)
	}
	return fmt.Sprintf("%s%% · 5xx %d/%d · 502 %d", observationPercent(100*float64(errors)/float64(requests)), errors, requests, badGateway)
}

func observationValue(metric, value string, english bool) string {
	if metric == "service_active" {
		if value == "1" {
			return fleetText(english, "运行中", "Active")
		}
		return fleetText(english, "未运行", "Inactive")
	}
	return value
}

// Text is safe for evidence views and reviewable exports. Only known metric
// values are rendered. It never copies filenames, hostnames, or error bodies.
func (s ObservationSample) Text(english bool) string {
	if s.Status != "success" {
		return ObservationStatusText(s.Status, english)
	}
	var fields []string
	for _, metric := range observationMetrics(s.Check) {
		value := ""
		if reason := s.issue(metric); reason != "" {
			value = ObservationStatusText(reason, english)
		} else {
			switch metric {
			case "http":
				value = trafficText(s.Facts["http_5xx"], s.Facts["requests"], s.Facts["http_502"], english)
			case "version":
				value = s.Version
			case "cpu_percent", "memory_percent":
				value = fmt.Sprintf("%d%%", s.Facts[metric])
			default:
				value = observationValue(metric, strconv.FormatInt(s.Facts[metric], 10), english)
			}
		}
		fields = append(fields, ObservationMetricName(metric, english)+" "+value)
	}
	return strings.Join(fields, " · ")
}

func (s ObservationStats) text(metric string, english bool) string {
	if s.Count == 0 {
		return ObservationStatusText(s.Reason, english)
	}
	var text string
	switch metric {
	case "http":
		text = trafficText(s.Errors, s.Requests, s.HTTP502, english)
	case "cpu_percent", "memory_percent":
		text = fleetText(english, "平均 ", "Mean ") + observationPercent(s.Percent) + "%"
	default:
		text = observationValue(metric, s.Value, english)
		if s.Changed {
			text += fleetText(english, "（期间有变化）", " (changed)")
		}
	}
	if s.Reason != "" && s.Reason != "no_traffic" {
		text += " · " + ObservationStatusText(s.Reason, english)
	}
	return text
}

func (row ObservationRow) Text(english bool) string {
	before, after := row.Before, row.After
	text := after.text(row.Metric, english)
	if before.Count > 0 && before.Reason == "" && after.Count > 0 && after.Reason == "" {
		text = before.text(row.Metric, english) + " → " + text
		switch row.Metric {
		case "http", "cpu_percent", "memory_percent":
			delta := after.Percent - before.Percent
			change := observationPercent(delta)
			if delta > 0 {
				change = "+" + change
			}
			text += " · " + change + fleetText(english, " 个百分点", " pp")
		}
	} else if before.Reason != "" && after.Count > 0 {
		text += " · " + fleetText(english, "发布前 ", "Before ") + before.text(row.Metric, english)
	}
	if row.Reason != "" && row.Reason != after.Reason {
		text += " · " + ObservationStatusText(row.Reason, english)
	}
	if !after.FirstError.IsZero() {
		text += " · " + fleetText(english, "首次异常 ", "First error ") + fleetTime(after.FirstError)
	}
	return text
}

// Markdown builds a local, deterministic report solely from authorized facts.
// Dynamic identifiers must be task-local aliases. No model text is interpolated.
func (r ObservationReport) Markdown(english bool) string {
	return r.observationText(english, true)
}

// Summary omits the evidence appendix. Each row still identifies its first
// anomaly or measurement, allowing explicit review of an individual sample.
func (r ObservationReport) Summary(english bool) string {
	return r.observationText(english, false)
}

func (r ObservationReport) observationText(english, includeEvidence bool) string {
	hosts, _, samples := r.selected()
	var out strings.Builder
	fmt.Fprintf(&out, "# %s\n\n%s · %s — %s\n", fleetText(english, "观察摘要", "Observation summary"), strings.Join(hosts, ", "), fleetTime(r.Start), fleetTime(r.End))
	if !r.Release.IsZero() {
		fmt.Fprintf(&out, "\n%s · %s\n", fleetText(english, "发布时点", "Release"), fleetTime(r.Release))
	}
	if r.Reason != "" {
		fmt.Fprintf(&out, "\n%s\n", ObservationStatusText(r.Reason, english))
	}
	for _, group := range r.Comparisons() {
		fmt.Fprintf(&out, "\n## %s\n\n%s %d/%d", ObservationMetricName(group.Metric, english), fleetText(english, "可比", "Comparable"), group.Valid, group.Total)
		if group.Metric == "http" && group.Requests > 0 {
			fmt.Fprintf(&out, " · %s", trafficText(group.Errors, group.Requests, group.HTTP502, english))
		}
		out.WriteString("\n\n")
		for _, row := range group.Rows {
			fmt.Fprintf(&out, "- %s · %s", row.Host, row.Text(english))
			fmt.Fprintf(&out, fleetText(english, " · 样本 %d · 缺口 %d", " · Samples %d · Gaps %d"), row.After.Count, row.After.Gaps)
			if row.FirstID != "" {
				fmt.Fprintf(&out, " · %s", row.FirstID)
			}
			out.WriteByte('\n')
		}
	}
	byID := make(map[string]ObservationSample, len(samples))
	for _, s := range samples {
		byID[s.ID] = s
	}
	for _, event := range r.Events {
		first, last := byID[event.FirstID], byID[event.LastID]
		if first.Host != event.Host || last.Host != event.Host || !slices.Contains(observationMetrics(first.Check), event.Metric) || last.Check != first.Check {
			continue
		}
		status := fleetText(english, "已恢复", "Recovered")
		if event.Active {
			status = fleetText(english, "仍异常", "Active incident")
		}
		fmt.Fprintf(&out, "\n%s · %s · %s · %s — %s · %s – %s\n", event.Host, ObservationMetricName(event.Metric, english), status, fleetTime(event.Started), fleetTime(event.Ended), event.FirstID, event.LastID)
	}
	if !includeEvidence {
		return out.String()
	}
	fmt.Fprintf(&out, "\n## %s\n\n", fleetText(english, "采样依据", "Evidence"))
	for _, sample := range samples {
		fmt.Fprintf(&out, "- %s · %s · %s — %s · %s · %s\n", sample.ID, sample.Host, fleetTime(sample.Start), fleetTime(sample.End), fleetTime(sample.At), sample.Text(english))
	}
	return out.String()
}
