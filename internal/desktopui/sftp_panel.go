package desktopui

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"ssh-guard/internal/sshproxy"
)

type remoteFilePanel struct {
	live    *sshproxy.LiveSession
	list    sshproxy.RemoteDirectory
	page    int
	busy    bool
	cancel  context.CancelFunc
	pending *fileTransfer
	status  string
	failed  bool
}

type fileTransfer struct {
	upload    bool
	overwrite bool
	local     string
	remote    string
}

func (a *App) toggleRemoteFiles(tab *SessionTab) {
	a.touchActivity()
	if panel := tab.remoteFiles; panel != nil {
		if panel.cancel != nil {
			panel.cancel()
		}
		tab.remoteFiles = nil
		return
	}
	live := tab.conn.liveSession()
	if !a.unlocked || tab.status != "connected" || live == nil {
		return
	}
	panel := &remoteFilePanel{live: live}
	tab.remoteFiles = panel
	a.loadRemoteFiles(tab, panel, "")
}

func (a *App) hasRemotePanel(tab *SessionTab, panel *remoteFilePanel) bool {
	return a.unlocked && a.findTabByID(tab.id) == tab && !tab.closing && tab.remoteFiles == panel
}

func (a *App) remotePanelConnected(tab *SessionTab, panel *remoteFilePanel) bool {
	return a.hasRemotePanel(tab, panel) && tab.status == "connected" && tab.conn.liveSession() == panel.live
}

func (a *App) loadRemoteFiles(tab *SessionTab, panel *remoteFilePanel, dir string) {
	if !a.remotePanelConnected(tab, panel) || panel.busy || panel.pending != nil {
		return
	}
	a.touchActivity()
	ctx, cancel := context.WithCancel(context.Background())
	panel.busy, panel.cancel = true, cancel
	panel.status, panel.failed = "正在读取目录…", false
	go func() {
		defer cancel()
		listing, err := panel.live.ListRemoteFiles(ctx, dir)
		a.runUI(func() {
			if !a.hasRemotePanel(tab, panel) {
				return
			}
			panel.busy, panel.cancel = false, nil
			panel.status, panel.failed = "", err != nil
			if err != nil {
				panel.status = err.Error()
				return
			}
			if a.remotePanelConnected(tab, panel) {
				panel.list, panel.page = listing, 0
			}
		})
	}()
}

func (a *App) chooseRemoteTransfer(tab *SessionTab, panel *remoteFilePanel, entry fs.FileInfo) {
	if !a.remotePanelConnected(tab, panel) || panel.busy || panel.pending != nil || panel.list.Path == "" {
		return
	}
	a.touchActivity()
	// Capture the connection and destination before opening the native picker.
	dir := panel.list.Path
	transfer := fileTransfer{upload: entry == nil}
	if entry != nil {
		var err error
		transfer.remote, err = sshproxy.RemoteFilePath(dir, entry.Name())
		if err != nil || !sshproxy.IsRegularTransferFile(entry) {
			return
		}
	}
	panel.busy = true
	panel.status, panel.failed = "", false
	parent, hostName := a.win, tab.host.Name
	go func() {
		var err error
		if transfer.upload {
			var selected []string
			selected, err = mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: parent, Title: "选择要上传到 " + hostName + " 的文件"})
			if len(selected) != 0 {
				transfer.local = selected[0]
				if err == nil {
					var targetErr error
					transfer.remote, targetErr = sshproxy.RemoteFilePath(dir, filepath.Base(transfer.local))
					err = targetErr
				}
			}
		} else {
			// The dialog's default is only a suggestion. Never join a server
			// filename directly into a local destination path.
			transfer.local, err = mygo.Dialog.Save(mygo.SaveDialogOptions{
				Parent:      parent,
				Title:       "保存下载文件",
				DefaultPath: localNameSuggestion(entry.Name()),
			})
		}
		a.runUI(func() { a.finishTransferPicker(tab, panel, dir, transfer, err) })
	}()
}

func (a *App) finishTransferPicker(tab *SessionTab, panel *remoteFilePanel, originalDir string, transfer fileTransfer, err error) {
	if !a.hasRemotePanel(tab, panel) {
		return
	}
	panel.busy = false
	if err != nil {
		panel.status, panel.failed = err.Error(), true
		return
	}
	if transfer.local == "" {
		return
	}
	if !a.remotePanelConnected(tab, panel) || panel.list.Path != originalDir {
		panel.status, panel.failed = "原会话或目录已变更，请重新选择文件", true
		return
	}
	a.preflightRemoteTransfer(tab, panel, transfer)
}

