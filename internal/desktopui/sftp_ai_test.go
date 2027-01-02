package desktopui

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/sshproxy"

	"github.com/egoist/mygo/ui"
	codeeditor "github.com/egoist/mygo/ui/editor"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

func TestSFTPAIDiffEditsAndLimits(t *testing.T) {
	for _, tc := range []struct{ original, replacement string }{
		{"a\nb\nc", "head\na\nb\ntail"},
		{"a\nb\nc\n", "a\nc\n"},
		{"a\n", "a"}, {"a", "a\n"}, {"a", ""}, {"中文\n", "\t中文\n"},
	} {
		content := codeeditor.NewBuffer("prefix" + tc.original + "suffix")
		sel := codeeditor.Selection{Anchor: 6 + len(tc.original), Head: 6}
		diff := newSFTPAIDiff(tc.original, tc.replacement)
		for i := range diff.selected {
			diff.selected[i] = true
		}
		if !diff.apply(content, sel, content.Version()) || content.String() != "prefix"+tc.replacement+"suffix" {
			t.Fatalf("incomplete replacement %q -> %q: %q", tc.original, tc.replacement, content.String())
		}
		if !content.Undo() || content.String() != "prefix"+tc.original+"suffix" || content.CanUndo() {
			t.Fatal("review must be a single undo step")
		}
	}
	content := codeeditor.NewBuffer("a\r\n" + strings.Repeat("x", sshproxy.MaxRemoteTextBytes-4))
	version := content.Version()
	selection := codeeditor.Selection{Head: 2}
	for _, invalid := range []string{"abc\n", "\x00\n"} {
		diff := newSFTPAIDiff("a\n", invalid)
		diff.selected[0] = true
		if diff.apply(content, selection, version) || content.Version() != version || content.CanUndo() {
			t.Fatal("unsafe or oversized edit modified the buffer")
		}
	}
	diff := newSFTPAIDiff("a\n", "ab\n")
	diff.selected[0] = true
	if !diff.apply(content, selection, version) {
		t.Fatal("exact 1 MiB edit rejected")
	}
	var out strings.Builder
	content.WriteTo(&out)
	if out.Len() != sshproxy.MaxRemoteTextBytes || !strings.HasPrefix(out.String(), "ab\r\n") {
		t.Fatal("CRLF byte count changed")
	}
	content.Undo()
	if diff.apply(content, selection, version) {
		t.Fatal("stale version with identical text accepted")
	}
}

func openAIEditorFixture(t *testing.T, modelURL, data string) (*App, *SessionTab, *ui.Tester) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fixture requires POSIX staging permissions")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "nginx.conf")
	if err := os.WriteFile(file, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	app, pane := newEditorTestApp(t, dir)
	enableTestAI(t, app, modelURL)
	view := ui.NewTester(app.View, 960, 640)
	app.runUI(func() { app.handleTerminalOpenLink(pane.id, file) })
	panel := pane.remoteFiles
	waitForDrawer(t, app, "selected configuration", func() bool { return !panel.busy && panel.selectedName == "nginx.conf" })
	view.Frame()
	view.Key(0, ui.KeySpace)
	waitForDrawer(t, app, "preview", func() bool { return panel.preview != nil && !panel.preview.loading })
	view.Frame()
	if view.HasText("AI 审阅") {
		t.Fatal("read-only preview exposed configuration editing")
	}
	clickNavigation(t, view, "编辑")
	waitForDrawer(t, app, "editable file", func() bool { return panel.editor != nil && panel.editor.revision != nil })
	pane.term.Feed([]byte("\x1b[2J\x1b[H$ "))
	view.Frame()
	return app, pane, view
}

