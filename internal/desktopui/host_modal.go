package desktopui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"
	"ssh-guard/internal/termhighlight"

	"github.com/egoist/mygo/ui"
)

type hostFormState struct {
	editingID           int64 // 0 for new host
	fromTemporary       int   // originating pane, for an explicit Save Host
	name                string
	username            string
	address             string
	port                string
	portEdited          bool
	authType            store.AuthType
	authEdited          bool
	password            string
	privateKey          string
	passphrase          string
	guardEnabled        bool
	recordSession       bool
	notes               string
	groupID             int64
	sshKeyID            int64
	agentProvider       store.AgentProvider
	agentPipe           string
	keyboardInteractive bool
	otpEdited           bool
	tagIDs              []int64
	jumpIDs             []int64
	addJumpID           int64
	proxyKind           store.ProxyKind
	proxyAddress        string
	keepAliveSeconds    string
	routeMode           store.RouteMode
	restorePTY          bool
	isBastion           bool
	isJumpServer        bool
	wasJumpServer       bool
	clearBookmarks      bool
	hasMemory           bool
	forwardAgent        bool
	ptyTemplate         string
	ptyPromptRegex      string
	ptyTimeoutSec       string
	ptyStepsJSON        string
	ptySecret           string
	ptyTOTP             string
	hasPTYSecret        bool
	hasPTYTOTP          bool
	proxyCmdBin         string
	proxyCmdArgsText    string
	highlightScheme     string
	routePending        bool
	confirmDirect       bool
	activeTab           int // 0=连接与认证, 1=路由与网络, 2=分组与备注
	errMsg              string
	pickingKey          bool
	secretGen           int
}

func (f *hostFormState) clearSecrets() {
	f.password = ""
	f.privateKey = ""
	f.passphrase = ""
	f.ptySecret = ""
	f.ptyTOTP = ""
	f.secretGen++
}

func (f *hostFormState) defaultPort() int {
	if f.isJumpServer {
		return 2222
	}
	return 22
}

func (f *hostFormState) portNumber() (int, error) {
	if raw := strings.TrimSpace(f.port); raw != "" {
		return strconv.Atoi(raw)
	}
	return f.defaultPort(), nil
}

func (f *hostFormState) applyHostType() {
	f.errMsg = ""
	if f.isJumpServer && f.routeMode == store.RoutePTYJump {
		// Preserve the SSH draft when a user switches back from JumpServer.
		f.restorePTY = true
		f.routeMode = store.RouteTCPJump
	} else if !f.isJumpServer && f.restorePTY {
		f.restorePTY = false
		f.routeMode = store.RoutePTYJump
	}
	if f.editingID != 0 || f.fromTemporary != 0 {
		return
	}
	if !f.portEdited {
		f.port = strconv.Itoa(f.defaultPort())
	}
	hasCredential := f.sshKeyID != 0 || f.privateKey != "" || f.passphrase != "" || f.password != ""
	if !f.authEdited && !f.pickingKey && !hasCredential {
		f.authType = store.AuthPrivateKey
		if f.isJumpServer {
			f.authType = store.AuthPassword
		}
	}
	if !f.otpEdited {
		f.keyboardInteractive = f.isJumpServer
	}
}

func (a *App) clearsJumpServerBookmarks(f *hostFormState) bool {
	if !f.wasJumpServer || !a.hasJumpServerBookmarks(f.editingID) {
		return false
	}
	port, _ := f.portNumber()
	h := &a.jumpServers[f.editingID].host
	return !f.isJumpServer || port != h.Port || strings.TrimSpace(f.address) != h.Address || strings.TrimSpace(f.username) != h.Username
}

func (f *hostFormState) applyPTYTemplate(tmpl string) {
	def := sshproxy.DefaultPTYJumpConfig(tmpl)
	f.ptyTemplate = def.Template
	f.ptyPromptRegex = def.TargetPromptRegex
	f.ptyTimeoutSec = strconv.Itoa(def.StepTimeoutSec)
	if b, err := json.MarshalIndent(def.Steps, "", "  "); err == nil {
		f.ptyStepsJSON = string(b)
	}
}

func parseProxyArgsLines(text string) []string {
	var args []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			args = append(args, line)
		}
	}
	return args
}

func (f *hostFormState) buildPTYConfigJSON() (string, error) {
	timeoutSec := 15
	if raw := strings.TrimSpace(f.ptyTimeoutSec); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v <= 0 || v > 120 {
			return "", fmt.Errorf("PTY 步骤超时必须为 1 到 120 之间的整数")
		}
		timeoutSec = v
	}
	var steps []sshproxy.PTYJumpStep
	if rawSteps := strings.TrimSpace(f.ptyStepsJSON); rawSteps != "" {
		if err := json.Unmarshal([]byte(rawSteps), &steps); err != nil {
			return "", fmt.Errorf("PTY Expect/Send 步骤 JSON 格式无效：%w", err)
		}
	}
	cfg := sshproxy.PTYJumpConfig{
		Template:          f.ptyTemplate,
		TargetPromptRegex: strings.TrimSpace(f.ptyPromptRegex),
		StepTimeoutSec:    timeoutSec,
		Steps:             steps,
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		return "", err
	}
	if _, err := sshproxy.ParsePTYJumpConfig(string(b)); err != nil {
		return "", err
	}
	return string(b), nil
}

func (a *App) openAddHostModal() {
	a.closeSiblingModals()
	a.hostModal = hostFormState{
		port:             "22",
		authType:         store.AuthPrivateKey,
		guardEnabled:     true,
		recordSession:    true,
		agentProvider:    store.AgentOpenSSH,
		keepAliveSeconds: "0",
		routeMode:        store.RouteTCPJump,
		secretGen:        a.hostModal.secretGen,
	}
	a.hostModal.applyPTYTemplate(sshproxy.PTYTemplateJumpServerDirect)
	a.hostOpen = true
}

