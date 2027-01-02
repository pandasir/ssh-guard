package ai

import (
	"regexp"
	"strings"
)

// A selection can start inside a value whose label is on an earlier line.
// Keep only its delimiter or indentation, never its contents.
type secretContinuation struct {
	quote  string
	indent int
	next   bool
}

func indentation(line string) int {
	return len(line) - len(strings.TrimLeft(line, " \t"))
}

func (c secretContinuation) includes(line string) bool {
	if c.next || c.quote != "" {
		return true
	}
	if c.indent == 0 {
		return false
	}
	// Blank lines inside YAML scalars do not terminate the value.
	for first := range strings.SplitSeq(line, "\n") {
		if strings.TrimSpace(first) != "" {
			return indentation(first) >= c.indent
		}
	}
	return true
}

func closesQuote(text, quote string) bool {
	for i := 0; i < len(text); i++ {
		if quote == "'" && strings.HasPrefix(text[i:], "''") {
			i++ // Escaped apostrophe in a YAML single-quoted value.
			continue
		}
		if strings.HasPrefix(text[i:], quote) {
			return true
		}
		if text[i] == '\\' && quote != "'''" {
			i++
		}
	}
	return false
}

func secretAfter(line string, start, end int) secretContinuation {
	value := strings.TrimSpace(line[end:])
	colon := strings.HasSuffix(line[start:end], ":")
	// YAML tags and anchors can precede either block style, in either order.
	for colon && (strings.HasPrefix(value, "!") || strings.HasPrefix(value, "&")) {
		i := strings.IndexAny(value, " \t")
		if i < 0 {
			value = ""
			break
		}
		value = strings.TrimLeft(value[i:], " \t")
	}
	// Check TOML's triple delimiters before the single-character forms.
	for _, quote := range []string{"\"\"\"", "'''", "\"", "'"} {
		if rest, ok := strings.CutPrefix(value, quote); ok {
			if !closesQuote(rest, quote) {
				return secretContinuation{quote: quote}
			}
			return secretContinuation{next: strings.HasSuffix(value, "\\")}
		}
	}
	if value == "" || strings.HasPrefix(value, "#") || strings.HasPrefix(value, "|") || strings.HasPrefix(value, ">") {
		return secretContinuation{indent: indentation(line) + 1, next: true}
	}
	next := strings.HasSuffix(value, "\\") || strings.EqualFold(value, "Bearer") || strings.EqualFold(value, "Basic")
	// Folded HTTP headers accept any indentation, including when the whole
	// header block is indented in a log. YAML requires deeper indentation.
	switch strings.ToLower(strings.TrimSpace(strings.TrimSuffix(line[start:end], ":"))) {
	case "authorization", "proxy-authorization", "cookie", "set-cookie":
		return secretContinuation{indent: 1, next: next}
	}
	if colon {
		return secretContinuation{indent: indentation(line) + 1, next: next}
	}
	return secretContinuation{next: next}
}

type selectionContext struct {
	inKey bool
	value secretContinuation
}

func (c *selectionContext) trackKey(line string) {
	if !strings.Contains(line, "--") {
		return
	}
	for _, marker := range keyMarker.FindAllStringSubmatch(line, -1) {
		c.inKey = strings.EqualFold(marker[1], "BEGIN")
	}
}

func (c *selectionContext) beforeLine(line string) {
	c.trackKey(line)
	if c.value.quote != "" {
		if closesQuote(line, c.value.quote) {
			c.value = secretContinuation{}
		}
		return
	}
	if c.value.includes(line) {
		c.value.next = strings.HasSuffix(strings.TrimSpace(line), "\\")
		return
	}
	c.value = secretContinuation{}
	if start, end := findSecretField(line); start >= 0 {
		c.value = secretAfter(line, start, end)
	}
}

// Check both edges, including a value spanning the entire selection. A line
// can contain several URLs or tokens, so the first match alone is insufficient.
func cutsCredential(line string, edge int) bool {
	crosses := func(pattern *regexp.Regexp) bool {
		for _, match := range pattern.FindAllStringIndex(line, -1) {
			if match[0] < edge && edge < match[1] {
				return true
			}
		}
		return false
	}
	return strings.Contains(line, "://") && crosses(urlCredential) ||
		mayContainToken(line) && crosses(tokenValue) || strings.Contains(line, "--") && crosses(privateHint)
}

func (c selectionContext) unsafeSelection(prefix, text, suffix string) bool {
	first, _, multiline := strings.Cut(text, "\n")
	line := prefix + first
	if !multiline {
		line += suffix
	}
	if c.inKey || c.value.includes(line) {
		return true
	}
	if prefix != "" {
		start, _ := findSecretField(line)
		if start >= 0 && start < len(prefix) || privateHint.MatchString(prefix) || cutsCredential(line, len(prefix)) {
			return true
		}
	}
	if suffix == "" {
		return false
	}
	if multiline {
		line = text[strings.LastIndexByte(text, '\n')+1:] + suffix
	}
	return cutsCredential(line, len(line)-len(suffix))
}

// TerminalOutput supplies a single grid snapshot. Preceding logical lines are
// inspected locally and never become part of the selected text.
type TerminalOutput interface {
	OutputContext(lines, maxBytes int, beforeLine func(string)) (prefix, text, suffix string, err error)
}

// ReadTerminalOutput checks the current selection (lines == 0) or the last N
// logical lines before handing the selected bytes to the normal redactor.
func ReadTerminalOutput(source TerminalOutput, lines int) (string, error) {
	var c selectionContext
	prefix, text, suffix, err := source.OutputContext(lines, MaxTextBytes, c.beforeLine)
	if err != nil {
		return "", err
	}
	if c.unsafeSelection(prefix, text, suffix) {
		return "", ErrSensitive
	}
	return text, nil
}

// CheckConfigSelection examines normalized editor text locally. The caller
// needs only the file up to the end of the last selected line. Redact still
// processes the selected bytes alone, including any complete secret fields.
func CheckConfigSelection(text string, start, end int) error {
	if start < 0 || end <= start || end > len(text) {
		return ErrSensitive
	}
	var c selectionContext
	lineStart := strings.LastIndexByte(text[:start], '\n') + 1
	if lineStart > 0 {
		before := text[:lineStart-1]
		if strings.Contains(before, "--") || mayContainSecretField(before) {
			for line := range strings.SplitSeq(before, "\n") {
				c.beforeLine(line)
			}
		}
	}
	suffix, _, _ := strings.Cut(text[end:], "\n")
	if c.unsafeSelection(text[lineStart:start], text[start:end], suffix) {
		return ErrSensitive
	}
	return nil
}
