// Package sshconfig reads a bounded, non-executable subset of OpenSSH client
// configuration for import into the desktop inventory.
package sshconfig

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"strings"
	"unicode"
)

const (
	maxConfigSize = 1 << 20
	maxAliases    = 2000
)

type directive struct {
	key    string
	values []string
	line   int
}

type section struct {
	patterns []string
	options  []directive
}

type config struct {
	sections []section
	aliases  []string
	hasMatch bool
}

func parse(r io.Reader) (config, error) {
	content, err := io.ReadAll(io.LimitReader(r, maxConfigSize+1))
	if err != nil {
		return config{}, err
	}
	if len(content) > maxConfigSize {
		return config{}, fmt.Errorf("SSH config exceeds %d bytes", maxConfigSize)
	}
	out := config{sections: []section{{patterns: []string{"*"}}}}
	seen := make(map[string]bool)
	inMatch := false
	scanner := bufio.NewScanner(bytes.NewReader(content))
	for line := 1; scanner.Scan(); line++ {
		key, values, err := splitDirective(scanner.Text())
		if err != nil {
			return config{}, fmt.Errorf("SSH config line %d: %w", line, err)
		}
		switch key {
		case "":
		case "match":
			out.hasMatch = true
			inMatch = true
		case "host":
			out.sections = append(out.sections, section{patterns: values})
			inMatch = false
			for _, value := range values {
				alias := strings.ToLower(value)
				if value == "" || strings.ContainsAny(value, "*?![]") || seen[alias] {
					continue
				}
				if len(out.aliases) >= maxAliases {
					return config{}, fmt.Errorf("SSH config exceeds %d host aliases", maxAliases)
				}
				out.aliases = append(out.aliases, value)
				seen[alias] = true
			}
		default:
			if !inMatch {
				current := &out.sections[len(out.sections)-1]
				current.options = append(current.options, directive{key: key, values: values, line: line})
			}
		}
	}
	return out, scanner.Err()
}

func splitDirective(line string) (string, []string, error) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return "", nil, nil
	}
	n := strings.IndexFunc(line, func(r rune) bool { return r == '=' || unicode.IsSpace(r) })
	if n < 0 {
		return "", nil, fmt.Errorf("missing argument for %s", line)
	}
	key := strings.ToLower(line[:n])
	raw := strings.TrimSpace(line[n:])
	raw = strings.TrimSpace(strings.TrimPrefix(raw, "="))
	var words []string
	var word strings.Builder
	quoted, started := false, false
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		switch {
		case ch == 0:
			return "", nil, fmt.Errorf("invalid NUL in %s", key)
		case ch == '"':
			quoted, started = !quoted, true
		case ch == '\\' && i+1 < len(raw) && strings.ContainsRune("\\\"# \t", rune(raw[i+1])):
			i++
			word.WriteByte(raw[i])
			started = true
		case !quoted && ch == '#':
			i = len(raw)
		case !quoted && (ch == ' ' || ch == '\t'):
			if started {
				words = append(words, word.String())
				word.Reset()
				started = false
			}
		default:
			word.WriteByte(ch)
			started = true
		}
	}
	if quoted {
		return "", nil, fmt.Errorf("unterminated quote in %s", key)
	}
	if started {
		words = append(words, word.String())
	}
	if len(words) == 0 {
		return "", nil, fmt.Errorf("missing argument for %s", key)
	}
	return key, words, nil
}

func (s section) matches(alias string) bool {
	matched := false
	lowerAlias := strings.ToLower(alias)
	for _, p := range s.patterns {
		p, negate := strings.CutPrefix(p, "!")
		yes := matchHostPattern(strings.ToLower(p), lowerAlias)
		if yes && negate {
			return false
		}
		matched = matched || yes
	}
	return matched
}

// matchHostPattern matches OpenSSH Host wildcards (* and ?) against the entire
// alias without treating '/' as a path separator.
func matchHostPattern(pattern, text string) bool {
	p, s := []rune(pattern), []rune(text)
	pi, si := 0, 0
	starIdx, matchIdx := -1, 0
	for si < len(s) {
		if pi < len(p) && (p[pi] == '?' || p[pi] == s[si]) {
			pi++
			si++
		} else if pi < len(p) && p[pi] == '*' {
			starIdx = pi
			matchIdx = si
			pi++
		} else if starIdx != -1 {
			pi = starIdx + 1
			matchIdx++
			si = matchIdx
		} else {
			return false
		}
	}
	for pi < len(p) && p[pi] == '*' {
		pi++
	}
	return pi == len(p)
}

func (c config) options(alias string) []directive {
	var out []directive
	for _, section := range c.sections {
		if section.matches(alias) {
			out = append(out, section.options...)
		}
	}
	return out
}
