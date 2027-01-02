package desktopui

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"sync"

	"ssh-guard/internal/sshproxy"

	"github.com/egoist/mygo/ui"
	codeeditor "github.com/egoist/mygo/ui/editor"
)

type remoteTextEditor struct {
	open, loading, saving, needsReopen, confirmDiscard bool
	ctx                                                context.Context
	cancel                                             context.CancelFunc
	path, message                                      string
	revision                                           *sshproxy.RemoteTextRevision
	content                                            *codeeditor.Buffer
	view                                               codeeditor.State
	review                                             *sftpAIReview
	initialVersion                                     uint64
	sizeVersion                                        uint64
	bytes                                              int
	mu                                                 sync.Mutex
	pending                                            []byte
}

func (e *remoteTextEditor) dirty() bool {
	return e != nil && e.content != nil && e.content.Version() != e.initialVersion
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
	a.openRemoteTextEditorPath(tab, panel, target)
}

func (a *App) openRemoteTextEditorPath(tab *SessionTab, panel *remoteFilePanel, target string) {
	if tab != a.activeSessionTab() || !a.remotePanelConnected(tab, panel) || panel.busy || panel.pending != nil || panel.editor != nil {
		return
	}
	if panel.live.IsPTYJump() {
		panel.status, panel.failed = "交互式 PTY 跳板的 SFTP 通道连接跳板主机。请从实际端点的 SSH 会话编辑文件。", true
		return
	}
	a.touchActivity()
	a.closeTerminalFind()
	a.cancelPaneSnippet(tab)
	ctx, cancel := context.WithCancel(context.Background())
	editor := &remoteTextEditor{open: true, loading: true, ctx: ctx, cancel: cancel, path: target}
	panel.closePreview()
	panel.releaseKeyboardFocus()
	panel.editor, panel.status, panel.failed = editor, "", false
	a.readRemoteText(tab, panel, editor)
}

