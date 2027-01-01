package desktopui

import (
	"encoding/base64"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"ssh-guard/internal/store"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"
)

func clickNavigation(t *testing.T, view *ui.Tester, action string) {
	t.Helper()
	if err := view.Click(action); err != nil {
		t.Fatalf("click %s: %v in %v", action, err, view.Texts())
	}
}

func TestSessionNavigationIdentityAndPosition(t *testing.T) {
	app := newUnlockedTestApp(t)
	host := store.Host{ID: 1, Name: "api", Address: "10.0.0.1", Username: "ops", Port: 22}
	prior := &SessionTab{id: 1, host: host}
	left := &SessionTab{id: 2, host: host}
	app.addWorkspaceTab(prior)
	app.addWorkspaceTab(left)
	group := left.workspace
	addPane := func(id int, h store.Host) *SessionTab {
		pane := &SessionTab{id: id, host: h, workspace: group}
		pane.sequence = app.nextSessionSequence(pane)
		app.tabs = append(app.tabs, pane)
		return pane
	}
	top := addPane(3, host)
	different := host
	different.ID = 2
	different.Address = "10.0.0.2"
	bottomLeft := addPane(4, different)
	bottomRight := addPane(5, host)
	group.root = &terminalPaneLayout{
		first: group.root,
		second: &terminalPaneLayout{vertical: true, first: &terminalPaneLayout{pane: top},
			second: &terminalPaneLayout{first: &terminalPaneLayout{pane: bottomLeft}, second: &terminalPaneLayout{pane: bottomRight}}},
	}
	if got := group.root.orderedPanes(nil); !slices.Equal(got, []*SessionTab{left, top, bottomLeft, bottomRight}) {
		t.Fatal("pane tree lost display order")
	}
	for pane, want := range map[*SessionTab]string{
		left: "api · 10.0.0.1 #2 · 左", top: "api · 10.0.0.1 #2 · 右上",
		bottomLeft: "api · 10.0.0.2 · 右下左", bottomRight: "api · 10.0.0.1 #2 · 右下右",
	} {
		if got := app.paneLabel(pane); got != want {
			t.Fatalf("label = %q, want %q", got, want)
		}
	}
	app.focusTerminalPane(bottomRight)
	app.closeTabByID(prior.id)
	app.closeTabByID(left.id)
	if app.activeSessionTab() != bottomRight || group.id != 2 || app.paneLabel(bottomRight) != "api · 10.0.0.1 #2 · 下右" {
		t.Fatalf("lost group or suffix after first pane closed: %q", app.paneLabel(bottomRight))
	}
	app.switchWorkspaceTabByIndex(0)
	if app.activeSessionTab() != bottomRight {
		t.Fatal("top level order drifted after close")
	}

	transient := host
	transient.ID = 0
	transient.Name = "temporary"
	transient.JumpIDs = []int64{10}
	one := &SessionTab{id: 6, host: transient, ephemeral: true}
	transient.JumpIDs = []int64{11}
	two := &SessionTab{id: 7, host: transient, ephemeral: true}
	app.hosts = []store.Host{{ID: 10, Name: "jump-a"}, {ID: 11, Name: "jump-b"}}
	app.addWorkspaceTab(one)
	app.addWorkspaceTab(two)
	if sameSessionTarget(one, two) || app.paneLabel(one) != "temporary · jump-a" || app.paneLabel(two) != "temporary · jump-b" {
		t.Fatal("different bastions must remain distinguishable")
	}
}

