package desktopui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"strings"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/sshconfig"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"
)

type hostImportState struct {
	open         bool
	busy         bool
	client       string
	skippedFiles int
	err          string
	rows         []hostImportRow
	cancel       context.CancelFunc
}

type hostImportRow struct {
	profile   sshconfig.Profile
	selected  bool
	identity  string
	phrase    string
	phraseGen int
}

const noImportedIdentity = "稍后配置凭据"

func (a *App) pickSSHConfigNative() (string, error) {
	home, _ := os.UserHomeDir()
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent: a.win, Title: "选择 OpenSSH 配置文件", DefaultPath: filepath.Join(home, ".ssh", "config"), ShowHiddenFiles: true,
	})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

func (a *App) closeHostImport() {
	if s := a.hostImport; s != nil {
		if s.cancel != nil {
			s.cancel()
		}
		for i := range s.rows {
			s.rows[i].phrase = ""
		}
		s.rows = nil
		a.hostImport = nil
	}
}

func (a *App) openHostImport() {
	if !a.unlocked || a.hostImport != nil {
		return
	}
	a.touchActivity()
	a.closeSiblingModals()
	state := &hostImportState{open: true, busy: true}
	a.hostImport = state
	ctx, cancel := context.WithCancel(context.Background())
	state.cancel = cancel
	go func() {
		defer cancel()
		filename, err := a.pickConfigFn()
		var profiles []sshconfig.Profile
		if err == nil && filename != "" && ctx.Err() == nil {
			profiles, err = a.previewHostImport(filename)
		}
		a.runUI(func() {
			if a.hostImport != state || !a.unlocked {
				return
			}
			if err == nil && filename == "" {
				a.closeHostImport()
				return
			}
			state.cancel, state.busy = nil, false
			if err != nil {
				state.err = err.Error()
				return
			}
			state.setProfiles(profiles)
		})
	}()
}

func (s *hostImportState) setProfiles(profiles []sshconfig.Profile) {
	s.rows = make([]hostImportRow, 0, len(profiles))
	for _, profile := range profiles {
		s.rows = append(s.rows, hostImportRow{
			profile: profile, selected: !profile.Invalid && profile.Conflict == "", identity: noImportedIdentity,
		})
	}
}

func (a *App) previewHostImport(filename string) ([]sshconfig.Profile, error) {
	config, err := openImportRegular(filename)
	if err != nil {
		return nil, err
	}
	defer config.Close()
	home, _ := os.UserHomeDir()
	hosts, err := a.store.ListHosts()
	if err != nil {
		return nil, err
	}
	return sshconfig.Preview(config, sshconfig.PreviewOptions{HomeDir: home, Username: importUsername(), Hosts: hosts})
}

func importUsername() string {
	username := ""
	if account, err := user.Current(); err == nil {
		username = account.Username
		if _, name, ok := strings.Cut(username, "\\"); ok {
			username = name
		}
	}
	return username
}

func openImportRegular(filename string) (*os.File, error) {
	if strings.HasPrefix(filename, "\\\\") {
		return nil, errors.New("请选择本机文件")
	}
	info, err := os.Stat(filename)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("请选择普通文件")
	}
	file, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	current, err := file.Stat()
	if err != nil || !os.SameFile(info, current) || !current.Mode().IsRegular() {
		file.Close()
		return nil, errors.New("文件已变化，请重新选择")
	}
	return file, nil
}

type hostImportSelection struct {
	item     store.ImportHost
	identity string
	phrase   []byte
}