func (a *App) openEditHostModal(h store.Host) {
	a.closeSiblingModals()
	a.hostModal.clearSecrets()
	a.hostModal.editingID = h.ID
	a.hostModal.fromTemporary = 0
	a.hostModal.name = h.Name
	a.hostModal.username = h.Username
	a.hostModal.address = h.Address
	a.hostModal.port = strconv.Itoa(h.Port)
	a.hostModal.authType = h.AuthType
	a.hostModal.guardEnabled = h.GuardEnabled
	a.hostModal.recordSession = !h.RecordingDisabled
	a.hostModal.notes = h.Notes
	a.hostModal.groupID = h.GroupID
	a.hostModal.sshKeyID = h.SSHKeyID
	a.hostModal.agentProvider = h.AgentProvider
	if h.AgentProvider == "" {
		a.hostModal.agentProvider = store.AgentOpenSSH
	}
	a.hostModal.agentPipe = h.AgentPipe
	a.hostModal.keyboardInteractive = h.KeyboardInteractive
	a.hostModal.tagIDs = append([]int64(nil), h.TagIDs...)
	a.hostModal.jumpIDs = append([]int64(nil), h.JumpIDs...)
	a.hostModal.addJumpID = 0
	a.hostModal.proxyKind, a.hostModal.proxyAddress = h.ProxyKind, h.ProxyAddress
	a.hostModal.keepAliveSeconds = strconv.Itoa(h.KeepAliveSeconds)
	a.hostModal.routeMode = h.RouteMode
	a.hostModal.restorePTY = false
	if a.hostModal.routeMode == "" {
		a.hostModal.routeMode = store.RouteTCPJump
	}
	a.hostModal.isBastion = h.IsBastion && !h.IsJumpServer
	a.hostModal.isJumpServer = h.IsJumpServer
	a.hostModal.wasJumpServer = h.IsJumpServer
	a.hostModal.clearBookmarks = false
	a.hostModal.hasMemory = a.hasStoredHostMemory(h.ID)
	a.hostModal.forwardAgent = h.ForwardAgent
	if cfg, err := sshproxy.ParsePTYJumpConfig(h.PTYJumpConfig); err == nil && h.PTYJumpConfig != "" {
		a.hostModal.ptyTemplate = cfg.Template
		if a.hostModal.ptyTemplate == "" {
			a.hostModal.ptyTemplate = sshproxy.PTYTemplateCustom
		}
		a.hostModal.ptyPromptRegex = cfg.TargetPromptRegex
		a.hostModal.ptyTimeoutSec = strconv.Itoa(cfg.StepTimeoutSec)
		if b, err := json.MarshalIndent(cfg.Steps, "", "  "); err == nil {
			a.hostModal.ptyStepsJSON = string(b)
		}
	} else {
		a.hostModal.applyPTYTemplate(sshproxy.PTYTemplateJumpServerDirect)
	}
	a.hostModal.hasPTYSecret = h.HasPTYSecret
	a.hostModal.hasPTYTOTP = h.HasPTYTOTP
	a.hostModal.proxyCmdBin = h.ProxyCmdBin
	a.hostModal.proxyCmdArgsText = strings.Join(h.ProxyCmdArgs, "\n")
	a.hostModal.highlightScheme = termhighlight.NormalizeBindingScheme(h.HighlightScheme)
	a.hostModal.routePending = h.RoutePending
	a.hostModal.confirmDirect = false
	a.hostModal.activeTab = 0
	a.hostModal.errMsg = ""
	a.hostModal.pickingKey = false
	a.hostOpen = true
}

func (a *App) closeHostModal() {
	a.hostOpen = false
	a.hostModal.clearSecrets()
	a.hostModal.errMsg = ""
}

