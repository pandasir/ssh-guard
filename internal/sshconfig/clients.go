package sshconfig

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/url"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"ssh-guard/internal/store"

	"go.yaml.in/yaml/v4"
	"golang.org/x/text/encoding/simplifiedchinese"
	textunicode "golang.org/x/text/encoding/unicode"
)

// ClientFileMatches limits folder imports to session files. A manually
// selected file may have an arbitrary name (e.g. a PuTTY Unix session).
func ClientFileMatches(client, filename string) bool {
	name := strings.ToLower(filename)
	ext := filepath.Ext(name)
	switch client {
	case "Xshell":
		return ext == ".xsh" || ext == ".xts"
	case "FinalShell":
		return ext == ".json"
	case "SecureCRT":
		return ext == ".ini" && name != "default.ini" && name != "__folderdata__.ini"
	case "PuTTY":
		// Unix PuTTY uses the session name as the filename, including dots
		// in hostnames and IP addresses. Check the header during folder scans.
		return ext == ".reg" || ext == ".putty" || !strings.HasPrefix(name, ".") && !strings.HasSuffix(name, "~")
	case "MobaXterm":
		return ext == ".mxtsessions" || ext == ".ini"
	case "Tabby":
		return ext == ".yaml" || ext == ".yml"
	case "WindTerm":
		return ext == ".wts" || filepath.Base(name) == "user.sessions"
	}
	return false
}

// PuTTYSessionFile distinguishes Unix session files from other files in
// the selected directory without loading arbitrary files into the preview.
func PuTTYSessionFile(name string, file io.ReaderAt) (bool, error) {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".reg", ".putty", "":
		return true, nil
	}
	var header [4096]byte
	n, err := file.ReadAt(header[:], 0)
	defer clear(header[:n])
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	data := bytes.TrimPrefix(header[:n], []byte{0xef, 0xbb, 0xbf})
	var host, session bool
	for line := range bytes.SplitSeq(data, []byte{'\n'}) {
		key, _, ok := bytes.Cut(line, []byte{'='})
		if !ok {
			continue
		}
		switch string(bytes.TrimSpace(key)) {
		case "HostName":
			host = true
		case "Protocol", "PortNumber", "Present":
			session = true
		}
	}
	return host && session, nil
}

var errClientFormat = errors.New("unrecognized client session file")
var ErrClientImportLimit = errors.New("client import too large")

const MaxClientImportBytes = 32 << 20
const maxXshellEntries = 2000

// ClientBatch shares the expanded byte and ZIP entry limits across all files
// selected for one import, including multiple archives in a folder.
type ClientBatch struct {
	expanded int64
	entries  int
}

// ParseClientFile extracts connection metadata only. In particular, never
// read any referenced files, evaluate commands, or copy authentication data.
func ParseClientFile(client, filename string, data []byte) ([]Profile, error) {
	var batch ClientBatch
	profiles, _, err := batch.Parse(context.Background(), client, filename, data)
	return profiles, err
}

func (b *ClientBatch) Parse(ctx context.Context, client, filename string, data []byte) ([]Profile, int, error) {
	if len(data) > MaxClientImportBytes {
		return nil, 0, ErrClientImportLimit
	}
	if client == "Xshell" && strings.EqualFold(filepath.Ext(filename), ".xts") {
		return b.xshellArchive(ctx, data)
	}
	b.expanded += int64(len(data))
	if b.expanded > MaxClientImportBytes {
		return nil, 0, ErrClientImportLimit
	}
	profiles, err := parseClientText(client, filename, data)
	return profiles, 0, err
}

