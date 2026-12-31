package sshproxy

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"strings"
	"time"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/store"
)

const (
	PTYTemplateJumpServerDirect = "jumpserver_direct"
	PTYTemplateJumpServerV4TUI  = "jumpserver_v4_tui"
	PTYTemplateJumpServerAsset  = "jumpserver_asset"
	PTYTemplateMenuSelect       = "menu_select"
	PTYTemplateSecondarySSH     = "secondary_ssh"
	PTYTemplateCustom           = "custom"

	PTYSendLiteral        = "literal"
	PTYSendTargetHost     = "target_host"
	PTYSendTargetUserHost = "target_user_host"
	PTYSendSSHCommand     = "ssh_command"
	PTYSendSecret         = "secret"
	PTYSendTOTP           = "totp"

	defaultPTYStepTimeoutSec = 15
	maxPTYStepTimeoutSec     = 120
	ptyRollingWindowBytes    = 16 * 1024
)

// PTYJumpStep defines one declarative Expect/Send interaction step for an
// interactive PTY bastion host (e.g., JumpServer, cloud bastion, menu shell).
type PTYJumpStep struct {
	Expect        string `json:"expect"`
	SendKind      string `json:"send_kind"`
	Value         string `json:"value,omitempty"`
	AppendNewline *bool  `json:"append_newline,omitempty"`
	Optional      bool   `json:"optional,omitempty"`
}

func (s PTYJumpStep) shouldAppendNewline() bool {
	if s.AppendNewline == nil {
		return true
	}
	return *s.AppendNewline
}

// PTYJumpConfig stores declarative auto-login steps for route_mode=pty_jump.
// It never contains plaintext passwords or TOTP secrets.
type PTYJumpConfig struct {
	Template          string            `json:"template,omitempty"`
	TargetPromptRegex string            `json:"target_prompt_regex,omitempty"`
	StepTimeoutSec    int               `json:"step_timeout_sec,omitempty"`
	Steps             []PTYJumpStep     `json:"steps,omitempty"`
	JumpServer        *jumpServerTarget `json:"jumpserver,omitempty"`
}

func boolPtr(v bool) *bool { return &v }

// DefaultPTYJumpConfig returns a built-in template configuration for common
// interactive bastion workflows.
func DefaultPTYJumpConfig(template string) PTYJumpConfig {
	switch template {
	case PTYTemplateJumpServerAsset:
		return PTYJumpConfig{
			Template:          template,
			TargetPromptRegex: `(?m)[$#]\s*$`,
			StepTimeoutSec:    defaultPTYStepTimeoutSec,
		}
	case PTYTemplateMenuSelect:
		return PTYJumpConfig{
			Template:          PTYTemplateMenuSelect,
			TargetPromptRegex: `(?m)[$#]\s*$`,
			StepTimeoutSec:    defaultPTYStepTimeoutSec,
			Steps: []PTYJumpStep{
				{Expect: `(?i)(menu|select|请输入|选择|Opt>)`, SendKind: PTYSendLiteral, Value: "1"},
			},
		}
	case PTYTemplateSecondarySSH:
		return PTYJumpConfig{
			Template:          PTYTemplateSecondarySSH,
			TargetPromptRegex: `(?m)[$#]\s*$`,
			StepTimeoutSec:    defaultPTYStepTimeoutSec,
			Steps: []PTYJumpStep{
				{Expect: `(?m)[$#]\s*$`, SendKind: PTYSendSSHCommand},
			},
		}
	default:
		if template != PTYTemplateJumpServerV4TUI {
			template = PTYTemplateJumpServerDirect
		}
		return PTYJumpConfig{
			Template:          template,
			TargetPromptRegex: `(?m)[$#]\s*$`,
			StepTimeoutSec:    defaultPTYStepTimeoutSec,
			Steps: []PTYJumpStep{
				{Expect: `t:纯文本模式`, SendKind: PTYSendLiteral, Value: "t", AppendNewline: boolPtr(false), Optional: true},
				{Expect: `(?m)Opt>\s*$`, SendKind: PTYSendLiteral, Value: "/{host}"},
			},
		}
	}
}

