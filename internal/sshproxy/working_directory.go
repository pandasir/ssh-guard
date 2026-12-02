package sshproxy

import (
	"bytes"
	"net/netip"
	"net/url"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

type WorkingDirectoryHint struct {
	Path     string
	Revision uint64
}

// WorkingDirectory returns the last valid hint from this session's PTY.
// SFTP callers must also verify that they operate on the same endpoint.
func (s *LiveSession) WorkingDirectory() WorkingDirectoryHint {
	if current := s.workingDirectory.Load(); current != nil {
		return *current
	}
	return WorkingDirectoryHint{}
}

func (s *LiveSession) observeWorkingDirectory(payload []byte) {
	raw, ok := bytes.CutPrefix(payload, []byte("7;"))
	if !ok || s.host == nil {
		return
	}
	dir := osc7Path(string(raw), s.host.Address, s.host.Name)
	old := s.WorkingDirectory()
	if dir == "" || dir == old.Path {
		return
	}
	s.workingDirectory.Store(&WorkingDirectoryHint{Path: dir, Revision: old.Revision + 1})
	if s.onWorkingDirectory != nil {
		s.onWorkingDirectory()
	}
}

func osc7Path(raw, address, name string) string {
	if !strings.HasPrefix(raw, "file://") || strings.ContainsAny(raw, "?#") {
		return ""
	}
	uri, err := url.Parse(raw)
	if err != nil || uri.Scheme != "file" || uri.User != nil || uri.Opaque != "" || !path.IsAbs(uri.Path) ||
		!utf8.ValidString(uri.Path) || strings.IndexFunc(uri.Path, unsafeDirectoryRune) >= 0 {
		return ""
	}
	if uri.Host != "" {
		host := uri.Hostname()
		if host == "" || uri.Port() != "" || strings.HasSuffix(uri.Host, ":") ||
			(!sameOSC7Host(host, address) && !sameOSC7Host(host, name)) {
			return ""
		}
	}
	return path.Clean(uri.Path)
}

func unsafeDirectoryRune(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
}

func sameOSC7Host(a, b string) bool {
	if one, err := netip.ParseAddr(a); err == nil {
		two, err := netip.ParseAddr(b)
		return err == nil && one.Unmap() == two.Unmap()
	}
	return b != "" && strings.EqualFold(strings.TrimSuffix(a, "."), strings.TrimSuffix(b, "."))
}
