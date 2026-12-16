package termhighlight

import (
	"strings"
)

type rawSpan struct {
	start int // byte offset inclusive
	end   int // byte offset exclusive
	style Style
}

var (
	styleDangerBold  = Style{ColorSlot: 2, Bold: true}
	styleDanger      = Style{ColorSlot: 2}
	styleWarningBold = Style{ColorSlot: 4, Bold: true}
	styleWarning     = Style{ColorSlot: 4}
	styleSuccess     = Style{ColorSlot: 3}
	styleSuccessBold = Style{ColorSlot: 3, Bold: true}
	styleInfo        = Style{ColorSlot: 7}
	styleInfoBold    = Style{ColorSlot: 7, Bold: true}
	styleAccent      = Style{ColorSlot: 5}
	styleURL         = Style{ColorSlot: 5, Underline: true}
	styleString      = Style{ColorSlot: 6}
	styleNumber      = Style{ColorSlot: 15}
	styleMuted       = Style{ColorSlot: 9}
	styleMutedDim    = Style{ColorSlot: 9, Dim: true}
)

var wordStyles = map[string]Style{
	// Error / fatal / failure
	"error":     styleDangerBold,
	"err":       styleDangerBold,
	"fatal":     styleDangerBold,
	"panic":     styleDangerBold,
	"fail":      styleDangerBold,
	"failed":    styleDangerBold,
	"failure":   styleDangerBold,
	"exception": styleDangerBold,
	"critical":  styleDangerBold,
	"crit":      styleDangerBold,
	"emerg":     styleDangerBold,
	"alert":     styleDangerBold,
	"segfault":  styleDangerBold,
	"oom":       styleDangerBold,

	// Warning
	"warn":       styleWarningBold,
	"warning":    styleWarningBold,
	"deprecated": styleWarning,
	"retry":      styleWarning,
	"retrying":   styleWarning,

	// Success / healthy
	"ok":          styleSuccessBold,
	"success":     styleSuccessBold,
	"succeeded":   styleSuccess,
	"passed":      styleSuccess,
	"active":      styleSuccess,
	"running":     styleSuccess,
	"connected":   styleSuccess,
	"healthy":     styleSuccess,
	"ready":       styleSuccess,
	"enabled":     styleSuccess,
	"true":        styleSuccess,
	"up":          styleSuccessBold,
	"established": styleSuccessBold,

	// Info / debug
	"info":   styleInfo,
	"notice": styleInfo,
	"debug":  styleMutedDim,
	"trace":  styleMutedDim,

	// Negation / denial
	"not":          styleDanger,
	"no":           styleDanger,
	"false":        styleDanger,
	"none":         styleMuted,
	"null":         styleMuted,
	"nil":          styleMuted,
	"denied":       styleDanger,
	"refused":      styleDanger,
	"timeout":      styleDanger,
	"unreachable":  styleDanger,
	"down":         styleDangerBold,
	"closed":       styleDanger,
	"disabled":     styleDanger,
	"inactive":     styleDanger,
	"rejected":     styleDanger,
	"forbidden":    styleDanger,
	"unauthorized": styleDanger,
	"invalid":      styleDanger,
}

var networkExtraWords = map[string]Style{
	"bgp":     styleAccent,
	"ospf":    styleAccent,
	"isis":    styleAccent,
	"vlan":    styleAccent,
	"vrf":     styleAccent,
	"mtu":     styleWarning,
	"idle":    styleWarning,
	"init":    styleWarning,
	"full":    styleSuccessBold,
	"rx":      styleInfo,
	"tx":      styleInfo,
	"up/up":   styleSuccessBold,
	"down":    styleDangerBold,
	"err-dis": styleDangerBold,
}

var syslogMonths = map[string]bool{
	"Jan": true, "Feb": true, "Mar": true, "Apr": true,
	"May": true, "Jun": true, "Jul": true, "Aug": true,
	"Sep": true, "Oct": true, "Nov": true, "Dec": true,
}