// Recognize the exact presets saved by previous releases, including their
// optional first-account step. User-authored expect/send scripts stay literal.
func (cfg PTYJumpConfig) usesJumpServerMenu() bool {
	switch cfg.Template {
	case PTYTemplateJumpServerAsset:
		return true
	case PTYTemplateJumpServerDirect, PTYTemplateJumpServerV4TUI:
		defaults := DefaultPTYJumpConfig(cfg.Template).Steps
		legacy := PTYJumpStep{Expect: `(?m)Account>\s*$`, SendKind: PTYSendLiteral, Value: "1", Optional: true}
		return reflect.DeepEqual(cfg.Steps, defaults) || reflect.DeepEqual(cfg.Steps, append(defaults, legacy))
	default:
		return false
	}
}

// ParsePTYJumpConfig decodes and validates a host's declarative PTY jump config.
func ParsePTYJumpConfig(raw string) (PTYJumpConfig, error) {
	trimmed := strings.TrimSpace(raw)
	var cfg PTYJumpConfig
	if trimmed == "" {
		cfg = DefaultPTYJumpConfig(PTYTemplateJumpServerDirect)
	} else {
		if err := json.Unmarshal([]byte(trimmed), &cfg); err != nil {
			return PTYJumpConfig{}, fmt.Errorf("解析 PTY 跳板配置失败：%w", err)
		}
		if len(cfg.Steps) == 0 && cfg.Template != "" && cfg.Template != PTYTemplateCustom {
			def := DefaultPTYJumpConfig(cfg.Template)
			cfg.Steps = def.Steps
			if cfg.TargetPromptRegex == "" {
				cfg.TargetPromptRegex = def.TargetPromptRegex
			}
		}
	}
	if cfg.Template == PTYTemplateJumpServerAsset && (cfg.JumpServer == nil || !cfg.JumpServer.Asset.valid()) {
		return PTYJumpConfig{}, errors.New("JumpServer 资产配置无效")
	}
	if cfg.StepTimeoutSec <= 0 {
		cfg.StepTimeoutSec = defaultPTYStepTimeoutSec
	}
	if cfg.StepTimeoutSec > maxPTYStepTimeoutSec {
		return PTYJumpConfig{}, fmt.Errorf("PTY 步骤超时不能超过 %d 秒", maxPTYStepTimeoutSec)
	}
	if cfg.TargetPromptRegex != "" {
		if _, err := regexp.Compile(cfg.TargetPromptRegex); err != nil {
			return PTYJumpConfig{}, fmt.Errorf("目标提示符正则无效：%w", err)
		}
	}
	for i, step := range cfg.Steps {
		if strings.TrimSpace(step.Expect) == "" {
			return PTYJumpConfig{}, fmt.Errorf("第 %d 步缺少匹配提示符（expect）", i+1)
		}
		if _, err := regexp.Compile(step.Expect); err != nil {
			return PTYJumpConfig{}, fmt.Errorf("第 %d 步 expect 正则无效：%w", i+1, err)
		}
		switch step.SendKind {
		case PTYSendLiteral, PTYSendTargetHost, PTYSendTargetUserHost, PTYSendSSHCommand, PTYSendSecret, PTYSendTOTP:
		default:
			return PTYJumpConfig{}, fmt.Errorf("第 %d 步包含不支持的发送类型：%s", i+1, step.SendKind)
		}
	}
	return cfg, nil
}

// GenerateTOTP computes a standard 6-digit RFC 6238 HMAC-SHA1 TOTP code from a
// Base32-encoded secret and zeroizes temporary key bytes before returning.
func GenerateTOTP(secretBase32 []byte, now time.Time) ([]byte, error) {
	cleaned := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(string(secretBase32)), " ", ""))
	if cleaned == "" {
		return nil, errors.New("TOTP 密钥为空")
	}
	if rem := len(cleaned) % 8; rem != 0 {
		cleaned += strings.Repeat("=", 8-rem)
	}
	key, err := base32.StdEncoding.DecodeString(cleaned)
	if err != nil {
		return nil, fmt.Errorf("TOTP Base32 密钥无效：%w", err)
	}
	defer crypto.Zeroize(key)

	counter := uint64(now.Unix() / 30)
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)
	mac := hmac.New(sha1.New, key)
	_, _ = mac.Write(msg[:])
	sum := mac.Sum(nil)
	defer crypto.Zeroize(sum)

	offset := sum[len(sum)-1] & 0x0f
	binCode := (uint32(sum[offset]&0x7f) << 24) |
		(uint32(sum[offset+1]) << 16) |
		(uint32(sum[offset+2]) << 8) |
		uint32(sum[offset+3])
	code := fmt.Sprintf("%06d", binCode%1_000_000)
	return []byte(code), nil
}

