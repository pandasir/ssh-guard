package desktopui

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

func TestClientFolderPreviewAndImport(t *testing.T) {
	app := newUnlockedTestApp(t)
	view := ui.NewTester(app.View, 960, 640)
	clickNavigation(t, view, "筛选主机")
	if err := view.ChooseMenuItem("从其他客户端导入…"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if !view.HasText("选择文件…") || !view.HasText("选择文件夹…") {
		t.Fatalf("missing picker: %v", view.Texts())
	}
	root := t.TempDir()
	dir := filepath.Join(root, "生产", "华北")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"api", "db"} {
		data := "[CONNECTION]\nProtocol=SSH\nHost=" + name + ".example\nPort=2200\n[CONNECTION:AUTHENTICATION]\nUserName=ops\nPassword=unused-private-value\n"
		if err := os.WriteFile(filepath.Join(dir, name+".xsh"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "bad.xsh"), []byte("wrong format"), 0600); err != nil {
		t.Fatal(err)
	}
	south := filepath.Join(root, "生产", "华南")
	if err := os.MkdirAll(south, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(south, "api.xsh"), []byte("[CONNECTION]\nHost=south.example\nUserName=ops"), 0600); err != nil {
		t.Fatal(err)
	}
	rows, skipped, err := app.previewClientFiles(t.Context(), "Xshell", []string{root})
	if err != nil || len(rows) != 3 || skipped != 1 {
		t.Fatalf("preview = %+v skipped=%d %v", rows, skipped, err)
	}
	app.hostImport.setProfiles(rows)
	view.Frame()
	if !view.HasText("生产/华北/api  ·  ops@api.example:2200") || strings.Contains(strings.Join(view.Texts(), " "), "unused-private-value") {
		t.Fatalf("preview: %v", view.Texts())
	}
	if !view.HasText("生产/华南/api  ·  ops@south.example") || !app.hostImport.rows[2].selected {
		t.Fatalf("duplicate display name lost: %v", view.Texts())
	}
	if groups, err := app.store.ListHostLabels(store.GroupLabel); err != nil || len(groups) != 0 {
		t.Fatal("preview mutated inventory")
	}
	clickNavigation(t, view, "生产/华北/db  ·  ops@db.example:2200")
	clickNavigation(t, view, "导入所选主机")
	waitCond(t, 2*time.Second, func() bool {
		app.uiMu.Lock()
		defer app.uiMu.Unlock()
		return app.hostImport == nil
	}, "client host import")
	if len(app.hosts) != 2 || len(app.hostGroups) != 3 || len(app.sshKeys) > 0 {
		t.Fatalf("inventory: %+v %+v", app.hosts, app.hostGroups)
	}
	groups := map[string]string{"api.example": "生产/华北", "south.example": "生产/华南"}
	for _, saved := range app.hosts {
		host, err := app.store.GetHost(saved.ID)
		if err != nil || host.AuthType != store.AuthPending || !host.GuardEnabled || host.EncSecretData != "" || host.SSHKeyID != 0 || host.Username != "ops" || app.groupPath(host.GroupID) != groups[host.Address] {
			t.Fatalf("imported host: %+v %v", host, err)
		}
	}
	again, _, err := app.previewClientFiles(t.Context(), "Xshell", []string{root})
	if err != nil || len(again) != 3 || again[0].Conflict == "" || again[1].Conflict != "" || again[2].Conflict == "" {
		t.Fatalf("repeat import: %+v, %v", again, err)
	}
	for _, name := range []string{"db.example.org", "192.168.1.10"} {
		contents := "Present=1\nHostName=" + name + "\nProtocol=ssh\nPortNumber=22\nUserName=ops\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "unrelated.txt"), []byte("HostName=unrelated.example"), 0600); err != nil {
		t.Fatal(err)
	}
	putty, skipped, err := app.previewClientFiles(t.Context(), "PuTTY", []string{root})
	if err != nil || len(putty) != 2 || skipped != 0 || putty[0].Name != "192.168.1.10" || putty[1].Name != "db.example.org" || putty[1].GroupPath != "生产/华北" {
		t.Fatalf("PuTTY folder: %+v skipped=%d err=%v", putty, skipped, err)
	}
}

func TestClientFolderExportContainers(t *testing.T) {
	app := newUnlockedTestApp(t)
	root := t.TempDir()
	for _, dir := range []string{"terminal", "生产"} {
		if err := os.Mkdir(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	wind := []byte(`[{"session.target":"ops@host.example","session.protocol":"SSH","session.group":"Ops>East"}]`)
	if err := os.WriteFile(filepath.Join(root, "terminal", "user.sessions"), wind, 0o600); err != nil {
		t.Fatal(err)
	}
	rows, skipped, err := app.previewClientFiles(t.Context(), "WindTerm", []string{root})
	if err != nil || skipped != 0 || len(rows) != 1 || rows[0].Address != "host.example" || rows[0].GroupPath != "Ops/East" {
		t.Fatalf("WindTerm user.sessions: %+v skipped=%d err=%v", rows, skipped, err)
	}
	var data bytes.Buffer
	w := zip.NewWriter(&data)
	member, err := w.Create("华东/app.xsh")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := member.Write([]byte("[CONNECTION]\nHost=app.example\nUserName=ops")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "生产", "sessions.xts"), data.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	rows, skipped, err = app.previewClientFiles(t.Context(), "Xshell", []string{root})
	if err != nil || skipped != 0 || len(rows) != 1 || rows[0].Name != "app" || rows[0].GroupPath != "生产/华东" {
		t.Fatalf("Xshell archive: %+v skipped=%d err=%v", rows, skipped, err)
	}
}

func TestInventoryNestedDragAndBatchEdit(t *testing.T) {
	app := newUnlockedTestApp(t)
	for _, path := range []string{"Production/East", "Staging"} {
		if err := app.store.SaveHostLabel(store.GroupLabel, 0, path); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.store.SaveHostLabel(store.TagLabel, 0, "web"); err != nil {
		t.Fatal(err)
	}
	writer := testCredentialWriter(t, app)
	for _, name := range []string{"api", "db"} {
		if _, err := writer.CreateHost(&store.Host{Name: name, Address: name + ".example", Username: "ops", Port: 22, AuthType: store.AuthInteractive}); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.loadHosts(); err != nil {
		t.Fatal(err)
	}
	view := ui.NewTester(app.View, 980, 680)
	drag := func(from, to string) {
		t.Helper()
		start, ok := view.Find(from)
		end, found := view.Find(to)
		if !ok || !found {
			t.Fatalf("cannot drag %s to %s in %v", from, to, view.Texts())
		}
		view.Press(start.X+start.W/2, start.Y+start.H/2)
		view.Move(start.X+start.W/2+12, start.Y+start.H/2)
		view.Move(end.X+end.W/2, end.Y+end.H/2)
		view.Release(end.X+end.W/2, end.Y+end.H/2)
		view.Frame()
	}
	clickNavigation(t, view, "选择主机 api")
	if err := view.ClickWith(ui.Ctrl, "选择主机 db"); err != nil {
		t.Fatal(err)
	}
	if !view.HasText("整理 2") {
		t.Fatalf("multi-selection: %v", view.Texts())
	}
	drag("选择主机 db", "折叠分组 East")
	for _, h := range app.hosts {
		if app.groupPath(h.GroupID) != "Production/East" {
			t.Fatalf("host %s not moved: %v", h.Name, view.Texts())
		}
	}
	clickNavigation(t, view, "折叠分组 Production")
	if view.HasText("选择主机 db") || view.HasText("折叠分组 East") {
		t.Fatal("collapsed parent still shows children")
	}
	app.groupFilter = app.hostGroups[0].ID
	if len(app.filteredHosts()) != 2 {
		t.Fatal("parent filter lost nested hosts")
	}
	app.resetInventoryFilters()
	clickNavigation(t, view, "展开分组 Production")
	drag("折叠分组 East", "折叠分组 Staging")
	if app.groupPath(app.hosts[0].GroupID) != "Staging/East" {
		t.Fatalf("group not moved: %+v", app.hostGroups)
	}
	for _, action := range []string{"添加", "移除"} {
		clickNavigation(t, view, "筛选主机")
		if err := view.ChooseMenuItem("多选主机"); err != nil {
			t.Fatal(err)
		}
		clickNavigation(t, view, "全选")
		clickNavigation(t, view, "整理 2")
		clickNavigation(t, view, action)
		clickNavigation(t, view, "应用")
		for _, h := range app.hosts {
			if slices.Contains(h.TagIDs, app.hostTags[0].ID) != (action == "添加") || app.groupPath(h.GroupID) != "Staging/East" {
				t.Fatalf("batch %s: %+v", action, h)
			}
		}
	}
	app.lang = LangEn
	app.sidebarWidth = minSidebarWidth
	app.sidebar.selectedHosts = map[int64]bool{app.hosts[0].ID: true}
	view.Frame()
	for _, label := range []string{"Run on Hosts", "End Selection"} {
		button, ok := view.Find(label)
		if !ok || button.W < 20 || button.X+button.W > workspaceRailWidth+minSidebarWidth {
			t.Fatalf("narrow sidebar clipped %q: %+v", label, button)
		}
	}
	clickNavigation(t, view, "Run on Hosts")
	if app.snippets == nil || app.snippets.script == nil || !view.HasText("Script") {
		t.Fatal("multi-selection did not open the script editor")
	}
	for _, target := range app.snippets.script.targets {
		if target.selected != (target.host.ID == app.hosts[0].ID) {
			t.Fatal("batch targets do not match the sidebar selection")
		}
	}
}
