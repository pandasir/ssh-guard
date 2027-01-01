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
	remaining := int(time.Until(d.request.Deadline).Seconds())
	if remaining < 0 {
		remaining = 0
	}
	palette := colors(c)
	modal := ui.DialogBase(c, &d.open, func(backdrop, panel ui.Element) {
		styleModalPanel(c, backdrop, panel, 600)
		if remaining > 0 {
			c.After(500 * time.Millisecond)
		}
		modalHeader(c, a.tr("确认执行命令", "Confirm Command"), func() { a.resolveGuardPrompt(tab, d, false) }, d.busy)
		ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
			ui.Text(c, tab.promptTarget(tab.host.Name)+" · "+d.request.RuleName).TextColor(palette.Warn).SingleLine().Shrink(1)
			ui.Box(c).Padding(2, 8).Radius(999).Background(palette.WarnBg).Border(1, palette.WarnBorder).Children(func() {
				ui.Text(c, a.trf("剩余 %ds", "%ds left", remaining)).FontSize(11).Bold().TextColor(palette.Warn).SingleLine()
			})
		})
		ui.Box(c).FillWidth().Padding(10).Radius(8).Background(palette.InputBg).Border(1, palette.Border).Children(func() {
			ui.Scroll(c.Key("guard-command")).MaxHeight(180).Children(func() {
				ui.Text(c, d.request.Command).FontSize(12).TextColor(palette.TextPrimary)
			})
		})
		ui.Text(c, a.tr("确认仅允许本次提交，超时或取消将丢弃命令。", "Approval applies to this submission only. Timeout or cancel discards it.")).FontSize(12).TextColor(palette.TextMuted)
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if applyDisabledButton(subtleButton(c, a.tr("取消", "Cancel"), 6, 12), d.busy).Clicked() {
				a.resolveGuardPrompt(tab, d, false)
			}
			if applyDisabledButton(dangerActionButton(c, a.tr("确认执行", "Run Command"), 6, 15), d.busy).Clicked() {
				a.resolveGuardPrompt(tab, d, true)
			}
		})
	})
	if modal.Dismissed() {
		a.resolveGuardPrompt(tab, d, false)
	}
}