func (b *ClientBatch) xshellArchive(ctx context.Context, data []byte) ([]Profile, int, error) {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	// With zipinsecurepath=0, NewReader also returns a usable reader. Check
	// every member below so one invalid path cannot hide valid siblings.
	if archive == nil || err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return nil, 0, errClientFormat
	}
	b.entries += len(archive.File)
	if b.entries > maxXshellEntries {
		return nil, 0, ErrClientImportLimit
	}
	var profiles []Profile
	skipped := 0
	for _, member := range archive.File {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		name := member.Name
		if !strings.EqualFold(path.Ext(name), ".xsh") {
			continue
		}
		if !utf8.ValidString(name) {
			name, err = simplifiedchinese.GB18030.NewDecoder().String(name)
			if err != nil {
				skipped++
				continue
			}
		}
		if member.Flags&1 != 0 || !member.Mode().IsRegular() || !fs.ValidPath(name) ||
			strings.ContainsAny(name, "\\:") || strings.ContainsFunc(name, unicode.IsControl) || len(name) > 4096 || strings.Count(name, "/") > 32 {
			skipped++
			continue
		}
		remaining := MaxClientImportBytes - b.expanded
		if member.UncompressedSize64 > uint64(remaining) {
			return nil, 0, ErrClientImportLimit
		}
		reader, err := member.Open()
		if err != nil {
			skipped++
			continue
		}
		contents, readErr := io.ReadAll(io.LimitReader(reader, remaining+1))
		closeErr := reader.Close()
		b.expanded += int64(len(contents))
		if b.expanded > MaxClientImportBytes {
			clear(contents)
			return nil, 0, ErrClientImportLimit
		}
		if readErr != nil || closeErr != nil {
			clear(contents)
			skipped++
			continue
		}
		items, err := parseClientText("Xshell", path.Base(name), contents)
		clear(contents)
		if err != nil {
			skipped++
			continue
		}
		if dir := path.Dir(name); dir != "." {
			for i := range items {
				items[i].GroupPath = dir
			}
		}
		profiles = append(profiles, items...)
	}
	return profiles, skipped, nil
}

func parseClientText(client, filename string, data []byte) ([]Profile, error) {
	var err error
	switch {
	case bytes.HasPrefix(data, []byte{0xff, 0xfe}), bytes.HasPrefix(data, []byte{0xfe, 0xff}):
		data, err = textunicode.UTF16(textunicode.LittleEndian, textunicode.ExpectBOM).NewDecoder().Bytes(data)
	case !utf8.Valid(data):
		data, err = simplifiedchinese.GB18030.NewDecoder().Bytes(data)
	}
	if err != nil || bytes.IndexByte(data, 0) >= 0 {
		return nil, errClientFormat
	}
	data = bytes.TrimSpace(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}))
	base := filepath.Base(filename)
	name := strings.TrimSuffix(base, filepath.Ext(base))
	switch client {
	case "Tabby":
		return tabbyProfiles(data)
	case "WindTerm", "FinalShell":
		return jsonProfiles(client, name, data)
	case "Xshell", "SecureCRT", "PuTTY", "MobaXterm":
		if client == "PuTTY" && !strings.EqualFold(filepath.Ext(base), ".reg") {
			name = base
			if decoded, err := url.PathUnescape(base); err == nil {
				name = decoded
			}
		}
		return iniProfiles(client, name, string(data))
	}
	return nil, errClientFormat
}

// CheckClientProfiles deduplicates by endpoint. Third-party clients commonly
// allow different servers to share a display name across session folders.
func CheckClientProfiles(profiles []Profile, opts PreviewOptions) {
	aliases, endpoints := make(map[string]bool), make(map[string]string)
	for _, host := range opts.Hosts {
		aliases[strings.ToLower(host.Name)] = true
		endpoints[endpointKey(host.Address, host.Port, host.Username)] = host.Name
	}
	for i := range profiles {
		p := &profiles[i]
		p.Username = strings.TrimSpace(p.Username)
		if p.Username == "" {
			p.Username = opts.Username
		}
		p.GroupPath = strings.Trim(strings.ReplaceAll(p.GroupPath, "\\", "/"), "/")
		if p.GroupPath != "" {
			path, err := store.NormalizeGroupPath(p.GroupPath)
			if err != nil {
				p.Invalid = true
			} else {
				p.GroupPath = path
			}
		}
		if p.Invalid || !validAddress(p.Address) || p.Port < 1 || p.Port > 65535 || p.Username == "" || strings.ContainsFunc(p.Name+p.Username, unicode.IsControl) {
			p.Invalid = true
			continue
		}
		endpoint := endpointKey(p.Address, p.Port, p.Username)
		p.Conflict = endpoints[endpoint]
		if p.Conflict != "" {
			continue
		}
		if aliases[strings.ToLower(p.Name)] && p.GroupPath != "" {
			p.Name = p.GroupPath + "/" + p.Name
		}
		base := p.Name
		for suffix := 2; aliases[strings.ToLower(p.Name)]; suffix++ {
			p.Name = base + " (" + strconv.Itoa(suffix) + ")"
		}
		aliases[strings.ToLower(p.Name)], endpoints[endpoint] = true, p.Name
	}
}