func localNameSuggestion(name string) string {
	if name == "" || strings.ContainsAny(name, "/\\:*?\"<>|") || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return "download"
	}
	for _, r := range name {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return "download"
		}
	}
	return name
}

func (a *App) preflightRemoteTransfer(tab *SessionTab, panel *remoteFilePanel, transfer fileTransfer) {
	ctx, cancel := context.WithCancel(context.Background())
	panel.busy, panel.cancel = true, cancel
	panel.status = "正在检查目标文件…"
	go func() {
		var exists bool
		var err error
		if transfer.upload {
			exists, err = panel.live.RemoteTargetExists(ctx, transfer.remote)
		} else {
			exists, err = sshproxy.LocalTargetExists(transfer.local)
		}
		a.runUI(func() {
			defer cancel()
			if !a.hasRemotePanel(tab, panel) {
				return
			}
			panel.busy, panel.cancel = false, nil
			panel.status, panel.failed = "", err != nil
			if err != nil {
				panel.status = err.Error()
				return
			}
			if ctx.Err() != nil || !a.remotePanelConnected(tab, panel) {
				return
			}
			if exists || transfer.upload {
				transfer.overwrite = exists
				panel.pending = &transfer
				return
			}
			a.startRemoteTransfer(tab, panel, transfer, false)
		})
	}()
}

func (a *App) startRemoteTransfer(tab *SessionTab, panel *remoteFilePanel, transfer fileTransfer, overwrite bool) {
	if !a.remotePanelConnected(tab, panel) || panel.busy {
		return
	}
	a.touchActivity()
	ctx, cancel := context.WithCancel(context.Background())
	panel.busy, panel.cancel = true, cancel
	direction := "下载"
	if transfer.upload {
		direction = "上传"
	}
	label := direction + " " + path.Base(transfer.remote)
	panel.status, panel.failed = label+"…", false
	go func() {
		defer cancel()
		progress := func(copied, total int64) {
			a.runUI(func() {
				if ctx.Err() == nil && panel.busy && a.hasRemotePanel(tab, panel) {
					panel.status = fmt.Sprintf("%s · %d / %d 字节", label, copied, total)
				}
			})
		}
		var err error
		if transfer.upload {
			err = panel.live.UploadFile(ctx, transfer.local, transfer.remote, overwrite, progress)
		} else {
			err = panel.live.DownloadFile(ctx, transfer.remote, transfer.local, overwrite, progress)
		}
		a.runUI(func() {
			current := a.hasRemotePanel(tab, panel)
			var uncertain *sshproxy.UnknownPublicationError
			var cleanup *sshproxy.StagingCleanupError
			if !current {
				if errors.As(err, &uncertain) || errors.As(err, &cleanup) {
					if a.unlocked {
						a.pushToast(direction, err.Error(), "error")
					} else if len(a.sftpNotices) < 16 {
						a.sftpNotices = append(a.sftpNotices, err.Error())
					}
				}
				return
			}
			panel.busy, panel.cancel = false, nil
			panel.status, panel.failed = label+"完成", err != nil
			if err != nil {
				panel.status = err.Error()
			}
			kind := "success"
			if err != nil {
				kind = "error"
			}
			a.pushToast(label, panel.status, kind)
			if transfer.upload && (err == nil || (errors.As(err, &cleanup) && cleanup.Published)) {
				a.loadRemoteFiles(tab, panel, panel.list.Path)
			}
		})
	}()
}

func awaitSFTPCleanup(tabs []*SessionTab) {
	var pending []<-chan struct{}
	for _, tab := range tabs {
		if tab.conn != nil {
			if live := tab.conn.liveSession(); live != nil {
				if done := live.CancelSFTP(); done != nil {
					pending = append(pending, done)
				}
			}
		}
	}
	if len(pending) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), sshproxy.SFTPCleanupBudget)
	defer cancel()
	for _, done := range pending {
		select {
		case <-done:
		case <-ctx.Done():
			return
		}
	}
}

