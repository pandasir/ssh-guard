package desktopui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"sync"

	"ssh-guard/internal/sshproxy"

	"github.com/egoist/mygo/ui"
	codeeditor "github.com/egoist/mygo/ui/editor"
)

type remoteTextEditor struct {
	open, loading, saving, needsReopen bool
	ctx                                context.Context
	cancel                             context.CancelFunc
	path, message                      string
	revision                           *sshproxy.RemoteTextRevision
	content                            *codeeditor.Buffer
	view                               codeeditor.State
	sizeVersion                        uint64
	bytes                              int
	mu                                 sync.Mutex
	pending                            []byte
}

func (a *App) openRemoteTextEditor(tab *SessionTab, panel *remoteFilePanel, entry fs.FileInfo) {
	if tab != a.activeSessionTab() || !a.remotePanelConnected(tab, panel) || panel.busy || panel.pending != nil || panel.editor != nil ||
		!sshproxy.IsRegularTransferFile(entry) {
		return
	}
	if panel.live.IsPTYJump() {
		panel.status, panel.failed = "交互式 PTY 跳板的 SFTP 通道连接跳板主机。请从实际端点的 SSH 会话编辑文件。", true
		return
	}
	target, err := sshproxy.RemoteFilePath(panel.list.Path, entry.Name())
	if err != nil {
		return
	}
	a.touchActivity()
	a.closeTerminalFind()
	a.cancelPaneSnippet(tab)
	ctx, cancel := context.WithCancel(context.Background())
	editor := &remoteTextEditor{open: true, loading: true, ctx: ctx, cancel: cancel, path: target}
	panel.editor, panel.status, panel.failed = editor, "", false
	go func() {
		data, revision, err := panel.live.OpenRemoteText(ctx, target)
		editor.mu.Lock()
		if ctx.Err() != nil {
			clear(data)
		} else {
			editor.pending = data
		}
		editor.mu.Unlock()
		a.runUI(func() {
			editor.mu.Lock()
			content := editor.pending
			editor.pending = nil
			editor.mu.Unlock()
			defer clear(content)
			if !a.remoteEditorCurrent(tab, panel, editor) {
				return
			}
			editor.loading = false
			if err != nil {
				editor.message = err.Error()
				editor.needsReopen = true
				return
			}
			editor.content = codeeditor.NewBuffer(string(content))
			editor.view.Buffer = editor.content
			editor.view.NoAutoClose, editor.view.NoFolding = true, true
			editor.view.SoftWrap = false
			editor.view.Label = "文件内容"
			editor.bytes, editor.sizeVersion = len(content), editor.content.Version()
			editor.revision = revision
		})
	}()
}

func (a *App) remoteEditorCurrent(tab *SessionTab, panel *remoteFilePanel, editor *remoteTextEditor) bool {
	return a.activeSessionTab() == tab && panel.editor == editor && editor.ctx.Err() == nil && a.remotePanelConnected(tab, panel)
}

func (a *App) closeRemoteTextEditor(panel *remoteFilePanel) {
	if panel == nil || panel.editor == nil {
		return
	}
	editor := panel.editor
	panel.editor = nil
	editor.cancel()
	if editor.content != nil {
		editor.content.Reset("")
	}
	editor.revision = nil
	editor.mu.Lock()
	clear(editor.pending)
	editor.pending = nil
	editor.mu.Unlock()
}

