package desktopui

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
)

func TestTerminalFindWorkspace(t *testing.T) {
	if _, patched := any((*terminal.Terminal)(nil)).(terminalModeSearcher); !patched {
		t.Skip("terminal find requires the repository MyGo patch")
	}
	app := newUnlockedTestApp(t)
	if err := terminal.Load(); err != nil {
		t.Fatal(err)
	}
	for i, kind := range []tabKind{tabKindSSH, tabKindLocal} {
		term, err := terminal.New(terminal.Options{Conn: newBlockedReplayConn(), NoBlink: true})
		if err != nil {
			t.Fatal(err)
		}
		tab := &SessionTab{id: i + 1, kind: kind, title: "本地终端 #1", term: term}
		tab.host.Name = "测试主机"
		app.tabs = append(app.tabs, tab)
		term.Feed([]byte("a needle\r\nb needle\r\nc NEEDLE\r\n"))
	}
	ssh, local := app.tabs[0], app.tabs[1]
	tester := ui.NewTester(app.renderWorkspace, 1100, 720)
	tester.Frame()
	typeQuery := func(query string) {
		t.Helper()
		tester.Type(query)
		tester.Frame()
		tester.Frame()
	}
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
		tester.Frame()
	}
	checkText := func(want string) {
		t.Helper()
		if got := tester.Texts(); !slices.Contains(got, want) {
			t.Fatalf("wanted %q in %v", want, got)
		}
	}
	checkCleared := func(tab *SessionTab) {
		t.Helper()
		if app.terminalFind != nil || (tab.term.SearchStatus() != terminal.SearchStatus{}) {
			t.Fatalf("retained terminal search state for %s", tab.displayName())
		}
	}

	app.platform = "windows"
	tester.Frame()
	tester.Key(ui.Ctrl, ui.KeyF)
	tester.Frame()
	if app.terminalFind == nil || app.terminalFind.tab != ssh || !tester.Focused("查找终端内容") || app.terminalShouldAutoFocus(ssh) {
		t.Fatal("Ctrl+F did not focus the SSH search field")
	}
	typeQuery("needle")
	checkText("1 / 3")
	click("区分大小写")
	checkText("1 / 2")
	click("下一处")
	checkText("2 / 2")
	click("上一处")
	checkText("1 / 2")
	tester.Key(ui.Ctrl, ui.KeyG)
	tester.Frame()
	checkText("2 / 2")
	tester.Key(ui.Ctrl|ui.Shift, ui.KeyG)
	tester.Frame()
	checkText("1 / 2")
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	checkCleared(ssh)
	if !tester.Focused("Terminal") {
		t.Fatal("Escape did not restore terminal focus")
	}

	app.buildAppMenu("windows").ItemByID(menuIDTerminalFind).Click(nil, nil)
	tester.Frame()
	typeQuery("needle")
	checkText("1 / 3")
	click("切换会话 本地终端 #1")
	checkCleared(ssh)

	app.platform = "darwin/arm64"
	tester.Frame()
	tester.Key(ui.Super, ui.KeyF)
	tester.Frame()
	if app.terminalFind == nil || app.terminalFind.tab != local || !tester.Focused("查找终端内容") {
		t.Fatal("Cmd+F did not focus the local terminal search field")
	}
	click("正则")
	// Repeated Cmd+F re-focuses the query input.
	tester.Key(ui.Super, ui.KeyF)
	tester.Frame()
	if !tester.Focused("查找终端内容") {
		t.Fatal("repeated Cmd+F did not re-focus search input")
	}
	typeQuery("[")
	checkText("无效正则")
	if status := local.term.SearchStatus(); status.Total != 0 {
		t.Fatalf("invalid regex retained matches: %+v", status)
	}
	app.LockVault("")
	if app.terminalFind != nil {
		t.Fatal("lock retained the search field")
	}
}
