package sshproxy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type jumpServerMenu struct {
	ctx     context.Context
	chunks  <-chan []byte
	write   func([]byte) (int, error)
	timeout time.Duration
}

const (
	maxMenuBytes  = 512 << 10
	maxAssetPages = 256
	maxAssets     = 10000
)

var (
	textModeHint = regexp.MustCompile(`(?i)\bt\s*[:：]\s*(?:纯文本模式|文本模式|(?:plain\s*)?text\s*mode)`)
	menuPrompt   = regexp.MustCompile(`(?i)(?:^|[\r\n])\s*(Opt|Asset|Host|\[Host\]|ID|Account|Protocol)>\s*$`)
	pageCaption  = regexp.MustCompile(`(?i)(?:page|页码)\s*[:：]\s*([0-9]+)[,，\s]+(?:[^\r\n]*?[,，\s]+)?(?:total pages?|总页数)\s*[:：]\s*([0-9]+)`)
	pageFraction = regexp.MustCompile(`(?i)(?:page|页码|第)\s*[:：]?\s*([0-9]+)\s*(?:/|页[,，\s]*共)\s*([0-9]+)`)
	assetRange   = regexp.MustCompile(`(?m)(?:^|[ \t])([0-9]+)-([0-9]+)\s*/\s*([0-9]+)[ \t\r]*$`)
	noAssets     = regexp.MustCompile(`(?im)^\s*(?:no (?:matching )?assets(?: found)?|没有(?:匹配)?资产|暂无资产|无资产|没有可用资产)[.!。！]?\s*$`)
	columnSpace  = regexp.MustCompile(`\s{2,}|\t`)
)

func (m jumpServerMenu) send(input string) error {
	if err := m.ctx.Err(); err != nil {
		return err
	}
	n, err := m.write([]byte(input))
	if err == nil && n != len(input) {
		return io.ErrShortWrite
	}
	return err
}

// read waits for a complete prompt, keeping split escape sequences and UTF-8
// intact. Only the initial banner can trigger a switch out of full-screen mode.
func (m jumpServerMenu) read(allowSwitch bool, shell *regexp.Regexp) (text, prompt string, err error) {
	timer := time.NewTimer(m.timeout)
	defer timer.Stop()
	var buf bytes.Buffer
	for {
		select {
		case <-m.ctx.Done():
			return "", "", m.ctx.Err()
		case <-timer.C:
			return "", "", errors.New("等待 JumpServer 菜单超时")
		case chunk, ok := <-m.chunks:
			if !ok {
				return "", "", io.EOF
			}
			if buf.Len()+len(chunk) > maxMenuBytes {
				return "", "", errors.New("JumpServer 菜单超出大小限制")
			}
			buf.Write(chunk)
			// Recheck only the tail, not every row on every SSH packet.
			raw := buf.Bytes()
			tail := stripANSIForMatch(raw[max(0, len(raw)-ptyRollingWindowBytes):])
			if hit := menuPrompt.FindSubmatch(tail); hit != nil {
				return string(stripANSIForMatch(raw)), strings.ToLower(string(hit[1])), nil
			}
			if allowSwitch && textModeHint.Match(tail) {
				if err := m.send("t"); err != nil {
					return "", "", err
				}
				allowSwitch = false
				buf.Reset()
				continue
			}
			if shell != nil && shell.Match(tail) {
				return "", "shell", nil
			}
		}
	}
}

func isAssetPrompt(prompt string) bool {
	return prompt == "opt" || prompt == "[host]" || prompt == "asset" || prompt == "host"
}

func (m jumpServerMenu) enter() error {
	_, prompt, err := m.read(true, nil)
	if err != nil {
		return err
	}
	if !isAssetPrompt(prompt) {
		return errors.New("未识别 JumpServer 主菜单")
	}
	return nil
}

type assetRow struct {
	id    string
	asset JumpServerAsset
}

// KoKo uses tablewriter's pipe-separated tables. Also accept plain text
// columns when a server omits the vertical separators.
func menuCells(line string) []string {
	line = strings.TrimSpace(line)
	line = strings.ReplaceAll(line, "│", "|")
	if !strings.Contains(line, "|") {
		cells := columnSpace.Split(line, -1)
		if len(cells) < 2 {
			return strings.Fields(line)
		}
		return cells
	}
	line = strings.TrimSuffix(strings.TrimPrefix(line, "|"), "|")
	cells := strings.Split(line, "|")
	for i := range cells {
		cells[i] = strings.TrimSpace(cells[i])
	}
	return cells
}

func columnIndex(header []string, names ...string) int {
	for i, label := range header {
		for _, name := range names {
			if strings.EqualFold(name, label) {
				return i
			}
		}
	}
	return -1
}