// scanBuiltin scans a single line using WindTerm-style single-line tokenizers.
func scanBuiltin(scheme, s string, out []rawSpan) []rawSpan {
	if scheme == SchemeOff || len(s) == 0 {
		return out
	}
	isNet := scheme == SchemeNetwork
	isLogs := scheme == SchemeLogs

	n := len(s)
	i := 0
	for i < n {
		b := s[i]

		// 1. Quoted strings: "..." or '...'
		if (b == '"' || b == '\'') && (i == 0 || isDelimBefore(s[i-1])) {
			if end := scanQuoted(s, i, b); end > i+1 {
				out = append(out, rawSpan{start: i, end: end, style: styleString})
				i = end
				continue
			}
		}

		// 2. Syslog timestamp: "Dec  5 23:22:10"
		if b >= 'A' && b <= 'Z' && (i == 0 || isDelimBefore(s[i-1])) && i+15 <= n {
			if end := scanSyslogTimestamp(s, i); end > i {
				out = append(out, rawSpan{start: i, end: end, style: styleMutedDim})
				i = end
				continue
			}
		}

		// 3. URL: http://, https://, ssh://, ftp://
		if (b == 'h' || b == 's' || b == 'f') && (i == 0 || isDelimBefore(s[i-1])) {
			if end := scanURL(s, i); end > i {
				out = append(out, rawSpan{start: i, end: end, style: styleURL})
				i = end
				continue
			}
		}

		// 4. ISO-8601 timestamp: 2026-12-05T23:22:10... or 2026-12-05 23:22:10
		if isDigit(b) && (i == 0 || isDelimBefore(s[i-1])) {
			if end := scanISOTimestamp(s, i); end > i {
				out = append(out, rawSpan{start: i, end: end, style: styleMutedDim})
				i = end
				continue
			}
		}

		// 5. UUID (8-4-4-4-12 hex)
		if isHex(b) && (i == 0 || isDelimBefore(s[i-1])) && i+36 <= n {
			if isUUID(s[i : i+36]) && (i+36 == n || isDelimAfter(s[i+36])) {
				out = append(out, rawSpan{start: i, end: i + 36, style: styleInfo})
				i += 36
				continue
			}
		}

		// 6. MAC address: aa:bb:cc:dd:ee:ff or aa-bb-cc-dd-ee-ff
		if isHex(b) && (i == 0 || isDelimBefore(s[i-1])) && i+17 <= n {
			if isMAC(s[i : i+17]) && (i+17 == n || isDelimAfter(s[i+17])) {
				st := styleInfo
				if isNet {
					st = styleInfoBold
				}
				out = append(out, rawSpan{start: i, end: i + 17, style: st})
				i += 17
				continue
			}
		}

		// 7. IPv4 (with optional :port or /cidr)
		if isDigit(b) && (i == 0 || isDelimBefore(s[i-1])) {
			if end := scanIPv4(s, i); end > i {
				st := styleInfo
				if isNet {
					st = styleInfoBold
				}
				out = append(out, rawSpan{start: i, end: end, style: st})
				i = end
				continue
			}
		}

		// 8. IPv6 (e.g., fe80::1, ::1, 2001:db8::1/64)
		if (isHex(b) || b == ':') && (i == 0 || isDelimBefore(s[i-1])) {
			if end := scanIPv6(s, i); end > i {
				st := styleInfo
				if isNet {
					st = styleInfoBold
				}
				out = append(out, rawSpan{start: i, end: end, style: st})
				i = end
				continue
			}
		}

		// 9. Unix file paths: /var/log/syslog, ./script.sh, ~/config
		if (b == '/' || (b == '.' && i+1 < n && s[i+1] == '/') || (b == '~' && i+1 < n && s[i+1] == '/')) &&
			(i == 0 || isPathBoundaryBefore(s[i-1])) {
			if end := scanUnixPath(s, i); end > i+1 {
				out = append(out, rawSpan{start: i, end: end, style: styleAccent})
				i = end
				continue
			}
		}

		// 10. CLI flags: --flag, -f, -fno-access-control (skip in logs scheme to keep prose clean)
		if !isLogs && b == '-' && (i == 0 || s[i-1] == ' ' || s[i-1] == '\t') {
			if end := scanCLIFlag(s, i); end > i+1 {
				out = append(out, rawSpan{start: i, end: end, style: styleWarning})
				i = end
				continue
			}
		}

		// 11. Network interface identifiers (network scheme only): eth0, ens192, Gi0/1, vlan10
		if isNet && isAlpha(b) && (i == 0 || isDelimBefore(s[i-1])) {
			if end := scanNetInterface(s, i); end > i {
				out = append(out, rawSpan{start: i, end: end, style: styleAccent})
				i = end
				continue
			}
		}

		// 12. Hex literals (0x...) or numbers/units (42, 99.5%, 128MB, 42ms)
		if isDigit(b) && (i == 0 || isDelimBefore(s[i-1])) {
			if end := scanNumberOrHex(s, i); end > i {
				out = append(out, rawSpan{start: i, end: end, style: styleNumber})
				i = end
				continue
			}
		}

		// 13. Keyword words (log levels, status, negation, network tokens)
		if isAlpha(b) && (i == 0 || isWordBoundaryBefore(s[i-1])) {
			end := i + 1
			for end < n && (isAlpha(s[end]) || isDigit(s[end]) || s[end] == '_') {
				end++
			}
			if end == n || isWordBoundaryAfter(s[end]) {
				word := strings.ToLower(s[i:end])
				if isNet {
					if st, ok := networkExtraWords[word]; ok {
						out = append(out, rawSpan{start: i, end: end, style: st})
						i = end
						continue
					}
				}
				if st, ok := wordStyles[word]; ok {
					out = append(out, rawSpan{start: i, end: end, style: st})
					i = end
					continue
				}
			}
			i = end
			continue
		}

		i++
	}
	return out
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }
func isAlpha(b byte) bool { return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') }
func isHex(b byte) bool {
	return isDigit(b) || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

func isDelimBefore(b byte) bool {
	switch b {
	case ' ', '\t', '(', '[', '{', '<', '=', ':', ',', ';', '|', '"', '\'':
		return true
	}
	return false
}

func isDelimAfter(b byte) bool {
	switch b {
	case ' ', '\t', ')', ']', '}', '>', ',', ';', '|', '"', '\'', ':', '.', '!', '?':
		return true
	}
	return false
}

func isPathBoundaryBefore(b byte) bool {
	switch b {
	case ' ', '\t', '=', ':', '(', '[', '{', ',', '"', '\'':
		return true
	}
	return false
}

func isWordBoundaryBefore(b byte) bool {
	return !isAlpha(b) && !isDigit(b) && b != '_' && b != '-' && b != '/'
}

func isWordBoundaryAfter(b byte) bool {
	return !isAlpha(b) && !isDigit(b) && b != '_' && b != '-'
}

func scanQuoted(s string, i int, quote byte) int {
	n := len(s)
	for j := i + 1; j < n; j++ {
		if s[j] == '\\' && j+1 < n {
			j++
			continue
		}
		if s[j] == quote {
			if j-i <= 1 {
				return i
			}
			return j + 1
		}
	}
	return i
}

func scanURL(s string, i int) int {
	rest := s[i:]
	prefixLen := 0
	switch {
	case strings.HasPrefix(rest, "https://"):
		prefixLen = 8
	case strings.HasPrefix(rest, "http://"):
		prefixLen = 7
	case strings.HasPrefix(rest, "ssh://"):
		prefixLen = 6
	case strings.HasPrefix(rest, "ftp://"):
		prefixLen = 6
	default:
		return i
	}
	j := i + prefixLen
	for j < len(s) {
		c := s[j]
		if c <= ' ' || c == '"' || c == '\'' || c == '<' || c == '>' || c == ')' || c == ']' || c == '}' {
			break
		}
		j++
	}
	for j > i+prefixLen && (s[j-1] == '.' || s[j-1] == ',' || s[j-1] == ';') {
		j--
	}
	if j <= i+prefixLen {
		return i
	}
	return j
}

func scanISOTimestamp(s string, i int) int {
	// Minimum: YYYY-MM-DD HH:MM:SS (19 chars) or YYYY-MM-DDTHH:MM:SS
	if i+19 > len(s) {
		return i
	}
	if !(isDigit(s[i]) && isDigit(s[i+1]) && isDigit(s[i+2]) && isDigit(s[i+3]) &&
		s[i+4] == '-' && isDigit(s[i+5]) && isDigit(s[i+6]) &&
		s[i+7] == '-' && isDigit(s[i+8]) && isDigit(s[i+9]) &&
		(s[i+10] == 'T' || s[i+10] == ' ') &&
		isDigit(s[i+11]) && isDigit(s[i+12]) && s[i+13] == ':' &&
		isDigit(s[i+14]) && isDigit(s[i+15]) && s[i+16] == ':' &&
		isDigit(s[i+17]) && isDigit(s[i+18])) {
		return i
	}
	j := i + 19
	// Optional fractional seconds .123456
	if j < len(s) && (s[j] == '.' || s[j] == ',') {
		k := j + 1
		for k < len(s) && isDigit(s[k]) {
			k++
		}
		if k > j+1 {
			j = k
		}
	}
	// Optional timezone Z or +08:00 / -0700
	if j < len(s) && s[j] == 'Z' {
		j++
	} else if j+5 <= len(s) && (s[j] == '+' || s[j] == '-') && isDigit(s[j+1]) && isDigit(s[j+2]) {
		if j+6 <= len(s) && s[j+3] == ':' && isDigit(s[j+4]) && isDigit(s[j+5]) {
			j += 6
		} else if isDigit(s[j+3]) && isDigit(s[j+4]) {
			j += 5
		}
	}
	return j
}

func scanSyslogTimestamp(s string, i int) int {
	// "Dec  5 23:22:10" or "Dec 15 23:22:10" (15 chars)
	if i+15 > len(s) || !syslogMonths[s[i:i+3]] || s[i+3] != ' ' {
		return i
	}
	if !((s[i+4] == ' ' || isDigit(s[i+4])) && isDigit(s[i+5]) && s[i+6] == ' ') {
		return i
	}
	if isDigit(s[i+7]) && isDigit(s[i+8]) && s[i+9] == ':' &&
		isDigit(s[i+10]) && isDigit(s[i+11]) && s[i+12] == ':' &&
		isDigit(s[i+13]) && isDigit(s[i+14]) {
		return i + 15
	}
	return i
}

func isUUID(sub string) bool {
	if len(sub) != 36 {
		return false
	}
	for idx := 0; idx < 36; idx++ {
		switch idx {
		case 8, 13, 18, 23:
			if sub[idx] != '-' {
				return false
			}
		default:
			if !isHex(sub[idx]) {
				return false
			}
		}
	}
	return true
}

func isMAC(sub string) bool {
	if len(sub) != 17 {
		return false
	}
	sep := sub[2]
	if sep != ':' && sep != '-' {
		return false
	}
	for idx := 0; idx < 17; idx++ {
		if idx%3 == 2 {
			if sub[idx] != sep {
				return false
			}
		} else if !isHex(sub[idx]) {
			return false
		}
	}
	return true
}

func scanIPv4(s string, i int) int {
	j := i
	for octet := 0; octet < 4; octet++ {
		if octet > 0 {
			if j >= len(s) || s[j] != '.' {
				return i
			}
			j++
		}
		start := j
		val := 0
		for j < len(s) && isDigit(s[j]) && j-start < 3 {
			val = val*10 + int(s[j]-'0')
			j++
		}
		if j == start || val > 255 || (j < len(s) && isDigit(s[j])) {
			return i
		}
	}
	// Optional /CIDR or :port
	if j < len(s) && s[j] == '/' {
		k := j + 1
		val := 0
		for k < len(s) && isDigit(s[k]) && k-(j+1) < 2 {
			val = val*10 + int(s[k]-'0')
			k++
		}
		if k > j+1 && val <= 32 && (k == len(s) || !isDigit(s[k])) {
			j = k
		}
	} else if j < len(s) && s[j] == ':' {
		k := j + 1
		val := 0
		for k < len(s) && isDigit(s[k]) && k-(j+1) < 5 {
			val = val*10 + int(s[k]-'0')
			k++
		}
		if k > j+1 && val <= 65535 && (k == len(s) || !isDigit(s[k])) {
			j = k
		}
	}
	if j < len(s) && !isDelimAfter(s[j]) {
		return i
	}
	return j
}

func scanIPv6(s string, i int) int {
	j := i
	colons := 0
	hasDouble := false
	hexDigits := 0
	groupLen := 0
	for j < len(s) {
		c := s[j]
		if isHex(c) {
			groupLen++
			if groupLen > 4 {
				return i
			}
			hexDigits++
			j++
		} else if c == ':' {
			colons++
			if j+1 < len(s) && s[j+1] == ':' {
				if hasDouble {
					return i
				}
				hasDouble = true
				colons++
				j += 2
				groupLen = 0
				continue
			}
			groupLen = 0
			j++
		} else {
			break
		}
	}
	if colons < 2 || hexDigits == 0 {
		return i
	}
	// Avoid matching plain HH:MM:SS times (2 colons, no ::, all 2-digit decimal)
	if !hasDouble && colons == 2 && j-i == 8 {
		return i
	}
	// Optional /prefix
	if j < len(s) && s[j] == '/' {
		k := j + 1
		val := 0
		for k < len(s) && isDigit(s[k]) && k-(j+1) < 3 {
			val = val*10 + int(s[k]-'0')
			k++
		}
		if k > j+1 && val <= 128 && (k == len(s) || !isDigit(s[k])) {
			j = k
		}
	}
	if j < len(s) && !isDelimAfter(s[j]) {
		return i
	}
	return j
}

func scanUnixPath(s string, i int) int {
	j := i
	hasSlash := false
	hasWordChar := false
	for j < len(s) {
		c := s[j]
		if c == '/' {
			hasSlash = true
			j++
			continue
		}
		if isAlpha(c) || isDigit(c) || c == '.' || c == '_' || c == '-' || c == '~' || c == '+' || c == '@' {
			if isAlpha(c) || isDigit(c) {
				hasWordChar = true
			}
			j++
			continue
		}
		break
	}
	if !hasSlash || !hasWordChar {
		return i
	}
	for j > i+1 && (s[j-1] == '.' || s[j-1] == ',' || s[j-1] == ':') {
		j--
	}
	return j
}

func scanCLIFlag(s string, i int) int {
	j := i + 1
	if j < len(s) && s[j] == '-' {
		j++
	}
	if j >= len(s) || !isAlpha(s[j]) {
		return i
	}
	for j < len(s) && (isAlpha(s[j]) || isDigit(s[j]) || s[j] == '-' || s[j] == '_') {
		j++
	}
	if j < len(s) && s[j] != ' ' && s[j] != '\t' && s[j] != '=' && !isDelimAfter(s[j]) {
		return i
	}
	return j
}

func scanNetInterface(s string, i int) int {
	// Match common Linux/Cisco/Juniper interface patterns: eth0, ens192, enp0s3, bond0, vlan10, Gi0/1, Te1/0/1, Eth1/1, lo0
	j := i
	for j < len(s) && isAlpha(s[j]) {
		j++
	}
	prefix := strings.ToLower(s[i:j])
	switch prefix {
	case "eth", "ens", "enp", "eno", "em", "bond", "vlan", "br", "tun", "tap", "wg", "lo",
		"gi", "fa", "te", "xe", "ge", "et", "po", "hu", "fo":
	default:
		return i
	}
	if j >= len(s) || !isDigit(s[j]) {
		return i
	}
	for j < len(s) && (isDigit(s[j]) || s[j] == '/' || s[j] == '.' || s[j] == ':' || isAlpha(s[j])) {
		j++
	}
	if j < len(s) && !isDelimAfter(s[j]) {
		return i
	}
	return j
}

func scanNumberOrHex(s string, i int) int {
	j := i
	// 0x... hex literal
	if s[j] == '0' && j+2 < len(s) && (s[j+1] == 'x' || s[j+1] == 'X') && isHex(s[j+2]) {
		j += 2
		for j < len(s) && isHex(s[j]) {
			j++
		}
		if j < len(s) && !isDelimAfter(s[j]) {
			return i
		}
		return j
	}
	for j < len(s) && isDigit(s[j]) {
		j++
	}
	if j < len(s) && s[j] == '.' && j+1 < len(s) && isDigit(s[j+1]) {
		j++
		for j < len(s) && isDigit(s[j]) {
			j++
		}
	}
	// Optional common unit suffix: %, ms, s, us, ns, B, KB, MB, GB, TB, KiB, MiB, GiB
	if j < len(s) {
		switch {
		case s[j] == '%':
			j++
		case isAlpha(s[j]):
			uStart := j
			for j < len(s) && isAlpha(s[j]) && j-uStart < 4 {
				j++
			}
			unit := strings.ToLower(s[uStart:j])
			switch unit {
			case "b", "k", "m", "g", "t", "kb", "mb", "gb", "tb", "kib", "mib", "gib", "tib",
				"ms", "us", "ns", "s", "min", "h", "hz", "khz", "mhz", "ghz", "bps", "kbps", "mbps", "gbps":
			default:
				return i
			}
		}
	}
	if j < len(s) && !isDelimAfter(s[j]) {
		return i
	}
	return j
}
