package desktopui

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

func TestAISettingsDialogAndPreferences(t *testing.T) {
	app := newUnlockedTestApp(t)
	if err := app.store.SaveHostLabel(store.GroupLabel, 0, "staging"); err != nil {
		t.Fatal(err)
	}
	writer, err := app.store.NewCredentialWriter(app.vault)
	if err != nil {
		t.Fatal(err)
	}
	id, err := writer.CreateHost(&store.Host{Name: "web", Address: "example.org", Port: 22, Username: "ops", AuthType: store.AuthInteractive})
	if err != nil {
		t.Fatal(err)
	}
	if err := app.loadHosts(); err != nil {
		t.Fatal(err)
	}
	app.tofuOpen = true
	app.openAISettings()
	if app.aiSettings != nil {
		t.Fatal("settings took focus from a security prompt")
	}
	app.tofuOpen = false
	app.openCommandPalette()
	items := filterPaletteItems(app.collectPaletteItems(), "AI 设置")
	if len(items) == 0 || items[0].id != "action:ai_settings" {
		t.Fatal("settings missing while AI is disabled")
	}
	app.executePaletteItem(items[0])
	view := ui.NewTester(app.View, 960, 640)
	view.Frame()
	d := app.aiSettings
	if d == nil || app.aiEnabled || app.commandPalette != nil || !view.HasText("AI 设置") {
		t.Fatal("settings did not open in the disabled state")
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
	}))
	defer server.Close()
	const model, key = "private-ui-model", "private-ui-credential"
	clickNavigation(t, view, "允许")
	clickNavigation(t, view, "服务地址")
	view.Type(server.URL + "/v1/")
	clickNavigation(t, view, "模型")
	view.Type(model)
	clickNavigation(t, view, "API Key")
	view.Type(key)
	if d.key != key || d.settings.Model != model || d.settings.Policy != ai.Allow || view.HasText(key) {
		t.Fatal("credentials were visible or fields were not updated")
	}
	clickNavigation(t, view, "选择…")
	clickNavigation(t, view, "· staging")
	clickNavigation(t, view, "分组访问权限")
	view.Key(0, ui.KeyDown)
	view.Key(0, ui.KeyDown)
	view.Key(0, ui.KeyEnter)
	clickNavigation(t, view, "选择…")
	clickNavigation(t, view, "· web")
	clickNavigation(t, view, "主机访问权限")
	view.Key(0, ui.KeyDown)
	view.Key(0, ui.KeyEnter)
	saveWorkspaceFrame(t, view, "ai-settings.png")
	clickNavigation(t, view, "保存")
	if !app.aiEnabled || app.aiSettings != nil || d.key != "" || d.address != "" {
		t.Fatalf("save failed or retained a plaintext draft: %s", d.err)
	}
	cfg, err := app.store.AISettings(t.Context(), app.vault)
	if err != nil || cfg.BaseURL != server.URL+"/v1" || cfg.Model != model || !cfg.HasKey ||
		cfg.Groups[app.hostGroups[0].ID] != ai.LocalOnly || cfg.Hosts[id] != ai.Disabled {
		t.Fatalf("saved settings mismatch: group=%q host=%q err=%v", cfg.Groups[app.hostGroups[0].ID], cfg.Hosts[id], err)
	}
	app.setLanguage(LangEn)
	app.openAISettings()
	view.Frame()
	if !view.HasText("AI Settings") || !view.HasText("Clear saved key") || app.aiSettings.key != "" {
		t.Fatal("missing English controls or key reloaded into form")
	}
	saveWorkspaceFrame(t, view, "ai-settings-en.png")
	app.saveUIPrefs()
	prefs, err := os.ReadFile(app.uiPrefsPath())
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{server.URL, model, key, ai.LocalOnly} {
		if bytes.Contains(prefs, []byte(marker)) {
			t.Fatal("AI data leaked to UI preferences")
		}
	}
	clickNavigation(t, view, "Off")
	clickNavigation(t, view, "Save")
	if app.aiEnabled || app.aiSettings != nil || calls.Load() != 0 {
		t.Fatal("save did not disable AI or triggered an unexpected request")
	}
}