func (a *App) commitHostImport(state *hostImportState) {
	if state == nil || a.hostImport != state || !a.unlocked || state.busy {
		return
	}
	a.touchActivity()
	var selected []hostImportSelection
	for i := range state.rows {
		row := &state.rows[i]
		p := row.profile
		if row.selected && !p.Invalid && p.Conflict == "" {
			h := store.Host{
				Name: p.Name, Address: p.Address, Port: p.Port, Username: p.Username,
				AuthType: store.AuthPending, GuardEnabled: true, RoutePending: p.RoutePending,
			}
			item := store.ImportHost{Host: h, GroupPath: p.GroupPath}
			if state.client != "" {
				// Third-party files provide connection metadata only.
				selected = append(selected, hostImportSelection{item: item})
				continue
			}
			for _, j := range p.Jumps {
				item.Jumps = append(item.Jumps, store.ImportJump{
					Alias: j.Alias, HostID: j.HostID, Address: j.Address, Port: j.Port, Username: j.Username,
				})
			}
			selection := hostImportSelection{item: item}
			for _, identity := range p.Identities {
				if identity.Path == row.identity && identity.Issue == "" {
					selection.identity = identity.Path
					selection.phrase = []byte(row.phrase)
					break
				}
			}
			selected = append(selected, selection)
		}
		row.phrase = ""
		row.phraseGen++
	}
	if len(selected) == 0 {
		return
	}
	state.busy, state.err = true, ""
	ctx, cancel := context.WithCancel(context.Background())
	state.cancel = cancel
	go func() {
		defer cancel()
		err := a.persistHostImport(ctx, selected)
		for _, s := range selected {
			crypto.Zeroize(s.phrase)
		}
		a.runUI(func() {
			if a.hostImport != state || !a.unlocked {
				return
			}
			state.cancel, state.busy = nil, false
			if err != nil {
				state.err = err.Error()
				return
			}
			a.closeHostImport()
			if err := a.loadHosts(); err != nil {
				a.pushToast(a.tr("加载主机失败", "Failed to Load Hosts"), err.Error(), "error")
				return
			}
			a.pushToast(a.trf("已导入 %d 台主机", "Imported %d hosts", len(selected)), "", "info")
		})
	}()
}

func (a *App) persistHostImport(ctx context.Context, selected []hostImportSelection) error {
	writer, err := a.store.NewCredentialWriter(a.vault)
	if err != nil {
		return err
	}
	batch := make([]store.ImportHost, 0, len(selected))
	for _, selection := range selected {
		if err := ctx.Err(); err != nil {
			return err
		}
		item := selection.item
		if selection.identity != "" {
			key, err := a.encryptImportedKey(item.Host.Name, selection.identity, selection.phrase)
			if err != nil {
				return fmt.Errorf("%s 的私钥导入失败：%w", item.Host.Name, err)
			}
			item.Key = key
		}
		batch = append(batch, item)
	}
	return writer.ImportHosts(ctx, batch)
}

func (a *App) encryptImportedKey(name, filename string, phrase []byte) (*store.SSHKey, error) {
	file, err := openImportRegular(filename)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, sshconfig.MaxIdentityBytes+1))
	defer crypto.Zeroize(data)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || len(data) > sshconfig.MaxIdentityBytes {
		return nil, errors.New("身份文件必须是非空的 64 KiB 以内的私钥")
	}
	return a.prepareSSHKey("OpenSSH · "+name, data, phrase)
}

func (a *App) prepareSSHKey(name string, data, phrase []byte) (*store.SSHKey, error) {
	var err error
	if len(phrase) == 0 {
		_, err = ssh.ParsePrivateKey(data)
	} else {
		_, err = ssh.ParsePrivateKeyWithPassphrase(data, phrase)
	}
	if err != nil {
		return nil, errors.New("无法读取私钥，请核对格式和口令")
	}
	secret, err := a.vault.EncryptSecret(data)
	if err != nil {
		return nil, err
	}
	pass, err := a.vault.EncryptSecret(phrase)
	if err != nil {
		return nil, err
	}
	return &store.SSHKey{Name: name, Secret: *secret, Pass: *pass}, nil
}

