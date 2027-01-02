package desktopui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode"

	"ssh-guard/internal/sshproxy"

	"github.com/egoist/mygo/ui"
)

type authChallengeDialog struct {
	ctx        context.Context
	challenge  sshproxy.AuthChallenge
	load       *jumpServerLoad
	background bool
	accounts   []string
	chosen     int
	answers    []string
	result     chan []string
	open       bool
}

func (tab *SessionTab) clearAuthPrompt() {
	if d := tab.authPrompt; d != nil {
		clear(d.answers)
		tab.authPrompt = nil
	}
}

func (a *App) promptSSHAuthentication(ctx context.Context, tabID int, attempt uint64, challenge sshproxy.AuthChallenge) ([]string, error) {
	return a.waitForAuthDialog(ctx, tabID, attempt, &authChallengeDialog{challenge: challenge})
}

func (a *App) jumpServerAuthPrompt() *authChallengeDialog {
	if len(a.jumpAuthQueue) > 0 {
		return a.jumpAuthQueue[0]
	}
	return nil
}

func (a *App) removeJumpAuth(req *jumpServerLoad) {
	a.jumpAuthQueue = slices.DeleteFunc(a.jumpAuthQueue, func(d *authChallengeDialog) bool {
		if d.load != req {
			return false
		}
		clear(d.answers)
		return true
	})
}

func (a *App) waitForAuthDialog(ctx context.Context, tabID int, attempt uint64, dialog *authChallengeDialog) ([]string, error) {
	dialog.ctx, dialog.open = ctx, true
	dialog.result = make(chan []string, 1)
	dialog.answers = make([]string, len(dialog.challenge.Questions))
	ready := make(chan struct{})
	go a.runUI(func() {
		defer close(ready)
		if req := dialog.load; req != nil || dialog.background {
			if a.unlocked && ctx.Err() == nil && (dialog.background || a.currentJumpServerLoad(req)) {
				a.jumpAuthQueue = append(a.jumpAuthQueue, dialog)
			} else {
				close(dialog.result)
			}
			return
		}
		tab := a.findTabByID(tabID)
		if !a.unlocked || tab == nil || tab.closing || tab.dialAttempt != attempt || ctx.Err() != nil {
			close(dialog.result)
			return
		}
		tab.authPrompt = dialog
		if len(dialog.accounts) == 0 {
			tab.statusText = a.tr("等待 SSH 交互认证 · ", "Awaiting SSH auth · ") + dialog.challenge.HostName
		}
	})
	defer func() {
		go a.runUI(func() {
			if dialog.load != nil || dialog.background {
				if i := slices.Index(a.jumpAuthQueue, dialog); i >= 0 {
					clear(dialog.answers)
					a.jumpAuthQueue = slices.Delete(a.jumpAuthQueue, i, i+1)
				}
				return
			}
			if tab := a.findTabByID(tabID); tab != nil && tab.authPrompt == dialog {
				tab.clearAuthPrompt()
			}
		})
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-ready:
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case result, ok := <-dialog.result:
		if !ok {
			return nil, errors.New("已取消 SSH 交互认证")
		}
		return result, nil
	}
}

func (a *App) finishSSHAuthPrompt(tab *SessionTab, dialog *authChallengeDialog, submit bool) {
	if !a.unlocked || dialog == nil {
		return
	}
	if req := dialog.load; req != nil || dialog.background {
		if a.jumpServerAuthPrompt() != dialog || (req != nil && !a.currentJumpServerLoad(req)) {
			return
		}
		a.jumpAuthQueue = slices.Delete(a.jumpAuthQueue, 0, 1)
	} else if tab == nil || tab != a.activeSessionTab() || tab.authPrompt != dialog {
		return
	} else {
		tab.authPrompt = nil
		if submit && len(dialog.accounts) == 0 {
			tab.statusText = a.tr("正在验证 SSH 应答", "Verifying SSH response")
		}
	}
	a.touchActivity()
	if submit && dialog.ctx.Err() == nil {
		answers := make([]string, len(dialog.answers))
		copy(answers, dialog.answers)
		dialog.result <- answers
	}
	clear(dialog.answers)
	close(dialog.result)
}

