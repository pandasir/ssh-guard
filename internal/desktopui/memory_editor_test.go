package desktopui

import (
	"os"
	"testing"

	"github.com/egoist/mygo/ui"
	codeeditor "github.com/egoist/mygo/ui/editor"
)

func memoryDraftFixture(t *testing.T) (*App, *SessionTab, *ui.Tester, *remoteTextEditor, *memoryFile) {
	t.Helper()
	a, p, view, _ := repairFileFixture(t, "original\n", "http://127.0.0.1:11434/v1", nil)
	f, err := a.readMemory(p.host)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.saveMemory(f, nil, f.data, true); err != nil {
		t.Fatal(err)
	}
	e := p.remoteFiles.editor
	e.content.Edit(codeeditor.Edit{Start: 0, End: 8, Text: "manual draft"})
	view.Frame()
	clickNavigation(t, view, "交给任务")
	view.Frame()
	if p.repair == nil || p.repair.editor != e || !e.dirty() {
		t.Fatal("manual draft was not transferred")
	}
	row := f.row
	p.repair.source.memory = &row
	return a, p, view, e, f
}

func TestMemoryEditorReturnedWhenReferenceCleared(t *testing.T) {
	a, p, view, e, f := memoryDraftFixture(t)
	revision := e.revision
	chat := a.aiChat
	if err := a.clearMemory(f); err != nil {
		t.Fatal(err)
	}
	if a.aiChat != chat || p.repair != nil || p.remoteFiles.editor != e || e.revision != revision || e.ctx.Err() != nil || !e.dirty() || e.content.String() != "manual draft\n" {
		t.Fatal("lost draft or changed the active chat during invalidation")
	}
	view.Frame()
	if !view.HasText("编辑远程文本") || !view.HasText("● 未保存") {
		t.Fatal("draft did not remount", view.Texts())
	}
	e.content.Undo()
	if e.content.String() != "original\n" {
		t.Fatal("undo history was discarded")
	}
	if data, err := os.ReadFile(e.path); err != nil || string(data) != "original\n" {
		t.Fatal("recovery wrote the remote file", err)
	}
}

func TestMemoryEditorWaitsForOtherEditor(t *testing.T) {
	a, p, view, e, f := memoryDraftFixture(t)
	panel := p.remoteFiles
	a.runUI(func() { a.openRemoteTextEditorPath(p, panel, e.path) })
	waitForDrawer(t, a, "other editor", func() bool { return panel.editor != nil && panel.editor.revision != nil })
	other := panel.editor
	other.content.Set("separate draft\n")
	if err := a.store.ClearHostMemory(t.Context(), a.vault, f.row); err != nil {
		t.Fatal(err)
	}
	a.recheckAgent(p)
	view.Frame()
	if p.repair != nil || len(p.returnedDrafts) != 1 || panel.editor != other || other.content.String() != "separate draft\n" || e.ctx.Err() != nil {
		t.Fatal("another editor was displaced")
	}
	a.closeRemoteTextEditor(panel)
	panel.busy = true
	view.Frame()
	if panel.editor != nil {
		t.Fatal("draft interrupted a transfer")
	}
	panel.busy = false
	view.Frame()
	if panel.editor != e || len(p.returnedDrafts) != 0 || e.content.String() != "manual draft\n" {
		t.Fatal("draft not restored when panel became available")
	}
}

func TestMemoryEditorPendingDraftClearedOnLock(t *testing.T) {
	a, p, _, e, f := memoryDraftFixture(t)
	p.remoteFiles.busy = true
	if err := a.clearMemory(f); err != nil {
		t.Fatal(err)
	}
	if len(p.returnedDrafts) != 1 {
		t.Fatal("pending draft expected")
	}
	a.runUI(func() { a.LockVault("") })
	if len(p.returnedDrafts) != 0 || e.ctx.Err() == nil || e.revision != nil || e.content.Len() != 0 {
		t.Fatal("draft crossed a lock")
	}
}