func (a *App) saveHostForm() {
	a.touchActivity()
	f := &a.hostModal
	f.errMsg = ""

	name := strings.TrimSpace(f.name)
	username := strings.TrimSpace(f.username)
	address := strings.TrimSpace(f.address)
	if name == "" || address == "" || username == "" {
		f.activeTab = 0
		f.errMsg = a.tr("名称、地址和用户名不能为空", "Name, host and username are required")
		return
	}
	port, err := f.portNumber()
	if err != nil || port <= 0 || port > 65535 {
		f.activeTab = 0
		f.errMsg = a.tr("端口必须为 1 到 65535 之间的整数", "Port must be an integer between 1 and 65535")
		return
	}

	proxyAddr := ""
	if f.proxyKind != store.ProxyDirect {
		proxyAddr = strings.TrimSpace(f.proxyAddress)
	}
	if err := sshproxy.ValidateUpstreamProxy(f.proxyKind, proxyAddr); err != nil {
		f.activeTab = 1
		f.errMsg = err.Error()
		return
	}
	keepAliveSeconds := 0
	if raw := strings.TrimSpace(f.keepAliveSeconds); raw != "" {
		seconds, err := strconv.Atoi(raw)
		if err != nil || seconds < 0 || seconds > 3600 {
			f.activeTab = 1
			f.errMsg = a.tr("SSH 心跳间隔必须介于 0 和 3600 秒之间。", "Keep-alive interval must be between 0 and 3600 seconds.")
			return
		}
		keepAliveSeconds = seconds
	}

	routeMode := f.routeMode
	if routeMode == "" || (f.isJumpServer && routeMode == store.RoutePTYJump) {
		routeMode = store.RouteTCPJump
	}
	var ptyCfgJSON string
	var proxyCmdBin string
	var proxyCmdArgs []string
	switch routeMode {
	case store.RoutePTYJump:
		if len(f.jumpIDs) == 0 {
			f.activeTab = 1
			f.errMsg = a.tr("交互式 PTY 跳板模式至少需要选择一台跳板机", "Choose at least one jump host for interactive PTY mode")
			return
		}
		var err error
		ptyCfgJSON, err = f.buildPTYConfigJSON()
		if err != nil {
			f.activeTab = 1
			f.errMsg = err.Error()
			return
		}
	case store.RouteProxyCommand:
		proxyCmdBin = strings.TrimSpace(f.proxyCmdBin)
		proxyCmdArgs = parseProxyArgsLines(f.proxyCmdArgsText)
		if err := sshproxy.ValidateProxyCommand(proxyCmdBin, proxyCmdArgs); err != nil {
			f.activeTab = 1
			f.errMsg = err.Error()
			return
		}
	}

	writer, err := a.store.NewCredentialWriter(a.vault)
	if err != nil {
		f.errMsg = err.Error()
		return
	}
	h := &store.Host{}
	if f.editingID != 0 {
		h, err = a.store.GetHost(f.editingID)
		if err != nil {
			f.errMsg = a.tr("读取原主机配置失败: ", "Could not read the saved host: ") + err.Error()
			return
		}
	}
	h.Name, h.Username, h.Address, h.Port = name, username, address, port
	h.GuardEnabled, h.Notes = f.guardEnabled, strings.TrimSpace(f.notes)
	h.RecordingDisabled = !f.recordSession
	h.HighlightScheme = termhighlight.NormalizeBindingScheme(f.highlightScheme)
	h.GroupID, h.TagIDs = f.groupID, f.tagIDs
	h.JumpIDs = f.jumpIDs
	h.ProxyKind, h.ProxyAddress = f.proxyKind, proxyAddr
	h.KeepAliveSeconds = keepAliveSeconds
	h.RouteMode = routeMode
	h.IsJumpServer = f.isJumpServer
	h.IsBastion = f.isBastion || f.isJumpServer
	h.ForwardAgent = f.forwardAgent
	if routeMode == store.RoutePTYJump {
		h.PTYJumpConfig = ptyCfgJSON
	}
	if routeMode == store.RouteProxyCommand {
		h.ProxyCmdBin = proxyCmdBin
		h.ProxyCmdArgs = proxyCmdArgs
	} else {
		h.ProxyCmdBin = ""
		h.ProxyCmdArgs = nil
	}
	if f.confirmDirect && len(h.JumpIDs) == 0 {
		h.RoutePending = false
		h.JumpIDs = nil
	}
	if len(h.JumpIDs) > 0 || routeMode == store.RouteProxyCommand {
		h.RoutePending = false
		if len(h.JumpIDs) > 0 {
			if _, err := a.store.ResolveRoute(context.Background(), *h); err != nil {
				f.activeTab = 1
				f.errMsg = err.Error()
				return
			}
		}
	}

	if f.isJumpServer && h.RoutePending {
		f.activeTab = 1
		f.errMsg = a.tr("请先确认 JumpServer 的连接路由", "Confirm the JumpServer connection route first")
		return
	}
	if f.isJumpServer && f.authType == store.AuthPending {
		f.activeTab = 0
		f.errMsg = a.tr("请选择 JumpServer 的认证方式", "Choose a JumpServer authentication method")
		return
	}
	if !f.clearBookmarks && a.clearsJumpServerBookmarks(f) {
		f.activeTab = 0
		f.errMsg = a.tr("更改堡垒机或登录账号前，请确认清除原有资产引用", "Confirm removal of the saved asset references before changing the server or login")
		return
	}

	secret := f.privateKey
	if f.authType == store.AuthPassword {
		secret = f.password
	}
	phrase := f.passphrase
	ptySecret := f.ptySecret
	ptyTOTP := f.ptyTOTP

	if err := a.saveHostCredentials(h, f, secret, phrase); err != nil {
		f.activeTab = 0
		f.errMsg = err.Error()
		return
	}
	if routeMode == store.RoutePTYJump && ptySecret != "" {
		buf := []byte(ptySecret)
		env, err := a.vault.EncryptSecret(buf)
		crypto.Zeroize(buf)
		if err != nil {
			f.activeTab = 1
			f.errMsg = a.tr("加密 PTY 二级密码失败: ", "Could not encrypt the PTY credential: ") + err.Error()
			return
		}
		h.EncPTYSecretDEK, h.EncPTYSecretData = env.EncDEK, env.EncSecret
	}
	if routeMode == store.RoutePTYJump && ptyTOTP != "" {
		buf := []byte(ptyTOTP)
		env, err := a.vault.EncryptSecret(buf)
		crypto.Zeroize(buf)
		if err != nil {
			f.activeTab = 1
			f.errMsg = a.tr("加密 PTY TOTP 密钥失败: ", "Could not encrypt the PTY TOTP key: ") + err.Error()
			return
		}
		h.EncPTYTOTPDEK, h.EncPTYTOTPData = env.EncDEK, env.EncSecret
	}
	h.KeyboardInteractive = f.keyboardInteractive && (h.AuthType == store.AuthPassword || h.AuthType == store.AuthPrivateKey || h.AuthType == store.AuthAgent)

	if h.ID == 0 {
		id, err := writer.CreateHost(h)
		if err != nil {
			f.errMsg = a.tr("保存主机失败: ", "Could not save host: ") + err.Error()
			return
		}
		h.ID = id
		a.store.AddAuditLog(id, h.Name, "HOST_CREATE", "INFO", "desktop-local",
			fmt.Sprintf("新增主机 %s@%s:%d (%s)", h.Username, h.Address, h.Port, h.AuthType))
		if pane := a.findTabByID(f.fromTemporary); pane != nil && pane.ephemeral &&
			pane.host.Address == h.Address && pane.host.Port == h.Port && pane.host.Username == h.Username &&
			pane.host.RouteMode == h.RouteMode && slices.Equal(pane.host.JumpIDs, h.JumpIDs) {
			// This connection still uses its original ephemeral credentials.
			// Only future workspace restores may reference the new host.
			pane.savedAsID = id
		}
	} else {
		if err := writer.UpdateHost(h); err != nil {
			f.errMsg = a.tr("更新主机失败: ", "Could not update host: ") + err.Error()
			return
		}
		a.invalidateJumpServerAssets(h.ID)
		a.stopHostTunnels(h.ID)
		if a.jumpPool != nil {
			a.jumpPool.EvictHost(h.ID)
		}
		a.store.AddAuditLog(h.ID, h.Name, "HOST_UPDATE", "INFO", "desktop-local", "更新主机配置")
	}
	a.closeHostModal()
	if err := a.loadHosts(); err != nil {
		a.pushToast(a.tr("主机已保存，列表刷新失败", "Host saved, refresh failed"), err.Error(), "error")
		return
	}
	if h.IsJumpServer && !f.wasJumpServer {
		a.openJumpServerAssets(h.ID)
	}
	a.pushToast(a.tr("主机已保存", "Host Saved"), name, "info")
}