func menuID(word string) bool {
	n, err := strconv.Atoi(word)
	return err == nil && n > 0 && n <= maxAssets && word == strconv.Itoa(n)
}

func parseAssetPage(text string, page, offset int) (rows []assetRow, more bool, err error) {
	caption := pageCaption.FindStringSubmatch(text)
	if caption == nil {
		caption = pageFraction.FindStringSubmatch(text)
	}
	expected := 0
	if caption != nil {
		current, _ := strconv.Atoi(caption[1])
		total, _ := strconv.Atoi(caption[2])
		if current != page || total < page || total > maxAssetPages {
			return nil, false, errors.New("JumpServer 资产页码异常")
		}
		more = current < total
	} else if span := assetRange.FindStringSubmatch(text); span != nil {
		// KoKo 5 prints a range of absolute row numbers instead of page numbers.
		start, _ := strconv.Atoi(span[1])
		end, _ := strconv.Atoi(span[2])
		total, _ := strconv.Atoi(span[3])
		if start != offset+1 || end < start || total < end || total > maxAssets {
			return nil, false, errors.New("JumpServer 资产范围异常")
		}
		expected = end - start + 1
		more = end < total
	} else if page > 1 {
		return nil, false, errors.New("无法确认 JumpServer 资产页码")
	}

	name, address, group := -1, -1, -1
	ids := make(map[string]bool)
	for _, line := range strings.Split(text, "\n") {
		cells := menuCells(line)
		if len(cells) < 2 {
			continue
		}
		if columnIndex(cells[:1], "ID", "Number", "No.", "编号", "序号") == 0 {
			name = columnIndex(cells, "Name", "Hostname", "名称", "主机名", "资产名", "资产名称")
			address = columnIndex(cells, "Address", "IP", "地址", "IP地址", "资产地址")
			group = columnIndex(cells, "Organization", "Group", "Node", "组织", "分组", "节点")
			continue
		}
		if !menuID(cells[0]) {
			continue
		}
		if name < 0 || address < 0 || max(name, address) >= len(cells) || ids[cells[0]] {
			return nil, false, errors.New("无法确认 JumpServer 资产列或编号")
		}
		asset := JumpServerAsset{Name: cells[name], Address: cells[address]}
		if group >= 0 && group < len(cells) {
			asset.Group = cells[group]
		}
		if asset.Name == "" || !asset.valid() {
			return nil, false, errors.New("JumpServer 资产信息不完整")
		}
		ids[cells[0]] = true
		rows = append(rows, assetRow{cells[0], asset})
	}
	if expected != 0 && len(rows) != expected {
		return nil, false, errors.New("JumpServer 资产列表不完整")
	}
	if len(rows) == 0 && (more || page != 1 || !noAssets.MatchString(text)) {
		return nil, false, errors.New("无法识别 JumpServer 资产列表")
	}
	return rows, more, nil
}

func (m jumpServerMenu) assetPage(action string, page, offset int) ([]assetRow, bool, error) {
	if err := m.send(action + "\r"); err != nil {
		return nil, false, err
	}
	text, prompt, err := m.read(false, nil)
	if err != nil {
		return nil, false, err
	}
	if !isAssetPrompt(prompt) {
		return nil, false, errors.New("意外的 JumpServer 资产提示符")
	}
	return parseAssetPage(text, page, offset)
}

func (m jumpServerMenu) listAssets() ([]JumpServerAsset, error) {
	if err := m.enter(); err != nil {
		return nil, err
	}
	seen := make(map[JumpServerAsset]bool)
	var assets []JumpServerAsset
	action := "p"
	offset := 0
	for page := 1; page <= maxAssetPages; page++ {
		rows, more, err := m.assetPage(action, page, offset)
		if err != nil {
			return nil, fmt.Errorf("第 %d 页：%w", page, err)
		}
		for _, row := range rows {
			if !seen[row.asset] {
				if len(assets) >= maxAssets {
					return nil, errors.New("JumpServer 资产数量超出限制")
				}
				seen[row.asset] = true
				assets = append(assets, row.asset)
			}
		}
		if !more {
			return assets, nil
		}
		offset += len(rows)
		action = "n"
	}
	return nil, errors.New("JumpServer 资产页数超出限制")
}

func assetMenuID(rows []assetRow, more bool, wanted JumpServerAsset) (string, error) {
	if more {
		return "", errors.New("资产搜索结果有多页，请手动选择")
	}
	var id string
	for _, row := range rows {
		item := row.asset
		// A manual entry can be either a name or an address. If discovery
		// supplied both, require both to match, even when only one row is shown.
		match := item.Address == wanted.Address || item.Name == wanted.Address
		if wanted.Name != "" {
			match = item.Address == wanted.Address && item.Name == wanted.Name
		}
		if wanted.Group != "" && item.Group != "" && wanted.Group != item.Group {
			continue
		}
		if !match {
			continue
		}
		if id != "" {
			return "", errors.New("匹配到多个同名或同地址资产，请手动选择")
		}
		id = row.id
	}
	if id == "" {
		return "", errors.New("没有完全匹配的授权资产")
	}
	return id, nil
}

