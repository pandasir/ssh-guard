package desktopui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

type workspaceDialog struct {
	open      bool
	name      string
	err       string
	deleting  int64
	replacing int64
}

func (a *App) loadWorkspaces() error {
	list, err := a.store.ListWorkspaces(context.Background(), a.vault)
	a.workspaces = list
	return err
}

func (a *App) openWorkspaces() {
	if !a.unlocked || a.hasOtherBlockingModal(a.activeSessionTab()) {
		return
	}
	a.touchActivity()
	a.closeSiblingModals()
	d := &workspaceDialog{open: true}
	if err := a.loadWorkspaces(); err != nil {
		d.err = err.Error()
	}
	a.workspaceDialog = d
}

// Only durable identities can be restored. Collapse splits whose temporary
// child is omitted so an unsaved address or secret never enters the snapshot.
func snapshotPane(node *terminalPaneLayout, active *SessionTab) *store.WorkspacePane {
	if node == nil {
		return nil
	}
	pane := node.pane
	if pane == nil {
		first, second := snapshotPane(node.first, active), snapshotPane(node.second, active)
		if first == nil {
			return second
		}
		if second == nil {
			return first
		}
		return &store.WorkspacePane{First: first, Second: second, Vertical: node.vertical, Percent: node.percent}
	}
	if pane.closing {
		return nil
	}
	saved := &store.WorkspacePane{Current: pane == active, Local: pane.kind == tabKindLocal}
	if saved.Local {
		if pane.term != nil {
			saved.Dir = pane.term.Dir()
		}
		return saved
	}
	saved.HostID = pane.host.ID
	saved.Tmux = pane.tmuxSession
	if pane.ephemeral {
		saved.HostID = pane.savedAsID
	}
	if saved.HostID <= 0 {
		return nil
	}
	saved.Address, saved.Port, saved.Username = pane.host.Address, pane.host.Port, pane.host.Username
	if pane.conn != nil {
		if live := pane.conn.liveSession(); live != nil && !live.IsPTYJump() {
			saved.Dir = live.WorkingDirectory().Path
			if pane.remoteFiles != nil && pane.remoteFiles.live == live {
				saved.Files = pane.remoteFiles.list.Path
			}
		}
	}
	return saved
}

func (a *App) saveCurrentWorkspace(d *workspaceDialog) {
	if !a.unlocked || a.workspaceDialog != d || a.hasSecurityPromptOpen(a.activeSessionTab()) {
		return
	}
	item := store.Workspace{Name: strings.TrimSpace(d.name)}
	for _, saved := range a.workspaces {
		if strings.EqualFold(saved.Name, item.Name) {
			if d.replacing != saved.ID {
				d.replacing, d.deleting = saved.ID, 0
				return
			}
			item.ID, item.Revision = saved.ID, saved.Revision
			break
		}
	}
	for _, active := range a.workspaceTabs() {
		if active.workspace == nil {
			continue
		}
		if root := snapshotPane(active.workspace.root, active); root != nil {
			if active == a.activeSessionTab() {
				item.Active = len(item.Groups)
			}
			item.Groups = append(item.Groups, *root)
		}
	}
	if len(item.Groups) == 0 {
		d.err = a.tr("请先打开已保存的主机或本地终端。", "Open a saved host or local terminal first.")
		return
	}
	if err := a.store.SaveWorkspace(context.Background(), a.vault, item); err != nil {
		if errors.Is(err, store.ErrWorkspaceChanged) {
			d.replacing = 0
			_ = a.loadWorkspaces()
		}
		d.err = err.Error()
		return
	}
	if err := a.loadWorkspaces(); err != nil {
		d.err = err.Error()
		return
	}
	a.workspaceDialog = nil
	a.pushToast(a.tr("工作区已保存", "Workspace Saved"), item.Name, "success")
}

// Prepare every terminal before attaching it to the workspace or dialing.
// Failed restores leave existing tabs and their focus untouched.
func (a *App) buildWorkspacePane(saved *store.WorkspacePane, group *terminalWorkspaceTab, panes *[]*SessionTab, depth int) (*terminalPaneLayout, error) {
	if saved == nil || depth >= maxWorkspacePanes {
		return nil, errors.New(a.tr("工作区布局无效", "Invalid workspace layout"))
	}
	if saved.First != nil || saved.Second != nil {
		first, err := a.buildWorkspacePane(saved.First, group, panes, depth+1)
		if err != nil {
			return nil, err
		}
		second, err := a.buildWorkspacePane(saved.Second, group, panes, depth+1)
		if err != nil {
			return nil, err
		}
		return &terminalPaneLayout{first: first, second: second, vertical: saved.Vertical, percent: saved.Percent}, nil
	}
	var pane *SessionTab
	var err error
	if saved.Local {
		dir := saved.Dir
		if info, err := os.Stat(dir); err != nil || !info.IsDir() || !filepath.IsAbs(dir) {
			dir = ""
		}
		pane, err = a.newLocalPane(dir)
	} else {
		host, readErr := a.store.GetHost(saved.HostID)
		if readErr != nil || host.Address != saved.Address || host.Username != saved.Username || host.Port != saved.Port || !canConnectHost(host) {
			return nil, errors.New(a.trf("主机已变更或不可用：%s", "Host changed or unavailable: %s", saved.Address))
		}
		pane, err = a.newSSHPane(*host)
		if err == nil {
			pane.restoreFiles, pane.restoreDir = saved.Files, saved.Dir
			pane.tmuxSession = saved.Tmux
		}
	}
	if err != nil {
		return nil, err
	}
	pane.workspace = group
	if saved.Current || group.active == nil {
		group.active = pane
	}
	*panes = append(*panes, pane)
	return &terminalPaneLayout{pane: pane}, nil
}

