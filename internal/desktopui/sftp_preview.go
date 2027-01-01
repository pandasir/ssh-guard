package desktopui

import (
	"context"
	"io/fs"
	"path"

	"ssh-guard/internal/sshproxy"

	"github.com/egoist/mygo/ui"
	codeeditor "github.com/egoist/mygo/ui/editor"
)

func (p *remoteFilePanel) closePreview() {
	if p.preview != nil {
		p.preview.release()
		p.preview = nil
	}
}

func (a *App) compactFilePreview() bool {
	return !a.fileWorkspace && a.workspaceWidth < workspaceRailWidth+defaultSidebarWidth+minTerminalWidth+defaultFileWidth
}

func (p *remoteFilePanel) selectEntry(name string) {
	if p.selectedName != name {
		p.closePreview()
		p.selectedName = name
	}
}

func (a *App) toggleFilePreview(tab *SessionTab, p *remoteFilePanel, entry fs.FileInfo) {
	if tab != a.activeSessionTab() || !a.remotePanelConnected(tab, p) || p.live.IsPTYJump() ||
		p.busy || p.blocksWorkspace() || p.batchMode || !sshproxy.IsRegularTransferFile(entry) {
		return
	}
	a.touchActivity()
	p.selectEntry(entry.Name())
	p.requestListFocus()
	if p.preview != nil {
		p.closePreview()
		return
	}
	target, err := sshproxy.RemoteFilePath(p.list.Path, entry.Name())
	if err != nil {
		p.status, p.failed = err.Error(), true
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.revealSelected = true
	p.preview = &remoteTextEditor{path: target, loading: true, ctx: ctx, cancel: cancel}
	a.readRemoteText(tab, p, p.preview)
}

func (a *App) renderFilePreview(c *ui.Context, tab *SessionTab, p *remoteFilePanel, focus bool) {
	palette := colors(c)
	preview := p.preview
	box := ui.Column(c.Key(preview)).Basis(0).Background(palette.InputBg).BorderColor(palette.BorderStrong)
	if a.fileWorkspace {
		box.Grow(9).FillHeight().MinWidth(0).BorderWidth(0, 0, 0, 1)
		preview.view.LineNumbers = codeeditor.LineNumbersOn
	} else {
		box.Grow(2).FillWidth().BorderWidth(1, 0, 0, 0)
		preview.view.LineNumbers = codeeditor.LineNumbersOff
	}
	if focus {
		box.Focus()
	}
	if !a.hasOtherBlockingModal(tab) && box.Shortcut(0, ui.KeySpace) {
		p.closePreview()
		p.requestListFocus()
		return
	}
	box.Children(func() {
		header := ui.Row(c).FillWidth().Padding(5, 8).Gap(6).AlignItems(ui.Center)
		if a.fileWorkspace {
			header.Height(32).Padding(0, 8).Background(palette.TopBarBg).BorderWidth(0, 0, 1, 0).BorderColor(palette.Divider)
		}
		header.Children(func() {
			if a.fileWorkspace {
				ui.Text(c, a.tr("预览", "Preview")).FontSize(12).TextColor(palette.TextSecondary).Grow(1)
			} else if a.compactFilePreview() {
				ui.Text(c, path.Base(preview.path)).SingleLine().FontSize(12).TextColor(palette.TextPrimary).Grow(1).Shrink(1)
			} else {
				ui.Box(c).Grow(1)
			}
			if preview.content != nil && subtleButton(c, a.tr("编辑", "Edit"), 3, 9).Clicked() {
				a.openRemoteTextEditorPath(tab, p, preview.path)
			}
			if iconToolButton(c, iconCloseSVG, a.tr("关闭预览", "Close Preview"), false).Clicked() {
				p.closePreview()
				p.requestListFocus()
			}
		})
		if p.preview != preview {
			return
		}
		switch {
		case preview.loading:
			ui.Text(c, a.tr("正在读取文件…", "Loading file…")).Padding(10).FontSize(12).TextColor(palette.TextMuted)
		case preview.message != "":
			ui.Column(c).Padding(10).Gap(8).Children(func() {
				errorBanner(c, preview.message)
				if subtleButton(c, a.tr("下载文件", "Download File"), 4, 10).Clicked() {
					for _, entry := range p.list.Entries {
						if entry.Name() == p.selectedName && sshproxy.IsRegularTransferFile(entry) {
							p.closePreview()
							a.chooseRemoteTransfer(tab, p, entry)
							break
						}
					}
				}
			})
		default:
			// MyGo can still paint the old tree after the model releases its buffer.
			preview.view.Label = a.tr("文件预览", "File preview")
			view := codeeditor.View(c.Key("file-preview"), &preview.view).FillWidth().Grow(1).
				OnUnmount(func() {
					if preview.ctx.Err() != nil {
						preview.view = codeeditor.State{}
					}
				})
			if box.Focused() {
				view.Focus()
			}
		}
	})
}