func (a *App) saveHostCredentials(h *store.Host, form *hostFormState, secret, phrase string) error {
	auth, keyID := form.authType, form.sshKeyID
	if auth == store.AuthPending && h.AuthType == store.AuthPending {
		return nil
	}
	h.AgentProvider, h.AgentPipe = "", ""
	if auth == store.AuthInteractive {
		h.AuthType, h.SSHKeyID = auth, 0
		h.EncSecretDEK, h.EncSecretData = "", ""
		h.EncPassDEK, h.EncPassData = "", ""
		return nil
	}
	if auth == store.AuthAgent {
		pipe := strings.TrimSpace(form.agentPipe)
		if err := sshproxy.ValidateAgentConfiguration(form.agentProvider, pipe); err != nil {
			return err
		}
		h.AuthType, h.SSHKeyID = auth, 0
		h.EncSecretDEK, h.EncSecretData = "", ""
		h.EncPassDEK, h.EncPassData = "", ""
		h.AgentProvider = form.agentProvider
		if form.agentProvider == store.AgentPageant {
			h.AgentPipe = pipe
		}
		return nil
	}
	if auth != store.AuthPassword && auth != store.AuthPrivateKey {
		return errors.New(a.tr("请选择有效的认证方式", "Choose an authentication method"))
	}
	if auth == store.AuthPrivateKey && keyID != 0 {
		h.AuthType, h.SSHKeyID = auth, keyID
		h.EncSecretDEK, h.EncSecretData = "", ""
		h.EncPassDEK, h.EncPassData = "", ""
		return nil
	}
	changed := auth != h.AuthType || h.SSHKeyID != 0
	if secret == "" && (changed || h.EncSecretData == "") {
		return errors.New(a.tr("请填写认证凭据", "Enter credentials"))
	}
	if secret != "" {
		buf := []byte(secret)
		env, err := a.vault.EncryptSecret(buf)
		crypto.Zeroize(buf)
		if err != nil {
			return fmt.Errorf(a.tr("加密凭据失败: %w", "Could not encrypt credentials: %w"), err)
		}
		h.EncSecretDEK, h.EncSecretData = env.EncDEK, env.EncSecret
	}
	if auth == store.AuthPassword || changed || secret != "" {
		h.EncPassDEK, h.EncPassData = "", ""
	}
	if auth == store.AuthPrivateKey && phrase != "" {
		buf := []byte(phrase)
		env, err := a.vault.EncryptSecret(buf)
		crypto.Zeroize(buf)
		if err != nil {
			return fmt.Errorf(a.tr("加密私钥口令失败: %w", "Could not encrypt passphrase: %w"), err)
		}
		h.EncPassDEK, h.EncPassData = env.EncDEK, env.EncSecret
	}
	h.AuthType, h.SSHKeyID = auth, 0
	return nil
}

func (a *App) triggerPickPrivateKey() {
	if a.hostModal.pickingKey {
		return
	}
	a.hostModal.pickingKey = true
	a.hostModal.errMsg = ""
	editID := a.hostModal.editingID
	secretGen := a.hostModal.secretGen
	go func() {
		content, err := a.pickKeyFn()
		a.runUI(func() {
			if !a.unlocked || !a.hostOpen || a.hostModal.editingID != editID || a.hostModal.secretGen != secretGen {
				return
			}
			a.hostModal.pickingKey = false
			if err != nil {
				a.hostModal.errMsg = a.tr("读取私钥文件失败: ", "Could not read the key file: ") + err.Error()
				return
			}
			if content != "" {
				a.hostModal.privateKey = content
				a.hostModal.secretGen++
			}
		})
	}()
}

