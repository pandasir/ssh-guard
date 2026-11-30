package desktopui

import (
	"fmt"
	"strings"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

type sshKeyEditor struct {
	open       bool
	key        store.HostLabel
	name       string
	privateKey string
	phrase     string
	err        string
	generation int
	picking    bool
	deleting   bool
}

func (e *sshKeyEditor) clearSecrets() {
	e.privateKey, e.phrase = "", ""
	e.generation++
	e.picking = false
}

func (e *sshKeyEditor) selectKey(key store.HostLabel) {
	e.clearSecrets()
	e.key, e.name = key, key.Name
	e.deleting, e.err = false, ""
}

func (a *App) openSSHKeyEditor() {
	if a.unlocked && a.sshKeyEditor == nil {
		a.touchActivity()
		a.closeSiblingModals()
		a.sshKeyEditor = &sshKeyEditor{open: true}
	}
}

func (a *App) openSSHKeyEditorOverlay() {
	if a.unlocked && a.sshKeyEditor == nil {
		a.touchActivity()
		a.sshKeyEditor = &sshKeyEditor{open: true}
	}
}

func (a *App) closeSSHKeyEditor() {
	if e := a.sshKeyEditor; e != nil {
		e.clearSecrets()
		a.sshKeyEditor = nil
	}
}

func (a *App) pickEditorSSHKey(e *sshKeyEditor) {
	a.touchActivity()
	e.picking = true
	generation := e.generation
	go func() {
		content, err := a.pickKeyFn()
		a.runUI(func() {
			if a.sshKeyEditor != e || e.generation != generation || !a.unlocked {
				return
			}
			e.picking = false
			if err != nil {
				e.err = err.Error()
			} else if content != "" {
				e.privateKey = content
				e.generation++
			}
		})
	}()
}

func (a *App) saveEditorSSHKey(e *sshKeyEditor) {
	if a.sshKeyEditor != e || !a.unlocked {
		return
	}
	a.touchActivity()
	name := strings.TrimSpace(e.name)
	if name == "" || (e.key.ID == 0 && e.privateKey == "") || (e.privateKey == "" && e.phrase != "") {
		e.err = "请填写名称和所需的私钥内容。"
		return
	}
	data, phrase := []byte(e.privateKey), []byte(e.phrase)
	e.clearSecrets()
	defer crypto.Zeroize(data)
	defer crypto.Zeroize(phrase)
	key := store.SSHKey{ID: e.key.ID, Name: name}
	if len(data) > 0 {
		replacement, err := a.prepareSSHKey(name, data, phrase)
		if err != nil {
			e.err = err.Error()
			return
		}
		key.Secret, key.Pass = replacement.Secret, replacement.Pass
	}
	if err := a.store.SaveSSHKey(key); err != nil {
		e.err = "保存密钥失败：" + err.Error()
		return
	}
	e.selectKey(store.HostLabel{})
	if err := a.loadHosts(); err != nil {
		e.err = err.Error()
	}
}

func (a *App) deleteEditorSSHKey(e *sshKeyEditor) {
	if a.sshKeyEditor != e || !a.unlocked {
		return
	}
	a.touchActivity()
	if err := a.store.DeleteSSHKey(e.key.ID); err != nil {
		e.err = err.Error()
		return
	}
	e.selectKey(store.HostLabel{})
	if err := a.loadHosts(); err != nil {
		e.err = err.Error()
	}
}

func (a *App) renderSSHKeyEditor(c *ui.Context) {
	e := a.sshKeyEditor
	if e == nil {
		return
	}
	dialog := ui.DialogBase(c, &e.open, func(backdrop, panel ui.Element) {
		styleModalPanel(backdrop, panel, 515)
		panel.MaxHeight(640)
		ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "SSH 密钥库").FontSize(16).Bold().TextColor(colTextPrimary)
			if subtleButton(c, "×", 2, 8).Clicked() {
				a.closeSSHKeyEditor()
			}
		})
		ui.Scroll(c.Key("key-list")).MaxHeight(130).Gap(4).Children(func() {
			if len(a.sshKeys) == 0 {
				ui.Box(c).Padding(12, 10).Radius(7).Background(colInputBg).Border(1, colBorder).Children(func() {
					ui.Text(c, "暂无共享密钥，可在下方添加。").FontSize(12).TextColor(colTextDim)
				})
				return
			}
			for _, key := range a.sshKeys {
				activeKey := key.ID == e.key.ID
				rowBg := colInputBg
				rowBorder := colBorder
				if activeKey {
					rowBg = ui.RGBA(59, 130, 246, 0.14)
					rowBorder = ui.RGBA(96, 165, 250, 0.45)
				}
				ui.Row(c.Key(key.ID)).Gap(6).Padding(5, 8).Radius(7).Background(rowBg).Border(1, rowBorder).AlignItems(ui.Center).Children(func() {
					ui.Text(c, key.Name).Grow(1).SingleLine().TextColor(colTextPrimary)
					if subtleButton(c, "管理", 4, 8).Clicked() {
						e.selectKey(key)
					}
				})
			}
		})
		var names []string
		if e.key.ID != 0 {
			for _, host := range a.hosts {
				if host.SSHKeyID == e.key.ID {
					names = append(names, host.Name)
				}
			}
			if len(names) != 0 {
				ui.Text(c, "引用主机："+strings.Join(names, "、")).TextColor(colTextMuted)
				ui.Text(c, "替换后，这些主机的下一次连接会使用新密钥。").TextColor(colWarn)
			}
		}
		ui.Field(c, "密钥名称", func() {
			ui.TextInput(c.Key(fmt.Sprintf("name-%d", e.generation)), &e.name).Placeholder("输入密钥名称")
		})
		ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
			title := "私钥"
			if e.key.ID != 0 {
				title = "新私钥（留空只改名称）"
			}
			ui.Text(c, title)
			if applyDisabledButton(subtleButton(c, "选择私钥文件", 4, 9), e.picking).Clicked() {
				a.pickEditorSSHKey(e)
			}
		})
		ui.TextArea(c.Key(fmt.Sprintf("private-key-%d", e.generation)), &e.privateKey).Height(100)
		ui.TextInput(c.Key(fmt.Sprintf("key-phrase-%d", e.generation)), &e.phrase).Password().Placeholder("加密私钥口令（如有）")
		if e.err != "" {
			ui.Text(c, e.err).TextColor(colDanger)
		}
		ui.Row(c).Justify(ui.End).Gap(7).Children(func() {
			if e.key.ID != 0 {
				if subtleButton(c, "新增密钥", 4, 10).Clicked() {
					e.selectKey(store.HostLabel{})
				}
				label := "删除"
				if e.deleting {
					label = "确认删除"
				}
				if applyDisabledButton(dangerActionButton(c, label, 4, 10), len(names) > 0).Clicked() {
					if e.deleting {
						a.deleteEditorSSHKey(e)
					} else {
						e.deleting = true
					}
				}
			}
			save := "保存密钥"
			if e.key.ID != 0 && e.privateKey != "" {
				save = "确认替换"
			}
			if applyDisabledButton(glowPrimaryButton(c, save, 4, 12), e.picking).Clicked() {
				a.saveEditorSSHKey(e)
			}
			if subtleButton(c, "关闭", 4, 9).Clicked() {
				a.closeSSHKeyEditor()
			}
		})
	})
	if dialog.Dismissed() || !e.open {
		a.closeSSHKeyEditor()
	}
}
