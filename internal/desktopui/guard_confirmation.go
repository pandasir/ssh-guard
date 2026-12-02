package desktopui

import (
	"time"

	"ssh-guard/internal/sshproxy"

	"github.com/egoist/mygo/ui"
)

type guardConfirmationDialog struct {
	request    sshproxy.GuardConfirmation
	session    *sshproxy.LiveSession
	open, busy bool
	timer      *time.Timer
}

func (tab *SessionTab) clearGuardPrompt() {
	if tab.guardPrompt == nil {
		return
	}
	if tab.guardPrompt.timer != nil {
		tab.guardPrompt.timer.Stop()
	}
	tab.guardPrompt = nil
}

func (a *App) presentGuardConfirmation(tabID int, attempt uint64, tc *TabConn, request sshproxy.GuardConfirmation) {
	live := tc.liveSession()
	tab := a.findTabByID(tabID)
	if live == nil || live.SessionID() != request.SessionID {
		return
	}
	if !a.unlocked || tab == nil || tab.closing || tab.dialAttempt != attempt || !time.Now().Before(request.Deadline) {
		go live.ResolveGuardConfirmation(request.ID, false)
		return
	}
	if request.Snippet && (tab != a.activeSessionTab() || tab.snippet == nil || tab.snippet.live != live) {
		go live.ResolveGuardConfirmation(request.ID, false)
		return
	}
	tab.clearGuardPrompt()
	dialog := &guardConfirmationDialog{request: request, session: live, open: true}
	tab.guardPrompt = dialog
	dialog.timer = time.AfterFunc(time.Until(request.Deadline), func() {
		a.runUI(func() {
			if current := a.findTabByID(tabID); current != nil && current.guardPrompt == dialog {
				current.clearGuardPrompt()
			}
		})
	})
}

func (a *App) resolveGuardPrompt(tab *SessionTab, dialog *guardConfirmationDialog, allow bool) {
	if tab == nil || tab != a.activeSessionTab() || tab.guardPrompt != dialog || dialog.busy {
		return
	}
	dialog.busy = true
	tabID := tab.id
	go func() {
		err := dialog.session.ResolveGuardConfirmation(dialog.request.ID, allow)
		a.runUI(func() {
			current := a.findTabByID(tabID)
			if current == nil || current.guardPrompt != dialog {
				return
			}
			current.clearGuardPrompt()
			if err != nil {
				a.pushToast("命令确认失败", err.Error(), "error")
			}
		})
	}()
}

func (a *App) renderGuardConfirmation(c *ui.Context) {
	tab := a.activeSessionTab()
	if tab == nil || tab.guardPrompt == nil {
		return
	}
	d := tab.guardPrompt
	modal := ui.DialogBase(c, &d.open, func(backdrop, panel ui.Element) {
		styleModalPanel(backdrop, panel, 600)
		ui.Text(c, "确认执行命令").FontSize(16).Bold().TextColor(colTextPrimary)
		ui.Text(c, tab.promptTarget(tab.host.Name)+" · "+d.request.RuleName).TextColor(colWarn)
		ui.Scroll(c.Key("guard-command")).MaxHeight(180).Children(func() { ui.Text(c, d.request.Command).TextColor(colTextPrimary) })
		ui.Text(c, "确认仅允许本次提交，超时或取消将丢弃命令。").TextColor(colTextMuted)
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if subtleButton(c, "取消", 6, 12).Disabled(d.busy).Clicked() {
				a.resolveGuardPrompt(tab, d, false)
			}
			if dangerActionButton(c, "确认执行", 6, 15).Disabled(d.busy).Clicked() {
				a.resolveGuardPrompt(tab, d, true)
			}
		})
	})
	if modal.Dismissed() {
		a.resolveGuardPrompt(tab, d, false)
	}
}