// KoKo uses ID> for both protocol and account tables. Match the header
// first, so a protocol number can never double as an account choice.
func loginOptions(text, prompt string) (protocol bool, ids, labels []string, err error) {
	account := prompt == "account"
	protocol = prompt == "protocol"
	seen := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		cells := menuCells(line)
		if len(cells) < 2 {
			continue
		}
		if columnIndex(cells[:1], "ID", "Number", "No.", "编号", "序号") == 0 {
			if len(ids) > 0 {
				return false, nil, nil, errors.New("JumpServer 选项已变化")
			}
			protocol = columnIndex(cells, "Protocol", "协议") == 1
			account = columnIndex(cells, "Username", "User", "用户名", "账号", "账户") >= 1
			continue
		}
		if !menuID(cells[0]) {
			continue
		}
		if seen[cells[0]] || protocol == account || len(ids) >= 256 {
			return false, nil, nil, errors.New("无法确认 JumpServer 登录选项")
		}
		seen[cells[0]] = true
		if protocol && !strings.EqualFold(cells[1], "ssh") {
			continue
		}
		label := cells[1]
		if len(cells) > 2 && cells[2] != "" && cells[2] != label {
			label += " · " + cells[2]
		}
		if label == "" || len(label) > 512 || strings.Contains(label, "...") || strings.Contains(label, "…") {
			return false, nil, nil, errors.New("JumpServer 登录选项不完整")
		}
		ids = append(ids, cells[0])
		labels = append(labels, label)
	}
	if len(ids) == 0 || protocol && len(ids) != 1 {
		return false, nil, nil, errors.New("请手动选择 JumpServer 协议或账号")
	}
	return protocol, ids, labels, nil
}

// KoKo 5 can immediately connect a single partial match for /keyword. Start
// from the list and refine it with // only when it spans multiple pages.
func (m jumpServerMenu) selectAsset(asset JumpServerAsset) error {
	rows, more, err := m.assetPage("p", 1, 0)
	if err != nil {
		return err
	}
	if more {
		rows, more, err = m.assetPage("//"+asset.Address, 1, 0)
		if err != nil {
			return err
		}
	}
	id, err := assetMenuID(rows, more, asset)
	if err != nil {
		return err
	}
	return m.send(id + "\r")
}

func (m jumpServerMenu) login(asset JumpServerAsset, fromList bool, shell *regexp.Regexp, chooseAccount func(context.Context, []string) (int, error)) error {
	if !asset.valid() {
		return errors.New("JumpServer 资产信息无效")
	}
	if err := m.enter(); err != nil {
		return err
	}
	if fromList {
		if err := m.selectAsset(asset); err != nil {
			return err
		}
	} else if err := m.send("/" + asset.Address + "\r"); err != nil {
		return err
	}
	selectedAsset := fromList
	var selectedProtocol, selectedAccount bool
	for {
		text, prompt, err := m.read(false, shell)
		if err != nil {
			return err
		}
		if prompt == "shell" {
			return nil
		}
		if selectedAccount {
			return errors.New("JumpServer 未进入目标终端")
		}

		if isAssetPrompt(prompt) {
			if selectedAsset || selectedProtocol {
				return errors.New("JumpServer 已返回主菜单")
			}
			rows, more, err := parseAssetPage(text, 1, 0)
			if err != nil {
				return err
			}
			id, err := assetMenuID(rows, more, asset)
			if err != nil {
				return err
			}
			if err := m.send(id + "\r"); err != nil {
				return err
			}
			selectedAsset = true
			continue
		}

		protocol, ids, labels, err := loginOptions(text, prompt)
		if err != nil {
			return err
		}
		if protocol && selectedProtocol {
			return errors.New("JumpServer 未接受所选协议")
		}
		index := 0
		if len(ids) > 1 {
			if chooseAccount == nil {
				return errors.New("请选择资产账号")
			}
			ctx, cancel := context.WithTimeout(m.ctx, 2*time.Minute)
			index, err = chooseAccount(ctx, labels)
			expired := ctx.Err() != nil
			cancel()
			if expired || err != nil || index < 0 || index >= len(ids) {
				return errors.New("已取消资产账号选择")
			}
		}
		if err := m.send(ids[index] + "\r"); err != nil {
			return err
		}
		if protocol {
			selectedProtocol = true
		} else {
			selectedAccount = true
		}
	}
}
