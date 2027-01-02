package desktopui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

type memoryReference struct {
	id, label, body, directory string
	selected, allowed, task    bool
}

type memoryReview struct {
	source             *fleetSources
	items              []memoryReference
	book               *ai.Runbook
	mode, base, notice string
	redact             func(string) (string, error)
}

// Check the original hosts and group memberships as well as the groups they
// belong to now. The live route was checked separately by bindAgent.
func (a *App) memoryPolicy(ctx context.Context, meta ai.MemoryMeta, targetID int64, settings store.AISettings, groups []store.HostLabel, hosts map[int64]store.Host, aliases map[string]string) bool {
	if len(meta.Route) == 0 || len(meta.Route) != len(meta.Groups) || meta.Route[len(meta.Route)-1] != targetID {
		return false
	}
	_, local, err := ai.NormalizeBaseURL(settings.BaseURL)
	if err != nil || meta.Policy != ai.Allow && !(meta.Policy == ai.LocalOnly && local) {
		return false
	}
	route := make([]store.Host, 0, len(meta.Route))
	for _, id := range meta.Route {
		host, ok := hosts[id]
		if !ok {
			saved, err := a.store.GetHostContext(ctx, id)
			if err != nil {
				return false
			}
			host = *saved
			hosts[id] = host
		}
		for _, value := range []string{host.Name, host.Address, host.Username} {
			if value != "" && aliases != nil {
				aliases[value] = ""
			}
		}
		route = append(route, host)
	}
	if meta.Origin == "" || memoryOrigin(route, meta.Policy).Origin != meta.Origin {
		return false
	}
	for i, group := range meta.Groups {
		if group != route[i].GroupID {
			route = append(route, store.Host{ID: route[i].ID, GroupID: group})
		}
	}
	policy := ai.EffectivePolicy(settings, false, route, groups)
	return policy == ai.Allow || policy == ai.LocalOnly && local
}

// A previous jump or group can restrict a reference even after the user
// connects directly. Re-read those policies on inventory changes only.
func (a *App) memoryOriginsCurrent(ctx context.Context, source *fleetSources) bool {
	settings, err := a.store.AISettings(ctx, a.vault)
	if err != nil || settings.Revision != source.revision {
		return false
	}
	groups, err := a.store.ListHostLabelsContext(ctx, store.GroupLabel)
	if err != nil {
		return false
	}
	hosts := make(map[int64]store.Host)
	for _, origin := range source.origins {
		if !a.memoryPolicy(ctx, origin, source.memory.HostID, settings, groups, hosts, nil) {
			return false
		}
	}
	return true
}

// Render values in the same order and units in the save dialog and preview.
// Partial results already have a dedicated status.
func (a *App) memoryCheckText(check ai.MemoryCheck) string {
	fields := []string{a.memoryStatus(check.Status)}
	for _, key := range sshproxy.AgentFieldNames(check.Name) {
		value, ok := check.Facts[key]
		if !ok {
			continue
		}
		var text string
		switch key {
		case "partial":
			continue
		case "instance_match":
			text = a.tr("实例未确认", "Instance unconfirmed")
			if value == 1 {
				text = a.tr("实例匹配", "Instance matched")
			}
		case "first_502_unix", "started_unix":
			label := a.tr("首次 502", "First 502")
			if key == "started_unix" {
				label = a.tr("启动", "Started")
			}
			text = label + " " + time.Unix(value, 0).Local().Format("2006-01-02 15:04:05 MST")
		case "http_502":
			text = a.trf("502 共 %d 次", "HTTP 502 × %d", value)
		case "config_port", "upstream_port", "listen_port", "container_port", "published_port":
			label := a.tr("端口", "Port")
			if key == "container_port" {
				label = a.tr("容器端口", "Container port")
			}
			if key == "published_port" {
				label = a.tr("映射端口", "Published port")
			}
			text = fmt.Sprintf("%s %d", label, value)
		case "service_active", "container_running":
			text = a.tr("未运行", "Inactive")
			if value == 1 {
				text = a.tr("运行中", "Active")
			}
		case "restarts":
			text = a.trf("重启 %d 次", "Restarts %d", value)
		case "files":
			text = a.trf("%d 个文件", "%d files", value)
		case "samples":
			text = a.trf("采样 %d 次", "%d samples", value)
		case "bytes":
			text = formatByteSize(value)
		case "cpu_percent":
			text = fmt.Sprintf("CPU %d%%", value)
		case "previous_cpu_percent":
			text = a.trf("上次 CPU %d%%", "Previous CPU %d%%", value)
		case "memory_percent":
			text = a.trf("内存 %d%%", "Memory %d%%", value)
		case "swap_percent":
			text = fmt.Sprintf("Swap %d%%", value)
		case "disk_percent":
			text = a.trf("磁盘 %d%%", "Disk %d%%", value)
		case "inode_percent":
			text = fmt.Sprintf("inode %d%%", value)
		case "inode_free":
			text = a.trf("剩余 inode %d", "Free inodes %d", value)
		case "rx_bytes_sec":
			text = "↓ " + formatByteSize(value) + "/s"
		case "tx_bytes_sec":
			text = "↑ " + formatByteSize(value) + "/s"
		case "top_cpu_tenths", "cpu_tenths":
			text = fmt.Sprintf("CPU %.1f%%", float64(value)/10)
		case "memory_bytes", "top_memory_bytes":
			text = a.tr("内存 ", "Memory ") + formatByteSize(value)
		case "memory_limit_bytes":
			text = a.tr("内存无限制", "No memory limit")
			if value > 0 {
				text = a.tr("内存上限 ", "Memory limit ") + formatByteSize(value)
			}
		case "top_repeated":
			text = a.tr("首位进程变化", "Top process changed")
			if value == 1 {
				text = a.tr("同一进程持续居首", "Same top process")
			}
		case "auto_restart":
			text = a.tr("自动重启已关", "Auto-restart off")
			if value == 1 {
				text = a.tr("自动重启已开", "Auto-restart on")
			}
		default:
			text = fmt.Sprintf("%s %d", key, value)
		}
		fields = append(fields, text)
	}
	return strings.Join(fields, " · ")
}