func (a *App) renderSSHAuthPrompt(c *ui.Context) {
	tab := a.activeSessionTab()
	if a.tofuOpen {
		return
	}
	var d *authChallengeDialog
	if tab != nil {
		d = tab.authPrompt
	}
	if d == nil {
		d = a.jumpServerAuthPrompt()
		tab = nil
	}
	if d == nil || d.ctx != nil && d.ctx.Err() != nil {
		return
	}
	challenge := d.challenge
	palette := colors(c)
	modal := ui.DialogBase(c.Key(d), &d.open, func(backdrop, panel ui.Element) {
		if len(d.accounts) > 0 {
			styleModalPanel(c, backdrop, panel, 400)
			_, height := c.Size()
			panel.MaxHeight(min(480, height-32))
			modalHeader(c, a.tr("选择资产账号", "Select Asset Account"), func() { a.finishSSHAuthPrompt(tab, d, false) })
			ui.Text(c, tab.promptTarget(tab.host.Name)).TextColor(palette.TextSecondary).SingleLine().TruncateMiddle()
			ui.Scroll(c.Key("jump-accounts")).Shrink(1).Gap(4).Children(func() {
				for i, account := range d.accounts {
					if subtleButton(c.Key(i), sshPromptText(account), 7, 12).FillWidth().Clicked() {
						d.chosen = i
						a.finishSSHAuthPrompt(tab, d, true)
					}
				}
			})
			if subtleButton(c, a.tr("手动接管", "Take Over"), 6, 12).Clicked() {
				a.finishSSHAuthPrompt(tab, d, false)
			}
			return
		}
		styleModalPanel(c, backdrop, panel, 520)
		panel.MaxHeight(620)
		modalHeader(c, a.tr("SSH 交互认证", "SSH Interactive Auth"), func() { a.finishSSHAuthPrompt(tab, d, false) })
		endpoint := challenge.Endpoint
		if challenge.User != "" {
			endpoint = challenge.User + "@" + endpoint
		}
		ui.Text(c, tab.promptTarget(challenge.HostName+" · "+endpoint)).TextColor(palette.TextMuted).SingleLine().TruncateMiddle()
		ui.Scroll(c.Key("ssh-auth-fields")).MaxHeight(410).Gap(8).Children(func() {
			if challenge.Instruction != "" {
				ui.Box(c).Padding(8, 10).Radius(7).Background(palette.InputBg).Border(1, palette.Border).Children(func() {
					ui.Text(c, sshPromptText(challenge.Instruction)).FontSize(12).TextColor(palette.TextSecondary)
				})
			}
			lastIdx := len(challenge.Questions) - 1
			for i, question := range challenge.Questions {
				ui.Field(c.Key(i), sshPromptText(question), func() {
					input := ui.TextInput(c.Key(i), &d.answers[i])
					if !challenge.Echo[i] {
						input.Password()
					}
					if i == 0 {
						input.AutoFocus()
					}
					if input.Submitted() && i == lastIdx {
						a.finishSSHAuthPrompt(tab, d, true)
					}
				})
			}
		})
		submitLabel := a.tr("提交应答", "Submit")
		if len(challenge.Questions) == 0 {
			submitLabel = a.tr("继续", "Continue")
		}
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if task := a.fleet; task != nil && task.running != nil && d.background && d.ctx != nil && d.ctx.Value(fleetAuthKey{}) == task.running {
				if subtleButton(c, a.tr("停止排障", "Stop Diagnostics"), 6, 12).Clicked() {
					a.stopFleet(task)
					a.finishSSHAuthPrompt(tab, d, false)
					return
				}
				ui.Spacer(c)
			}
			if subtleButton(c, a.tr("取消连接", "Cancel"), 6, 12).Clicked() {
				a.finishSSHAuthPrompt(tab, d, false)
			}
			if glowPrimaryButton(c, submitLabel, 6, 12).Clicked() {
				a.finishSSHAuthPrompt(tab, d, true)
			}
		})
	})
	if modal.Dismissed() || !d.open {
		a.finishSSHAuthPrompt(tab, d, false)
	}
}

func sshPromptText(text string) string {
	var clean strings.Builder
	for _, r := range text {
		if !unicode.IsControl(r) || r == '\n' {
			clean.WriteRune(r)
		}
		if clean.Len() >= 8192 {
			break
		}
	}
	return clean.String()
}