func (a *App) renderHostModal(c *ui.Context) {
	if !a.hostOpen || a.hostMemory != nil {
		return
	}
	f := &a.hostModal
	title := a.tr("新增 SSH 主机", "New SSH Host")
	secretHint := " *"
	if f.editingID != 0 {
		title = a.tr("编辑 SSH 主机", "Edit SSH Host")
		secretHint = a.tr("（留空则保留原加密凭据）", " (leave blank to keep the saved credential)")
	}
	if f.isJumpServer {
		title = a.tr("添加堡垒机", "Add Bastion")
		if f.editingID != 0 {
			title = a.tr("编辑堡垒机", "Edit Bastion")
		}
	}

	palette := colors(c)
	m := ui.DialogBase(c, &a.hostOpen, func(backdrop, panel ui.Element) {
		styleModalPanel(c, backdrop, panel, 560)
		_, height := c.Size()
		panel.MaxHeight(min(660, height-32))

		a.modalHeader(c, title, a.closeHostModal)

		tabItems := []struct {
			idx   int
			label string
		}{
			{0, a.tr("连接与认证", "Connection & Auth")},
			{1, a.tr("路由与网络", "Routing & Network")},
			{2, a.tr("分组与备注", "Group & Notes")},
		}
		ui.Row(c).Gap(3).Padding(3).Radius(8).Background(palette.InputBg).Children(func() {
			for _, item := range tabItems {
				selected := f.activeTab == item.idx
				tabBtn := ui.ButtonBase(c.Key(fmt.Sprintf("host-tab-%d", item.idx))).Grow(1).Padding(6, 10).Radius(6).Cursor(ui.CursorPointer)
				if selected {
					tabBtn.Background(palette.Selection)
				} else if tabBtn.Hovered() {
					tabBtn.Background(palette.SurfaceBtnHover)
				}
				fg := palette.TextMuted
				if selected {
					fg = palette.TextPrimary
				}
				tabBtn.Center().Children(func() {
					ui.Text(c, item.label).FontSize(12).FontWeight(500).TextColor(fg).SingleLine()
				})
				if tabBtn.Clicked() {
					f.activeTab = item.idx
				}
			}
		})

		ui.Scroll(c.Key(fmt.Sprintf("host-form-scroll-%d", f.activeTab))).Shrink(1).Gap(10).Children(func() {
			switch f.activeTab {
			case 0:
				a.renderHostModalConnectionTab(c, f, secretHint)
			case 1:
				a.renderHostModalRouteTab(c, f)
			case 2:
				a.renderHostModalMetaTab(c, f)
			}
		})

		if a.clearsJumpServerBookmarks(f) {
			ui.Checkbox(c.Key("host-clear-bookmarks"), &f.clearBookmarks,
				a.tr("确认清除原堡垒机的本地收藏、别名和手动资产", "Remove the previous server's local favorites, aliases and manual assets"))
		} else {
			f.clearBookmarks = false
		}
		var saved *store.Host
		if f.editingID > 0 {
			for i := range a.hosts {
				if a.hosts[i].ID == f.editingID {
					saved = &a.hosts[i]
					break
				}
			}
		}
		if saved != nil && f.hasMemory {
			port, _ := f.portNumber()
			if strings.TrimSpace(f.address) != saved.Address || port != saved.Port || strings.TrimSpace(f.username) != saved.Username {
				ui.Text(c, a.tr("保存后将清除此主机的记忆和流程。", "Saving will clear this host’s memory and runbooks.")).TextColor(palette.Warn).FontSize(13)
			}
		}
		errorBanner(c, f.errMsg)

		ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
			if saved != nil && (f.hasMemory || a.aiEnabled && saved.KnownHostFP != "") {
				if subtleButton(c, a.tr("主机记忆", "Host memory"), 6, 12).Clicked() {
					a.openHostMemory(*saved, nil, nil)
				}
				ui.Spacer(c)
			}
			if subtleButton(c, a.tr("取消", "Cancel"), 6, 14).Clicked() {
				a.closeHostModal()
			}
			saveLabel := a.tr("保存", "Save")
			if f.isJumpServer && !f.wasJumpServer {
				saveLabel = a.tr("保存并获取资产", "Save & Load Assets")
			}
			if glowPrimaryButton(c, saveLabel, 6, 16).Clicked() {
				a.saveHostForm()
			}
		})
	})

	if m.Dismissed() {
		a.closeHostModal()
	}
}