func TestAISettingsConnectionAndKeyBinding(t *testing.T) {
	app := newUnlockedTestApp(t)
	const key = "probe-only-key"
	var original, other atomic.Int32
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		original.Add(1)
		if r.Header.Get("Authorization") != "Bearer "+key {
			t.Error("missing test key")
		}
		io.WriteString(w, `{"choices":[{"message":{"content":"OK"}}]}`)
	}))
	defer first.Close()
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		other.Add(1)
		if r.Header.Get("Authorization") != "" {
			t.Error("probe reused a key from another address")
		}
		http.Error(w, "sensitive-server-body", http.StatusUnauthorized)
	}))
	defer second.Close()
	app.openAISettings()
	d := app.aiSettings
	d.settings.Policy, d.settings.Model = ai.LocalOnly, "fixture"
	d.address, d.key = first.URL, key
	app.testAIConnection(d)
	waitForDrawer(t, app, "successful probe", func() bool { return d.testCancel == nil })
	cfg, err := app.store.AISettings(t.Context(), app.vault)
	if err != nil || !d.tested || original.Load() != 1 || cfg.Revision != 0 || app.aiEnabled {
		t.Fatal("test changed saved settings", err)
	}
	app.saveAISettings(d)
	app.openAISettings()
	d = app.aiSettings
	app.testAIConnection(d)
	waitForDrawer(t, app, "saved key probe", func() bool { return d.testCancel == nil })
	if !d.tested || original.Load() != 2 {
		t.Fatal("could not test the original endpoint with its saved key")
	}
	view := ui.NewTester(app.View, 960, 640)
	view.Frame()
	clickNavigation(t, view, "API Key")
	view.Type("new-draft-key")
	clickNavigation(t, view, "服务地址")
	view.Command("selectAll")
	view.Type(second.URL)
	if d.address != second.URL || d.key != "" || d.tested {
		t.Fatal("editing address retained a draft key or stale result")
	}
	app.testAIConnection(d)
	if d.err == "" || d.testCancel != nil || other.Load() != 0 {
		t.Fatal("changed endpoint probe was not blocked")
	}
	app.saveAISettings(d)
	if app.aiSettings != d || d.err == "" {
		t.Fatal("changed endpoint saved without resolving existing key")
	}
	view.Frame()
	clickNavigation(t, view, "清除已保存的密钥")
	if !d.clearKey {
		t.Fatal("clear saved key was not selected")
	}
	clickNavigation(t, view, "测试连接")
	waitForDrawer(t, app, "failed probe", func() bool { return d.testCancel == nil })
	cfg, err = app.store.AISettings(t.Context(), app.vault)
	if err != nil || cfg.BaseURL != first.URL || !cfg.HasKey || other.Load() != 1 ||
		!strings.Contains(d.err, "401") || strings.Contains(d.err, "sensitive-server-body") {
		t.Fatalf("failed probe result: original=%v hasKey=%v requests=%d unauthorized=%v err=%v", cfg.BaseURL == first.URL, cfg.HasKey, other.Load(), strings.Contains(d.err, "401"), err)
	}
	app.saveAISettings(d)
	cfg, err = app.store.AISettings(t.Context(), app.vault)
	if err != nil || cfg.BaseURL != second.URL || cfg.HasKey {
		t.Fatal("clear-key save failed", err)
	}
}

func TestAISettingsCancelOnCloseAndLock(t *testing.T) {
	app := newUnlockedTestApp(t)
	started, cancelled := make(chan struct{}, 2), make(chan struct{}, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		started <- struct{}{}
		select {
		case <-r.Context().Done():
			cancelled <- struct{}{}
		case <-time.After(5 * time.Second):
			t.Error("request survived cancellation")
		}
	}))
	defer server.Close()
	wait := func(ch <-chan struct{}) {
		t.Helper()
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			t.Fatal("missing test request lifecycle event")
		}
	}
	app.openAISettings()
	for _, lock := range []bool{false, true} {
		d := app.aiSettings
		app.runUI(func() {
			d.address, d.settings.Model, d.key = server.URL, "fixture", "temporary-key"
			app.testAIConnection(d)
		})
		wait(started)
		app.runUI(func() {
			if lock {
				app.LockVault("test")
			} else {
				app.closeAISettings()
			}
			app.openAISettings()
		})
		wait(cancelled)
		if d.key != "" || d.address != "" || d.testCancel != nil {
			t.Fatal("test kept credential input or pending operation")
		}
		if lock {
			if app.aiSettings != nil || app.aiEnabled {
				t.Fatal("locked settings still available")
			}
		} else if app.aiSettings == nil || app.aiSettings == d || app.aiSettings.err != "" || app.aiSettings.tested {
			t.Fatal("stale probe affected reopened settings")
		}
	}
}

func TestAISettingsDiscardActiveAIDraft(t *testing.T) {
	app := newUnlockedTestApp(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	pane := &SessionTab{id: 1, snippet: &paneSnippetOperation{ai: true, cancel: cancel}}
	app.addWorkspaceTab(pane)
	app.openAISettings()
	if pane.snippet != nil || ctx.Err() == nil {
		t.Fatal("AI command draft survived opening settings")
	}
}
