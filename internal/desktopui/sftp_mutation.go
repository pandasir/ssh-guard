package desktopui

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"ssh-guard/internal/sshproxy"

	"github.com/egoist/mygo/ui"
)

type remoteEntryMutation struct {
	open  bool
	chmod bool
	dir   string
	path  string
	gen   uint64
	entry fs.FileInfo
	mode  string
	err   string
}

func (a *App) openRemoteMutation(panel *remoteFilePanel, entry fs.FileInfo, chmod bool) {
	if panel == nil || entry == nil || panel.busy || panel.pending != nil || panel.mutation != nil ||
		(!sshproxy.IsRegularTransferFile(entry) && !(chmod && entry.IsDir())) {
		return
	}
	path, err := sshproxy.RemoteFilePath(panel.list.Path, entry.Name())
	if err != nil {
		panel.status, panel.failed = err.Error(), true
		return
	}
	a.touchActivity()
	panel.contextMenuOpen = false
	panel.mutation = &remoteEntryMutation{
		open: true, chmod: chmod, dir: panel.list.Path, path: path, gen: panel.listGen, entry: entry,
		mode: fmt.Sprintf("%03o", entry.Mode().Perm()),
	}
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
	if !a.remotePanelConnected(tab, panel) || panel.list.Path != m.dir || panel.listGen != m.gen {
		panel.mutation = nil
		panel.status, panel.failed = "原远程文件选择已失效，请刷新后重新确认。", true
		return
	}
	var mode fs.FileMode
	if m.chmod {
		var err error
		mode, err = sshproxy.ParseSFTPMode(m.mode)
		if err != nil {
			m.err = err.Error()
			return
		}
	}
	panel.mutation = nil
	a.touchActivity()
	label := "删除远程文件"
	if m.chmod {
		label = "修改远程权限"
	}
	ctx, cancel := context.WithCancel(context.Background())
	panel.busy, panel.cancel = true, cancel
	panel.status, panel.failed = label+"…", false
	go func() {
		defer cancel()
		var err error
		if m.chmod {
			err = panel.live.ChmodRemoteEntry(ctx, m.dir, m.entry, mode)
		} else {
			err = panel.live.DeleteRemoteFile(ctx, m.dir, m.entry)
		}
		a.runUI(func() {
			if !a.hasRemotePanel(tab, panel) {
				var unknown *sshproxy.UnknownMutationError
				if errors.As(err, &unknown) {
					if a.unlocked {
						a.pushToast(label, err.Error(), "error")
					} else if len(a.sftpNotices) < 16 {
						a.sftpNotices = append(a.sftpNotices, err.Error())
					}
				}
				return
			}
			panel.busy, panel.cancel = false, nil
			panel.status, panel.failed = "", err != nil
			if err != nil {
				panel.status = err.Error()
				a.pushToast(label, err.Error(), "error")
				return
			}
			a.pushToast(label+"成功", m.path, "success")
			if panel.list.Path == m.dir {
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
	title, confirm := "删除远程文件", "确认删除"
	if m.chmod {
		title, confirm = "修改远程权限", "确认修改"
	}
	dialog := ui.DialogBase(c, &m.open, func(backdrop, body ui.Element) {
		styleModalPanel(c, backdrop, body, 520)
		modalHeader(c, title, func() { panel.mutation = nil })
		ui.Box(c).FillWidth().Padding(8, 10).Radius(6).Background(palette.InputBg).Border(1, palette.Border).
			Tooltip("SFTP v3 无法保证远程路径在两次请求之间保持不变。").Children(func() {
			ui.Text(c, tab.host.Name+":"+m.path).FontSize(12).TextColor(palette.AccentText)
		})
		if m.chmod {
			ui.Text(c, "当前权限 "+formatSFTPMode(m.entry.Mode())).FontSize(12).TextColor(palette.TextMuted)
			ui.Row(c).Gap(10).AlignItems(ui.End).Children(func() {
				ui.Box(c).Grow(1).Children(func() {
					ui.Field(c, "新权限（八进制）", func() {
						inp := ui.TextInput(c.Key("sftp-mode"), &m.mode).Placeholder("640").AutoFocus()
						if inp.Changed() {
							m.err = ""
						}
						if inp.Submitted() {
							a.confirmRemoteMutation(tab, panel, m)
						}
					})
				})
				previewText := "无效权限"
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
				ui.Text(c, "常用预设：").FontSize(11.5).TextColor(palette.TextDim)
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
				ui.Text(c, "提交后会清除现有的特殊权限位。").FontSize(12).TextColor(palette.Warn)
			}
		} else {
			ui.Text(c, "此操作将永久删除远程文件，不可撤销。").FontSize(12).TextColor(palette.Warn)
		}
		errorBanner(c, m.err)
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if subtleButton(c, "取消", 6, 12).Clicked() {
				panel.mutation = nil
			}
			if m.chmod {
				if glowPrimaryButton(c, confirm, 6, 15).Tooltip("SFTP v3 无法保证远程路径在两次请求之间保持不变。").Clicked() {
					a.confirmRemoteMutation(tab, panel, m)
				}
			} else {
				if dangerActionButton(c, confirm, 6, 15).Tooltip("SFTP v3 无法保证远程路径在两次请求之间保持不变。").Clicked() {
					a.confirmRemoteMutation(tab, panel, m)
				}
			}
		})
	})
	if dialog.Dismissed() || !m.open {
		panel.mutation = nil
	}
}
