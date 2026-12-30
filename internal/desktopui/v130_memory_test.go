package desktopui

import (
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"ssh-guard/internal/sshproxy"
)

func TestFourPaneSearchAndEditorMemory(t *testing.T) {
	if _, patched := any((*terminal.Terminal)(nil)).(terminalModeSearcher); !patched || runtime.GOOS == "windows" {
		t.Skip("requires the repository MyGo patch and a POSIX SFTP fixture")
	}
	const budget = 28 << 20
	previousLimit := debug.SetMemoryLimit(budget)
	defer debug.SetMemoryLimit(previousLimit)
	previousGC := debug.SetGCPercent(25)
	defer debug.SetGCPercent(previousGC)

	dir := t.TempDir()
	source := filepath.Join(dir, "memory.txt")
	if err := os.WriteFile(source, []byte(strings.Repeat("m", sshproxy.MaxRemoteTextBytes)), 0o600); err != nil {
		t.Fatal(err)
	}
	app, first := newEditorTestApp(t, dir)
	tester := ui.NewTester(app.View, 1280, 820)
	tester.Frame()
	wait := func(what string, ready func() bool) {
		t.Helper()
		waitCond(t, 3*time.Second, func() bool {
			app.uiMu.Lock()
			defer app.uiMu.Unlock()
			return ready()
		}, what)
		tester.Frame()
	}
	sample := func(label string) {
		t.Helper()
		debug.FreeOSMemory()
		var stats runtime.MemStats
		runtime.ReadMemStats(&stats)
		metric, phys, err := currentProcessPhysicalMemory()
		const mib = 1 << 20
		t.Logf("%s: heap %.2f MiB, Go runtime %.2f MiB, %s %.2f MiB (%v)",
			label, float64(stats.HeapAlloc)/mib, float64(stats.Sys-stats.HeapReleased)/mib, metric, float64(phys)/mib, err)
		if debug.SetMemoryLimit(-1) != budget {
			t.Fatal("steady-state Go memory limit changed")
		}
	}
	sample("one connected pane")
	for cycle := range 2 {
		app.uiMu.Lock()
		current := app.activeSessionTab()
		if current == nil {
			app.connectHost(first.host.ID)
			current = app.activeSessionTab()
		}
		for i := range 3 {
			app.splitTerminalPane(current, current.host.ID, i%2 != 0)
			current = app.activeSessionTab()
		}
		app.uiMu.Unlock()
		wait("four live panes", func() bool {
			for _, pane := range app.tabs {
				if pane.status != "connected" {
					return false
				}
			}
			return len(app.tabs) == 4
		})
		fill := []byte(strings.Repeat("native scrollback fixture needle "+strings.Repeat("x", 58)+"\r\n", 16_000))
		for _, pane := range app.tabs {
			pane.term.Feed(fill)
		}
		clear(fill)
		app.uiMu.Lock()
		app.openTerminalFind()
		app.terminalFind.query = "needle"
		app.uiMu.Unlock()
		tester.Frame()
		tester.Frame()
		wait("full scrollback query", func() bool { return current.term.SearchStatus().Total > 0 })
		sample("four panes with full scrollback and highlights")

		app.uiMu.Lock()
		app.toggleRemoteFiles(current)
		app.uiMu.Unlock()
		wait("remote file listed", func() bool { return len(current.remoteFiles.list.Entries) == 1 })
		panel := current.remoteFiles
		app.runUI(func() {
			app.closeTerminalFind()
			app.toggleFilePreview(current, panel, panel.list.Entries[0])
		})
		wait("1 MiB preview populated", func() bool {
			return panel.preview != nil && panel.preview.content != nil && panel.preview.content.Len() == sshproxy.MaxRemoteTextBytes
		})
		preview := panel.preview
		sample("four panes with a 1 MiB preview")
		app.uiMu.Lock()
		app.openRemoteTextEditor(current, panel, panel.list.Entries[0])
		app.uiMu.Unlock()
		tester.Frame()
		if panel.preview != nil || preview.content.Len() != 0 || preview.view.Buffer != nil {
			t.Fatal("preview retained when entering editor")
		}
		wait("1 MiB editor populated", func() bool {
			return panel.editor != nil && panel.editor.content.Len() == sshproxy.MaxRemoteTextBytes
		})
		sample("four panes with a 1 MiB editor")
		editor := panel.editor
		app.uiMu.Lock()
		if cycle == 0 {
			app.closeAllTabs()
		} else {
			app.LockVault("")
		}
		app.uiMu.Unlock()
		tester.Frame()
		if editor.content.Len() != 0 || len(app.tabs) != 0 || app.terminalFind != nil {
			t.Fatalf("cycle %d retained workspace content", cycle+1)
		}
		sample("after closing all panes")
	}
	if app.unlocked || app.vault.IsUnlocked() {
		t.Fatal("final cycle left the vault unlocked")
	}
	recordings, err := app.store.ListRecordings(10)
	if err != nil || len(recordings) != 8 {
		t.Fatalf("close and lock finalized %d pane recordings, expected 8: %v", len(recordings), err)
	}
}