func TestSFTPAISelectiveApplyAndExplicitSave(t *testing.T) {
	const original = "  proxy_read_timeout 60s;\n  # 上传\n  client_max_body_size 1m;\n"
	const revised = "  proxy_read_timeout 90s;\n  # 上传\n  client_max_body_size 10m;\n"
	const prefix = "# outside-selection\nserver {\n"
	const task = "调整超时和上传大小"
	const data = prefix + original + "}\n"
	captured := make(chan aiTestPayload, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body aiTestPayload
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		captured <- body
		answer, _ := json.Marshal(map[string]string{"replacement": revised})
		replyAI(w, string(answer))
	}))
	defer server.Close()
	app, pane, view := openAIEditorFixture(t, server.URL, data)
	panel := pane.remoteFiles
	editor := panel.editor
	file := editor.path
	uploads := func() []string {
		t.Helper()
		logs, err := app.store.ListAuditLogs(50)
		if err != nil {
			t.Fatal(err)
		}
		var results []string
		for _, log := range logs {
			if log.EventType == "SFTP_UPLOAD" {
				results = append(results, log.Result)
			}
		}
		return results
	}
	editor.content.Set(data + "# unsaved\n")
	view.Frame()
	editor.view.Select(len(prefix), len(prefix)+len(original))
	view.Frame()
	clickNavigation(t, view, "AI 审阅")
	view.Frame()
	d := editor.review
	if d == nil || d.text != original || len(captured) != 0 {
		t.Fatal("incorrect scope or implicit request", editor.message)
	}
	clickNavigation(t, view, "修订")
	clickNavigation(t, view, "要求")
	view.Type(task)
	saveWorkspaceFrame(t, view, "sftp-ai-preview-zh.png")
	clickNavigation(t, view, "发送")
	waitCond(t, 4*time.Second, func() bool { view.Frame(); return d.request == nil }, "revision")
	if d.diff == nil || len(d.diff.selected) != 2 || len(captured) != 1 {
		t.Fatalf("expected two local hunks after one request: %s %v", d.err, view.Texts())
	}
	message := <-captured
	if len(message.Messages) != 2 || message.Messages[1].Content != task+"\n\n"+original || strings.Contains(message.Messages[0].Content, "nginx.conf") {
		t.Fatal("request differs from approved selection and task")
	}
	clickNavigation(t, view, "采纳第 2 处")
	view.Frame()
	saveWorkspaceFrame(t, view, "sftp-ai-review-zh.png")
	app.setLanguage(LangEn)
	view.Frame()
	saveWorkspaceFrame(t, view, "sftp-ai-review-en.png")
	clickNavigation(t, view, "Apply Selected")
	view.Frame()
	want := strings.Replace(data, "1m;", "10m;", 1) + "# unsaved\n"
	if editor.review != nil || editor.content.String() != want || len(uploads()) != 0 || !view.Focused("File contents") {
		t.Fatal("application changed unintended lines, uploaded, or failed to restore editor focus", view.Texts())
	}
	if got, err := os.ReadFile(file); err != nil || string(got) != data {
		t.Fatal("remote file changed before save", err)
	}
	if !editor.content.Undo() || editor.content.String() != data+"# unsaved\n" || !editor.content.Redo() {
		t.Fatal("undo/redo lost pre-existing edits")
	}
	view.Frame()
	clickNavigation(t, view, "Save and Replace")
	waitForDrawer(t, app, "saved changes", func() bool { return panel.editor == nil && !panel.busy })
	if got, err := os.ReadFile(file); err != nil || string(got) != want || !slices.Equal(uploads(), []string{"complete"}) {
		t.Fatal("explicit save failed or produced duplicate audit records", err)
	}
}

