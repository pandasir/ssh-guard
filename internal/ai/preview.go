package ai

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"regexp/syntax"
	"strings"
	"unicode/utf8"
)

const (
	masked      = "⟦REDACTED⟧"
	ipv4Literal = `(?:[0-9]{1,3}\.){3}[0-9]{1,3}`
)

var (
	ErrPreviewSize = errors.New("AI preview exceeds limit")
	ErrSensitive   = errors.New("ambiguous AI input")
	keyMarker      = regexp.MustCompile(`(?i)-----[ \t]*(BEGIN|END) ([A-Z0-9 -]*PRIVATE KEY)-----`)
	privateHint    = regexp.MustCompile(`(?i)-{2,}\s*(?:BEGIN|END)[^\r\n]*PRIVATE[ \t]+KEY`)
	// Only skip a known command prefix where -p means port or -u means unit.
	// Its arguments and all subsequent commands still undergo normal masking.
	plainOption = regexp.MustCompile(`^[ \t]*(?:sudo[ \t]+)?(?:ssh[ \t]+-p|(?:docker|podman)[ \t]+run[ \t]+-p|journalctl[ \t]+-u)[ \t]+`)
	secretField = regexp.MustCompile(`(?im)\b(?:authorization|proxy-authorization|cookie|set-cookie|[\w-]*(?:password|passwd|passphrase|secret|token|api[-_]?key|access[-_]?key(?:[-_]?id)?|private[-_]?key|credential|otp))['"]?[ \t]*[:=]|` +
		`\bbearer[ \t]+|(?:^|[ \t])--(?:password|pass|passwd|passphrase|token|secret|api-key|user|auth)(?:[ \t=]|$)|` +
		`\b(?:mysql|mysqldump|mariadb|sshpass)\b[^\n]*?[ \t](?-i:-p)|\bcurl\b[^\n]*?[ \t]-u|` +
		`(?:^|[ \t])(?:-u|-p)[ \t=]|[?&](?:key|auth|signature|sig)=|(?:口令|密码|令牌|密钥)[ \t]*[：:=]`)
	urlCredential = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://)[^\s/?#]+@`)
	tokenValue    = regexp.MustCompile(`\b(?:sk-[a-zA-Z0-9_-]{12,}|gh[pousr]_[A-Za-z0-9_]{20,}|eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+)`)
	// A leading colon belongs to an address only in a double colon. Include
	// an optional dotted tail so IPv4-mapped IPv6 is masked as a single unit.
	ipValue     = regexp.MustCompile(`(?i)(?:[0-9a-f]{1,4}:(?:[0-9a-f]{0,4}:)+|::(?:[0-9a-f]{0,4}:)*)(?:` + ipv4Literal + `|[0-9a-f]{0,4})|` + ipv4Literal)
	placeholder = regexp.MustCompile(`⟦(?:HOST_[0-9]+|REDACTED)⟧`)
)

// Redact produces the exact user message displayed before transmission. Identity
// mappings are request-local and never used to expand a model's reply.
func Redact(input string, identities []string) (string, error) {
	return redact(input, identities, nil)
}

// AliasRedactor compiles the task's fixed inventory once, rather than once per
// mount, host and model field. Ambiguous names and other IPs stay anonymous.
func AliasRedactor(aliases map[string]string) func(string) (string, error) {
	fixed := make(map[string]string, len(aliases))
	identities := make([]string, 0, len(aliases))
	for identity, name := range aliases {
		identity = strings.ToLower(strings.TrimSpace(identity))
		if ip, err := netip.ParseAddr(identity); err == nil {
			identity = ip.String()
		}
		if prior, found := fixed[identity]; found {
			if prior != name {
				fixed[identity] = ""
			}
			continue
		}
		fixed[identity] = name
		identities = append(identities, identity)
	}
	mask, err := hostReplacer("", identities, fixed)
	return func(input string) (string, error) {
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(input) == "" {
			return "", nil
		}
		return redact(input, nil, mask)
	}
}

func redact(input string, identities []string, maskHosts func(string) string) (string, error) {
	if !utf8.ValidString(input) || strings.TrimSpace(input) == "" {
		return "", ErrSensitive
	}
	input = strings.ReplaceAll(input, "\r\n", "\n")
	input = strings.ReplaceAll(input, "\r", "\n")
	text, err := maskPrivateKeys(input)
	if err != nil {
		return "", err
	}
	if maskHosts == nil {
		maskHosts, err = hostReplacer(text, identities, nil)
		if err != nil {
			return "", err
		}
	}

	// A long key block can shrink to a single placeholder. Check the size
	// after redaction, stopping as soon as the approved text cannot fit.
	var out strings.Builder
	for text != "" {
		line, rest, newline := strings.Cut(text, "\n")
		if strings.ContainsFunc(line, func(r rune) bool { return r != '\t' && unsafeRune(r) }) {
			return "", ErrSensitive
		}
		line, err = maskFields(line, rest)
		if err != nil {
			return "", err
		}
		line = maskHosts(line)
		size := out.Len() + len(line)
		if size > MaxTextBytes || (newline && size == MaxTextBytes) {
			return "", ErrPreviewSize
		}
		out.WriteString(line)
		if newline {
			out.WriteByte('\n')
		}
		text = rest
	}
	return out.String(), nil
}

