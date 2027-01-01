package sshconfig

import (
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"ssh-guard/internal/store"
)

const MaxIdentityBytes = 64 << 10

type Identity struct {
	Path  string
	Issue string
}

type Jump struct {
	HostID   int64
	Alias    string
	Address  string
	Port     int
	Username string
}

type Profile struct {
	Name         string
	GroupPath    string
	Address      string
	Port         int
	Username     string
	Identities   []Identity
	Jumps        []Jump
	RoutePending bool
	Conflict     string
	Invalid      bool
	Issues       []string
	jumpSpec     string
}

type PreviewOptions struct {
	HomeDir  string
	Username string
	Hosts    []store.Host
}

func Preview(r io.Reader, opts PreviewOptions) ([]Profile, error) {
	cfg, err := parse(r)
	if err != nil {
		return nil, err
	}
	list := make([]Profile, 0, len(cfg.aliases))
	byAlias := make(map[string]int, len(cfg.aliases))
	savedAliases := make(map[string][]store.Host, len(opts.Hosts))
	savedEndpoints := make(map[string][]store.Host, len(opts.Hosts))
	for _, host := range opts.Hosts {
		alias := strings.ToLower(host.Name)
		key := endpointKey(host.Address, host.Port, host.Username)
		savedAliases[alias] = append(savedAliases[alias], host)
		savedEndpoints[key] = append(savedEndpoints[key], host)
	}
	for _, alias := range cfg.aliases {
		p := buildProfile(alias, cfg.options(alias), opts)
		if cfg.hasMatch {
			p.RoutePending = true
			p.Issues = append(p.Issues, "Match 未导入，请核对连接路由")
		}
		if hosts := savedAliases[strings.ToLower(p.Name)]; len(hosts) > 0 {
			p.Conflict = hosts[0].Name
		} else if hosts := savedEndpoints[endpointKey(p.Address, p.Port, p.Username)]; len(hosts) > 0 {
			p.Conflict = hosts[0].Name
		}
		byAlias[strings.ToLower(alias)] = len(list)
		list = append(list, p)
	}
	for i := range list {
		list[i].resolveJumps(list, byAlias, savedAliases, savedEndpoints, opts.Hosts)
	}
	checked := make([]bool, len(list))
	for i := range list {
		checkJumpDependencies(list, byAlias, checked, i)
	}
	return list, nil
}

func buildProfile(alias string, directives []directive, opts PreviewOptions) Profile {
	p := Profile{Name: alias, Address: alias, Username: opts.Username, Port: 22}
	first := make(map[string]bool)
	var files []string
	for _, d := range directives {
		switch d.key {
		case "hostname", "user", "port", "proxyjump":
			if first[d.key] {
				continue
			}
			first[d.key] = true
			if len(d.values) != 1 {
				p.Invalid = true
				p.Issues = append(p.Issues, fmt.Sprintf("第 %d 行 %s 参数无效", d.line, d.key))
				continue
			}
			value := d.values[0]
			switch d.key {
			case "hostname":
				p.Address = strings.ReplaceAll(value, "%h", alias)
			case "user":
				p.Username = value
			case "port":
				p.Port, _ = strconv.Atoi(value)
			case "proxyjump":
				p.jumpSpec = value
			}
		case "identityfile":
			if len(d.values) != 1 {
				p.Issues = append(p.Issues, fmt.Sprintf("第 %d 行 IdentityFile 参数无效", d.line))
				continue
			}
			if !strings.EqualFold(d.values[0], "none") {
				files = append(files, d.values[0])
			}
		case "include", "proxycommand", "canonicalizehostname", "canonicaldomains", "proxyusefdpass":
			p.RoutePending = true
			p.Issues = append(p.Issues, fmt.Sprintf("第 %d 行 %s 未导入，请核对路由", d.line, d.key))
		default:
			if !first[d.key] {
				p.Issues = append(p.Issues, fmt.Sprintf("第 %d 行 %s 未导入", d.line, d.key))
				first[d.key] = true
			}
		}
	}
	if !validAddress(p.Address) || p.Port < 1 || p.Port > 65535 || strings.TrimSpace(p.Username) == "" ||
		strings.ContainsFunc(p.Username, unicode.IsControl) {
		p.Invalid = true
		p.Issues = append(p.Issues, "主机地址、SSH 端口或用户名无效")
	}
	seen := make(map[string]bool)
	for _, file := range files {
		candidate := identity(p, opts.HomeDir, file)
		if !seen[candidate.Path] {
			p.Identities = append(p.Identities, candidate)
			seen[candidate.Path] = true
		}
	}
	return p
}