// The model only sees fields on the review, never internal IDs, policy,
// connection identity or a serialized host document.
func (a *App) memoryTaskText(t ai.MemoryTask) string {
	var out strings.Builder
	if t.Service != "" {
		out.WriteString(a.tr("服务 · ", "Service · ") + t.Service)
	}
	for _, s := range t.Checks {
		fmt.Fprintf(&out, "\n%s · %s", a.agentCheckTitle(s.Name), a.memoryCheckText(s))
	}
	if t.Hypothesis != "" {
		out.WriteString(a.tr("\n当时推测 · ", "\nPrior hypothesis · ") + t.Hypothesis)
	}
	for _, s := range t.Actions {
		fmt.Fprintf(&out, "\n%s · %s", a.repairStepTitle(s.Kind), a.memoryStatus(s.Status))
	}
	out.WriteString(a.tr("\n当时验证 · ", "\nPrior verification · ") + a.memoryStatus(t.Verification))
	if t.Note != "" {
		out.WriteString(a.tr("\n用户补注 · ", "\nUser note · ") + t.Note)
	}
	return strings.TrimSpace(out.String())
}

func (a *App) memoryBookText(b ai.Runbook) string {
	var out strings.Builder
	out.WriteString(b.Name)
	if b.AppliesTo != "" {
		out.WriteString(" · " + b.AppliesTo)
	}
	for i, step := range b.Steps {
		fmt.Fprintf(&out, "\n%d. %s", i+1, a.agentCheckTitle(step.Check))
		if step.After > 0 {
			fmt.Fprintf(&out, a.tr(" · 第 %d 步 ", " · Step %d "), step.After)
			if step.Condition == "success" {
				out.WriteString(a.memoryStatus("success"))
			} else {
				fmt.Fprintf(&out, "%s ≥ %d", step.Condition, step.Threshold)
			}
		}
		if step.Stop {
			out.WriteString(a.tr(" · 失败即停", " · Stop on failure"))
		}
	}
	if b.Intent != "" {
		out.WriteString(a.tr("\n变更意图 · ", "\nChange intent · ") + b.Intent)
	}
	if b.Verification != "" {
		out.WriteString(a.tr("\n验证标准 · ", "\nSuccess criteria · ") + b.Verification)
	}
	return out.String()
}