// Mask through the end of the line. If a field's value could continue on a
// following line, ask for a smaller selection instead of exposing its tail.
func maskFields(line, rest string) (string, error) {
	if start, end := findSecretField(line); start >= 0 {
		if rest != "" && secretAfter(line, start, end).includes(rest) {
			return "", ErrSensitive
		}
		line = line[:start] + masked
	}
	if strings.Contains(line, "://") {
		line = urlCredential.ReplaceAllString(line, "$1"+masked+"@")
	}
	if mayContainToken(line) {
		line = tokenValue.ReplaceAllString(line, masked)
	}
	return line, nil
}

func mayContainToken(line string) bool {
	return strings.Contains(line, "sk-") || strings.Contains(line, "gh") || strings.Contains(line, "eyJ")
}

// Checking a late selection may visit every earlier line. Avoid running
// secretField on ordinary assignments, paths and log timestamps. Each
// alternative has a literal below (long s also case-folds to s in RE2).
func mayContainSecretField(text string) bool {
	lower := strings.ToLower(text)
	for _, hint := range []string{
		"pass", "secret", "token", "api", "access", "private", "credential", "otp", "auth", "cookie", "bearer",
		"-p", "-u", "?key", "&key", "?sig", "&sig", "口令", "密码", "令牌", "密钥", "ſ",
	} {
		if strings.Contains(lower, hint) {
			return true
		}
	}
	return false
}

func findSecretField(line string) (int, int) {
	if mayContainSecretField(line) {
		offset := len(plainOption.FindString(line))
		if match := secretField.FindStringIndex(line[offset:]); match != nil {
			return offset + match[0], offset + match[1]
		}
	}
	return -1, -1
}

func hostReplacer(text string, identities []string, fixed map[string]string) (func(string) string, error) {
	aliases := make(map[string]string)
	reserved := make(map[string]bool)
	for _, token := range placeholder.FindAllString(text, -1) {
		reserved[token] = true
	}
	next := 1
	alias := func(value string) string {
		key := strings.ToLower(value)
		if fixed != nil {
			if name := fixed[key]; name != "" {
				return name
			}
			return masked
		}
		if a, ok := aliases[key]; ok {
			return a
		}
		for {
			label := fmt.Sprintf("⟦HOST_%d⟧", next)
			next++
			if !reserved[label] {
				aliases[key] = label
				return label
			}
		}
	}
	// Prefer the longest label and leave existing aliases intact on re-preview.
	patterns := []string{placeholder.String()}
	for _, value := range identities {
		if value == "" || strings.ContainsAny(value, "⟦⟧") {
			continue
		}
		pattern := regexp.QuoteMeta(value)
		if syntax.IsWordChar(rune(value[0])) {
			pattern = `\b` + pattern
		}
		if syntax.IsWordChar(rune(value[len(value)-1])) {
			pattern += `\b`
		}
		patterns = append(patterns, pattern)
	}
	if fixed != nil {
		// Match the original names and IPs in a single pass. A replacement
		// such as H1 can itself be another machine's real name.
		patterns = append(patterns, ipValue.String())
	}
	var labels *regexp.Regexp
	if len(patterns) > 1 {
		var err error
		labels, err = regexp.Compile("(?i)" + strings.Join(patterns, "|"))
		if err != nil {
			return nil, ErrSensitive
		}
		labels.Longest()
	}
	replaceIP := func(value string) string {
		if ip, err := netip.ParseAddr(value); err == nil {
			return alias(ip.String())
		}
		// A log timestamp can look like the prefix of a mapped address.
		if pos := strings.LastIndexByte(value, ':'); pos >= 0 && strings.Contains(value, ".") {
			if ip, err := netip.ParseAddr(value[pos+1:]); err == nil {
				return value[:pos+1] + alias(ip.String())
			}
		}
		return value
	}
	return func(line string) string {
		if fixed == nil && strings.ContainsAny(line, ":.") {
			line = ipValue.ReplaceAllStringFunc(line, replaceIP)
		}
		if labels == nil {
			return line
		}
		return labels.ReplaceAllStringFunc(line, func(value string) string {
			if placeholder.MatchString(value) {
				return value
			}
			if fixed != nil && strings.ContainsAny(value, ":.") {
				if _, known := fixed[strings.ToLower(value)]; !known {
					return replaceIP(value)
				}
			}
			return alias(value)
		})
	}, nil
}

func maskPrivateKeys(text string) (string, error) {
	if !strings.Contains(text, "--") {
		return text, nil
	}
	markers := keyMarker.FindAllStringSubmatchIndex(text, -1)
	if len(markers)%2 != 0 {
		return "", ErrSensitive
	}
	var out strings.Builder
	start := 0
	for i := 0; i < len(markers); i += 2 {
		begin, end := markers[i], markers[i+1]
		if !strings.EqualFold(text[begin[2]:begin[3]], "BEGIN") || !strings.EqualFold(text[end[2]:end[3]], "END") || !strings.EqualFold(text[begin[4]:begin[5]], text[end[4]:end[5]]) {
			return "", ErrSensitive
		}
		out.WriteString(text[start:begin[0]])
		out.WriteString(masked)
		start = end[1]
	}
	if len(markers) > 0 {
		out.WriteString(text[start:])
		text = out.String()
	}
	if privateHint.MatchString(text) {
		return "", ErrSensitive
	}
	return text, nil
}
