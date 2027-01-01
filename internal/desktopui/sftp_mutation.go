package desktopui

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"ssh-guard/internal/sshproxy"

	"github.com/egoist/mygo/ui"
)

type remoteEntryMutation struct {
	open   bool
	action remoteFileAction
	target string
	dir    string
	path   string
	gen    uint64
	entry  fs.FileInfo
	mode   string
	err    string
}

func (a *App) openRemoteMutation(panel *remoteFilePanel, entry fs.FileInfo, chmod bool) {
	if panel == nil {
		return
	}
	action := actionDelete
	if chmod {
		action = actionChmod
	}
	a.openFileAction(panel, action, panel.list.Path, entry)
}

func formatSFTPMode(mode fs.FileMode) string {
	value := uint32(mode.Perm())
	if mode&fs.ModeSetuid != 0 {
		value |= 04000
	}
	if mode&fs.ModeSetgid != 0 {
		value |= 02000
	}
	if mode&fs.ModeSticky != 0 {
		value |= 01000
	}
	return fmt.Sprintf("%04o", value)
}

func (a *App) confirmRemoteMutation(tab *SessionTab, panel *remoteFilePanel, m *remoteEntryMutation) {
	if panel.mutation != m || panel.busy {
		return
	}
	if !a.remotePanelConnected(tab, panel) || panel.list.Path != m.dir || panel.listGen != m.gen || !panel.permitsFileAction(m.action, m.entry) {
		panel.mutation = nil
		panel.status, panel.failed = a.tr("原远程文件选择已失效，请刷新后重新确认。", "The selection changed. Refresh and try again."), true
		return
	}
	var mode fs.FileMode
	switch m.action {
	case actionChmod:
		var err error
		mode, err = sshproxy.ParseSFTPMode(m.mode)
		if err != nil {
			m.err = err.Error()
			return
		}
	case actionMove:
		m.target = strings.TrimSpace(m.target)
		if !path.IsAbs(m.target) || strings.Contains(m.target, "/../") || strings.HasSuffix(m.target, "/..") {
			m.err = a.tr("请输入目标目录的绝对路径", "Enter an absolute destination folder path.")
			return
		}
		m.target = path.Clean(m.target)
		if m.path == m.outputPath() || strings.HasPrefix(m.outputPath(), m.path+"/") {
			m.err = a.tr("不能移动到原位置或自身子目录", "Choose another folder outside the source.")
			return
		}
	case actionNewFile, actionCompress, actionExtract:
		m.target = strings.TrimSpace(m.target)
		if err := sshproxy.ValidateRemoteEntryName(m.target); err != nil {
			m.err = a.tr(err.Error(), "Enter a valid name without slashes.")
			return
		}
		if _, ok := sshproxy.RemoteArchiveBase(m.target); m.action == actionCompress && !ok {
			m.err = a.tr("请输入 .zip、.tar、.tar.gz 或 .tgz 文件名", "Use .zip, .tar, .tar.gz or .tgz.")
			return
		}
	}
	panel.mutation = nil
	panel.closePreview()
	a.touchActivity()
	label, _, _ := a.fileActionLabels(m)
	label = strings.TrimSuffix(label, "…")
	ctx, cancel := context.WithCancel(context.Background())
	deletingTree := m.action == actionDelete && m.entry.IsDir()
	var task *sftpTransferTask
	if deletingTree || m.action == actionCompress || m.action == actionExtract {
		task = panel.beginTransferTask(cancel, false)
		task.operation = label
	} else {
		panel.busy, panel.cancel = true, cancel
	}
	panel.status, panel.failed = label+"…", false
	go func() {
		defer cancel()
		var err error
		switch m.action {
		case actionChmod:
			err = panel.live.ChmodRemoteEntry(ctx, m.dir, m.entry, mode)
		case actionNewFile:
			_, err = panel.live.CreateRemoteFile(ctx, m.dir, m.target)
		case actionMove:
			err = panel.live.MoveRemoteEntry(ctx, path.Dir(m.path), m.entry, m.target)
		case actionCompress:
			err = panel.live.CompressRemoteEntry(ctx, m.dir, m.entry, m.target)
		case actionExtract:
			err = panel.live.ExtractRemoteArchive(ctx, m.dir, m.entry, m.target)
		case actionDelete:
			if m.entry.IsDir() {
				err = panel.live.DeleteRemoteTree(ctx, m.dir, m.entry)
			} else {
				err = panel.live.DeleteRemoteFile(ctx, m.dir, m.entry)
			}
		}
		a.runUI(func() {
			// Once recursive removal starts, even a cancellation may leave an
			// incomplete tree. Retain the count and refresh the affected directory.
			var unknown *sshproxy.UnknownMutationError
			var publication *sshproxy.UnknownPublicationError
			var cleanup *sshproxy.StagingCleanupError
			review := deletingTree && err != nil && err != context.Canceled ||
				errors.As(err, &unknown) || errors.As(err, &publication) || errors.As(err, &cleanup)
			if !a.hasRemotePanel(tab, panel) || task != nil && panel.task != task {
				if review {
					if a.unlocked {
						a.pushToast(label, err.Error(), "error")
					} else if len(a.sftpNotices) < 16 {
						a.sftpNotices = append(a.sftpNotices, err.Error())
					}
				}
				return
			}
			if task != nil {
				if a.finishTransferTask(tab, panel, task, review) {
					return
				}
			} else {
				panel.busy, panel.cancel = false, nil
			}
			panel.status, panel.failed = "", err != nil
			if err != nil {
				panel.status = err.Error()
				a.pushToast(label, err.Error(), "error")
				if deletingTree && review && a.remotePanelConnected(tab, panel) && panel.list.Path == m.dir {
					a.navigateSFTP(tab, panel, &sftpNavigation{target: m.dir, failure: panel.status})
				}
				return
			}
			if clip := panel.clipboard; clip != nil && (m.action == actionMove || m.action == actionDelete) && path.Join(clip.dir, clip.entry.Name()) == m.path {
				panel.clipboard = nil
			}
			a.pushToast(label, m.outputPath(), "success")
			if a.remotePanelConnected(tab, panel) && panel.list.Path == m.dir {
				a.loadRemoteFiles(tab, panel, m.dir)
			}
		})
	}()
}