func (a *App) renderHostModalConnectionTab(c *ui.Context, f *hostFormState, secretHint string) {
	// Connection settings.
	ui.Column(c).Padding(6, 2).Gap(8).Children(func() {
		ui.RadioGroup(c.Key("host-type"), func() {
			ssh := ui.Radio(c, &f.isJumpServer, false, a.tr("SSH 主机", "SSH Host"))
			jumpServer := ui.Radio(c, &f.isJumpServer, true, "JumpServer")
			if ssh.Changed() || jumpServer.Changed() {
				f.applyHostType()
			}
		}).Row().Gap(16).Label(a.tr("主机类型", "Host Type"))
		ui.Field(c, a.tr("主机名称 *", "Name *"), func() {
			if ui.TextInput(c.Key("host-name"), &f.name).Placeholder(a.tr("例如：生产-Web-01", "e.g. prod-web-01")).AutoFocus().Submitted() {
				a.saveHostForm()
			}
		})
		ui.Row(c).Gap(8).Children(func() {
			ui.Column(c).Grow(3).Children(func() {
				ui.Field(c, a.tr("主机地址 *", "Host / IP *"), func() {
					if ui.TextInput(c.Key("host-addr"), &f.address).Placeholder(a.tr("10.0.0.12 或域名", "10.0.0.12 or hostname")).Submitted() {
						a.saveHostForm()
					}
				})
			})
			ui.Column(c).Width(78).Children(func() {
				ui.Field(c, a.tr("端口", "Port"), func() {
					input := ui.TextInput(c.Key("host-port"), &f.port).Placeholder(strconv.Itoa(f.defaultPort()))
					if input.Changed() {
						f.portEdited = true
					}
					if input.Submitted() {
						a.saveHostForm()
					}
				})
			})
			ui.Column(c).Grow(2).Children(func() {
				ui.Field(c, a.tr("用户名 *", "Username *"), func() {
					if ui.TextInput(c.Key("host-user"), &f.username).Placeholder("root").Submitted() {
						a.saveHostForm()
					}
				})
			})
		})
	})

	palette := colors(c)
	ui.Divider(c).Background(palette.Divider)
	ui.Column(c).Padding(6, 2).Gap(9).Children(func() {
		authChoices := []struct {
			kind  store.AuthType
			label string
		}{
			{store.AuthPrivateKey, a.tr("公私钥", "Private Key")},
			{store.AuthPassword, a.tr("密码", "Password")},
			{store.AuthAgent, "Agent"},
			{store.AuthInteractive, a.tr("交互认证", "Interactive")},
		}
		ui.Row(c).Gap(3).Padding(3).Radius(8).Background(palette.InputBg).Border(1, palette.Border).Children(func() {
			for _, opt := range authChoices {
				selected := f.authType == opt.kind
				btn := ui.ButtonBase(c.Key(fmt.Sprintf("auth-opt-%s", opt.kind))).Grow(1).Padding(6, 6).Radius(6).Cursor(ui.CursorPointer)
				if opt.kind == store.AuthInteractive {
					btn.Tooltip(a.tr("连接时按服务端提示输入口令或一次性验证码", "Enter credentials or one-time codes when prompted by the server"))
				}
				fg := palette.TextMuted
				if selected {
					btn.Background(palette.Selection)
					fg = palette.TextPrimary
				} else if btn.Hovered() {
					btn.Background(palette.SurfaceBtnHover)
					fg = palette.TextSecondary
				}
				btn.Center().Children(func() {
					ui.Text(c, opt.label).FontSize(12).FontWeight(500).TextColor(fg).SingleLine()
				})
				if btn.Clicked() {
					f.authType = opt.kind
					f.authEdited = true
				}
			}
		})

		switch f.authType {
		case store.AuthAgent:
			a.renderAgentFields(c, f)
		case store.AuthPassword:
			ui.Field(c, a.tr("SSH 密码", "SSH Password")+secretHint, func() {
				if ui.TextInput(c.Key(fmt.Sprintf("host-pw-%d", f.secretGen)), &f.password).
					Password().Placeholder(a.tr("输入登录密码", "Enter password")).Submitted() {
					a.saveHostForm()
				}
			})
		case store.AuthPrivateKey:
			if len(a.sshKeys) > 0 {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Box(c).Grow(1).Children(func() {
						if labelPicker(c.Key("host-shared-key"), &f.sshKeyID, []store.HostLabel{{Name: a.tr("使用单独私钥", "Use inline key")}}, a.sshKeys) {
							f.clearSecrets()
						}
					})
					if subtleButton(c, a.tr("密钥库", "Keys"), 5, 10).Clicked() {
						a.openSSHKeyEditorOverlay()
					}
				})
			}
			if f.sshKeyID == 0 {
				ui.Column(c).Gap(6).Children(func() {
					ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
						ui.Text(c, a.tr("私钥内容", "Private Key")+secretHint).FontSize(12).TextColor(palette.TextMuted)
						ui.Row(c).Gap(6).Children(func() {
							if applyDisabledButton(subtleButton(c, a.tr("从文件导入", "Import File"), 3, 9), f.pickingKey).Clicked() {
								a.triggerPickPrivateKey()
							}
							if len(a.sshKeys) == 0 {
								if subtleButton(c, a.tr("密钥库", "Keys"), 3, 9).Clicked() {
									a.openSSHKeyEditorOverlay()
								}
							}
						})
					})
					ui.TextArea(c.Key(fmt.Sprintf("host-key-%d", f.secretGen)), &f.privateKey).
						Height(84).Placeholder(a.tr("粘贴 PEM / OpenSSH 私钥，或点击右上角从文件导入", "Paste PEM / OpenSSH private key, or import from file"))
				})
				if ui.TextInput(c.Key(fmt.Sprintf("host-pass-%d", f.secretGen)), &f.passphrase).
					Password().Placeholder(a.tr("私钥口令 Passphrase（未加密可留空）", "Key passphrase (optional)")).Submitted() {
					a.saveHostForm()
				}
			}
		}
	})

	// Compact single-row security, OTP and recording toggles
	ui.Row(c).Padding(10, 2, 4, 2).BorderWidth(1, 0, 0, 0).BorderColor(palette.Divider).
		Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(10).Children(func() {
		ui.Checkbox(c.Key("host-guard"), &f.guardEnabled, a.tr("高危命令守卫", "Command Guard")).
			Tooltip(a.tr("客户端辅助拦截 rm -rf /、mkfs、dd 等高危命令，非服务端安全边界", "Client-side guard against destructive commands like rm -rf /, mkfs, and dd"))
		if f.authType == store.AuthPassword || f.authType == store.AuthPrivateKey || f.authType == store.AuthAgent {
			otp := ui.Checkbox(c.Key("host-auth-interactive"), &f.keyboardInteractive, a.tr("允许 OTP 二次认证", "Allow OTP")).
				Tooltip(a.tr("允许服务端在主认证后追加 Keyboard-Interactive / OTP 挑战", "Allow server Keyboard-Interactive / OTP challenge after primary auth"))
			if otp.Changed() {
				f.otpEdited = true
			}
		}
		ui.Checkbox(c.Key("host-record"), &f.recordSession, a.tr("录制会话", "Record Session")).
			Tooltip(a.tr("在本机加密录制终端输出（不含输入内容）；关闭后该主机的新会话不生成录像，连接仍写入审计日志", "Encrypt terminal output locally (output only). Disabled hosts still log connections."))
	})
}