func (a *App) saveRemoteTextEditor(tab *SessionTab, panel *remoteFilePanel, editor *remoteTextEditor) {
	if !a.remoteEditorCurrent(tab, panel, editor) || editor.loading || editor.saving || editor.revision == nil ||
		editor.needsReopen || editor.size() > sshproxy.MaxRemoteTextBytes {
		return
	}
	var buffer bytes.Buffer
	buffer.Grow(editor.size())
	if _, err := editor.content.WriteTo(&buffer); err != nil {
		editor.message = err.Error()
		clear(buffer.Bytes())
		return
	}
	data, revision := buffer.Bytes(), editor.revision
	a.touchActivity()
	editor.saving, editor.message = true, ""
	go func() {
		err := panel.live.SaveRemoteText(editor.ctx, revision, data)
		clear(data)
		a.runUI(func() {
			if !a.remoteEditorCurrent(tab, panel, editor) {
				if err != nil && a.hasRemotePanel(tab, panel) {
					var unknown *sshproxy.UnknownPublicationError
					if errors.As(err, &unknown) {
						panel.status, panel.failed = err.Error(), true
					}
				}
				return
			}
			editor.saving = false
			if err != nil {
				var unknown *sshproxy.UnknownPublicationError
				editor.message = err.Error()
				editor.needsReopen = errors.Is(err, sshproxy.ErrRemoteTextChanged) || errors.As(err, &unknown)
				return
			}
			a.closeRemoteTextEditor(panel)
			a.terminalFocus = tab.term
			a.pushToast("文件已保存", editor.path, "success")
			a.loadRemoteFiles(tab, panel, panel.list.Path)
		})
	}()
}

func (a *App) renderRemoteTextEditor(c *ui.Context, tab *SessionTab, panel *remoteFilePanel) {
	editor := panel.editor
	if editor == nil {
		return
	}
	if !a.remoteEditorCurrent(tab, panel, editor) {
		a.closeRemoteTextEditor(panel)
		return
	}
	dialog := ui.DialogBase(c.Key(editor), &editor.open, func(backdrop, body ui.Element) {
		styleModalPanel(backdrop, body, 790)
		body.MaxHeight(660)
		ui.Text(c, "编辑远程文本").FontSize(16).Bold().TextColor(colTextPrimary)
		ui.Text(c, tab.promptTarget(tab.host.Name)+" · "+editor.path).TextColor(colTextSecondary)
		if editor.loading {
			ui.Text(c, "正在读取文件…").TextColor(colTextMuted)
		}
		if editor.message != "" {
			ui.Text(c, editor.message).TextColor(colDanger)
		}
		if editor.revision != nil {
			editor.view.ReadOnly = editor.saving
			codeeditor.View(c.Key("sftp-editor-content"), &editor.view).FillWidth().Height(325).AutoFocus().
				OnUnmount(func() { editor.view = codeeditor.State{} })
			ui.Text(c, fmt.Sprintf("%d / %d 字节", editor.size(), sshproxy.MaxRemoteTextBytes)).FontSize(12).TextColor(colTextSecondary)
			ui.Text(c, "保存会原子替换原文件。暂存权限为 0600，替换可能改变原文件权限、所有者或 ACL。").TextColor(colWarn)
		}
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			label := "关闭编辑器"
			if editor.saving || editor.loading {
				label = "取消并关闭"
			}
			if subtleButton(c, label, 5, 9).Clicked() {
				editor.open = false
			}
			if editor.revision == nil && !editor.loading {
				if subtleButton(c, "下载文件", 5, 9).Clicked() {
					for _, entry := range panel.list.Entries {
						if p, err := sshproxy.RemoteFilePath(panel.list.Path, entry.Name()); err == nil && p == editor.path {
							a.closeRemoteTextEditor(panel)
							a.chooseRemoteTransfer(tab, panel, entry)
							break
						}
					}
				}
			}
			if editor.revision != nil &&
				glowPrimaryButton(c, "保存并替换", 5, 10).
					Disabled(editor.saving || editor.needsReopen || editor.size() > sshproxy.MaxRemoteTextBytes).Clicked() {
				a.saveRemoteTextEditor(tab, panel, editor)
			}
		})
	})
	if dialog.Dismissed() || !editor.open {
		a.closeRemoteTextEditor(panel)
		a.terminalFocus = tab.term
	}
}

func (e *remoteTextEditor) size() int {
	if version := e.content.Version(); version != e.sizeVersion {
		n, _ := e.content.WriteTo(io.Discard)
		e.bytes, e.sizeVersion = int(n), version
	}
	return e.bytes
}
