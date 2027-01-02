package ai

import (
	"fmt"
	"strings"
	"time"
)

// A report is assembled entirely from the task snapshot. File selection and
// publication belong to the UI after the user has reviewed these exact bytes.
type FleetReport struct {
	TaskID                string
	Hosts                 []string
	Results               []FleetResult
	Advice                []FleetAdvice
	StartedAt, FinishedAt time.Time
	Threshold             int
	Stopped, ModelError   bool
	Redact                func(string) (string, error)
}

func fleetText(english bool, zh, en string) string {
	if english {
		return en
	}
	return zh
}

func FleetCheckName(check string, english bool) string {
	switch check {
	case "disk":
		return fleetText(english, "磁盘使用率", "Disk usage")
	case "inode":
		return fleetText(english, "inode 使用率", "Inode usage")
	case "kernel":
		return fleetText(english, "内核版本", "Kernel release")
	case "batch":
		return fleetText(english, "批量执行", "Batch")
	default:
		return fleetText(english, "未知检查", "Unknown check")
	}
}

var fleetStatuses = []struct{ id, zh, en string }{
	{"success", "成功", "Succeeded"},
	{"failed", "失败", "Failed"},
	{"blocked", "已拦截", "Blocked"},
	{"expired", "授权过期", "Expired"},
	{"invalid", "无效", "Invalid"},
	{"timeout", "超时", "Timed out"},
	{"unknown", "结果未知", "Unknown outcome"},
	{"cancelled", "已取消", "Cancelled"},
	{"unavailable", "不可用", "Unavailable"},
	{"unauthorized", "未授权", "Not authorized"},
	{"skipped", "条件未满足", "Condition not met"},
	{"missing", "缺少证据", "Missing evidence"},
	{"budget", "输出额度已用尽", "Output limit reached"},
	{"truncated", "输出已截断", "Truncated"},
	{"audit_incomplete", "审计未完成", "Audit incomplete"},
}

func FleetStatusText(status string, english bool) string {
	for _, label := range fleetStatuses {
		if label.id == status {
			return fleetText(english, label.zh, label.en)
		}
	}
	return fleetText(english, "结果未知", "Unknown outcome")
}

func fleetStatusSummary(results []FleetResult, english bool) string {
	counts := FleetStatusCounts(results)
	var labels []string
	for _, status := range fleetStatuses {
		if n := counts[status.id]; n > 0 {
			labels = append(labels, fmt.Sprintf("%s %d", fleetText(english, status.zh, status.en), n))
		}
	}
	return strings.Join(labels, " · ")
}

func fleetTime(at time.Time) string {
	if at.IsZero() {
		return "—"
	}
	return at.UTC().Format(time.RFC3339)
}

// Prevent dynamic values from introducing new blocks, HTML, images or links.
func fleetPlain(text string) string {
	var out strings.Builder
	for _, r := range text {
		if unsafeRune(r) {
			out.WriteByte(' ')
			continue
		}
		if strings.ContainsRune("\\`*_{}[]()<>!#|&:~", r) {
			out.WriteByte('\\')
		}
		out.WriteRune(r)
	}
	return out.String()
}

func (r FleetReport) Markdown(english bool) string {
	if r.Redact == nil {
		r.Redact = func(text string) (string, error) { return Redact(text, nil) }
	}
	var hosts []string
	selected := make(map[string]bool, len(r.Hosts))
	for _, host := range r.Hosts {
		if fleetHost.MatchString(host) && !selected[host] {
			hosts = append(hosts, host)
			selected[host] = true
		}
	}
	var results []FleetResult
	for _, result := range r.Results {
		if result.TaskID == r.TaskID && selected[result.Host] && fleetEvidence.MatchString(result.ID) {
			results = append(results, result)
		}
	}
	var out strings.Builder
	fmt.Fprintf(&out, "# %s\n\n%s · %s — %s\n", fleetText(english, "运维报告", "Operations report"),
		strings.Join(hosts, ", "), fleetTime(r.StartedAt), fleetTime(r.FinishedAt))
	if r.Stopped {
		out.WriteString(fleetText(english, "\n用户已停止任务。\n", "\nStopped by the user.\n"))
	}
	if r.ModelError {
		out.WriteString(fleetText(english, "\n模型请求失败。\n", "\nModel request failed.\n"))
	}
	if summary := fleetStatusSummary(results, english); summary != "" {
		fmt.Fprintf(&out, "\n%s · %s\n", fleetText(english, "各主机检查的最新状态", "Latest status per host and check"), summary)
	}
	r.writeFleetMetrics(&out, hosts, results, english)
	fmt.Fprintf(&out, "\n## %s\n\n", fleetText(english, "执行记录", "Check attempts"))
	for _, result := range results {
		delete(selected, result.Host)
		fmt.Fprintf(&out, "- %s · %s · %s", result.ID, result.Host, FleetCheckName(result.Check, english))
		if result.Step > 0 {
			fmt.Fprintf(&out, fleetText(english, " · 计划 %d 第 %d 步 · 第 %d 次", " · Plan %d step %d · Attempt %d"), result.Version, result.Step, result.Attempt)
		}
		fmt.Fprintf(&out, " · %s · %s", fleetTime(result.At), FleetStatusText(result.Status, english))
		if result.Truncated {
			out.WriteString(" · " + FleetStatusText("truncated", english))
		}
		if result.AuditError {
			out.WriteString(" · " + FleetStatusText("audit_incomplete", english))
		}
		out.WriteByte('\n')
	}
	for _, host := range hosts {
		if selected[host] {
			fmt.Fprintf(&out, "- %s · %s\n", host, FleetStatusText("missing", english))
		}
	}
	if len(r.Advice) > 0 {
		r.writeFleetAdvice(&out, results, english)
	}
	return out.String()
}