func formatSecondarySSHCommand(host *store.Host) string {
	port := host.Port
	if port <= 0 {
		port = 22
	}
	if port == 22 {
		return fmt.Sprintf("ssh %s@%s", host.Username, host.Address)
	}
	return fmt.Sprintf("ssh -p %d %s@%s", port, host.Username, host.Address)
}

func expandPTYLiteral(val string, host *store.Host) string {
	if host == nil || !strings.Contains(val, "{") {
		return val
	}
	port := host.Port
	if port <= 0 {
		port = 22
	}
	r := strings.NewReplacer(
		"{host}", host.Address,
		"{user}", host.Username,
		"{port}", fmt.Sprintf("%d", port),
	)
	return r.Replace(val)
}

func resolvePTYStepPayload(step PTYJumpStep, host *store.Host, vault *crypto.Vault, now time.Time) ([]byte, bool, error) {
	switch step.SendKind {
	case PTYSendLiteral:
		return []byte(expandPTYLiteral(step.Value, host)), false, nil
	case PTYSendTargetHost:
		return []byte(host.Address), false, nil
	case PTYSendTargetUserHost:
		return []byte(fmt.Sprintf("%s@%s", host.Username, host.Address)), false, nil
	case PTYSendSSHCommand:
		return []byte(formatSecondarySSHCommand(host)), false, nil
	case PTYSendSecret:
		if vault == nil || !vault.IsUnlocked() {
			return nil, true, crypto.ErrVaultLocked
		}
		env := crypto.Envelope{EncDEK: host.EncPTYSecretDEK, EncSecret: host.EncPTYSecretData}
		if env.EncSecret == "" {
			return nil, true, errors.New("未配置 PTY 二级密码")
		}
		plain, err := vault.DecryptSecret(&env)
		if err != nil {
			return nil, true, fmt.Errorf("解密 PTY 二级密码失败：%w", err)
		}
		return plain, true, nil
	case PTYSendTOTP:
		if vault == nil || !vault.IsUnlocked() {
			return nil, true, crypto.ErrVaultLocked
		}
		env := crypto.Envelope{EncDEK: host.EncPTYTOTPDEK, EncSecret: host.EncPTYTOTPData}
		if env.EncSecret == "" {
			return nil, true, errors.New("未配置 PTY TOTP 密钥")
		}
		secret, err := vault.DecryptSecret(&env)
		if err != nil {
			return nil, true, fmt.Errorf("解密 PTY TOTP 密钥失败：%w", err)
		}
		defer crypto.Zeroize(secret)
		code, err := GenerateTOTP(secret, now)
		if err != nil {
			return nil, true, err
		}
		return code, true, nil
	default:
		return nil, false, fmt.Errorf("不支持的发送类型：%s", step.SendKind)
	}
}