func TestSessionNavigationEditedHostReconnect(t *testing.T) {
	app := newUnlockedTestApp(t)
	old := &SessionTab{id: 1, host: store.Host{ID: 17, Name: "api", Address: "192.0.2.3", Username: "ops", Port: 22}}
	app.addWorkspaceTab(old)
	edited := old.host
	edited.Address = "192.0.2.4"
	fresh := &SessionTab{id: 2, host: edited}
	app.addWorkspaceTab(fresh)
	if sameSessionTarget(old, fresh) || app.paneLabel(fresh) != "api · 192.0.2.4 #2" {
		t.Fatalf("edited endpoint lost its distinguishing fields: %q", app.paneLabel(fresh))
	}
	// Both manual and automatic reconnect refresh the saved host in place.
	old.host = edited
	if app.paneLabel(old) != "api" || app.paneLabel(fresh) != "api #2" {
		t.Fatalf("reconnect conflated existing groups: %q and %q", app.paneLabel(old), app.paneLabel(fresh))
	}
	group := fresh.workspace
	peer := &SessionTab{id: 3, host: edited, workspace: group}
	peer.sequence = app.nextSessionSequence(peer)
	group.root = &terminalPaneLayout{first: group.root, second: &terminalPaneLayout{pane: peer}}
	app.tabs = append(app.tabs, peer)
	app.focusTerminalPane(peer)
	app.toggleSidebar()
	view := ui.NewTester(app.View, 1280, 820)
	clickNavigation(t, view, "折叠 api #2")
	if !group.collapsed || app.selectorLabel(peer) != "右" || !slices.Contains(view.Texts(), "api #2") {
		t.Fatalf("folded parent and selector lost active identity: %v", view.Texts())
	}
	app.toggleSidebar()
	view.Frame()
	if app.selectorLabel(peer) != "api #2 · 右" {
		t.Fatalf("hidden parent target = %q", app.selectorLabel(peer))
	}
}

func TestSessionNavigationDuplicateBastions(t *testing.T) {
	app := newUnlockedTestApp(t)
	app.hosts = []store.Host{
		{ID: 1, Name: "jump", Address: "192.0.2.1", IsBastion: true},
		{ID: 2, Name: "jump", Address: "192.0.2.2", IsBastion: true},
		{ID: 3, Name: "api", Address: "10.0.0.1"},
		{ID: 4, Name: "api", Address: "10.0.0.1", JumpIDs: []int64{1}},
		{ID: 5, Name: "api", Address: "10.0.0.1", JumpIDs: []int64{1}},
		{ID: 6, Name: "api", Address: "10.0.0.1", JumpIDs: []int64{2}},
	}
	labels := app.inventoryLabels()
	if labels[4] == labels[5] || labels[4] == labels[6] || labels[5] == labels[6] {
		t.Fatalf("same-endpoint options are ambiguous: %v", labels)
	}
	view := ui.NewTester(app.View, 960, 640)
	clickNavigation(t, view, "筛选主机")
	if err := view.ChooseMenuItem("跳板机", "jump · 192.0.2.2"); err != nil {
		t.Fatal(err)
	}
	if hosts := app.filteredHosts(); len(hosts) != 1 || hosts[0].ID != 6 {
		t.Fatal("wrong downstream target")
	}
	for id := 1; id <= 2; id++ {
		pane := &SessionTab{id: id, ephemeral: true, host: store.Host{Name: "temporary", Address: "10.0.0.1", JumpIDs: []int64{int64(id)}}}
		app.addWorkspaceTab(pane)
	}
	if app.paneLabel(app.tabs[0]) == app.paneLabel(app.tabs[1]) {
		t.Fatal("temporary sessions through namesakes are indistinguishable")
	}
}

func TestSessionNavigationWeakSelection(t *testing.T) {
	app := newUnlockedTestApp(t)
	pane := &SessionTab{id: 1, host: store.Host{ID: 1, Name: "api"}}
	app.addWorkspaceTab(pane)
	app.toggleSidebar()
	view := ui.NewTester(app.View, 1280, 820)
	row, ok := view.Find("切换会话 api")
	if !ok {
		t.Fatal("missing session row")
	}
	// The blank region to the right of the text is painted by the row.
	x, y := int(row.X+row.W-10), int(row.Y+row.H/2)
	strong := view.Image().RGBAAt(x, y)
	view.SetWindowActive(false)
	weak := view.Image().RGBAAt(x, y)
	if strong == weak {
		t.Fatal("inactive window retained the keyboard focus color")
	}
	view.SetWindowActive(true)
	pane.remoteFiles = &remoteFilePanel{focusList: true}
	view.Frame()
	if view.Image().RGBAAt(x, y) != weak || app.activeSessionTab() != pane || app.selectorLabel(pane) != "" {
		t.Fatal("file-list focus should retain a weak selection on the same session")
	}
}

