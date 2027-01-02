package desktopui

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/sshproxy"

	"github.com/egoist/mygo/ui"
)

func hostMemoryFixture(t *testing.T) (*App, *SessionTab, *ui.Tester) {
	t.Helper()
	a, p := connectedFixture(t, newTestSSHServer(t, "fixture"))
	enableTestAI(t, a, "http://127.0.0.1:11434/v1")
	a.runUI(func() {
		if err := a.loadHosts(); err != nil {
			t.Fatal(err)
		}
	})
	view := ui.NewTester(a.View, 960, 640)
	view.Frame()
	return a, p, view
}

func TestHostMemoryProfileAndCleanup(t *testing.T) {
	a, p, view := hostMemoryFixture(t)
	host := p.host
	a.runUI(func() { a.openEditHostModal(host); a.hostModal.notes = "pending notes" })
	view.Frame()
	clickNavigation(t, view, "主机记忆")
	if d := a.hostMemory; d == nil || d.file.row.Enabled || d.file.row.ID != 0 {
		t.Fatal("host memory must be off until opted in")
	}
	clickNavigation(t, view, "启用主机记忆")
	clickNavigation(t, view, "添加档案")
	if !view.Focused("内容") {
		t.Fatal("missing initial focus", view.Texts())
	}
	view.Type("Ubuntu")
	clickNavigation(t, view, "项目")
	view.Type("api")
	clickNavigation(t, view, "保存")
	d := a.hostMemory
	if d.err != "" || len(d.file.data.Facts) != 1 || d.file.data.Facts[0].Project != "api" {
		t.Fatal(d.err, d.file.data)
	}
	first := d.file.data.Facts[0]
	clickNavigation(t, view, "Ubuntu")
	if !view.HasText(a.memorySource(first.MemoryMeta)) {
		t.Fatal("missing source", view.Texts())
	}
	d.edit.fact.Value = "Ubuntu LTS"
	clickNavigation(t, view, "取消")
	if !reflect.DeepEqual(first, d.file.data.Facts[0]) {
		t.Fatal("cancelled edit changed the current version")
	}
	clickNavigation(t, view, "Ubuntu")
	d.edit.fact.Value = "Ubuntu LTS"
	clickNavigation(t, view, "保存")
	if f := d.file.data.Facts[0]; f.ID != first.ID || f.Revision != first.Revision+1 || f.Value != "Ubuntu LTS" {
		t.Fatal(f, d.err)
	}
	view.Key(0, ui.KeyEscape)
	view.Frame()
	if a.hostMemory != nil || !a.hostOpen || a.hostModal.notes != "pending notes" {
		t.Fatal("memory review discarded the host form")
	}
	a.hostModal.username = "other"
	view.Frame()
	if !view.HasText("保存后将清除此主机的记忆和流程。") {
		t.Fatal("missing host identity change notice", view.Texts())
	}
	a.closeHostModal()
	a.enqueueTofu(&tofuItem{endpoint: sshproxy.HostEndpoint{ID: host.ID, Name: host.Name}, isMismatch: true, tabID: p.id, attempt: p.dialAttempt})
	view.Frame()
	if !view.HasText("更换信任指纹将清除此主机的记忆和流程。") {
		t.Fatal("missing trust change notice", view.Texts())
	}
	a.dismissActiveTofu()
	a.Shutdown()

	reopened, err := NewApp(Options{DataDir: a.dataDir, SkipLoadVT: true})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Shutdown()
	reopened.unlockPass = "test-master-password"
	reopened.submitUnlock()
	reopened.setLanguage(LangEn)
	reopened.openHostMemory(host, nil, nil)
	view = ui.NewTester(reopened.View, 1280, 820)
	view.Frame()
	if reopened.hostMemory == nil || !view.HasText("Ubuntu LTS") {
		t.Fatal("saved profile unavailable on restart", view.Texts())
	}
	clickNavigation(t, view, "Enable host memory")
	if reopened.hostMemory.file.row.Enabled || view.HasText("Add fact") {
		t.Fatal("disabled memory remained editable")
	}
	clickNavigation(t, view, "Ubuntu LTS")
	if view.HasText("Save") || !view.HasText("Ubuntu LTS") {
		t.Fatal("missing read-only details", view.Texts())
	}
	clickNavigation(t, view, "Delete")
	clickNavigation(t, view, "Confirm deletion")
	if len(reopened.hostMemory.file.data.Facts) != 0 || reopened.hostMemory.file.row.Enabled {
		t.Fatal("cannot delete disabled entry")
	}
	clickNavigation(t, view, "Clear memory")
	clickNavigation(t, view, "Confirm deletion")
	if reopened.hasStoredHostMemory(host.ID) {
		t.Fatal("clear left host data behind")
	}
}