func clientProfile(name, group, host, port, user string) Profile {
	host = strings.TrimSpace(host)
	host = strings.TrimPrefix(host, "ssh://")
	if login, address, ok := strings.Cut(host, "@"); ok {
		if strings.ContainsAny(login, ":/") || strings.Contains(address, "@") {
			return Profile{Invalid: true}
		}
		host = address
		if user == "" {
			user = login
		}
	}
	if address, number, err := net.SplitHostPort(host); err == nil {
		if number == "" {
			return Profile{Invalid: true}
		}
		host, port = address, number
	} else if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = host
	}
	if port == "" {
		port = "22"
	}
	number, _ := strconv.Atoi(strings.TrimSpace(port))
	// Detach selected fields from the source string before retaining a preview.
	return Profile{Name: strings.Clone(name), GroupPath: strings.Clone(group), Address: strings.Clone(host), Port: number, Username: strings.Clone(user)}
}

func tabbyProfiles(data []byte) ([]Profile, error) {
	var config struct {
		Groups   []struct{ ID, Name, Parent string }
		Profiles []struct {
			Type, Name, Group string
			Options           struct {
				Host, Port, User string
				Jump             string `yaml:"jumpHost"`
				Proxy            string `yaml:"proxyCommand"`
				SOCKS            string `yaml:"socksProxyHost"`
			}
		}
	}
	if err := yaml.Unmarshal(data, &config); err != nil || config.Profiles == nil {
		return nil, errClientFormat
	}
	groups := make(map[string]int)
	for i, g := range config.Groups {
		groups[g.ID] = i
	}
	var out []Profile
	for _, item := range config.Profiles {
		if !strings.EqualFold(item.Type, "ssh") {
			continue
		}
		group := item.Group
		for id, depth := item.Group, 0; id != ""; depth++ {
			idx, ok := groups[id]
			if !ok {
				break
			}
			if depth >= len(groups) {
				return nil, errClientFormat
			}
			g := config.Groups[idx]
			if depth == 0 {
				group = g.Name
			} else {
				group = g.Name + "/" + group
			}
			id = g.Parent
		}
		opts := item.Options
		if opts.User == "" {
			opts.User = "root"
		}
		p := clientProfile(item.Name, group, opts.Host, opts.Port, opts.User)
		p.RoutePending = opts.Jump != "" || opts.Proxy != "" || opts.SOCKS != ""
		out = append(out, p)
	}
	return out, nil
}

// Only fields used by the preview are decoded. Some clients encode numeric
// ports and connection types as strings, others use JSON numbers.
type jsonSession struct {
	Name, Host, Username, Group string
	UserName                    string `json:"user_name"`
	Type, Port                  json.RawMessage
	ConnectionType              json.RawMessage `json:"connection_type"`
	LegacyType                  json.RawMessage `json:"conection_type"`
	ProxyID                     json.RawMessage `json:"proxy_id"`

	Protocol        string          `json:"session.protocol"`
	Label           string          `json:"session.label"`
	Target          string          `json:"session.target"`
	SessionGroup    string          `json:"session.group"`
	SessionPort     json.RawMessage `json:"session.port"`
	SessionUser     string          `json:"session.user"`
	SessionUsername string          `json:"session.username"`
	SessionProxy    json.RawMessage `json:"session.proxy"`
	JumpHost        json.RawMessage `json:"ssh.jumpHost"`
}

func sessionValue(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	if raw[0] == '"' {
		var value string
		if json.Unmarshal(raw, &value) == nil {
			return value
		}
	}
	return string(raw)
}