func TestSessionNavigationFocusAndVisibility(t *testing.T) {
	app := newUnlockedTestApp(t)
	host := store.Host{ID: 1, Name: "prod-api", Address: "10.0.0.1", TagIDs: []int64{1}}
	app.hosts = []store.Host{host, {ID: 2, Name: "other"}}
	app.hostTags = []store.HostLabel{{ID: 1, Name: "prod"}, {ID: 2, Name: "stage"}}
	first := &SessionTab{id: 1, host: host}
	app.addWorkspaceTab(first)
	group := first.workspace
	second := &SessionTab{id: 2, workspace: group, host: host, sequence: first.sequence}
	group.root = &terminalPaneLayout{first: group.root, second: &terminalPaneLayout{pane: second}}
	app.tabs = append(app.tabs, second)
	local := &SessionTab{id: 3, kind: tabKindLocal, title: "本地终端 #1"}
	app.addWorkspaceTab(local)
	app.toggleSidebar()
	view := ui.NewTester(app.View, 960, 640)
	view.Frame()
	clickNavigation(t, view, "切换窗格 2 prod-api")
	if app.activeSessionTab() != second || app.selectorLabel(second) != "" {
		t.Fatalf("expanded group target: %q %v", app.selectorLabel(second), view.Texts())
	}
	clickNavigation(t, view, "折叠 prod-api")
	if !group.collapsed || app.selectorLabel(second) != "右" {
		t.Fatalf("collapsed selector = %q", app.selectorLabel(second))
	}
	clickNavigation(t, view, "切换会话 本地终端 #1")
	clickNavigation(t, view, "切换会话 prod-api")
	if app.activeSessionTab() != second || group.collapsed {
		t.Fatal("group did not restore its most recent pane")
	}
	clickNavigation(t, view, "主机")
	clickNavigation(t, view, "选择主机 other")
	if app.activeSessionTab() != second || app.sidebar.selectedHost != 2 || app.selectorLabel(second) != "prod-api · 右" {
		t.Fatal("browsing changed the active target")
	}
	clickNavigation(t, view, "会话")
	second.host = store.Host{ID: 2, Name: "staging-db", TagIDs: []int64{2}}
	view.Frame()
	if !view.HasText("prod-api · 左") || !view.HasText("staging-db · 右") || app.hostEnvSeverity(app.activeSessionTab()) != envStaging {
		t.Fatalf("mixed pane labels: %v", view.Texts())
	}
	clickNavigation(t, view, "折叠 分屏")
	if app.selectorLabel(second) != "staging-db · 右" {
		t.Fatal("collapsed mixed group did not identify the actual host")
	}
	app.toggleSidebar()
	view.Frame()
	clickNavigation(t, view, "会话选择器")
	if err := view.ChooseMenuItem("prod-api · 左"); err != nil {
		t.Fatal(err)
	}
	if app.activeSessionTab() != first || app.sidebarVisible() || app.selectorLabel(first) != "prod-api · 左" || app.hostEnvSeverity(first) != envProd {
		t.Fatalf("hidden selection = %q", app.selectorLabel(first))
	}
	app.toggleSidebar()
	for i := 4; i < 36; i++ {
		app.addWorkspaceTab(&SessionTab{id: i, host: store.Host{ID: int64(i), Name: fmt.Sprintf("host-%d", i)}})
	}
	view.Frame()
	app.focusTerminalPane(first)
	view.Frame()
	if app.selectorLabel(first) != "" {
		t.Fatal("switching failed to reveal active item")
	}
	app.sidebar.sessionScroll.Y = app.sidebar.sessionScroll.MaxY
	view.Frame()
	if app.selectorLabel(first) != "prod-api · 左" {
		t.Fatalf("missing offscreen selector: %q", app.selectorLabel(first))
	}
	before := app.sidebar.sessionScroll.Y
	clickNavigation(t, view, "主机")
	clickNavigation(t, view, "会话")
	if app.sidebar.sessionScroll.Y != before {
		t.Fatal("switching sidebar pages reset scroll")
	}
}

