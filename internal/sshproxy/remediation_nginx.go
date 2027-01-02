package sshproxy

import (
	"bytes"
	"path"
	"strconv"
	"strings"
)

// RemediationUpstream changes the port token of exactly one previously
// identified loopback instance. Preserve comments, options and line endings.
func RemediationUpstream(original []byte, service string, before, after int) ([]byte, error) {
	if !validRemoteText(original) || !agentServiceName.MatchString(service) || before == after || after < 1 || after > 65535 || before < 1 || before > 65535 {
		return nil, ErrRemoteTextUnsupported
	}
	source := string(original)
	resolve := func(text string, expected int) bool {
		facts := agentConfigEvidence(text, service).Facts
		return facts["partial"] == 0 && facts["instance_match"] == 1 && facts["config_port"] == int64(expected)
	}
	if !resolve(source, before) {
		return nil, ErrRemoteTextChanged
	}
	upstream := ""
	offset := -1
	pos := 0
	for line := range strings.SplitAfterSeq(source, "\n") {
		directive, comment, _ := strings.Cut(line, "#")
		fields := strings.Fields(directive)
		if len(fields) > 0 {
			switch fields[0] {
			case "upstream":
				if len(fields) != 3 || fields[2] != "{" || upstream != "" {
					return nil, ErrRemoteTextChanged
				}
				upstream = fields[1]
			case "}":
				upstream = ""
			case "server":
				if upstream != "" && len(fields) > 1 {
					name := upstream
					if marked, ok := strings.CutPrefix(strings.TrimSpace(comment), "service="); ok {
						name = marked
					}
					address := strings.TrimSuffix(fields[1], ";")
					port, local := agentLocalPort(address)
					if local && port == int64(before) && agentUnit(name) == agentUnit(service) {
						if offset != -1 || !strings.HasSuffix(address, ":"+strconv.Itoa(before)) {
							return nil, ErrRemoteTextChanged
						}
						offset = pos + strings.Index(directive, address) + strings.LastIndexByte(address, ':') + 1
					}
				}
			}
		}
		pos += len(line)
	}
	if offset < 0 {
		return nil, ErrRemoteTextChanged
	}
	revised := bytes.Clone(original[:offset])
	revised = strconv.AppendInt(revised, int64(after), 10)
	revised = append(revised, original[offset+len(strconv.Itoa(before)):]...)
	if !validRemoteText(revised) || !resolve(string(revised), after) {
		clear(revised)
		return nil, ErrRemoteTextChanged
	}
	return revised, nil
}

// A separately edited include is eligible only when the reviewed main file
// directly names it or a matching absolute include pattern.
func RemediationIncludes(main []byte, target string) bool {
	if !validAgentPath(target) || !validRemoteText(main) {
		return false
	}
	for line := range strings.SplitSeq(string(main), "\n") {
		raw, _, _ := strings.Cut(line, "#")
		fields := strings.Fields(raw)
		if len(fields) != 2 || fields[0] != "include" || !strings.HasSuffix(fields[1], ";") {
			continue
		}
		pattern := strings.TrimSuffix(fields[1], ";")
		if path.IsAbs(pattern) && path.Clean(pattern) == pattern && !strings.ContainsAny(pattern, "$\\\"'") {
			if matched, err := path.Match(pattern, target); err == nil && matched {
				return true
			}
		}
	}
	return false
}