func (a *App) newMemoryReview(d *aiChatPanel, f *memoryFile, source *fleetSources, id, mode string) (*memoryReview, error) {
	if !f.writable || !f.row.Enabled || f.settings != source.revision || f.inventory != source.inventory.Load() || source.live[0].host.ID != f.host.ID {
		return nil, store.ErrHostMemoryChanged
	}
	ids := ai.MatchMemory(f.data, d.question)
	review := &memoryReview{source: source, mode: mode}
	if id != "" {
		ids = []string{id}
	}
	groups, err := a.store.ListHostLabels(store.GroupLabel)
	if err != nil {
		return nil, err
	}
	hosts := make(map[int64]store.Host)
	for _, h := range source.live[0].route {
		hosts[h.ID] = h
	}
	aliases := agentAliases(source.live[0])
	projects := make(map[string]bool)
	refs := make(map[string]memoryReference)
	add := func(meta ai.MemoryMeta, label, text string, task bool, dir string) {
		allowed := a.memoryPolicy(context.Background(), meta, f.host.ID, d.settings, groups, hosts, aliases)
		if allowed {
			source.origins = append(source.origins, ai.MemoryMeta{Route: meta.Route, Groups: meta.Groups, Policy: meta.Policy, Origin: meta.Origin})
		}
		if meta.Project != "" && label != meta.Project && !strings.HasPrefix(label, meta.Project+" ") {
			label = meta.Project + " · " + label
		}
		body := label + " · " + a.memorySource(meta) + "\n" + text
		label += " · " + meta.At.Local().Format("2006-01-02")
		refs[meta.ID] = memoryReference{id: meta.ID, label: label, body: body, allowed: allowed, task: task, directory: dir}
	}
	for _, t := range f.data.Tasks {
		if !slices.Contains(ids, t.ID) {
			continue
		}
		projects[t.Project] = true
		add(t.MemoryMeta, t.Symptom, a.memoryTaskText(t), true, "")
		if t.ID == id && mode != "ask" && len(t.Checks) > 0 {
			book := ai.NewRunbook(t)
			review.book = &book
		}
	}
	for _, b := range f.data.Runbooks {
		if !slices.Contains(ids, b.ID) {
			continue
		}
		add(b.MemoryMeta, b.Name, strings.TrimPrefix(a.memoryBookText(b), b.Name), false, "")
		if b.ID == id && mode != "ask" {
			review.book = &b
			if b.DirectoryID != "" {
				ids = append(ids, b.DirectoryID)
			}
		}
	}
	for _, x := range f.data.Facts {
		if id != "" && x.Project != "" && projects[x.Project] {
			ids = append(ids, x.ID)
		}
		if !slices.Contains(ids, x.ID) {
			continue
		}
		dir := ""
		if x.Kind == "directory" {
			dir = x.Value
		}
		add(x.MemoryMeta, a.memoryKind(x.Kind), x.Value, false, dir)
	}
	if id != "" && (!refs[id].allowed || mode != "ask" && review.book == nil) {
		return nil, store.ErrAISettingsChanged
	}
	for _, key := range ids {
		ref, ok := refs[key]
		if !ok {
			continue
		}
		ref.selected = ref.allowed && len(projects) <= 1
		if id != "" && key != id && d.memory != nil {
			if previous := slices.IndexFunc(d.memory.items, func(r memoryReference) bool { return r.id == key }); previous >= 0 && !d.memory.items[previous].selected {
				ref.selected = false
			}
		}
		review.items = append(review.items, ref)
		delete(refs, key)
	}
	if len(review.items) == 0 {
		query := strings.ToLower(d.question)
		if !strings.Contains(query, "上次") && !strings.Contains(query, "又出现") && !strings.Contains(query, "again") && !strings.Contains(query, "last time") {
			return nil, nil
		}
		review.notice = a.tr("未找到相关记录，可补充当前症状。", "No matching history. Add the current symptoms.")
	}
	review.redact = ai.AliasRedactor(aliases)
	row := f.row
	source.memory = &row
	if !a.memoryCurrent(d.pane, source) {
		return nil, store.ErrHostMemoryChanged
	}
	return review, nil
}

func (a *App) matchMemory(d *aiChatPanel) *memoryReview {
	if d.excerptPath != "" || !a.canDiagnose(d.pane) {
		return nil
	}
	present, err := a.store.HasHostMemory(context.Background(), d.pane.host.ID)
	if err != nil || !present {
		return nil
	}
	source, err := a.bindAgent(d.pane, d.settings)
	if err != nil {
		return nil
	}
	file, err := a.readMemoryFile(source.live[0].host, true)
	if err != nil || !file.row.Enabled {
		return nil
	}
	review, _ := a.newMemoryReview(d, file, source, "", "")
	return review
}

func (a *App) useMemory(f *memoryFile, p *SessionTab, id, mode string) error {
	d := a.aiChat
	if id == "" || d == nil || d.pane != p || p.repair != nil || p.agent != nil || d.request != nil || !a.checkAIChat(d) || (mode != "ask" && mode != "diagnose" && mode != "agent") {
		return store.ErrHostMemoryChanged
	}
	source, err := a.bindAgent(p, d.settings)
	if err != nil {
		return err
	}
	review, err := a.newMemoryReview(d, f, source, id, mode)
	if err != nil {
		return err
	}
	a.closeHostMemory()
	d.clearDraft()
	// Start with a clean task. A pending SFTP excerpt belongs to the
	// editor handoff only and cannot expand this historical reference.
	d.diagnose, d.remediate = mode != "ask", false
	d.details = agentDetails{}
	d.memory = review
	d.question = a.tr("解释所选历史记录与复查步骤。", "Explain the selected history and checks.")
	if d.diagnose {
		d.question = a.tr("用本次证据复查，指出已排除的假设和仍缺少的证据。", "Recheck with current evidence. Identify ruled-out hypotheses and missing evidence.")
		a.newAgentReview(d)
	} else {
		a.previewChat(d)
	}
	return nil
}