func validAddress(address string) bool {
	if _, err := netip.ParseAddr(address); err == nil {
		return true
	}
	return address != "" && !strings.HasPrefix(address, "-") && !strings.ContainsAny(address, "/\\[]:@%$*?!") &&
		!strings.ContainsFunc(address, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

func identity(p Profile, home, value string) Identity {
	expanded := strings.NewReplacer(
		"%d", home, "%h", p.Address, "%n", p.Name, "%p", strconv.Itoa(p.Port), "%r", p.Username,
	).Replace(value)
	if strings.HasPrefix(expanded, "~/") && home != "" {
		expanded = filepath.Join(home, expanded[2:])
	}
	if strings.ContainsAny(expanded, "%$") || !filepath.IsAbs(expanded) || strings.HasPrefix(expanded, "\\\\") {
		return Identity{Path: value, Issue: "无法解析路径，请在导入后通过密钥库添加"}
	}
	i := Identity{Path: filepath.Clean(expanded)}
	info, err := os.Stat(i.Path)
	switch {
	case err != nil:
		i.Issue = "身份文件缺失或无法访问"
	case !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > MaxIdentityBytes:
		i.Issue = "身份文件必须是非空的 64 KiB 以内普通文件"
	}
	return i
}

func endpointKey(address string, port int, user string) string {
	if addr, err := netip.ParseAddr(address); err == nil {
		address = addr.Unmap().String()
	}
	return net.JoinHostPort(strings.ToLower(address), strconv.Itoa(port)) + "\x00" + user
}

func (p *Profile) resolveJumps(list []Profile, byAlias map[string]int, savedAliases, savedEndpoints map[string][]store.Host, savedHosts []store.Host) {
	if p.jumpSpec == "" || strings.EqualFold(p.jumpSpec, "none") {
		return
	}
	seen := map[string]bool{endpointKey(p.Address, p.Port, ""): true}
	for _, raw := range strings.Split(p.jumpSpec, ",") {
		host, port, user := splitJump(raw)
		if host == "" {
			p.RoutePending = true
			p.Issues = append(p.Issues, "跳板格式无效")
			continue
		}
		alias := strings.ToLower(host)
		var out Jump
		var address string
		var actualPort int
		if idx, exists := byAlias[alias]; exists {
			target := list[idx]
			address, actualPort = target.Address, target.Port
			if !target.Invalid && (user == "" || user == target.Username) && (port == 0 || port == target.Port) {
				if target.Conflict == "" {
					out.Alias = target.Name
				} else if saved := savedEndpoints[endpointKey(target.Address, target.Port, target.Username)]; len(saved) == 1 {
					out = savedJump(saved[0])
				}
			}
		} else if saved := savedAliases[alias]; len(saved) == 1 &&
			(port == 0 || port == saved[0].Port) && (user == "" || user == saved[0].Username) {
			address, actualPort, out = saved[0].Address, saved[0].Port, savedJump(saved[0])
		} else {
			// An explicit endpoint can resolve to a saved host with a different display name.
			if port == 0 {
				port = 22
			}
			for _, saved := range savedHosts {
				if endpointKey(host, port, "") == endpointKey(saved.Address, saved.Port, "") && (user == "" || user == saved.Username) {
					if out.HostID != 0 {
						out = Jump{}
						break
					}
					address, actualPort, out = saved.Address, saved.Port, savedJump(saved)
				}
			}
		}
		key := endpointKey(address, actualPort, "")
		if (out.HostID == 0 && out.Alias == "") || seen[key] {
			p.RoutePending = true
			p.Issues = append(p.Issues, "跳板无法唯一解析或重复："+host)
			continue
		}
		seen[key] = true
		p.Jumps = append(p.Jumps, out)
	}
}

func savedJump(h store.Host) Jump {
	return Jump{HostID: h.ID, Address: h.Address, Port: h.Port, Username: h.Username}
}

func checkJumpDependencies(list []Profile, byAlias map[string]int, checked []bool, i int) bool {
	p := &list[i]
	if checked[i] {
		return !p.RoutePending
	}
	checked[i] = true
	// Temporarily mark the current node pending so a cycle cannot look resolved.
	pending := p.RoutePending
	p.RoutePending = true
	for _, jump := range p.Jumps {
		if jump.Alias != "" && !checkJumpDependencies(list, byAlias, checked, byAlias[strings.ToLower(jump.Alias)]) {
			pending = true
			p.Issues = append(p.Issues, "跳板路由未确认或存在环："+jump.Alias)
		}
	}
	p.RoutePending = pending
	return !p.RoutePending
}

func splitJump(raw string) (host string, port int, user string) {
	raw = strings.TrimSpace(raw)
	if !strings.Contains(raw, "://") {
		raw = "ssh://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "ssh" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || !validAddress(u.Hostname()) {
		return "", 0, ""
	}
	if _, present := u.User.Password(); present {
		return "", 0, ""
	}
	if s := u.Port(); s != "" {
		port, err = strconv.Atoi(s)
		if err != nil || port < 1 || port > 65535 {
			return "", 0, ""
		}
	}
	return u.Hostname(), port, u.User.Username()
}