func (a *App) renderHostModalRouteTab(c *ui.Context, f *hostFormState) {
	palette := colors(c)
	ui.Column(c).Padding(6, 2).Gap(10).Children(func() {
		ui.Field(c, a.tr("路由模式", "Route Mode"), func() {
			modes := []struct {
				mode  store.RouteMode
				label string
			}{
				{store.RouteTCPJump, a.tr("TCP 跳板/直连", "TCP / Direct")},
				{store.RoutePTYJump, a.tr("交互式 PTY 跳板", "Interactive PTY Jump")},
				{store.RouteProxyCommand, a.tr("ProxyCommand 网关", "ProxyCommand")},
			}
			ui.Row(c).Gap(4).Padding(3).Radius(8).Background(palette.InputBg).Border(1, palette.Border).Children(func() {
				for _, item := range modes {
					if f.isJumpServer && item.mode == store.RoutePTYJump {
						continue
					}
					selected := f.routeMode == item.mode || (f.routeMode == "" && item.mode == store.RouteTCPJump)
					btn := ui.ButtonBase(c.Key("route-mode-"+string(item.mode))).Grow(1).Padding(5, 6).Radius(6).Cursor(ui.CursorPointer)
					fg := palette.TextMuted
					if selected {
						btn.Background(palette.Selection)
						fg = palette.TextPrimary
					} else if btn.Hovered() {
						btn.Background(palette.SurfaceBtnHover)
						fg = palette.TextSecondary
					}
					btn.Center().Children(func() {
						ui.Text(c, item.label).FontSize(11).FontWeight(500).TextColor(fg).SingleLine()
					})
					if btn.Clicked() {
						f.routeMode = item.mode
						f.restorePTY = false
					}
				}
			})
		})

		ui.Row(c).Gap(16).AlignItems(ui.Center).Children(func() {
			if !f.isJumpServer {
				ui.Checkbox(c.Key("host-is-bastion"), &f.isBastion, a.tr("标记为跳板机 / 堡垒机角色", "Mark as Bastion / Jump Host"))
			}
			ui.Checkbox(c.Key("host-forward-agent"), &f.forwardAgent, a.tr("允许 SSH Agent Forwarding", "Enable Agent Forwarding"))
		})
		if f.forwardAgent {
			ui.Box(c).Padding(8, 10).Radius(7).Background(palette.WarnBg).Border(1, palette.WarnBorder).Children(func() {
				ui.Text(c, a.tr("安全风险提示：开启 Agent Forwarding 后，远端主机在会话期间可借用本机 SSH Agent 进行签名。仅在目标通过 TOFU/MITM 校验后挂载，并写入安全审计日志。", "Warning: Agent Forwarding lets the remote host sign using your local SSH Agent during the session. Audited after host key verification.")).
					FontSize(11).TextColor(palette.Warn)
			})
		}

		if f.routeMode == store.RouteProxyCommand {
			ui.Field(c, a.tr("ProxyCommand 可执行程序路径 *", "Executable Path *"), func() {
				if ui.TextInput(c.Key("host-proxy-cmd-bin"), &f.proxyCmdBin).Placeholder(a.tr("例如：aws、cloudflared 或 tsh", "e.g. aws, cloudflared, or tsh")).Submitted() {
					a.saveHostForm()
				}
			})
			ui.Field(c, a.tr("参数数组", "Arguments (one per line)"), func() {
				ui.TextArea(c.Key("host-proxy-cmd-args"), &f.proxyCmdArgsText).Height(72).
					Placeholder(a.tr("每行一个参数，仅允许 %h / %p / %r，禁止 sh -c\n例如：\naccess\nssh\n--hostname\n%h", "One arg per line; only %h / %p / %r allowed\ne.g.\naccess\nssh\n--hostname\n%h")).
					Tooltip(a.tr("每行一个参数，仅支持 %h / %p / %r 占位符，禁止 shell 包装", "One argument per line. Placeholders: %h / %p / %r. No shell wrappers."))
			})
		} else {
			a.renderJumpChain(c, f)
		}

		if !f.isJumpServer && f.routeMode == store.RoutePTYJump {
			ui.Field(c, a.tr("交互式堡垒机模板", "Interactive Bastion Template"), func() {
				templates := []struct {
					id    string
					label string
				}{
					{sshproxy.PTYTemplateJumpServerV4TUI, "JumpServer v4 (TUI)"},
					{sshproxy.PTYTemplateJumpServerDirect, "JumpServer (Opt>)"},
					{sshproxy.PTYTemplateMenuSelect, a.tr("菜单选号", "Menu Selection")},
					{sshproxy.PTYTemplateSecondarySSH, a.tr("二级 ssh", "Nested SSH")},
				}
				ui.Row(c).Wrap().Gap(6).Children(func() {
					for _, tmpl := range templates {
						btn := subtleButton(c.Key("pty-tmpl-"+tmpl.id), tmpl.label, 4, 9)
						if f.ptyTemplate == tmpl.id {
							btn.Background(palette.Selection)
						}
						if btn.Clicked() {
							f.applyPTYTemplate(tmpl.id)
						}
					}
				})
			})
			ui.Row(c).Gap(8).Children(func() {
				ui.Column(c).Grow(2).Children(func() {
					ui.Field(c, a.tr("目标 Shell 提示符正则", "Target Shell Prompt Pattern"), func() {
						if ui.TextInput(c.Key("pty-prompt-re"), &f.ptyPromptRegex).Placeholder(`[$#>]\s*$`).Submitted() {
							a.saveHostForm()
						}
					})
				})
				ui.Column(c).Width(100).Children(func() {
					ui.Field(c, a.tr("步骤超时(秒)", "Timeout (s)"), func() {
						if ui.TextInput(c.Key("pty-timeout"), &f.ptyTimeoutSec).Placeholder("15").Submitted() {
							a.saveHostForm()
						}
					})
				})
			})
			ui.Field(c, a.tr("Expect/Send 步骤 (JSON)", "Expect/Send Steps (JSON)"), func() {
				ui.TextArea(c.Key("pty-steps-json"), &f.ptyStepsJSON).Height(78).
					Tooltip(a.tr("自动登录阶段将暂停录像以保护二次凭据", "Recording pauses during automatic login to protect credentials"))
			})
			secHint := a.tr("（可选）", " (optional)")
			if f.hasPTYSecret {
				secHint = a.tr("（已保存，留空保留原值）", " (saved, leave blank to keep)")
			}
			totpHint := a.tr("（可选 Base32）", " (optional Base32)")
			if f.hasPTYTOTP {
				totpHint = a.tr("（已保存，留空保留原值）", " (saved, leave blank to keep)")
			}
			ui.Field(c, a.tr("PTY 二级密码", "PTY Secondary Secret")+secHint, func() {
				if ui.TextInput(c.Key(fmt.Sprintf("pty-sec-%d", f.secretGen)), &f.ptySecret).Password().Placeholder(a.tr("留空不修改", "Leave blank to keep")).Submitted() {
					a.saveHostForm()
				}
			})
			ui.Field(c, a.tr("PTY TOTP 密钥", "PTY TOTP Key")+totpHint, func() {
				if ui.TextInput(c.Key(fmt.Sprintf("pty-totp-%d", f.secretGen)), &f.ptyTOTP).Password().Placeholder(a.tr("Base32 密钥", "Base32 key")).Submitted() {
					a.saveHostForm()
				}
			})
		}

		if f.routeMode != store.RouteProxyCommand {
			ui.Field(c, a.tr("首跳代理", "Upstream Proxy"), func() {
				ui.RadioGroup(c, func() {
					ui.Radio(c, &f.proxyKind, store.ProxyDirect, a.tr("不使用代理", "None"))
					ui.Radio(c, &f.proxyKind, store.ProxyHTTP, "HTTP CONNECT")
					ui.Radio(c, &f.proxyKind, store.ProxySOCKS5, "SOCKS5")
				}).Row().Gap(10)
				if f.proxyKind != store.ProxyDirect {
					if ui.TextInput(c.Key("upstream-proxy"), &f.proxyAddress).Placeholder(a.tr("主机:端口", "host:port")).Submitted() {
						a.saveHostForm()
					}
				}
			})
		}

		ui.Field(c, a.tr("SSH 心跳间隔（秒）", "Keep-Alive Interval (sec)"), func() {
			if ui.TextInput(c.Key("host-ssh-keepalive"), &f.keepAliveSeconds).Placeholder(a.tr("0 表示关闭", "0 to disable")).Submitted() {
				a.saveHostForm()
			}
		})
		if f.routePending && len(f.jumpIDs) == 0 && f.routeMode != store.RouteProxyCommand {
			ui.Checkbox(c.Key("host-confirm-direct"), &f.confirmDirect, a.tr("导入的路由待配置，我已确认改为直连", "Confirm direct connection (skip pending route)"))
		}
	})
}