func TestSFTPAIReviewBoundaries(t *testing.T) {
	captured := make(chan aiTestPayload, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body aiTestPayload
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		captured <- body
		replyAI(w, "Please check the destination.")
	}))
	defer server.Close()
	const data = "secret=private-token\nport=80\n"
	app, pane, view := openAIEditorFixture(t, server.URL, data)
	panel := pane.remoteFiles
	editor := panel.editor
	open := func() { app.openSFTPAIReview(pane, panel, editor) }
	open()
	if editor.review != nil {
		t.Fatal("empty selection accepted")
	}
	editor.content.Set(strings.Repeat("z", ai.MaxTextBytes+1))
	editor.view.Select(0, editor.content.Len())
	open()
	if editor.review != nil || !strings.Contains(editor.message, "64 KiB") {
		t.Fatal("oversize selection not refused")
	}
	editor.content.Set(data)
	editor.view.Select(0, editor.content.Len())
	open()
	d := editor.review
	if d == nil || d.canRevise() || !strings.Contains(d.text, "⟦REDACTED⟧") {
		t.Fatal("redacted selection eligible for automated replacement")
	}
	view.Frame()
	clickNavigation(t, view, "检查")
	clickNavigation(t, view, "要求")
	view.Type("token=second-secret")
	clickNavigation(t, view, "发送")
	if d.request != nil || len(captured) != 0 || strings.Contains(d.task, "second-secret") {
		t.Fatal("edited preview was not rechecked")
	}
	clickNavigation(t, view, "发送")
	waitCond(t, 4*time.Second, func() bool { view.Frame(); return d.request == nil }, "configuration check")
	if d.diff != nil || d.reply == "" || len(captured) != 1 || editor.content.String() != data {
		t.Fatal("review altered file or failed", d.err)
	}
	request := <-captured
	if len(request.Messages) != 2 || request.Messages[1].Content != d.task+"\n\n"+d.text || strings.Contains(request.Messages[1].Content, "private-token") {
		t.Fatal("secret or unapproved content in request")
	}
	view.Key(0, ui.KeyEscape)
	view.Frame()
	if panel.editor != editor || editor.review != nil || d.reply != "" || d.text != "" {
		t.Fatal("Esc did not clear review and preserve editor")
	}
	editor.view.Select(0, editor.content.Len())
	open()
	d = editor.review
	settings, err := app.store.AISettings(t.Context(), app.vault)
	if err != nil {
		t.Fatal(err)
	}
	settings.Hosts[pane.host.ID] = ai.Disabled
	if err := app.store.SaveAISettings(t.Context(), app.vault, settings, nil, false); err != nil {
		t.Fatal(err)
	}
	app.sendSFTPAIReview(pane, panel, editor, d)
	if editor.review != nil || d.text != "" || len(captured) != 0 {
		t.Fatal("stale policy or selection survived")
	}
	open()
	if editor.review != nil || len(captured) != 0 {
		t.Fatal("disabled host sent a request")
	}
}

func TestSFTPAIRejectsSelectionsInsideCredentials(t *testing.T) {
	app, pane, _ := openAIEditorFixture(t, "http://127.0.0.1:11434/v1", "port=80\n")
	panel := pane.remoteFiles
	editor := panel.editor
	for _, data := range []string{
		"api_key = Example\n",
		"-----BEGIN PRIVATE KEY-----\nfirst\nExample\nlast\n-----END PRIVATE KEY-----\n",
		"secret: !!str |\n  first\n  Example\n",
		"api_key = \"\"\"\nfirst\nExample\n\"\"\"\n",
		"https://alice:Example@host/path\n",
	} {
		editor.content.Set(data + "port=80\n")
		start := strings.Index(data, "Example")
		editor.view.Select(start, start+len("Example"))
		app.openSFTPAIReview(pane, panel, editor)
		if editor.review != nil || editor.message == "" {
			t.Fatal("allowed selection inside a credential")
		}
		editor.view.Select(len(data), editor.content.Len())
		app.openSFTPAIReview(pane, panel, editor)
		if editor.review == nil || editor.review.text != "port=80\n" || !editor.review.canRevise() {
			t.Fatal("unrelated credentials affected a safe selection", editor.message)
		}
		editor.closeAIReview()
	}
}

// Drop the acknowledgement after the server publishes the reviewed edit.
type dropAIEditReply struct {
	ssh.Channel
	target string
}

func (ch dropAIEditReply) Write(packet []byte) (int, error) {
	if data, err := os.ReadFile(ch.target); err == nil && string(data) == "port=82\n" {
		_ = ch.Close()
		return 0, io.ErrClosedPipe
	}
	return ch.Channel.Write(packet)
}