func TestHostMemoryRememberSelection(t *testing.T) {
	a, p, view := hostMemoryFixture(t)
	a.setLanguage(LangEn)
	a.runUI(func() { a.openAIChat(true) })
	task := ai.MemoryTask{MemoryMeta: ai.MemoryMeta{Source: "agent", At: time.Now().UTC(), Project: "shop"}, Symptom: "HTTP 502", Service: "api-b", Verification: "failed",
		Checks:  []ai.MemoryCheck{{Name: "log", Status: "success", Facts: map[string]int64{"http_502": 4}}, {Name: "service", Status: "success", Facts: map[string]int64{"listen_port": 8102}}},
		Actions: []ai.MemoryAction{{Kind: "reload", Status: "success"}, {Kind: "verify", Status: "failed"}}}
	draft := &memoryDraft{task: &task, facts: []ai.MemoryFact{{Kind: "directory", Value: "/srv/shop"}, {Kind: "deployment", Value: "Docker"}}}
	open := func() { a.runUI(func() { a.openHostMemory(p.host, p, draft) }); view.Frame() }
	open()
	clickNavigation(t, view, "Enable host memory")
	clickNavigation(t, view, "Cancel")
	view.Frame()
	if a.hostMemory != nil || a.hasStoredHostMemory(p.host.ID) || !view.Focused("Ask a question") {
		t.Fatal("cancel wrote a record or lost composer focus", view.Texts())
	}
	open()
	d := a.hostMemory
	if d.edit.keep[0] || !d.edit.keep[1] || !view.HasText("Failed") {
		t.Fatal("directory opt-in or verification wrong", view.Texts())
	}
	clickNavigation(t, view, "Enable host memory")
	clickNavigation(t, view, "Keep item 2")
	clickNavigation(t, view, "Keep item 3")
	clickNavigation(t, view, "Notes")
	view.Type("review deployment")
	clickNavigation(t, view, "Save selected")
	view.Frame()
	if a.hostMemory != nil || a.aiChat == nil || !view.Focused("Ask a question") {
		t.Fatal("save failed", d.err)
	}
	f, err := a.readMemory(p.host)
	if err != nil || len(f.data.Tasks) != 1 || len(f.data.Facts) != 1 || f.data.Facts[0].Value != "Docker" {
		t.Fatal(err, f)
	}
	got := f.data.Tasks[0]
	if got.Verification != "failed" || got.Note != "review deployment" || len(got.Checks) != 1 || got.Checks[0].Name != "log" || len(got.Actions) != 1 || got.Actions[0].Kind != "verify" {
		t.Fatal(got)
	}
	if len(task.Checks) != 2 || len(task.Actions) != 2 || task.Note != "" || task.Checks[1].Name != "service" || task.Actions[0].Kind != "reload" {
		t.Fatal("candidate mutated")
	}
	a.runUI(func() { a.openHostMemory(p.host, p, nil) })
	view.Frame()
	clickNavigation(t, view, "Enable host memory")
	view.Key(0, ui.KeyEscape)
	open()
	if d := a.hostMemory; d == nil || d.draft != nil || d.edit != nil || !view.HasText("Host memory is off. Enable it here, then return to the task to save.") || view.HasText("Save selected") {
		t.Fatal("disabled host must show management only", view.Texts())
	}
	clickNavigation(t, view, "Enable host memory")
	view.Frame()
	f, err = a.readMemory(p.host)
	if err != nil || !f.row.Enabled || len(f.data.Tasks) != 1 || a.hostMemory != nil || !view.Focused("Ask a question") {
		t.Fatal("re-enabling must return to the task without saving the candidate", err)
	}
	open()
	a.hostMemory.edit.task.Symptom = "HTTP 504"
	clickNavigation(t, view, "Save selected")
	f, err = a.readMemory(p.host)
	if err != nil || len(f.data.Tasks) != 2 || f.data.Tasks[1].Symptom != "HTTP 504" {
		t.Fatal("reviewed task was not saved after re-enable", err)
	}
	a.runUI(func() {
		a.openAISettings()
		a.aiSettings.settings.Policy = ai.Disabled
		a.saveAISettings(a.aiSettings)
		a.openHostMemory(p.host, nil, nil)
	})
	view.Frame()
	clickNavigation(t, view, "Tasks")
	clickNavigation(t, view, "HTTP 502")
	if view.HasText("Save as runbook") || view.HasText("Save") || !view.HasText("Delete") {
		t.Fatal("disabled AI must allow local inspection and deletion only", view.Texts())
	}
}