func TestSessionNavigationBackgroundSignals(t *testing.T) {
	app := newUnlockedTestApp(t)
	first := &SessionTab{id: 1, host: store.Host{ID: 1, Name: "api"}}
	app.addWorkspaceTab(first)
	group := first.workspace
	peer := &SessionTab{id: 2, workspace: group, host: first.host, authPrompt: &authChallengeDialog{}, notifyState: "err"}
	first.hardwareWaiting = true
	first.guardPrompt = &guardConfirmationDialog{}
	group.root = &terminalPaneLayout{first: group.root, second: &terminalPaneLayout{pane: peer}}
	app.tabs = append(app.tabs, peer)
	app.addWorkspaceTab(&SessionTab{id: 3, host: store.Host{ID: 2, Name: "other"}})
	view := ui.NewTester(app.View, 1280, 820)
	for _, collapsed := range []bool{false, true} {
		group.collapsed = collapsed
		view.Frame()
		for _, label := range []string{"待认证", "等待硬件签名", "待确认", "后台长任务以非零状态退出"} {
			if !slices.Contains(view.Texts(), label) {
				t.Fatalf("signal %q missing, collapsed=%v, labels=%v", label, collapsed, view.Texts())
			}
		}
	}
	peer.authPrompt = nil
	first.guardPrompt = nil
	group.active = peer
	view.Frame()
	clickNavigation(t, view, "等待硬件签名")
	if app.activeSessionTab() != first {
		t.Fatal("group signal did not reveal the pane waiting for a signature")
	}
	first.hardwareWaiting = false
	if peer.notifyState != "err" {
		t.Fatal("sibling selection cleared completion")
	}
	app.focusTerminalPane(peer)
	view.Frame()
	if peer.notifyState != "" || view.HasText("待确认") || view.HasText("后台长任务以非零状态退出") {
		t.Fatal("stale completion or pending confirmation")
	}
}

func TestSidebarNavigationHostFilters(t *testing.T) {
	app := newUnlockedTestApp(t)
	app.hostGroups = []store.HostLabel{{ID: 1, Name: "prod"}}
	app.hostTags = []store.HostLabel{{ID: 7, Name: "web"}}
	app.hosts = []store.Host{
		{ID: 1, Name: "jump", IsBastion: true},
		{ID: 2, Name: "api", Address: "192.0.2.2", Username: "ops", Port: 22, GroupID: 1, TagIDs: []int64{7}, JumpIDs: []int64{1}},
		{ID: 3, Name: "api", Address: "192.0.2.3", Username: "ops", Port: 22, GroupID: 1, TagIDs: []int64{7}},
		{ID: 4, Name: "pending", RoutePending: true, AuthType: store.AuthPending},
	}
	view := ui.NewTester(app.View, 960, 640)
	clickNavigation(t, view, "折叠分组 prod")
	if !view.HasText("展开分组 prod") || view.HasText("192.0.2.2") {
		t.Fatal("collapsed group still shows its members")
	}
	for _, pair := range [][]string{{"分组", "prod"}, {"标签", "web"}, {"跳板机", "jump"}} {
		clickNavigation(t, view, "筛选主机")
		if err := view.ChooseMenuItem(pair...); err != nil {
			t.Fatal(err)
		}
	}
	app.requestHostSearchFocus()
	view.Frame()
	view.Type("ops")
	if !app.hostSearchFocused() || app.hostQuery != "ops" || !view.HasText("api · 192.0.2.2") || view.HasText("api · 192.0.2.3") {
		t.Fatalf("combined search and filters failed: %q %v", app.hostQuery, view.Texts())
	}
	clickNavigation(t, view, "重置筛选")
	if app.inventoryFiltered() || !app.collapsedGroups[1] {
		t.Fatal("reset lost a prior grouping or retained active filters")
	}
	if err := view.RightClick("选择主机 pending"); err != nil {
		t.Fatal(err)
	}
	if err := view.ChooseMenuItem("连接"); err == nil || len(app.tabs) != 0 {
		t.Fatal("pending host can connect")
	}
	if err := view.ChooseMenuItem("编辑"); err != nil || !app.hostOpen || app.hostModal.editingID != 4 {
		t.Fatalf("edit action failed: %v", err)
	}
	app.closeHostModal()
	view.Frame()
	if err := view.RightClick("选择主机 pending"); err != nil {
		t.Fatal(err)
	}
	if err := view.ChooseMenuItem("删除"); err != nil || !app.deleteAsk || app.deleteTarget.ID != 4 {
		t.Fatalf("deletion confirmation failed: %v", err)
	}
}