func (a *App) renderHostImport(c *ui.Context) {
	state := a.hostImport
	if state == nil {
		return
	}
	palette := colors(c)
	m := ui.DialogBase(c, &state.open, func(backdrop, panel ui.Element) {
		styleModalPanel(c, backdrop, panel, 620)
		panel.MaxHeight(680)
		title := a.tr("导入 OpenSSH 配置", "Import OpenSSH Config")
		if state.client != "" {
			title = a.tr("从其他客户端导入", "Import from Other Clients")
		}
		modalHeader(c, title, a.closeHostImport)
		if state.client != "" && !state.busy {
			a.renderClientPicker(c, state)
		}
		switch {
		case state.busy:
			ui.Text(c, a.tr("正在处理配置…", "Processing configuration...")).TextColor(palette.TextMuted)
		case state.err != "":
			errorBanner(c, state.err)
		case state.skippedFiles > 0:
			ui.Text(c, a.trf("跳过 %d 个无法解析的文件", "Skipped %d unreadable files", state.skippedFiles)).TextColor(palette.Warn)
		}
		ready := false
		if !state.busy && len(state.rows) > 0 {
			importable, skipped, selectedCount := 0, 0, 0
			for i := range state.rows {
				p := state.rows[i].profile
				if p.Invalid || p.Conflict != "" {
					skipped++
				} else {
					importable++
					if state.rows[i].selected {
						selectedCount++
					}
				}
			}
			ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Padding(6, 10).Radius(7).Background(palette.InputBg).Border(1, palette.Border).Children(func() {
				ui.Text(c, a.trf("可导入 %d 台 · 跳过 %d 台 · 已选 %d 台", "%d available · %d skipped · %d selected", importable, skipped, selectedCount)).
					FontSize(12).TextColor(palette.TextMuted)
				ui.Row(c).Gap(6).Children(func() {
					if applyDisabledButton(subtleButton(c, a.tr("全选可导入", "Select All"), 3, 8), importable == 0 || selectedCount == importable).Clicked() {
						for i := range state.rows {
							p := state.rows[i].profile
							if !p.Invalid && p.Conflict == "" {
								state.rows[i].selected = true
							}
						}
					}
					if applyDisabledButton(subtleButton(c, a.tr("全不选", "Clear"), 3, 8), selectedCount == 0).Clicked() {
						for i := range state.rows {
							state.rows[i].selected = false
							state.rows[i].phrase = ""
							state.rows[i].phraseGen++
						}
					}
				})
			})
			ui.Scroll(c.Key("ssh-import-list")).MaxHeight(390).Shrink(1).Gap(10).Children(func() {
				for i := range state.rows {
					row := &state.rows[i]
					a.renderHostImportRow(c.Key(i), row)
					ready = ready || row.selected
				}
			})
		} else if !state.busy && state.err == "" && (state.client == "" || state.rows != nil) {
			ui.Text(c, a.tr("没有找到可导入的 SSH 主机。", "No SSH hosts found.")).TextColor(palette.TextMuted)
		}
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if subtleButton(c, a.tr("取消", "Cancel"), 6, 12).Clicked() {
				a.closeHostImport()
			}
			if applyDisabledButton(glowPrimaryButton(c, a.tr("导入所选主机", "Import Selected"), 6, 14), !ready || state.busy).Clicked() {
				a.commitHostImport(state)
			}
		})
	})
	if m.Dismissed() || !state.open {
		a.closeHostImport()
	}
}

func (a *App) renderHostImportRow(c *ui.Context, row *hostImportRow) {
	p := row.profile
	palette := colors(c)
	ui.Column(c).Gap(4).Padding(9).Background(palette.InputBg).Children(func() {
		v := store.Host{Address: p.Address, Port: p.Port, Username: p.Username}
		name := p.Name
		if p.GroupPath != "" && !strings.HasPrefix(name, p.GroupPath+"/") {
			name = p.GroupPath + "/" + name
		}
		if ui.Checkbox(c.Key("selected"), &row.selected, name+"  ·  "+formatHostEndpoint(v)).
			Disabled(p.Invalid || p.Conflict != "").Changed() {
			row.phrase = ""
			row.phraseGen++
		}
		if p.Conflict != "" {
			ui.Text(c, a.trf("与 %s 重复，已跳过。", "Duplicate of %s, skipped.", p.Conflict)).TextColor(palette.Warn)
		}
		if p.Invalid && len(p.Issues) == 0 {
			ui.Text(c, a.tr("连接信息无效，已跳过。", "Invalid connection details, skipped.")).TextColor(palette.Warn)
		}
		if p.RoutePending && len(p.Issues) == 0 {
			ui.Text(c, a.tr("路由待配置", "Route pending")).TextColor(palette.Warn)
		}
		for _, issue := range p.Issues {
			ui.Text(c, issue).FontSize(11).TextColor(palette.Warn)
		}
		if len(p.Jumps) > 0 {
			var labels []string
			for _, jump := range p.Jumps {
				label := jump.Alias
				if label == "" {
					label = fmt.Sprintf("%s@%s:%d", jump.Username, jump.Address, jump.Port)
				}
				labels = append(labels, label)
			}
			ui.Text(c, "跳板："+strings.Join(labels, " → ")).FontSize(11).TextColor(palette.TextMuted)
		}
		if !row.selected {
			row.phrase = ""
			return
		}
		options := []string{noImportedIdentity}
		for _, identity := range p.Identities {
			if identity.Issue == "" {
				options = append(options, identity.Path)
			} else {
				ui.Text(c, identity.Path+" · "+identity.Issue).FontSize(11).TextColor(palette.Warn)
			}
		}
		if len(options) > 1 {
			if ui.Select(c.Key("identity"), &row.identity, options).Changed() {
				row.phrase = ""
				row.phraseGen++
			}
			if row.identity != noImportedIdentity {
				ui.TextInput(c.Key(fmt.Sprintf("identity-phrase-%d", row.phraseGen)), &row.phrase).
					Password().Placeholder("加密私钥口令（如有）")
			}
		}
	})
}