func (a *App) restoreWorkspace(saved store.Workspace) {
	if !a.unlocked || a.hasSecurityPromptOpen(a.activeSessionTab()) || saved.Active < 0 || saved.Active >= len(saved.Groups) {
		return
	}
	a.touchActivity()
	// A second app instance may have deleted or replaced this saved layout.
	err := a.loadWorkspaces()
	if err == nil && !slices.ContainsFunc(a.workspaces, func(current store.Workspace) bool {
		return current.ID == saved.ID && current.Revision == saved.Revision
	}) {
		err = store.ErrWorkspaceChanged
	}
	var panes []*SessionTab
	var focus *SessionTab
	initialLocalSeq := a.nextLocalSeq
	for i := range saved.Groups {
		if err != nil {
			break
		}
		group := &terminalWorkspaceTab{}
		group.root, err = a.buildWorkspacePane(&saved.Groups[i], group, &panes, 0)
		if err == nil {
			group.id = group.root.firstPane().id
			if i == saved.Active {
				focus = group.active
			}
		}
	}
	if err != nil {
		for _, pane := range panes {
			if pane.localClosed != nil {
				pane.localClosed.Store(true)
			}
			if pane.conn != nil {
				_ = pane.conn.Close()
			}
			_ = pane.term.Close()
		}
		a.nextLocalSeq = initialLocalSeq
		a.pushToast(a.tr("无法恢复工作区", "Cannot Restore Workspace"), err.Error(), "error")
		return
	}
	a.closeSiblingModals()
	for _, pane := range panes {
		pane.sequence = a.nextSessionSequence(pane)
		a.tabs = append(a.tabs, pane)
	}
	a.focusTerminalPane(focus)
	for _, pane := range panes {
		if pane.kind == tabKindSSH {
			a.startTabDial(pane)
		}
	}
}

func (a *App) renderWorkspaceDialog(c *ui.Context) {
	d := a.workspaceDialog
	if d == nil {
		return
	}
	closeDialog := func() { a.workspaceDialog = nil }
	dialog := ui.DialogBase(c.Key(d), &d.open, func(backdrop, panel ui.Element) {
		styleModalPanel(c, backdrop, panel, 500)
		a.modalHeader(c, a.tr("工作区", "Workspaces"), closeDialog)
		errorBanner(c, d.err)
		if len(a.tabs) > 0 {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				input := ui.TextInput(c.Key("workspace-name"), &d.name).Label(a.tr("工作区名称", "Workspace Name")).Placeholder(a.tr("工作区名称", "Workspace Name")).AutoFocus().Grow(1)
				if input.Changed() {
					d.replacing, d.deleting, d.err = 0, 0, ""
				}
				label := a.tr("保存当前布局", "Save Layout")
				if d.replacing != 0 {
					label = a.tr("确认覆盖", "Confirm Replace")
				}
				save := applyDisabledButton(glowPrimaryButton(c, label, 6, 12), strings.TrimSpace(d.name) == "")
				if save.Clicked() || input.Submitted() && d.replacing == 0 && strings.TrimSpace(d.name) != "" {
					a.saveCurrentWorkspace(d)
				}
			})
			if slices.ContainsFunc(a.tabs, func(tab *SessionTab) bool { return tab.ephemeral && tab.savedAsID == 0 }) {
				ui.Text(c, a.tr("临时连接将跳过，可先另存为主机。", "Temporary connections will be skipped. Save them as hosts to include them.")).FontSize(12).TextColor(colors(c).Warn)
			}
		} else if len(a.workspaces) == 0 {
			ui.Text(c, a.tr("请先打开已保存的主机或本地终端。", "Open a saved host or local terminal first.")).TextColor(colors(c).TextSecondary)
		}
		ui.Scroll(c.Key("workspaces")).MaxHeight(320).Gap(4).Children(func() {
			for _, saved := range a.workspaces {
				ui.Row(c.Key(saved.ID)).Height(38).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, saved.Name).SingleLine().Grow(1).TruncateMiddle().Tooltip(saved.Name)
					if d.deleting == saved.ID {
						if subtleButton(c, a.tr("取消", "Cancel"), 4, 9).Clicked() {
							d.deleting = 0
						}
						if dangerActionButton(c, a.tr("确认删除", "Confirm Delete"), 4, 9).Clicked() {
							if err := a.store.DeleteWorkspace(context.Background(), a.vault, saved); err != nil {
								d.err = err.Error()
							} else if err := a.loadWorkspaces(); err != nil {
								d.err = err.Error()
							}
							d.deleting = 0
						}
						return
					}
					if subtleButton(c, a.tr("恢复", "Restore"), 4, 9).Tooltip(a.tr("在当前会话旁打开保存的布局", "Open saved layout alongside current sessions")).Clicked() {
						a.restoreWorkspace(saved)
					}
					if subtleButton(c, a.tr("删除", "Delete"), 4, 9).Clicked() {
						d.deleting, d.replacing = saved.ID, 0
					}
				})
			}
		})
	})
	if dialog.Dismissed() {
		closeDialog()
	}
}
