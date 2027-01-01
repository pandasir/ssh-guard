package desktopui

import (
	"context"
	"strings"
	"time"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

type tmuxDialog struct {
	open, loading bool
	pane          *SessionTab
	live          *sshproxy.LiveSession
	sessions      []sshproxy.TmuxSession
	name, err     string
	cancel        context.CancelFunc
}

func canManageTmux(tab *SessionTab) bool {
	return tab != nil && tab.kind == tabKindSSH && tab.host.ID > 0 && !tab.host.IsJumpServer && tab.host.RouteMode != store.RoutePTYJump && tab.status == "connected" && tab.conn != nil && tab.conn.liveSession() != nil
}

func (a *App) closeTmuxDialog() {
	if d := a.tmux; d != nil {
		d.cancel()
		a.tmux = nil
	}
}

func (a *App) openTmuxDialog() {
	pane := a.activeSessionTab()
	if !a.unlocked || !canManageTmux(pane) {
		return
	}
	a.closeSiblingModals()
	a.touchActivity()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	d := &tmuxDialog{open: true, loading: true, pane: pane, live: pane.conn.liveSession(), cancel: cancel}
	a.tmux = d
	epoch := a.unlockEpoch.Load()
	go func() {
		defer cancel()
		items, err := d.live.ListTmuxSessions(ctx)
		a.runUIEpoch(epoch, func() {
			if a.tmux != d {
				return
			}
			d.loading = false
			if err != nil {
				d.err = a.tr("读取失败，请检查远端 tmux 和 SSH 执行权限。", "Check remote tmux availability and SSH exec permissions.")
				return
			}
			d.sessions = items
		})
	}()
}

func (a *App) attachTmux(d *tmuxDialog, name string) {
	name = strings.TrimSpace(name)
	if !sshproxy.ValidTmuxName(name) {
		d.err = a.tr("名称可用字母、数字、下划线和连字符，不能以连字符开头。", "Use letters, numbers, underscores or hyphens, with no leading hyphen.")
		return
	}
	if !a.unlocked || a.tmux != d || d.pane.conn.liveSession() != d.live {
		return
	}
	host, err := a.store.GetHost(d.pane.host.ID)
	if err != nil || !host.SameSSHRoute(d.pane.host) {
		d.err = a.tr("主机已变更，请重新连接。", "Host changed. Reconnect first.")
		return
	}
	pane, err := a.newSSHPane(*host)
	if err != nil {
		d.err = err.Error()
		return
	}
	pane.tmuxSession = name
	a.closeTmuxDialog()
	a.addWorkspaceTab(pane)
	a.startTabDial(pane)
}

func (a *App) renderTmuxDialog(c *ui.Context) {
	d := a.tmux
	if d == nil {
		return
	}
	if !a.unlocked || a.activeSessionTab() != d.pane || d.pane.conn.liveSession() != d.live {
		a.closeTmuxDialog()
		return
	}
	dialog := ui.DialogBase(c.Key(d), &d.open, func(backdrop, panel ui.Element) {
		styleModalPanel(c, backdrop, panel, 470)
		modalHeader(c, a.tr("tmux 会话", "tmux Sessions"), func() { d.open = false })
		errorBanner(c, d.err)
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			submitted := ui.TextInput(c.Key("tmux-name"), &d.name).Placeholder(a.tr("会话名称", "Session name")).Label(a.tr("会话名称", "Session name")).AutoFocus().Grow(1).Submitted()
			if glowPrimaryButton(c, a.tr("新建或接入", "Create or Attach"), 5, 10).Clicked() || submitted {
				a.attachTmux(d, d.name)
			}
		})
		if d.loading {
			ui.Text(c, a.tr("正在读取…", "Loading…")).TextColor(colors(c).TextMuted)
		}
		ui.Scroll(c.Key("tmux-list")).MaxHeight(320).Gap(6).Children(func() {
			for _, item := range d.sessions {
				ui.Row(c.Key(item.Name)).Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Text(c, item.Name).Grow(1).SingleLine()
					ui.Text(c, a.trf("%d 窗口 · %d 连接", "%d windows · %d clients", item.Windows, item.Attached)).FontSize(12).TextColor(colors(c).TextSecondary)
					if d.pane.tmuxSession == item.Name {
						if subtleButton(c, a.tr("分离", "Detach"), 4, 9).Clicked() {
							a.closeTmuxDialog()
							a.closeActivePane()
						}
					} else if subtleButton(c, a.tr("接入", "Attach"), 4, 9).Clicked() {
						a.attachTmux(d, item.Name)
					}
				})
			}
		})
	})
	if (dialog.Dismissed() || !d.open) && a.tmux == d {
		a.closeTmuxDialog()
	}
}