var (
	ansiOSCRe         = regexp.MustCompile(`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)
	ansiCursorMoveRe  = regexp.MustCompile(`\x1b\[[0-9;]*[Hf]`)
	ansiCSIRe         = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
	ansiSingleEscRe   = regexp.MustCompile(`\x1b[@-Z\\-_]`)
)

// stripANSIForMatch strips ANSI/OSC escape sequences before Expect regex matching.
// Cursor positioning sequences (e.g. JumpServer v4 bottom status bar) are turned
// into newlines so multi-line prompt regexes like (?m)[$#>]\s*$ still match cleanly.
func stripANSIForMatch(raw []byte) []byte {
	cleaned := ansiOSCRe.ReplaceAll(raw, nil)
	cleaned = ansiCursorMoveRe.ReplaceAll(cleaned, []byte("\n"))
	cleaned = ansiCSIRe.ReplaceAll(cleaned, nil)
	cleaned = ansiSingleEscRe.ReplaceAll(cleaned, nil)
	return cleaned
}

func waitForRegexMatchOrSkip(ctx context.Context, chunks <-chan []byte, window *bytes.Buffer, re, skipRe *regexp.Regexp, timeout time.Duration) (skipped bool, err error) {
	check := func() (matched, skip bool) {
		cleaned := stripANSIForMatch(window.Bytes())
		if re.Match(cleaned) {
			window.Reset()
			return true, false
		}
		if skipRe != nil && skipRe.Match(cleaned) {
			// Keep window intact so the next step or target prompt check can consume it.
			return false, true
		}
		return false, false
	}
	if m, s := check(); m || s {
		return s, nil
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-timer.C:
			return false, fmt.Errorf("等待提示符 %q 超时（%s）", re.String(), timeout)
		case chunk, ok := <-chunks:
			if !ok {
				return false, io.EOF
			}
			_, _ = window.Write(chunk)
			if window.Len() > ptyRollingWindowBytes {
				excess := window.Len() - ptyRollingWindowBytes
				window.Next(excess)
			}
			if m, s := check(); m || s {
				return s, nil
			}
		}
	}
}

func waitForRegexMatch(ctx context.Context, chunks <-chan []byte, window *bytes.Buffer, re *regexp.Regexp, timeout time.Duration) error {
	_, err := waitForRegexMatchOrSkip(ctx, chunks, window, re, nil, timeout)
	return err
}

// runPTYJumpAutoLogin executes declarative Expect/Send steps on an already
// authenticated bastion PTY while .cast recording and CommandGuard are paused.
// It always returns cleanly so the caller can resume recording/guard or hand
// control over to the user on fallback.
func runPTYJumpAutoLogin(
	ctx context.Context,
	cfg PTYJumpConfig,
	host *store.Host,
	vault *crypto.Vault,
	write func([]byte) (int, error),
	chunks <-chan []byte,
	nowFn func() time.Time,
	chooseAccount func(context.Context, []string) (int, error),
) error {
	if nowFn == nil {
		nowFn = time.Now
	}
	stepTimeout := time.Duration(cfg.StepTimeoutSec) * time.Second
	if stepTimeout <= 0 {
		stepTimeout = defaultPTYStepTimeoutSec * time.Second
	}
	var window bytes.Buffer

	var targetRe *regexp.Regexp
	if cfg.TargetPromptRegex != "" {
		var err error
		targetRe, err = regexp.Compile(cfg.TargetPromptRegex)
		if err != nil {
			return fmt.Errorf("目标提示符正则无效：%w", err)
		}
	}

	if cfg.usesJumpServerMenu() {
		asset := JumpServerAsset{Address: host.Address}
		if cfg.Template == PTYTemplateJumpServerAsset {
			asset = cfg.JumpServer.Asset
		}
		menu := jumpServerMenu{ctx: ctx, chunks: chunks, write: write, timeout: stepTimeout}
		return menu.login(asset, cfg.Template == PTYTemplateJumpServerAsset, targetRe, chooseAccount)
	}

	compiledSteps := make([]*regexp.Regexp, len(cfg.Steps))
	for i, step := range cfg.Steps {
		re, err := regexp.Compile(step.Expect)
		if err != nil {
			return fmt.Errorf("步骤 %d 正则错误：%w", i+1, err)
		}
		compiledSteps[i] = re
	}

	for i, step := range cfg.Steps {
		var skipRe *regexp.Regexp
		if step.Optional {
			if i+1 < len(compiledSteps) {
				skipRe = compiledSteps[i+1]
			} else {
				skipRe = targetRe
			}
		}
		skipped, err := waitForRegexMatchOrSkip(ctx, chunks, &window, compiledSteps[i], skipRe, stepTimeout)
		if err != nil {
			return fmt.Errorf("步骤 %d 匹配失败：%w", i+1, err)
		}
		if skipped {
			continue
		}
		payload, sensitive, err := resolvePTYStepPayload(step, host, vault, nowFn())
		if err != nil {
			if sensitive {
				crypto.Zeroize(payload)
			}
			return fmt.Errorf("步骤 %d 准备发送内容失败：%w", i+1, err)
		}
		var writeErr error
		if step.shouldAppendNewline() {
			out := make([]byte, len(payload)+1)
			copy(out, payload)
			out[len(payload)] = '\r'
			_, writeErr = write(out)
			if sensitive {
				crypto.Zeroize(out)
			}
		} else {
			_, writeErr = write(payload)
		}
		if sensitive {
			crypto.Zeroize(payload)
		}
		if writeErr != nil {
			return fmt.Errorf("步骤 %d 发送失败：%w", i+1, writeErr)
		}
	}

	if targetRe != nil {
		if err := waitForRegexMatch(ctx, chunks, &window, targetRe, stepTimeout); err != nil {
			return fmt.Errorf("未检测到目标 Shell 提示符：%w", err)
		}
	}
	return nil
}