func TestHostMemoryRunbookLifecycle(t *testing.T) {
	a, p, view := hostMemoryFixture(t)
	f, err := a.readMemory(p.host)
	if err != nil {
		t.Fatal(err)
	}
	task := ai.MemoryTask{MemoryMeta: ai.MemoryMeta{Source: "diagnose", Project: "service"}, Symptom: "Disk usage", Verification: "unverified",
		Checks: []ai.MemoryCheck{{Name: "filesystem", Status: "success", Facts: map[string]int64{"disk_percent": 95}}, {Name: "directory", Status: "success", Facts: map[string]int64{"bytes": 123}}}}
	next := ai.HostMemory{Tasks: []ai.MemoryTask{task}, Facts: []ai.MemoryFact{{Kind: "directory", Value: "/var/log"}}}
	if err := a.saveMemory(f, &memoryDraft{task: &task}, next, true); err != nil {
		t.Fatal(err)
	}
	a.runUI(func() { a.openAIChat(true); a.openHostMemory(p.host, p, nil) })
	view.Frame()
	clickNavigation(t, view, "历史任务")
	clickNavigation(t, view, "Disk usage")
	clickNavigation(t, view, "保存为流程")
	d := a.hostMemory
	book := d.edit.book
	if book == nil || !view.Focused("流程名称") || book.ID != f.data.Tasks[0].ID {
		t.Fatal("lost source when deriving runbook", view.Texts())
	}
	clickNavigation(t, view, "目录引用")
	clickNavigation(t, view, "/var/log")
	clickNavigation(t, view, "第 2 步的操作")
	clickNavigation(t, view, "上移")
	if book.Steps[0].Check != "directory" {
		t.Fatal("runbook did not reorder checks")
	}
	clickNavigation(t, view, "第 1 步的操作")
	clickNavigation(t, view, "下移")
	clickNavigation(t, view, "第 2 步的操作")
	clickNavigation(t, view, "移除检查")
	if len(book.Steps) != 1 {
		t.Fatal("runbook did not remove a step")
	}
	clickNavigation(t, view, "添加检查")
	clickNavigation(t, view, "目录占用")
	clickNavigation(t, view, "第 2 步的前置检查")
	clickNavigation(t, view, "第 1 步 · 容量和 inode")
	clickNavigation(t, view, "第 2 步的触发条件")
	clickNavigation(t, view, "磁盘 % ≥")
	if book.DirectoryID != f.data.Facts[0].ID || book.Steps[1].After != 1 || book.Steps[1].Threshold != 90 || !book.Steps[1].Stop {
		t.Fatal("condition or reference not set", book)
	}
	clickNavigation(t, view, "保存")
	if d.err != "" || len(d.file.data.Runbooks) != 1 || d.file.data.Runbooks[0].ID == f.data.Tasks[0].ID {
		t.Fatal(d.err, d.file.data.Runbooks)
	}
	committed := d.file.clone()
	clickNavigation(t, view, "Disk usage")
	d.edit.book.Steps[1].After = 2
	view.Frame()
	clickNavigation(t, view, "保存")
	if d.err == "" || !strings.Contains(d.err, "2") || !reflect.DeepEqual(d.file.data, committed) {
		t.Fatal("invalid dependency replaced good version", d.err, view.Texts())
	}
	clickNavigation(t, view, "取消")
	clickNavigation(t, view, "Disk usage")
	d.edit.book.Name = "容量检查"
	view.Frame()
	clickNavigation(t, view, "保存")
	clickNavigation(t, view, "容量检查")
	clickNavigation(t, view, "删除")
	clickNavigation(t, view, "确认删除")
	if len(d.file.data.Runbooks) != 0 || len(d.file.data.Tasks) != 1 || len(d.file.data.Facts) != 1 {
		t.Fatal("runbook deletion crossed entry boundaries")
	}
}