func jsonProfiles(client, name string, data []byte) ([]Profile, error) {
	var rows []jsonSession
	if len(data) > 0 && data[0] == '{' {
		var file struct {
			jsonSession
			Sessions []jsonSession
		}
		if json.Unmarshal(data, &file) != nil {
			return nil, errClientFormat
		}
		rows = file.Sessions
		if rows == nil {
			rows = []jsonSession{file.jsonSession}
		}
	} else if json.Unmarshal(data, &rows) != nil {
		return nil, errClientFormat
	}
	var out []Profile
	for _, row := range rows {
		if client == "WindTerm" {
			if row.Target == "" || row.Protocol != "" && !strings.EqualFold(row.Protocol, "ssh") {
				continue
			}
			group := strings.ReplaceAll(row.SessionGroup, ">", "/")
			p := clientProfile(row.Label, group, row.Target, sessionValue(row.SessionPort), cmp.Or(row.SessionUser, row.SessionUsername))
			p.RoutePending = sessionValue(row.SessionProxy) != "" || sessionValue(row.JumpHost) != ""
			out = append(out, p)
			continue
		}
		kind := cmp.Or(sessionValue(row.LegacyType), sessionValue(row.ConnectionType), sessionValue(row.Type))
		if row.Host == "" || kind != "" && kind != "100" && !strings.EqualFold(kind, "ssh") {
			continue
		}
		if row.Name == "" && len(rows) == 1 {
			row.Name = strings.TrimSuffix(name, "_connect_config")
		}
		p := clientProfile(row.Name, row.Group, row.Host, sessionValue(row.Port), cmp.Or(row.UserName, row.Username))
		proxy := sessionValue(row.ProxyID)
		p.RoutePending = proxy != "" && proxy != "0"
		out = append(out, p)
	}
	return out, nil
}

func hexPort(value string) string {
	v, err := strconv.ParseUint(strings.TrimPrefix(value, "dword:"), 16, 16)
	if err != nil {
		return "0"
	}
	return strconv.Itoa(int(v))
}

func iniProfiles(client, name, text string) ([]Profile, error) {
	var out []Profile
	var host, user, port, protocol, group, section string
	var route bool
	flush := func() {
		if host != "" && (protocol == "" || protocol == "ssh" || protocol == "ssh2") {
			p := clientProfile(name, group, host, port, user)
			p.RoutePending = route
			out = append(out, p)
		}
		host, user, port, protocol, route = "", "", "", "", false
	}
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == ';' || line[0] == '#' {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.ToLower(line[1 : len(line)-1])
			if client == "PuTTY" {
				flush()
				name = ""
				const prefix = `\putty\sessions\`
				if pos := strings.Index(section, prefix); pos >= 0 {
					name, _ = url.PathUnescape(line[1+pos+len(prefix) : len(line)-1])
				}
			}
			group = ""
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if client == "SecureCRT" && len(key) > 2 && key[1] == ':' {
			// SecureCRT prefixes quoted field names with a value type (S: or D:).
			key = key[2:]
		}
		key = strings.Trim(key, "\"")
		value = strings.Trim(strings.TrimSpace(value), "\"")
		lower := strings.ToLower(key)
		switch client {
		case "MobaXterm":
			if !strings.HasPrefix(section, "bookmarks") {
				continue
			}
			if lower == "subrep" {
				group = value
				continue
			}
			// The first number is the bookmark icon. Only protocol 0 is SSH.
			_, payload, _ := strings.Cut(strings.TrimPrefix(value, "#"), "#")
			entry, ssh := strings.CutPrefix(payload, "0%")
			if fields := strings.SplitN(entry, "%", 4); ssh && len(fields) >= 3 {
				out = append(out, clientProfile(key, group, fields[0], fields[1], fields[2]))
			}
		case "PuTTY":
			if name == "" || name == "Default Settings" {
				continue
			}
			switch lower {
			case "hostname":
				host = value
			case "username":
				user = strings.ReplaceAll(value, `\\`, `\`)
			case "protocol":
				protocol = strings.ToLower(value)
			case "portnumber":
				port = value
				if strings.HasPrefix(port, "dword:") {
					port = hexPort(port)
				}
			case "proxymethod":
				route = value != "0" && value != "dword:00000000"
			}
		case "SecureCRT":
			switch lower {
			case "hostname":
				host = value
			case "username":
				user = value
			case "protocol name":
				protocol = strings.ToLower(value)
			case "[ssh2] port":
				port = hexPort(value)
			case "firewall name":
				route = value != "" && !strings.EqualFold(value, "none")
			}
		case "Xshell":
			if section == "connection" {
				switch lower {
				case "host":
					host = value
				case "port":
					port = value
				case "protocol":
					protocol = strings.ToLower(value)
				}
			}
			if lower == "username" && (section == "connection" || section == "connection:authentication") {
				user = value
			}
		}
	}
	flush()
	if len(out) == 0 && section == "" && !strings.Contains(strings.ToLower(text), "hostname") {
		return nil, errClientFormat
	}
	return out, nil
}