func TestSidebarNavigationConnectAndSplit(t *testing.T) {
	app := newUnlockedTestApp(t)
	if err := terminal.Load(); err != nil {
		t.Fatal(err)
	}
	const fixturePass = "navigation-fixture"
	server := newTestSSHServer(t, fixturePass)
	app.dialConnFn = server.dial
	app.openAddHostModal()
	app.hostModal.name = "staging"
	app.hostModal.address = "192.0.2.10"
	app.hostModal.username = "ops"
	app.hostModal.authType = store.AuthPassword
	app.hostModal.password = fixturePass
	app.saveHostForm()
	if len(app.hosts) != 1 {
		t.Fatal(app.hostModal.errMsg)
	}
	if err := app.store.UpsertKnownHost(&store.KnownHost{
		HostID: app.hosts[0].ID, KeyType: server.pubKey.Type(), Fingerprint: ssh.FingerprintSHA256(server.pubKey), PublicKeyBase64: base64.StdEncoding.EncodeToString(server.pubKey.Marshal()),
	}); err != nil {
		t.Fatal(err)
	}
	view := ui.NewTester(app.View, 1280, 820)
	row, ok := view.Find("选择主机 staging")
	if !ok {
		t.Fatalf("missing host: %v", view.Texts())
	}
	view.ClickAt(row.X+26, row.Y+row.H/2)
	if len(app.tabs) != 0 {
		t.Fatal("single click opened a session")
	}
	view.ClickAt(row.X+26, row.Y+row.H/2)
	wait := func(count int) {
		t.Helper()
		waitCond(t, 3*time.Second, func() bool {
			app.uiMu.Lock()
			defer app.uiMu.Unlock()
			return len(app.tabs) == count && app.activeSessionTab().status == "connected"
		}, "sidebar activated a live pane")
		view.Frame()
	}
	wait(1)
	clickNavigation(t, view, "显示侧边栏")
	if err := view.RightClick("选择主机 staging"); err != nil {
		t.Fatal(err)
	}
	if err := view.ChooseMenuItem("在右侧分屏打开"); err != nil {
		t.Fatal(err)
	}
	wait(2)
	if !app.hostSearchVisible() {
		t.Fatal("creating a split replaced the pinned inventory")
	}
	clickNavigation(t, view, "会话")
	if !view.HasText("切换窗格 2 staging") || !view.HasText("右") {
		t.Fatalf("new pane missing from tree: %v", view.Texts())
	}
}

func TestSidebarNavigationFooter(t *testing.T) {
	app := newUnlockedTestApp(t)
	opened := make(chan string, 2)
	app.openDirFn = func(path string) error { opened <- path; return nil }
	current := &SessionTab{id: 1, host: store.Host{ID: 1, Name: "api"}}
	app.addWorkspaceTab(current)
	view := ui.NewTester(app.View, 1280, 820)
	for _, lang := range []string{LangZhCN, LangEn} {
		app.setLanguage(lang)
		view.Frame()
		clickNavigation(t, view, app.tr("更多", "More"))
		for _, name := range []string{app.tr("录像", "Recordings"), app.tr("审计", "Audit"), app.tr("终端偏好设置…", "Terminal Preferences…")} {
			if !slices.Contains(view.Menu(), name) {
				t.Fatalf("missing %s in %v", name, view.Menu())
			}
		}
		if err := view.ChooseMenuItem(app.tr("数据目录", "Data Directory")); err != nil {
			t.Fatal(err)
		}
		select {
		case path := <-opened:
			if path != app.dataDir || app.activeSessionTab() != current {
				t.Fatal("wrong data dir or switched session")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("data directory action did not launch")
		}
	}
	clickNavigation(t, view, "Lock")
	if app.unlocked || app.activeSessionTab() != nil || strings.Contains(strings.Join(view.Texts(), " "), "api") {
		t.Fatal("lock action retained session state")
	}
}
