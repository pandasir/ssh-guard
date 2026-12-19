package desktopui

import (
	"context"
	"errors"
	"strings"
	"unicode"

	"ssh-guard/internal/sshproxy"

	"github.com/egoist/mygo/ui"
)

type authChallengeDialog struct {
	ctx       context.Context
	challenge sshproxy.AuthChallenge
	answers   []string
	result    chan []string
	open      bool
}

func (tab *SessionTab) clearAuthPrompt() {
	if d := tab.authPrompt; d != nil {
		clear(d.answers)
		tab.authPrompt = nil
	}
}

func (a *App) promptSSHAuthentication(ctx context.Context, tabID int, attempt uint64, challenge sshproxy.AuthChallenge) ([]string, error) {
	dialog := &authChallengeDialog{
		ctx: ctx, challenge: challenge, answers: make([]string, len(challenge.Questions)),
		result: make(chan []string, 1), open: true,
	}
	ready := make(chan struct{})
	go a.runUI(func() {
		defer close(ready)
		tab := a.findTabByID(tabID)
		if !a.unlocked || tab == nil || tab.closing || tab.dialAttempt != attempt || ctx.Err() != nil {
			close(dialog.result)
			return
		}
		tab.authPrompt = dialog
		tab.statusText = a.tr("等待 SSH 交互认证 · ", "Awaiting SSH auth · ") + challenge.HostName
	})
	defer func() {
		go a.runUI(func() {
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
	if !a.unlocked || tab == nil || tab != a.activeSessionTab() || tab.authPrompt != dialog {
		return
	}
	a.touchActivity()
	if submit && dialog.ctx.Err() == nil {
		answers := make([]string, len(dialog.answers))
		copy(answers, dialog.answers)
		dialog.result <- answers
		tab.statusText = a.tr("正在验证 SSH 应答", "Verifying SSH response")
	}
	tab.clearAuthPrompt()
	close(dialog.result)
}

func (a *App) renderSSHAuthPrompt(c *ui.Context) {
	tab := a.activeSessionTab()
	if tab == nil || tab.authPrompt == nil || a.tofuOpen {
		return
	}
	d := tab.authPrompt
	challenge := d.challenge
	modal := ui.DialogBase(c.Key(d), &d.open, func(backdrop, panel ui.Element) {
		styleModalPanel(backdrop, panel, 520)
		panel.MaxHeight(620)
		modalHeader(c, a.tr("SSH 交互认证", "SSH Interactive Auth"), func() { a.finishSSHAuthPrompt(tab, d, false) })
		ui.Text(c, tab.promptTarget(challenge.HostName+" · "+challenge.Endpoint)).TextColor(colTextMuted)
		ui.Scroll(c.Key("ssh-auth-fields")).MaxHeight(410).Gap(8).Children(func() {
			if challenge.Instruction != "" {
				ui.Box(c).Padding(8, 10).Radius(7).Background(colInputBg).Border(1, colBorder).Children(func() {
					ui.Text(c, sshPromptText(challenge.Instruction)).FontSize(12).TextColor(colTextSecondary)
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