func (r FleetReport) writeFleetMetrics(out *strings.Builder, hosts []string, results []FleetResult, english bool) {
	value := func(text string) string {
		clean, err := r.Redact(text)
		if err != nil || clean == "" {
			return fleetText(english, "待核实", "Unverified")
		}
		return fleetPlain(clean)
	}
	for _, group := range CompareFleet(hosts, results, r.Threshold) {
		fmt.Fprintf(out, "\n## %s", FleetCheckName(group.Check, english))
		if group.Mount != "" {
			out.WriteString(" · " + value(group.Mount))
		}
		fmt.Fprintf(out, fleetText(english, "\n\n可比 %d/%d", "\n\nComparable %d/%d"), group.Valid, group.Total)
		if group.Check != "kernel" {
			fmt.Fprintf(out, fleetText(english, " · 达到 %d%% 的主机 %d 台", " · Hosts ≥ %d%% · %d"), r.Threshold, group.Above)
		}
		out.WriteString("\n\n")
		var release string
		for _, row := range group.Rows {
			if row.Reason != "" {
				if release != "" {
					fmt.Fprintf(out, "\n### %s\n\n", fleetText(english, "不可比项", "Unavailable measurements"))
					release = ""
				}
				fmt.Fprintf(out, "- %s · %s", row.Host, FleetStatusText(row.Reason, english))
				if row.ID != "" {
					out.WriteString(" · " + row.ID)
				}
				out.WriteByte('\n')
				continue
			}
			if group.Check == "kernel" {
				if row.Value != release {
					release = row.Value
					fmt.Fprintf(out, "\n### %s\n\n", value(release))
				}
				fmt.Fprintf(out, "- %s · %s · L%d\n", row.Host, row.ID, row.Line)
			} else {
				fmt.Fprintf(out, "- %s · %d%% · %s · L%d\n", row.Host, row.Percent, row.ID, row.Line)
			}
		}
	}
}

func (r FleetReport) writeFleetAdvice(out *strings.Builder, results []FleetResult, english bool) {
	fmt.Fprintf(out, "\n## %s\n", fleetText(english, "模型建议（待核实）", "Model suggestions (unverified)"))
	linked := fleetReferences(results)
	labels := [...]string{"推断", "建议变更", "影响", "前提", "验证方法", "回滚条件", "恢复步骤"}
	if english {
		labels = [...]string{"Inference", "Proposed change", "Impact", "Prerequisites", "Verification", "Rollback condition", "Recovery"}
	}
	pending := fleetText(english, "待核实", "Unverified")
	for _, suggestion := range r.Advice {
		item, err := suggestion.Redacted(r.Redact)
		if err != nil {
			fmt.Fprintf(out, "\n%s\n", pending)
			continue
		}
		if item.Linked && item.Host != "" && linked[item.ID] == item.Host {
			fmt.Fprintf(out, "\n### %s · %s\n\n", item.Host, item.ID)
		} else {
			fmt.Fprintf(out, "\n### %s\n\n", fleetText(english, "无法核对证据", "Evidence not matched"))
		}
		for i, text := range []string{item.Analysis, item.Change, item.Impact, item.Prerequisite, item.Verify, item.RollbackWhen, item.Rollback} {
			if text == "" {
				text = pending
			}
			fmt.Fprintf(out, "- %s · %s\n", labels[i], fleetPlain(text))
		}
		out.WriteString(fleetText(english, "\n变更前需核实原始值和可用备份。\n", "\nVerify the original values and a usable backup before making changes.\n"))
	}
}