// Both views use the same audited bounded read. Keep a reference to queued
// bytes so a lock or a pane switch can clear them before the UI runs again.
func (a *App) readRemoteText(tab *SessionTab, panel *remoteFilePanel, editor *remoteTextEditor) {
	epoch := a.unlockEpoch.Load()
	gen := panel.listGen
	preview := panel.preview == editor
	ctx := editor.ctx
	go func() {
		data, revision, err := panel.live.OpenRemoteText(ctx, editor.path)
		editor.mu.Lock()
		if ctx.Err() != nil || epoch != a.unlockEpoch.Load() {
			clear(data)
			editor.mu.Unlock()
			return
		}
		editor.pending = data
		editor.mu.Unlock()
		a.runUIEpoch(epoch, func() {
			editor.mu.Lock()
			content := editor.pending
			editor.pending = nil
			editor.mu.Unlock()
			defer clear(content)
			if preview {
				if panel.preview != editor {
					return
				}
				if gen != panel.listGen || tab != a.activeSessionTab() || ctx.Err() != nil || !a.remotePanelConnected(tab, panel) {
					panel.closePreview()
					return
				}
			} else if !a.remoteEditorCurrent(tab, panel, editor) {
				return
			}
			editor.loading = false
			if err != nil {
				editor.message = err.Error()
				if preview && errors.Is(err, sshproxy.ErrRemoteTextUnsupported) {
					editor.message = a.tr("仅支持预览不超过 1 MiB 的 UTF-8 普通文本文件", "Preview supports regular UTF-8 text files up to 1 MiB.")
				}
				editor.needsReopen = true
				return
			}
			editor.content = codeeditor.NewBuffer(string(content))
			editor.view.Buffer = editor.content
			editor.view.NoAutoClose, editor.view.NoFolding = true, true
			editor.view.SoftWrap = false
			editor.view.Label = a.tr("文件内容", "File contents")
			if preview {
				editor.view.ReadOnly = true
				editor.view.Font = ui.Font{Family: "monospace", Size: 12}
				editor.view.LineNumbers = codeeditor.LineNumbersOff
				editor.view.NoIndentGuides, editor.view.NoActiveLine = true, true
				editor.view.Label = a.tr("文件预览", "File preview")
			}
			editor.bytes, editor.sizeVersion = len(content), editor.content.Version()
			editor.initialVersion = editor.sizeVersion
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
	editor.release()
}

func (editor *remoteTextEditor) release() {
	editor.cancel()
	if editor.review != nil {
		// The file view already unmounted when the review took its place.
		editor.closeAIReview()
		editor.view = codeeditor.State{}
	}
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
	if !a.remoteEditorCurrent(tab, panel, editor) || editor.loading || editor.saving || editor.review != nil || editor.revision == nil ||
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
	a.agentFileChanged(tab, editor.path)
	a.touchActivity()
	editor.saving, editor.message = true, ""
	go func() {
		err := panel.live.SaveRemoteText(editor.ctx, revision, data)
		clear(data)
		a.runUI(func() {
			if !a.remoteEditorCurrent(tab, panel, editor) {
				var unknown *sshproxy.UnknownPublicationError
				var cleanup *sshproxy.StagingCleanupError
				if errors.As(err, &unknown) || errors.As(err, &cleanup) {
					if a.remotePanelConnected(tab, panel) {
						panel.status, panel.failed = err.Error(), true
					} else if a.unlocked {
						a.pushToast(a.tr("远程文件", "Remote Files"), err.Error(), "error")
					} else if len(a.sftpNotices) < 16 {
						a.sftpNotices = append(a.sftpNotices, err.Error())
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
			a.pushToast(a.tr("文件已保存", "File Saved"), editor.path, "success")
			a.repairAfterManualSave(tab, editor.path)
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
	if editor.review != nil {
		a.renderSFTPAIReview(c, tab, panel, editor)
		return
	}
	palette := colors(c)
	saveMod := ui.Ctrl
	if a.isDarwin() {
		saveMod = ui.Super
	}
	discardRequested := false
	dialog := ui.DialogBase(c.Key(editor), &editor.open, func(backdrop, body ui.Element) {
		styleModalPanel(c, backdrop, body, 790)
		body.MaxHeight(660)
		body.OnShortcut(saveMod, ui.KeyS, func() {
			a.saveRemoteTextEditor(tab, panel, editor)
		})
		ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(1).Children(func() {
				ui.Text(c, a.tr("编辑远程文本", "Edit Remote Text")).FontSize(16).Bold().TextColor(palette.TextPrimary)
				if editor.dirty() {
					ui.Box(c).Padding(2, 7).Radius(999).Background(palette.WarnBg).Border(1, palette.WarnBorder).Children(func() {
						ui.Text(c, a.tr("● 未保存", "● Unsaved")).FontSize(11).TextColor(palette.Warn).SingleLine()
					})
				}
			})
			if iconToolButton(c, iconCloseSVG, a.tr("关闭", "Close"), false).Clicked() {
				discardRequested = true
			}
		})
		ui.Text(c, tab.promptTarget(tab.host.Name)+" · "+editor.path).FontSize(12).TextColor(palette.TextSecondary)
		if editor.loading {
			ui.Text(c, a.tr("正在读取文件…", "Loading file…")).TextColor(palette.TextMuted)
		}
		errorBanner(c, editor.message)
		if editor.revision != nil {
			editor.view.Label = a.tr("文件内容", "File contents")
			editor.view.ReadOnly = editor.saving
			codeeditor.View(c.Key("sftp-editor-content"), &editor.view).FillWidth().Height(325).AutoFocus().
				OnUnmount(func() {
					// The editor can remount while its draft is still live.
					if editor.ctx.Err() != nil {
						editor.view = codeeditor.State{}
					}
				})
			curSize := editor.size()
			if e := tab.agentExcerpt; e != nil && e.path == editor.path && e.version != editor.content.Version() {
				tab.agentExcerpt = nil
			}
			sizeCol := palette.TextSecondary
			if curSize > sshproxy.MaxRemoteTextBytes {
				sizeCol = palette.Danger
			}
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				ui.Text(c, formatByteSize(int64(curSize))+" / "+formatByteSize(sshproxy.MaxRemoteTextBytes)).FontSize(12).TextColor(sizeCol)
				a.renderEditorRemediation(c, tab, panel, editor)
				if a.aiEnabled && !editor.saving && !editor.needsReopen && !editor.confirmDiscard {
					ready := !editor.view.Selection().Empty() && curSize <= sshproxy.MaxRemoteTextBytes
					button := subtleButton(c, a.tr("AI 审阅", "AI Review"), 4, 10).KeepFocus().
						Tooltip(a.tr("解释、检查或修订选中的配置", "Explain, check or revise the selected configuration"))
					if applyDisabledButton(button, !ready).Clicked() && ready {
						a.openSFTPAIReview(tab, panel, editor)
					}
				}
			})
		}
		if panel.editor != editor {
			return
		}
		if editor.confirmDiscard && editor.dirty() {
			ui.Row(c).Padding(8, 10).Radius(7).Background(palette.WarnBg).Border(1, palette.WarnBorder).
				Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, a.tr("有未保存修改，确认放弃吗？", "Discard unsaved changes?")).FontSize(12).TextColor(palette.Warn)
				ui.Row(c).Gap(6).Children(func() {
					if subtleButton(c, a.tr("继续编辑", "Keep Editing"), 4, 9).Clicked() {
						editor.confirmDiscard = false
					}
					if dangerActionButton(c, a.tr("放弃并关闭", "Discard and Close"), 4, 9).Clicked() {
						a.closeRemoteTextEditor(panel)
						a.terminalFocus = tab.term
					}
				})
			})
		}
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			label := a.tr("关闭编辑器", "Close Editor")
			if editor.saving || editor.loading {
				label = a.tr("取消并关闭", "Cancel and Close")
			}
			if subtleButton(c, label, 5, 9).Clicked() {
				discardRequested = true
			}
			if editor.needsReopen && !editor.loading {
				if subtleButton(c, a.tr("重新加载", "Reload"), 5, 9).Clicked() {
					targetPath := editor.path
					a.closeRemoteTextEditor(panel)
					a.openRemoteTextEditorPath(tab, panel, targetPath)
					return
				}
			}
			if editor.revision == nil && !editor.loading {
				if subtleButton(c, a.tr("下载文件", "Download File"), 5, 9).Clicked() {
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
				applyDisabledButton(glowPrimaryButton(c, a.tr("保存并替换", "Save and Replace"), 5, 10), editor.saving || editor.needsReopen || editor.size() > sshproxy.MaxRemoteTextBytes).
					Tooltip(a.tr("保存时保留读写执行权限，特殊权限位、所有者或 ACL 可能改变。", "Saving preserves read, write and execute permissions. Special bits, ownership or ACLs may change.")).Clicked() {
				a.saveRemoteTextEditor(tab, panel, editor)
			}
		})
	})
	if panel.editor == editor && (discardRequested || dialog.Dismissed() || !editor.open) {
		if editor.dirty() {
			editor.open = true
			editor.confirmDiscard = !editor.confirmDiscard
		} else {
			a.closeRemoteTextEditor(panel)
			a.terminalFocus = tab.term
		}
	}
}

func (e *remoteTextEditor) size() int {
	if version := e.content.Version(); version != e.sizeVersion {
		n, _ := e.content.WriteTo(io.Discard)
		e.bytes, e.sizeVersion = int(n), version
	}
	return e.bytes
}