func TestSFTPAIConflictAndLostAcknowledgement(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture requires POSIX staging permissions")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "proxy.conf")
	if err := os.WriteFile(file, []byte("port=80\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	server := newTestSSHServer(t, "fixture")
	server.sftpHandler = func(channel ssh.Channel) {
		s, err := sftp.NewServer(dropAIEditReply{channel, file}, sftp.WithServerWorkingDirectory(dir))
		if err == nil {
			_ = s.Serve()
		}
	}
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		replyAI(w, `{"replacement":"port=82\n"}`)
	}))
	defer model.Close()
	app, pane := connectedFixture(t, server)
	enableTestAI(t, app, model.URL)
	view := ui.NewTester(app.View, 960, 640)
	app.runUI(func() { app.handleTerminalOpenLink(pane.id, file) })
	panel := pane.remoteFiles
	waitForDrawer(t, app, "selected file", func() bool { return !panel.busy })
	app.runUI(func() { app.openRemoteTextEditorPath(pane, panel, file) })
	for attempt := range 2 {
		waitForDrawer(t, app, "open or reload file", func() bool { return panel.editor != nil && panel.editor.revision != nil })
		view.Frame()
		editor := panel.editor
		if attempt == 1 && editor.content.String() != "port=81\n" {
			t.Fatal("reload did not discard the stale revision")
		}
		view.Command("selectAll")
		clickNavigation(t, view, "AI 审阅")
		clickNavigation(t, view, "修订")
		clickNavigation(t, view, "发送")
		waitCond(t, 4*time.Second, func() bool { view.Frame(); return editor.review != nil && editor.review.diff != nil }, "revision")
		clickNavigation(t, view, "采纳第 1 处")
		clickNavigation(t, view, "应用所选")
		if attempt == 0 {
			if err := os.WriteFile(file, []byte("port=81\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		clickNavigation(t, view, "保存并替换")
		waitForDrawer(t, app, "save rejected or unconfirmed", func() bool { return editor.needsReopen })
		view.Frame()
		if attempt == 0 {
			clickNavigation(t, view, "重新加载")
		}
	}
	app.saveRemoteTextEditor(pane, panel, panel.editor)
	logs, err := app.store.ListAuditLogs(50)
	if err != nil {
		t.Fatal(err)
	}
	var uploads []string
	for _, entry := range logs {
		if entry.EventType == "SFTP_UPLOAD" {
			uploads = append(uploads, entry.Result)
		}
	}
	if panel.editor.saving || !slices.Equal(uploads, []string{"unknown", "failed"}) {
		t.Fatalf("unexpected retry or outcomes %v", uploads)
	}
}

func TestSFTPAIReviewInvalidation(t *testing.T) {
	app, pane, view := openAIEditorFixture(t, "http://127.0.0.1:11434/v1", "port=80\n")
	panel := pane.remoteFiles
	for _, action := range []string{"edit", "close", "switch", "lock"} {
		if panel.editor == nil {
			app.runUI(func() { app.openRemoteTextEditorPath(pane, panel, filepath.Join(panel.list.Path, "nginx.conf")) })
			waitForDrawer(t, app, "reopen file", func() bool { return panel.editor != nil && panel.editor.revision != nil })
		}
		editor := panel.editor
		editor.view.Select(0, editor.content.Len())
		app.openSFTPAIReview(pane, panel, editor)
		d := editor.review
		if d == nil {
			t.Fatal(action, editor.message)
		}
		ctx, cancel := context.WithCancel(t.Context())
		d.request = &aiRequest{cancel: cancel}
		view.Frame()
		app.runUI(func() {
			switch action {
			case "edit":
				editor.content.Set("port=99\n")
			case "close":
				app.closeRemoteTextEditor(panel)
			case "switch":
				app.addWorkspaceTab(&SessionTab{id: 20, kind: tabKindLocal, title: "local"})
				app.activatePane(pane)
			case "lock":
				app.LockVault("fixture")
			}
		})
		view.Frame()
		if ctx.Err() == nil || editor.review != nil || d.text != "" || d.request != nil {
			t.Fatal(action, "did not invalidate request and clear text")
		}
		cancel()
	}
}
