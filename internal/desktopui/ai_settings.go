package desktopui

import (
	"context"
	"errors"
	"strings"
	"unicode"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/crypto"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

type aiSettingsDialog struct {
	open            bool
	settings        store.AISettings
	address, key    string
	clearKey        bool
	keyInput        int
	hosts           []store.HostLabel
	hostID, groupID int64
	err             string
	tested          bool
	testCancel      context.CancelFunc
	revision        uint64
}

func (a *App) openAISettings() {
	pane := a.activeSessionTab()
	if !a.unlocked || a.aiSettings != nil || a.hasSecurityPromptOpen(pane) {
		return
	}
	a.touchActivity()
	a.closeSiblingModals()
	if pane != nil && pane.snippet != nil && pane.snippet.ai {
		a.cancelPaneSnippet(pane)
	}
	settings, err := a.store.AISettings(context.Background(), a.vault)
	if err != nil {
		a.pushToast(a.tr("AI 设置", "AI Settings"), a.tr("无法读取模型配置。", "Could not load model settings."), "error")
		return
	}
	d := &aiSettingsDialog{open: true, settings: settings, address: settings.BaseURL}
	labels := a.inventoryLabels()
	for _, host := range a.hosts {
		d.hosts = append(d.hosts, store.HostLabel{ID: host.ID, Name: labels[host.ID]})
	}
	a.aiSettings = d
}

func (d *aiSettingsDialog) edited() {
	if d.testCancel != nil {
		d.testCancel()
		d.testCancel = nil
	}
	d.revision++
	d.tested, d.err = false, ""
}

func (a *App) closeAISettings() {
	if d := a.aiSettings; d != nil {
		d.edited()
		*d = aiSettingsDialog{}
		a.aiSettings = nil
	}
}

// The editable address is separate from the saved key's canonical binding.
// Validation applies to both probes and saves, including unsaved credentials.
func (a *App) aiSettingsValue(d *aiSettingsDialog, test bool) (store.AISettings, bool) {
	if d == nil || d != a.aiSettings || !a.unlocked || d.testCancel != nil || a.hasSecurityPromptOpen(a.activeSessionTab()) {
		return store.AISettings{}, false
	}
	a.touchActivity()
	d.edited()
	cfg := d.settings
	cfg.Model = strings.TrimSpace(cfg.Model)
	cfg.BaseURL = strings.TrimSpace(d.address)
	if test || cfg.Policy != ai.Disabled || cfg.BaseURL != "" || cfg.Model != "" || d.key != "" {
		address, local, err := ai.NormalizeBaseURL(cfg.BaseURL)
		switch {
		case err != nil:
			d.err = ai.ErrorText(err, a.isEnglish())
		case cfg.Policy == ai.LocalOnly && !local:
			d.err = a.tr("仅本机模式需要回环地址。", "Local only requires a loopback address.")
		case cfg.Model == "" || strings.ContainsFunc(cfg.Model, unicode.IsControl):
			d.err = a.tr("请输入有效的模型名称。", "Enter a valid model name.")
		case strings.ContainsFunc(d.key, unicode.IsSpace) || strings.ContainsFunc(d.key, unicode.IsControl):
			d.err = a.tr("请检查 API Key 中的空白或控制字符。", "Remove spaces and control characters from the API key.")
		}
		cfg.BaseURL = address
	}
	if d.err == "" && cfg.HasKey && cfg.BaseURL != d.settings.BaseURL && d.key == "" && !d.clearKey {
		d.err = a.tr("服务地址已变更，请输入新密钥或清除已保存的密钥。", "Address changed. Enter a new key or clear the saved key.")
	}
	return cfg, d.err == ""
}

func (a *App) saveAISettings(d *aiSettingsDialog) {
	cfg, ok := a.aiSettingsValue(d, false)
	if !ok {
		return
	}
	key := []byte(d.key)
	err := a.store.SaveAISettings(context.Background(), a.vault, cfg, key, d.clearKey)
	crypto.Zeroize(key)
	if err != nil {
		d.err = a.tr("保存失败，请检查设置。", "Could not save settings.")
		if errors.Is(err, store.ErrAISettingsChanged) {
			d.err = a.tr("设置已变更，请重新打开。", "Settings changed. Reopen AI Settings.")
		}
		return
	}
	a.aiEnabled = cfg.Policy != ai.Disabled
	a.closeFleet()
	a.forgetAllConversations()
	a.closeRecordingSummary()
	a.closeAISettings()
}

func (a *App) testAIConnection(d *aiSettingsDialog) {
	cfg, ok := a.aiSettingsValue(d, true)
	if !ok {
		return
	}
	key := []byte(d.key)
	if len(key) == 0 && cfg.HasKey && !d.clearKey {
		var err error
		key, err = a.store.AIKey(context.Background(), a.vault, cfg)
		if err != nil {
			d.err = a.tr("无法读取密钥，请重新打开设置。", "Could not load the key. Reopen AI Settings.")
			return
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	d.testCancel = cancel
	epoch, revision := a.unlockEpoch.Load(), d.revision
	a.trackTeardown(func() {
		defer cancel()
		err := ai.TestConnection(ctx, cfg.BaseURL, cfg.Model, key)
		crypto.Zeroize(key)
		// Lock waits for workers, so dispatch only after releasing the key and
		// allow this worker to finish independently of the UI thread.
		go a.runUIEpoch(epoch, func() {
			if a.aiSettings != d || d.revision != revision {
				return
			}
			d.testCancel = nil
			d.tested = err == nil
			d.err = ai.ErrorText(err, a.isEnglish())
		})
	})
}

func (a *App) renderAISettings(c *ui.Context) {
	d := a.aiSettings
	if d == nil {
		return
	}
	if !a.unlocked || a.hasSecurityPromptOpen(a.activeSessionTab()) {
		a.closeAISettings()
		return
	}
	modal := ui.DialogBase(c.Key(d), &d.open, func(backdrop, panel ui.Element) {
		styleModalPanel(c, backdrop, panel, 520)
		panel.MaxHeightPercent(94)
		a.modalHeader(c, a.tr("AI 设置", "AI Settings"), a.closeAISettings)
		ui.Scroll(c.Key("ai-settings-form")).Shrink(1).Gap(10).Children(func() {
			ui.Field(c, a.tr("全局访问", "Global access"), func() {
				old := d.settings.Policy
				ui.RadioGroup(c.Key("access"), func() {
					ui.Radio(c, &d.settings.Policy, ai.Disabled, a.tr("关闭", "Off"))
					ui.Radio(c, &d.settings.Policy, ai.LocalOnly, a.tr("仅本机", "Local only"))
					ui.Radio(c, &d.settings.Policy, ai.Allow, a.tr("允许", "Allow"))
				}).Row().Gap(18)
				if old != d.settings.Policy {
					d.edited()
				}
			})
			ui.Field(c, a.tr("服务地址", "Base URL"), func() {
				if ui.TextInput(c.Key("ai-address"), &d.address).AutoFocus().Placeholder("https://api.openai.com/v1").Changed() {
					d.key, d.clearKey = "", false
					d.keyInput++
					d.edited()
				}
			})
			ui.Field(c, a.tr("模型", "Model"), func() {
				if ui.TextInput(c.Key("ai-model"), &d.settings.Model).Changed() {
					d.edited()
				}
			})
			ui.Field(c, "API Key", func() {
				hint := a.tr("可选", "Optional")
				if d.settings.HasKey && !d.clearKey {
					hint = a.tr("留空沿用已保存的密钥", "Leave blank to keep the saved key")
					if address, _, _ := ai.NormalizeBaseURL(d.address); address != d.settings.BaseURL {
						hint = a.tr("输入新密钥或清除已保存的密钥", "Enter a new key or clear the saved key")
					}
				}
				input := ui.TextInput(c.Key("ai-key").Key(d.keyInput), &d.key).Password().Placeholder(hint).Disabled(d.clearKey)
				if input.Changed() {
					d.edited()
				}
				if input.Submitted() {
					a.saveAISettings(d)
				}
			})
			if d.settings.HasKey && ui.Checkbox(c.Key("clear-key"), &d.clearKey, a.tr("清除已保存的密钥", "Clear saved key")).Changed() {
				d.key = ""
				d.keyInput++
				d.edited()
			}
			a.renderAISourcePolicy(c.Key("group"), d, a.tr("分组", "Group"), &d.groupID, a.hostGroups, d.settings.Groups)
			a.renderAISourcePolicy(c.Key("host"), d, a.tr("主机", "Host"), &d.hostID, d.hosts, d.settings.Hosts)
		})
		errorBanner(c, d.err)
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if d.testCancel != nil {
				if subtleButton(c, a.tr("停止测试", "Stop Test"), 6, 12).Clicked() {
					d.edited()
				}
			} else if subtleButton(c, a.tr("测试连接", "Test Connection"), 6, 12).Clicked() {
				a.testAIConnection(d)
			}
			if d.tested {
				ui.Text(c, a.tr("连接成功", "Connected")).TextColor(colors(c).Success).FontSize(12)
			}
			ui.Box(c).Grow(1)
			if subtleButton(c, a.tr("取消", "Cancel"), 6, 12).Clicked() {
				a.closeAISettings()
			}
			if applyDisabledButton(glowPrimaryButton(c, a.tr("保存", "Save"), 6, 15), d.testCancel != nil).Clicked() {
				a.saveAISettings(d)
			}
		})
	})
	if modal.Dismissed() && a.aiSettings == d {
		a.closeAISettings()
	}
}

func (a *App) renderAISourcePolicy(c *ui.Context, d *aiSettingsDialog, title string, id *int64, labels []store.HostLabel, policies map[int64]string) {
	if len(labels) == 0 {
		return
	}
	ui.Field(c, title, func() {
		ui.Row(c).Gap(10).Children(func() {
			ui.Box(c).Grow(1).Shrink(1).Children(func() {
				if labelPicker(c.Key("source"), id, []store.HostLabel{{Name: a.tr("选择…", "Choose…")}}, labels) {
					d.edited()
				}
			})
			options := []termOptionItem{{"", "继承", "Inherit"}, {ai.Disabled, "关闭", "Off"}, {ai.LocalOnly, "仅本机", "Local only"}, {ai.Allow, "允许", "Allow"}}
			names := make([]string, len(options))
			for i, option := range options {
				names[i] = a.tr(option.label, option.labelEn)
			}
			value := a.optionLabel(options, policies[*id])
			picker := ui.Select(c.Key("policy"), &value, names).Label(title + a.tr("访问权限", " access")).Disabled(*id == 0).
				Tooltip(a.tr("全局、分组和主机限制以最严格的为准。", "The strictest applicable policy takes precedence."))
			if picker.Changed() && *id != 0 {
				if policy := optionIDByLabel(options, value); policy == "" {
					delete(policies, *id)
				} else {
					policies[*id] = policy
				}
				d.edited()
			}
		})
	})
}