func (a *App) renderRemoteFiles(c *ui.Context, tab *SessionTab) {
	panel := tab.remoteFiles
	if panel == nil {
		return
	}
	connected := a.remotePanelConnected(tab, panel)
	canBrowse := connected && !panel.busy && panel.pending == nil
	ui.Column(c.Key("remote-files")).Height(280).FillWidth().Padding(8, 12).Gap(6).
		Background(colCardBg).BorderWidth(1, 0, 0, 0).BorderColor(colDivider).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "远程文件 · "+tab.host.Name).TextColor(colTextPrimary).Bold()
			ui.Text(c, panel.list.Path).MaxWidth(420).TextColor(colTextSecondary).SingleLine()
			if canBrowse && panel.list.Path != "" && panel.list.Path != "/" && subtleButton(c, "上一级", 4, 8).Clicked() {
				a.loadRemoteFiles(tab, panel, path.Dir(panel.list.Path))
			}
			if canBrowse && subtleButton(c, "刷新", 4, 8).Clicked() {
				a.loadRemoteFiles(tab, panel, panel.list.Path)
			}
			if canBrowse && panel.list.Path != "" && subtleButton(c, "上传文件", 4, 8).Clicked() {
				a.chooseRemoteTransfer(tab, panel, nil)
			}
			if panel.cancel != nil && subtleButton(c, "取消操作", 4, 8).Clicked() {
				panel.cancel()
				panel.status = "正在取消…"
			}
		})
		if panel.status != "" {
			color := colTextSecondary
			if panel.failed {
				color = colDanger
			}
			ui.Text(c, panel.status).TextColor(color)
		}
		if !connected {
			ui.Text(c, "SSH 已断开，请重连后重新打开远程文件。").TextColor(colTextMuted)
			return
		}
		if transfer := panel.pending; transfer != nil {
			target := transfer.local
			if transfer.upload {
				target = tab.host.Name + ":" + transfer.remote
			}
			prompt, confirm := "上传到 "+target+"？", "确认上传"
			if transfer.overwrite {
				prompt = "覆盖 " + target + "？替换会使用新文件的私有权限，原所有者及访问权限可能改变。目标路径也可能被其他程序修改。"
				confirm = "确认覆盖"
			}
			ui.Text(c, prompt).TextColor(colTextSecondary)
			ui.Row(c).Gap(8).Children(func() {
				if subtleButton(c, "取消", 4, 8).Clicked() {
					panel.pending = nil
				}
				if subtleButton(c, confirm, 4, 8).Clicked() {
					panel.pending = nil
					a.startRemoteTransfer(tab, panel, *transfer, transfer.overwrite)
				}
			})
		}
		if panel.list.Path == "" {
			return
		}
		const pageSize = 50
		start := panel.page * pageSize
		end := min(start+pageSize, len(panel.list.Entries))
		if len(panel.list.Entries) == 0 {
			ui.Text(c, "空目录").TextColor(colTextMuted)
		}
		if panel.list.Truncated {
			ui.Text(c, "目录过大，仅显示服务器返回的前 2000 项。").TextColor(colTextMuted)
		}
		if len(panel.list.Entries) > pageSize {
			ui.Row(c).Gap(8).Children(func() {
				if start > 0 && subtleButton(c, "上一页", 3, 6).Clicked() {
					panel.page--
				}
				if end < len(panel.list.Entries) && subtleButton(c, "下一页", 3, 6).Clicked() {
					panel.page++
				}
			})
		}
		ui.Scroll(c.Key(panel.list.Path)).Grow(1).FillWidth().Children(func() {
			ui.Column(c).Gap(4).Children(func() {
				for _, entry := range panel.list.Entries[start:end] {
					ui.Row(c.Key(entry.Name())).Gap(8).AlignItems(ui.Center).Children(func() {
						kind := "文件"
						switch {
						case entry.IsDir():
							kind = "目录"
						case entry.Mode()&fs.ModeSymlink != 0:
							kind = "链接"
						case !sshproxy.IsRegularTransferFile(entry):
							kind = "特殊文件"
						}
						ui.Text(c, kind+"  "+entry.Name()).TextColor(colTextPrimary).SingleLine()
						if sshproxy.IsRegularTransferFile(entry) {
							ui.Text(c, fmt.Sprintf("%d 字节", entry.Size())).TextColor(colTextMuted).SingleLine()
						}
						if t := entry.ModTime(); !t.IsZero() && t.After(time.Unix(0, 0)) {
							ui.Text(c, t.Local().Format("2006-01-02 15:04")).TextColor(colTextMuted).SingleLine()
						}
						if canBrowse && entry.IsDir() && subtleButton(c, "打开", 3, 6).Clicked() {
							a.loadRemoteFiles(tab, panel, path.Join(panel.list.Path, entry.Name()))
						}
						if canBrowse && sshproxy.IsRegularTransferFile(entry) && subtleButton(c, "下载", 3, 6).Clicked() {
							a.chooseRemoteTransfer(tab, panel, entry)
						}
					})
				}
			})
		})
	})
}