func (d *aiChatPanel) memorySource() *fleetSources {
	if d.comparison != nil {
		return d.comparison
	}
	if d.priorMemory != nil {
		return d.priorMemory
	}
	if d.memory != nil && (d.memory.book != nil || slices.ContainsFunc(d.memory.items, func(ref memoryReference) bool { return ref.selected })) {
		return d.memory.source
	}
	if d.pane.conversation == nil {
		return nil
	}
	for i, t := range d.pane.conversation.turns {
		if d.useTurn[i] && t.memory != nil {
			return t.memory
		}
	}
	return nil
}

func (m *memoryReview) content(english bool) (string, error) {
	if m.book != nil && !slices.ContainsFunc(m.items, func(r memoryReference) bool { return r.selected && r.id == m.book.ID }) {
		return "", store.ErrHostMemoryChanged
	}
	var b strings.Builder
	b.WriteString(m.base)
	for _, ref := range m.items {
		if !ref.selected {
			continue
		}
		if !ref.allowed {
			return "", store.ErrAISettingsChanged
		}
		if b.Len() > len(m.base) {
			b.WriteString("\n\n")
		} else if english {
			b.WriteString("\n\n[History · recheck with current evidence]\n")
		} else {
			b.WriteString("\n\n[历史记录 · 待本次核实]\n")
		}
		b.WriteString(ref.body)
	}
	return m.redact(b.String())
}

func (a *App) refreshMemoryPreview(d *aiChatPanel) {
	text, err := d.memory.content(a.isEnglish())
	d.preview, d.err = text, ""
	if err != nil {
		// Keep the reference picker reachable so the user can reduce the scope.
		d.err = a.aiRequestError(err)
	}
}

func (a *App) validMemoryPreview(d *aiChatPanel) bool {
	if d.memory == nil {
		return true
	}
	text, err := d.memory.content(a.isEnglish())
	return err == nil && text != "" && text == d.preview && a.memoryCurrent(d.pane, d.memory.source)
}

func (a *App) renderMemoryReferences(c *ui.Context, d *aiChatPanel) {
	m := d.memory
	if m == nil {
		return
	}
	if m.notice != "" {
		ui.Text(c, m.notice).FillWidth().TextColor(colors(c).TextSecondary)
	}
	if len(m.items) == 0 {
		return
	}
	ui.Scroll(c.Key(m)).FillWidth().Height(float32(min(4, len(m.items)) * 26)).Gap(4).Children(func() {
		for i := range m.items {
			ref := &m.items[i]
			ui.Row(c.Key(ref.id)).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
				if !ref.allowed {
					ui.Text(c, ref.label).Grow(1).SingleLine().TruncateMiddle().TextColor(colors(c).TextSecondary)
					ui.Text(c, a.tr("来源受限", "Restricted")).FontSize(12).TextColor(colors(c).Warn)
					return
				}
				if ui.Checkbox(c, &ref.selected, ref.label).MinWidth(0).Grow(1).Tooltip(ref.body).Changed() {
					if m.book != nil && ref.id == m.book.ID && !ref.selected {
						d.clearDraft()
						return
					}
					if m.book != nil && ref.id == m.book.DirectoryID && d.review != nil {
						d.review.plan.scope.Path = ""
						if ref.selected {
							d.review.plan.scope.Path = ref.directory
						}
						d.review.refreshChecks()
					}
					a.refreshMemoryPreview(d)
				}
				if ref.task && !d.diagnose && d.pane.agent == nil && d.pane.repair == nil && subtleButton(c, a.tr("复查", "Recheck"), 3, 7).Clicked() {
					f, err := a.readMemory(m.source.live[0].host)
					if err == nil && a.memoryCurrent(d.pane, m.source) {
						err = a.useMemory(f, d.pane, ref.id, "diagnose")
					}
					if err != nil {
						d.err = a.memoryError(err)
					}
				}
			})
			if d.memory != m {
				return
			}
		}
	})
}

func (a *App) pollMemory(c *ui.Context, d *aiChatPanel) {
	if d.memory == nil && d.priorMemory == nil && d.comparison == nil && !slices.ContainsFunc(d.pane.conversation.turns, func(t aiTurn) bool { return t.memory != nil }) {
		return
	}
	c.After(500 * time.Millisecond)
	if time.Now().After(d.nextCheck) {
		a.checkAIChat(d)
	}
}