func (a *App) renderRemoteMutation(c *ui.Context, tab *SessionTab, panel *remoteFilePanel) {
	m := panel.mutation
	if m == nil {
		return
	}
	palette := colors(c)
	title, confirm, field := a.fileActionLabels(m)
	dialog := ui.DialogBase(c, &m.open, func(backdrop, body ui.Element) {
		styleModalPanel(c, backdrop, body, 520)
		a.modalHeader(c, title, func() { panel.mutation = nil })
		ui.Box(c).FillWidth().Padding(8, 10).Radius(6).Background(palette.InputBg).Border(1, palette.Border).
			Tooltip(m.path).Children(func() {
			ui.Text(c, a.sftpHostLabel(tab, panel)+":"+m.path).FontSize(12).TextColor(palette.AccentText)
		})
		if field != "" {
			ui.Field(c, field, func() {
				inp := ui.TextInput(c.Key("sftp-action-target"), &m.target).FillWidth().AutoFocus()
				if inp.Changed() {
					m.err = ""
				}
				if inp.Submitted() {
					a.confirmRemoteMutation(tab, panel, m)
				}
			})
		} else if m.action == actionChmod {
			ui.Text(c, a.tr("当前权限 ", "Current permissions ")+formatSFTPMode(m.entry.Mode())).FontSize(12).TextColor(palette.TextMuted)
			ui.Row(c).Gap(10).AlignItems(ui.End).Children(func() {
				ui.Box(c).Grow(1).Children(func() {
					ui.Field(c, a.tr("新权限（八进制）", "New Permissions (Octal)"), func() {
						inp := ui.TextInput(c.Key("sftp-mode"), &m.mode).Placeholder("640").AutoFocus()
						if inp.Changed() {
							m.err = ""
						}
						if inp.Submitted() {
							a.confirmRemoteMutation(tab, panel, m)
						}
					})
				})
				previewText := a.tr("无效权限", "Invalid mode")
				previewColor := palette.TextDim
				if parsed, err := sshproxy.ParseSFTPMode(m.mode); err == nil {
					previewText = strings.TrimPrefix(parsed.Perm().String(), "-")
					previewColor = palette.AccentText
				}
				ui.Box(c).Padding(7, 10).Radius(6).Background(palette.InputBg).Border(1, palette.Border).Children(func() {
					ui.Text(c, previewText).FontSize(12).Bold().TextColor(previewColor).SingleLine()
				})
			})
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, a.tr("常用预设：", "Presets")).FontSize(11.5).TextColor(palette.TextDim)
				for _, preset := range []string{"600", "644", "755"} {
					p := preset
					btn := subtleButton(c, p, 3, 9)
					if m.mode == p {
						btn.Background(palette.Selection).Border(1, palette.AccentLight.Alpha(0.55))
					}
					if btn.Clicked() {
						m.mode = p
						m.err = ""
					}
				}
			})
			if m.entry.Mode()&(fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky) != 0 {
				ui.Text(c, a.tr("提交后会清除现有的特殊权限位。", "Applying clears special permission bits.")).FontSize(12).TextColor(palette.Warn)
			}
		} else if m.entry.IsDir() {
			ui.Text(c, a.tr("此操作将永久删除文件夹及其全部内容，不可撤销。", "Permanently delete this folder and all its contents? This cannot be undone.")).FontSize(12).TextColor(palette.Warn)
		} else {
			ui.Text(c, a.tr("此操作将永久删除远程文件，不可撤销。", "This permanently deletes the remote file.")).FontSize(12).TextColor(palette.Warn)
		}
		errorBanner(c, m.err)
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if subtleButton(c, a.tr("取消", "Cancel"), 6, 12).Clicked() {
				panel.mutation = nil
			}
			if m.action != actionDelete {
				if glowPrimaryButton(c, confirm, 6, 15).Clicked() {
					a.confirmRemoteMutation(tab, panel, m)
				}
			} else {
				if dangerActionButton(c, confirm, 6, 15).Clicked() {
					a.confirmRemoteMutation(tab, panel, m)
				}
			}
		})
	})
	if dialog.Dismissed() || !m.open {
		panel.mutation = nil
	}
}