func (a *App) renderHostModalMetaTab(c *ui.Context, f *hostFormState) {
	ui.Column(c).Padding(6, 2).Gap(10).Children(func() {
		a.renderHostFormLabels(c, f)
		hlOpts := a.highlightOptions(true)
		curHL := a.hostHighlightLabel(f.highlightScheme)
		ui.Field(c, a.tr("语法高亮", "Syntax Highlighting"), func() {
			if ui.Select(c.Key("host-highlight-scheme"), &curHL, hlOpts).Changed() {
				f.highlightScheme = a.hostHighlightIDByLabel(curHL)
			}
		})
		ui.Field(c, a.tr("备注", "Notes"), func() {
			if ui.TextInput(c.Key("host-notes"), &f.notes).Placeholder(a.tr("可选备注信息", "Optional notes")).Submitted() {
				a.saveHostForm()
			}
		})
	})
}

func (a *App) renderAgentFields(c *ui.Context, f *hostFormState) {
	if !strings.HasPrefix(a.platform, "windows/") {
		ui.Text(c, a.tr("使用 SSH_AUTH_SOCK 指向的本机 Agent。", "Use the local agent from SSH_AUTH_SOCK.")).TextColor(colors(c).TextMuted)
		return
	}
	ui.Field(c, "Windows SSH Agent", func() {
		ui.RadioGroup(c, func() {
			ui.Radio(c, &f.agentProvider, store.AgentOpenSSH, a.tr("系统 OpenSSH", "System OpenSSH"))
			ui.Radio(c, &f.agentProvider, store.AgentPageant, "Pageant")
		}).Row().Gap(10)
	})
	if f.agentProvider == store.AgentPageant {
		ui.Field(c, a.tr("Pageant 本机命名管道", "Pageant Local Named Pipe"), func() {
			if ui.TextInput(c.Key("host-pageant-pipe"), &f.agentPipe).Placeholder(a.tr("粘贴 Pageant 导出的 IdentityAgent 路径", "Paste the IdentityAgent path exported by Pageant")).Submitted() {
				a.saveHostForm()
			}
		})
	}
}

func (a *App) renderDeleteHostDialog(c *ui.Context) {
	if !a.deleteAsk || a.deleteTarget == nil {
		return
	}
	target := *a.deleteTarget
	message := a.tr("确认删除该主机及其加密凭据？该主机已打开的终端会话将被同步关闭。", "Delete this host and its encrypted credentials? Active sessions will be closed.")
	if target.IsJumpServer && a.hasJumpServerBookmarks(target.ID) {
		message = a.tr("同时删除加密凭据、本地收藏、别名和手动资产，并关闭关联会话。", "This will remove the credentials, local favorites, aliases and manual assets, and close related sessions.")
	}
	if a.hasStoredHostMemory(target.ID) {
		message += a.tr("同时清除此主机的记忆和流程。", " This also clears the host’s memory and runbooks.")
	}
	res := ui.AlertDialog(c, &a.deleteAsk,
		a.trf("删除主机 %s？", "Delete Host %s?", target.Name),
		message,
		a.tr("取消", "Cancel"), a.tr("确认删除", "Delete"))
	if res == 1 {
		a.deleteHost(target)
		a.deleteTarget = nil
	} else if res == 0 || res == ui.AlertDismissed {
		a.deleteTarget = nil
	}
}

func (a *App) deleteHost(target store.Host) {
	a.touchActivity()
	users, err := a.store.JumpReferences(target.ID)
	if err != nil {
		a.pushToast("删除主机失败", err.Error(), "error")
		return
	}
	if len(users) != 0 {
		a.pushToast("主机仍被用作跳板", strings.Join(users, "、"), "error")
		return
	}
	a.closeTabsForHost(target.ID)
	a.stopHostTunnels(target.ID)
	if a.jumpPool != nil {
		a.jumpPool.EvictHost(target.ID)
	}
	if a.bastionFilter == target.ID {
		a.bastionFilter = 0
	}
	if err := a.store.DeleteHost(target.ID); err != nil {
		a.pushToast("删除主机失败", err.Error(), "error")
		return
	}
	a.invalidateJumpServerAssets(target.ID)
	a.store.AddAuditLog(target.ID, target.Name, "HOST_DELETE", "WARN", "desktop-local", "删除主机及关联加密凭据")
	_ = a.loadHosts()
	a.pushToast("主机已删除", target.Name, "info")
}
