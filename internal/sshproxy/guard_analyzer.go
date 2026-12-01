package sshproxy

import (
	"path"
	"regexp"
	"strings"
)

// This file implements a small, conservative shell command-line analyzer used
// by CommandGuard. It is NOT a full POSIX shell parser; it understands enough
// quoting, expansion, operators, wrappers and redirections to recognise the
// catastrophic commands listed below without relying on brittle regexes over
// the raw line.

const (
	ruleRmCritical  = "强制递归删除根目录或关键路径"
	ruleFindDelete  = "find 批量删除关键路径"
	ruleMvCritical  = "移动根目录或关键路径"
	ruleDiskWipe    = "格式化或擦除磁盘设备"
	ruleDDDevice    = "底层块设备覆盖 (dd)"
	ruleDevWrite    = "直接写入磁盘设备"
	ruleForkBomb    = "Fork 炸弹"
	rulePermissions = "递归修改关键路径权限或属主"
	rulePower       = "关机或重启指令"
	ruleFirewall    = "清空防火墙规则"

	// Appended to the rule name when the verdict relies on a partially known
	// line (e.g. after Tab completion whose result never crossed the input path).
	partialRuleSuffix = "（Tab 补全后无法确认完整路径，按高危处理）"

	maxAnalyzeDepth = 4
)

const (
	homeMark    = '\uE000' // unquoted ~, ~user, $HOME, ${HOME}
	unknownMark = '\uE001' // any other expansion whose value is unknowable locally

	// Synthetic absolute path used for the remote user's home directory. Its
	// parent is /home, so both "~" and "~/.." classify as critical.
	homeDirPath = "/home/~"
)

type shTokKind int

const (
	tokWord shTokKind = iota
	tokOp
	tokRedir
)

type shToken struct {
	kind shTokKind
	text string
	body string // heredoc body for "<<" / "<<-" redirections
}

type shRedir struct {
	op     string
	target string
	body   string
}

type shSegment struct {
	words  []string
	redirs []shRedir
	op     string // operator that terminated this segment ("" at end of input)
}

type guardVerdict struct {
	Hit        bool
	Rule       string
	Incomplete bool // shell would prompt for more input (PS2)
}

var (
	classicForkBombRe = regexp.MustCompile(`:\(\)\s*\{\s*:\s*\|\s*:\s*&\s*\}\s*;\s*:`)
	genericForkBombRe = regexp.MustCompile(`([A-Za-z_:.][\w:.-]*)\s*\(\)\s*\{\s*([A-Za-z_:.][\w:.-]*)\s*\|\s*([A-Za-z_:.][\w:.-]*)\s*&\s*;?\s*\}\s*;\s*([A-Za-z_:.][\w:.-]*)`)

	blockDevRe = regexp.MustCompile(`^/dev/(sd[a-z]|hd[a-z]|vd[a-z]|xvd[a-z]|nvme\d|mmcblk\d|md\d|dm-\d|mapper/|disk/|disk\d|rdisk\d)`)

	assignmentRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
)

var blockDevFamilies = []string{
	"/dev/sd", "/dev/hd", "/dev/vd", "/dev/xvd", "/dev/nvme", "/dev/mmcblk",
	"/dev/md", "/dev/dm-", "/dev/mapper/", "/dev/disk", "/dev/rdisk",
}

// Top-level directories whose *contents* are system-critical (rm -rf /usr/*).
var systemTopDirs = []string{
	"bin", "boot", "dev", "etc", "home", "lib", "lib32", "lib64", "libx32",
	"opt", "proc", "root", "run", "sbin", "srv", "sys", "usr", "var",
}

// Second-level directories considered critical when deleted themselves (/etc/ssh, /home/alice).
var criticalDepth2Parents = []string{"bin", "boot", "etc", "home", "lib", "lib32", "lib64", "libx32", "sbin", "usr"}

var criticalDepth2Exact = []string{"/var/lib"}

var shellNames = map[string]bool{"sh": true, "bash": true, "zsh": true, "dash": true, "ksh": true, "ash": true, "mksh": true, "fish": true}

// analyzeCommandLine inspects a submitted (possibly multi-line) command line.
// When partial is true, some text the user inserted (Tab completion, yank) is
// unknown, so path targets are treated as prefixes of what will actually run.
func analyzeCommandLine(line string, partial bool) guardVerdict {
	return analyzeDepth(line, partial, "", 0)
}

func analyzeDepth(line string, partial bool, cwd string, depth int) guardVerdict {
	return analyzeDepthIgnoring(line, partial, cwd, depth, nil)
}

func analyzeDepthIgnoring(line string, partial bool, cwd string, depth int, ignored map[string]bool) guardVerdict {
	if depth > maxAnalyzeDepth {
		return guardVerdict{}
	}
	if isForkBomb(line) && !ignored[ruleForkBomb] {
		return guardVerdict{Hit: true, Rule: ruleForkBomb}
	}
	toks, incomplete := lexShell(line)
	a := &analyzer{partial: partial, depth: depth, cwd: cwd, ignored: ignored}
	if rule, hit := a.run(toks); hit {
		if partial {
			rule += partialRuleSuffix
		}
		return guardVerdict{Hit: true, Rule: rule, Incomplete: incomplete}
	}
	return guardVerdict{Incomplete: incomplete}
}

func isForkBomb(line string) bool {
	if classicForkBombRe.MatchString(line) {
		return true
	}
	for _, m := range genericForkBombRe.FindAllStringSubmatch(line, -1) {
		if m[1] == m[2] && m[1] == m[3] && m[1] == m[4] {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Lexer
// ---------------------------------------------------------------------------

type pendingHeredoc struct {
	tokIdx    int
	delim     string
	stripTabs bool
}

func isWordBreak(r rune) bool {
	switch r {
	case ' ', '\t', '\n', ';', '&', '|', '(', ')', '<', '>':
		return true
	}
	return false
}

func isNameStart(r rune) bool {
	return r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
}

func isNameChar(r rune) bool {
	return isNameStart(r) || (r >= '0' && r <= '9')
}

func isUserChar(r rune) bool {
	return isNameChar(r) || r == '-' || r == '.'
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// lexShell tokenizes a shell command line. incomplete reports that an
// interactive shell would wait for more input (unclosed quote, trailing
// backslash or operator, missing heredoc terminator).
func lexShell(s string) (toks []shToken, incomplete bool) {
	rs := []rune(s)
	n := len(rs)
	var b strings.Builder
	inWord := false
	expectDelim := false
	stripTabs := false
	var heredocs []pendingHeredoc

	flush := func() {
		if !inWord {
			return
		}
		text := b.String()
		b.Reset()
		inWord = false
		if expectDelim {
			heredocs = append(heredocs, pendingHeredoc{tokIdx: len(toks) - 1, delim: text, stripTabs: stripTabs})
			expectDelim = false
		}
		toks = append(toks, shToken{kind: tokWord, text: text})
	}

	for i := 0; i < n; i++ {
		c := rs[i]
		switch {
		case c == '\\':
			if i+1 >= n {
				return toks, true
			}
			if rs[i+1] != '\n' {
				b.WriteRune(rs[i+1])
				inWord = true
			}
			i++
		case c == '\'':
			j := i + 1
			for j < n && rs[j] != '\'' {
				j++
			}
			if j >= n {
				return toks, true
			}
			b.WriteString(string(rs[i+1 : j]))
			inWord = true
			i = j
		case c == '"':
			inWord = true
			j := i + 1
			closed := false
			for j < n {
				d := rs[j]
				if d == '"' {
					closed = true
					break
				}
				if d == '\\' && j+1 < n && strings.ContainsRune("$`\"\\\n", rs[j+1]) {
					if rs[j+1] != '\n' {
						b.WriteRune(rs[j+1])
					}
					j += 2
					continue
				}
				if d == '$' || d == '`' {
					nj, ok := lexExpansion(rs, j, &b, true)
					if !ok {
						return toks, true
					}
					j = nj
					continue
				}
				b.WriteRune(d)
				j++
			}
			if !closed {
				return toks, true
			}
			i = j
		case c == '$' || c == '`':
			nj, ok := lexExpansion(rs, i, &b, false)
			if !ok {
				return toks, true
			}
			inWord = true
			i = nj - 1
		case c == '~' && !inWord:
			j := i + 1
			for j < n && isUserChar(rs[j]) {
				j++
			}
			if j == n || rs[j] == '/' || isWordBreak(rs[j]) {
				b.WriteRune(homeMark)
				i = j - 1
			} else {
				b.WriteRune(c)
			}
			inWord = true
		case c == '#' && !inWord:
			for i+1 < n && rs[i+1] != '\n' {
				i++
			}
		case c == ' ' || c == '\t':
			flush()
		case c == '\n':
			flush()
			toks = append(toks, shToken{kind: tokOp, text: "\n"})
			if len(heredocs) > 0 {
				next, ok := readHeredocBodies(rs, i+1, heredocs, toks)
				if !ok {
					return toks, true
				}
				heredocs = nil
				i = next - 1
			}
		case c == '&' && i+1 < n && rs[i+1] == '>':
			flush()
			op := "&>"
			i++
			if i+1 < n && rs[i+1] == '>' {
				op = "&>>"
				i++
			}
			toks = append(toks, shToken{kind: tokRedir, text: op})
		case c == ';' || c == '&' || c == '|' || c == '(' || c == ')':
			flush()
			op := string(c)
			if i+1 < n {
				switch two := string(rs[i : i+2]); two {
				case "&&", "||", ";;", "|&":
					op = two
					i++
				}
			}
			toks = append(toks, shToken{kind: tokOp, text: op})
		case c == '>' || c == '<':
			if inWord && isAllDigits(b.String()) {
				b.Reset()
				inWord = false
			} else {
				flush()
			}
			op := string(c)
			if i+1 < n {
				next := rs[i+1]
				switch {
				case c == '>' && (next == '>' || next == '|' || next == '&'):
					op += string(next)
					i++
				case c == '<' && next == '<':
					op = "<<"
					i++
					if i+1 < n && (rs[i+1] == '<' || rs[i+1] == '-') {
						op += string(rs[i+1])
						i++
					}
				case c == '<' && (next == '&' || next == '>'):
					op += string(next)
					i++
				}
			}
			toks = append(toks, shToken{kind: tokRedir, text: op})
			if op == "<<" || op == "<<-" {
				expectDelim = true
				stripTabs = op == "<<-"
			}
		default:
			b.WriteRune(c)
			inWord = true
		}
	}
	flush()
	if len(heredocs) > 0 || expectDelim {
		return toks, true
	}
	for k := len(toks) - 1; k >= 0; k-- {
		t := toks[k]
		if t.kind == tokOp && t.text == "\n" {
			continue
		}
		if t.kind == tokOp && (t.text == "|" || t.text == "&&" || t.text == "||" || t.text == "|&") {
			return toks, true
		}
		if t.kind == tokRedir {
			return toks, true
		}
		break
	}
	return toks, false
}

// lexExpansion handles $..., ${...}, $(...), $'...' and `...` starting at rs[i].
// It writes homeMark for $HOME/${HOME}, unknownMark for any other expansion,
// or a literal '$'. Returns the index right after the expansion.
func lexExpansion(rs []rune, i int, b *strings.Builder, inDouble bool) (int, bool) {
	n := len(rs)
	if rs[i] == '`' {
		for j := i + 1; j < n; j++ {
			if rs[j] == '\\' {
				j++
				continue
			}
			if rs[j] == '`' {
				b.WriteRune(unknownMark)
				return j + 1, true
			}
		}
		return n, false
	}
	if i+1 >= n {
		b.WriteRune('$')
		return i + 1, true
	}
	switch next := rs[i+1]; {
	case next == '(':
		depth := 0
		for j := i + 1; j < n; j++ {
			switch rs[j] {
			case '\\':
				j++
			case '(':
				depth++
			case ')':
				depth--
				if depth == 0 {
					b.WriteRune(unknownMark)
					return j + 1, true
				}
			}
		}
		return n, false
	case next == '{':
		for j := i + 2; j < n; j++ {
			if rs[j] == '}' {
				if string(rs[i+2:j]) == "HOME" {
					b.WriteRune(homeMark)
				} else {
					b.WriteRune(unknownMark)
				}
				return j + 1, true
			}
		}
		return n, false
	case next == '\'' && !inDouble:
		for j := i + 2; j < n; j++ {
			if rs[j] == '\\' {
				j++
				continue
			}
			if rs[j] == '\'' {
				body := string(rs[i+2 : j])
				if strings.ContainsRune(body, '\\') {
					b.WriteRune(unknownMark)
				} else {
					b.WriteString(body)
				}
				return j + 1, true
			}
		}
		return n, false
	case isNameStart(next):
		j := i + 1
		for j < n && isNameChar(rs[j]) {
			j++
		}
		if string(rs[i+1:j]) == "HOME" {
			b.WriteRune(homeMark)
		} else {
			b.WriteRune(unknownMark)
		}
		return j, true
	case strings.ContainsRune("@*#?$!-0123456789", next):
		b.WriteRune(unknownMark)
		return i + 2, true
	default:
		b.WriteRune('$')
		return i + 1, true
	}
}

// readHeredocBodies consumes heredoc bodies starting at rs[start] and stores
// each body on its redirection token. Returns the index after the last
// terminator line, or ok=false when a terminator has not been typed yet.
func readHeredocBodies(rs []rune, start int, docs []pendingHeredoc, toks []shToken) (int, bool) {
	pos := start
	n := len(rs)
	for _, d := range docs {
		var body strings.Builder
		found := false
		for pos < n {
			end := pos
			for end < n && rs[end] != '\n' {
				end++
			}
			line := string(rs[pos:end])
			cmp := line
			if d.stripTabs {
				cmp = strings.TrimLeft(line, "\t")
			}
			if end < n {
				pos = end + 1
			} else {
				pos = end
			}
			if cmp == d.delim {
				found = true
				break
			}
			body.WriteString(line)
			body.WriteByte('\n')
		}
		if !found {
			return pos, false
		}
		if d.tokIdx >= 0 && d.tokIdx < len(toks) {
			toks[d.tokIdx].body = body.String()
		}
	}
	return pos, true
}

// ---------------------------------------------------------------------------
// Analyzer
// ---------------------------------------------------------------------------

type analyzer struct {
	partial bool
	depth   int
	cwd     string // "" when unknown
	ignored map[string]bool
}

func splitSegments(toks []shToken) []shSegment {
	var segs []shSegment
	var cur shSegment
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		switch t.kind {
		case tokOp:
			cur.op = t.text
			segs = append(segs, cur)
			cur = shSegment{}
		case tokRedir:
			r := shRedir{op: t.text, body: t.body}
			if i+1 < len(toks) && toks[i+1].kind == tokWord {
				r.target = toks[i+1].text
				i++
			}
			cur.redirs = append(cur.redirs, r)
		default:
			cur.words = append(cur.words, t.text)
		}
	}
	segs = append(segs, cur)
	return segs
}

func (a *analyzer) run(toks []shToken) (string, bool) {
	var cwdStack []string
	for _, seg := range splitSegments(toks) {
		if rule, hit := a.checkSegment(seg); hit && !a.ignored[rule] {
			return rule, true
		}
		switch seg.op {
		case "(":
			cwdStack = append(cwdStack, a.cwd)
		case ")":
			if len(cwdStack) > 0 {
				a.cwd = cwdStack[len(cwdStack)-1]
				cwdStack = cwdStack[:len(cwdStack)-1]
			}
		}
	}
	return "", false
}

var shellKeywords = map[string]bool{
	"!": true, "{": true, "}": true, "if": true, "then": true, "else": true, "elif": true,
	"fi": true, "do": true, "done": true, "while": true, "until": true, "coproc": true,
}

func (a *analyzer) checkSegment(seg shSegment) (string, bool) {
	for _, r := range seg.redirs {
		switch r.op {
		case ">", ">>", ">|", "&>", "&>>", "<>":
			if a.isBlockDevice(r.target) && !a.ignored[ruleDevWrite] {
				return ruleDevWrite, true
			}
		}
	}
	args := seg.words
	// Strip leading keywords and variable assignments.
	for len(args) > 0 {
		if shellKeywords[args[0]] || assignmentRe.MatchString(args[0]) {
			args = args[1:]
			continue
		}
		if args[0] == "time" {
			args = args[1:]
			if len(args) > 0 && args[0] == "-p" {
				args = args[1:]
			}
			continue
		}
		break
	}
	if len(args) == 0 {
		return "", false
	}
	if args[0] == "for" || args[0] == "case" || args[0] == "select" || args[0] == "function" {
		return "", false
	}
	return a.checkCommand(args, seg.redirs)
}

func commandName(w string) string {
	if strings.ContainsAny(w, string([]rune{unknownMark, homeMark})) {
		return ""
	}
	return path.Base(w)
}

// skipOptions skips leading option words. valueOpts lists options that consume
// the next word. Returns the index of the first non-option word.
func skipOptions(args []string, start int, valueOpts map[string]bool) int {
	i := start
	for i < len(args) {
		a := args[i]
		if a == "--" {
			return i + 1
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			return i
		}
		if valueOpts[a] {
			i += 2
			continue
		}
		i++
	}
	return i
}

var (
	sudoValueOpts    = map[string]bool{"-u": true, "-g": true, "-h": true, "-p": true, "-C": true, "-r": true, "-t": true, "-U": true, "-D": true, "-T": true, "-R": true, "--user": true, "--group": true, "--host": true, "--prompt": true, "--chdir": true, "--role": true, "--type": true, "--other-user": true, "--close-from": true, "--command-timeout": true, "--chroot": true}
	doasValueOpts    = map[string]bool{"-u": true, "-C": true}
	envValueOpts     = map[string]bool{"-u": true, "-C": true, "-S": true, "--unset": true, "--chdir": true, "--split-string": true}
	niceValueOpts    = map[string]bool{"-n": true, "--adjustment": true}
	ioniceValueOpts  = map[string]bool{"-c": true, "-n": true, "-p": true, "-P": true, "-u": true, "--class": true, "--classdata": true}
	timeoutValueOpts = map[string]bool{"-s": true, "-k": true, "--signal": true, "--kill-after": true}
	execValueOpts    = map[string]bool{"-a": true}
)

func (a *analyzer) checkCommand(args []string, redirs []shRedir) (string, bool) {
	name := commandName(args[0])
	switch name {
	case "sudo", "doas", "env", "nohup", "nice", "ionice", "timeout", "stdbuf", "command", "builtin", "exec", "busybox", "xargs":
		rest := a.unwrap(name, args)
		if rest == nil {
			return "", false
		}
		return a.checkCommand(rest, redirs)
	case "su":
		for i := 1; i < len(args); i++ {
			if (args[i] == "-c" || args[i] == "--command") && i+1 < len(args) {
				return a.recurse(args[i+1])
			}
			if strings.HasPrefix(args[i], "--command=") {
				return a.recurse(strings.TrimPrefix(args[i], "--command="))
			}
		}
		return "", false
	case "eval":
		return a.recurse(strings.Join(args[1:], " "))
	case "cd", "pushd":
		a.updateCwd(args)
		return "", false
	}
	if shellNames[name] {
		return a.checkShell(args, redirs)
	}
	if strings.HasPrefix(name, "mkfs") {
		return ruleDiskWipe, true
	}
	switch name {
	case "rm":
		return a.checkRm(args)
	case "find":
		return a.checkFind(args)
	case "mv":
		return a.checkMv(args)
	case "chmod", "chown", "chgrp":
		return a.checkPerm(name, args)
	case "dd":
		for _, w := range args[1:] {
			if strings.HasPrefix(w, "of=") && a.isBlockDevice(strings.TrimPrefix(w, "of=")) {
				return ruleDDDevice, true
			}
		}
	case "tee":
		for _, w := range args[skipOptions(args, 1, nil):] {
			if a.isBlockDevice(w) {
				return ruleDevWrite, true
			}
		}
	case "wipefs", "blkdiscard", "shred", "mkswap":
		for _, w := range args[1:] {
			if a.isBlockDevice(w) {
				return ruleDiskWipe, true
			}
		}
	case "sgdisk":
		for _, w := range args[1:] {
			if w == "-Z" || w == "--zap-all" || w == "-o" || w == "--clear" {
				return ruleDiskWipe, true
			}
		}
	case "parted":
		for _, w := range args[1:] {
			if w == "mklabel" || w == "mktable" {
				return ruleDiskWipe, true
			}
		}
	case "shutdown", "reboot", "poweroff", "halt":
		for _, w := range args[1:] {
			if w == "--help" || (name == "shutdown" && (w == "-c" || w == "--show")) {
				return "", false
			}
		}
		return rulePower, true
	case "init", "telinit":
		if i := skipOptions(args, 1, nil); i < len(args) && (args[i] == "0" || args[i] == "6") {
			return rulePower, true
		}
	case "systemctl":
		if i := skipOptions(args, 1, map[string]bool{"-H": true, "-M": true, "--host": true, "--machine": true}); i < len(args) {
			switch args[i] {
			case "reboot", "poweroff", "halt", "kexec", "soft-reboot":
				return rulePower, true
			}
		}
	case "iptables", "ip6tables", "iptables-legacy", "ip6tables-legacy", "iptables-nft", "ip6tables-nft":
		for _, w := range args[1:] {
			if w == "--flush" || (strings.HasPrefix(w, "-") && !strings.HasPrefix(w, "--") && strings.ContainsRune(w[1:], 'F')) {
				return ruleFirewall, true
			}
		}
	case "nft":
		for i := 1; i+1 < len(args); i++ {
			if args[i] == "flush" && args[i+1] == "ruleset" {
				return ruleFirewall, true
			}
		}
	}
	return "", false
}

// unwrap returns the wrapped command of a wrapper such as sudo/env/nohup, or
// nil when the wrapper does not execute a further command.
func (a *analyzer) unwrap(name string, args []string) []string {
	var i int
	switch name {
	case "sudo":
		i = skipOptions(args, 1, sudoValueOpts)
	case "doas":
		i = skipOptions(args, 1, doasValueOpts)
	case "env":
		i = skipOptions(args, 1, envValueOpts)
		for i < len(args) && assignmentRe.MatchString(args[i]) {
			i++
		}
	case "nice":
		i = skipOptions(args, 1, niceValueOpts)
	case "ionice":
		i = skipOptions(args, 1, ioniceValueOpts)
	case "timeout":
		i = skipOptions(args, 1, timeoutValueOpts)
		i++ // DURATION
	case "exec":
		i = skipOptions(args, 1, execValueOpts)
	case "command":
		for _, w := range args[1:] {
			if w == "-v" || w == "-V" {
				return nil
			}
		}
		i = skipOptions(args, 1, nil)
	case "xargs":
		i = skipOptions(args, 1, map[string]bool{"-I": true, "-L": true, "-n": true, "-P": true, "-s": true, "-d": true, "-E": true, "-a": true})
	default: // nohup, stdbuf, builtin, busybox
		i = skipOptions(args, 1, nil)
	}
	if i >= len(args) {
		return nil
	}
	return args[i:]
}

func (a *analyzer) recurse(script string) (string, bool) {
	v := analyzeDepthIgnoring(script, a.partial, a.cwd, a.depth+1, a.ignored)
	if !v.Hit {
		return "", false
	}
	return strings.TrimSuffix(v.Rule, partialRuleSuffix), true
}

func (a *analyzer) checkShell(args []string, redirs []shRedir) (string, bool) {
	for i := 1; i < len(args); i++ {
		w := args[i]
		if w == "--" {
			break
		}
		if !strings.HasPrefix(w, "-") || strings.HasPrefix(w, "--") {
			if strings.HasPrefix(w, "--") {
				continue
			}
			break // script file argument
		}
		if strings.ContainsRune(w[1:], 'c') {
			// First non-option argument after -c is the command string.
			for j := i + 1; j < len(args); j++ {
				if !strings.HasPrefix(args[j], "-") {
					return a.recurse(args[j])
				}
			}
			return "", false
		}
	}
	for _, r := range redirs {
		if (r.op == "<<" || r.op == "<<-") && r.body != "" {
			return a.recurse(r.body)
		}
		if r.op == "<<<" && r.target != "" {
			return a.recurse(r.target)
		}
	}
	return "", false
}

func (a *analyzer) updateCwd(args []string) {
	i := skipOptions(args, 1, nil)
	if i >= len(args) {
		a.cwd = homeDirPath
		return
	}
	if args[i] == "-" {
		a.cwd = ""
		return
	}
	if p, ok := a.resolve(args[i], a.partial); ok {
		a.cwd = p
	} else {
		a.cwd = ""
	}
}

// resolve converts a lexed word into a cleaned absolute path. When partial is
// set, the word is treated as a prefix of the real path (trailing glob).
func (a *analyzer) resolve(w string, partial bool) (string, bool) {
	if w == "" || strings.ContainsRune(w, unknownMark) {
		return "", false
	}
	if strings.HasPrefix(w, string(homeMark)) {
		w = homeDirPath + strings.TrimPrefix(w, string(homeMark))
	}
	if strings.ContainsRune(w, homeMark) {
		return "", false
	}
	if partial {
		w += "*"
	}
	if !strings.HasPrefix(w, "/") {
		if a.cwd == "" {
			return "", false
		}
		w = a.cwd + "/" + w
	}
	return path.Clean(w), true
}

func isAllGlob(elem string) bool {
	if elem == ".*" {
		return true
	}
	if elem == "" {
		return false
	}
	return strings.Trim(elem, "*") == ""
}

func globMatchAny(pattern string, names []string) bool {
	for _, n := range names {
		if ok, _ := path.Match(pattern, n); ok {
			return true
		}
	}
	return false
}

func pathElems(p string) []string {
	p = strings.TrimPrefix(p, "/")
	if p == "" {
		return nil
	}
	return strings.Split(p, "/")
}

// dirIsCritical reports whether deleting/moving the directory p itself is catastrophic.
func dirIsCritical(p string) bool {
	elems := pathElems(p)
	switch len(elems) {
	case 0:
		return true
	case 1:
		return true
	case 2:
		if globMatchAny(elems[0], criticalDepth2Parents) {
			return true
		}
		for _, ex := range criticalDepth2Exact {
			if ok, _ := path.Match(p, ex); ok {
				return true
			}
		}
	}
	return false
}

// contentsAreCritical reports whether wiping everything inside dir is catastrophic.
func contentsAreCritical(dir string) bool {
	elems := pathElems(dir)
	switch len(elems) {
	case 0:
		return true
	case 1:
		return globMatchAny(elems[0], systemTopDirs)
	case 2:
		if globMatchAny(elems[0], []string{"usr", "home"}) {
			return true
		}
		for _, ex := range criticalDepth2Exact {
			if ok, _ := path.Match(dir, ex); ok {
				return true
			}
		}
	}
	return false
}

func isCriticalPath(p string) bool {
	elems := pathElems(p)
	if n := len(elems); n > 0 && isAllGlob(elems[n-1]) {
		return contentsAreCritical("/" + strings.Join(elems[:n-1], "/"))
	}
	return dirIsCritical(p)
}

func (a *analyzer) isCriticalTarget(w string) bool {
	p, ok := a.resolve(w, a.partial)
	return ok && isCriticalPath(p)
}

func (a *analyzer) isBlockDevice(w string) bool {
	if w == "" || strings.ContainsAny(w, string([]rune{unknownMark, homeMark})) {
		return false
	}
	p := w
	if strings.HasPrefix(p, "/") {
		p = path.Clean(p)
	}
	if blockDevRe.MatchString(p) {
		return true
	}
	if a.partial && strings.HasPrefix(w, "/dev/") {
		if w == "/dev/" {
			return true
		}
		for _, fam := range blockDevFamilies {
			if strings.HasPrefix(fam, w) {
				return true
			}
		}
	}
	return false
}

func (a *analyzer) checkRm(args []string) (string, bool) {
	recursive, noPreserve := false, false
	var targets []string
	endOpts := false
	for _, w := range args[1:] {
		switch {
		case !endOpts && w == "--":
			endOpts = true
		case !endOpts && strings.HasPrefix(w, "--"):
			switch w {
			case "--recursive":
				recursive = true
			case "--no-preserve-root":
				noPreserve = true
			}
		case !endOpts && strings.HasPrefix(w, "-") && len(w) > 1:
			if strings.ContainsAny(w[1:], "rR") {
				recursive = true
			}
		default:
			targets = append(targets, w)
		}
	}
	if noPreserve {
		return ruleRmCritical, true
	}
	if !recursive {
		return "", false
	}
	for _, t := range targets {
		if a.isCriticalTarget(t) {
			return ruleRmCritical, true
		}
	}
	return "", false
}

var findFilterPredicates = map[string]bool{
	"-name": true, "-iname": true, "-path": true, "-ipath": true, "-wholename": true, "-iwholename": true,
	"-regex": true, "-iregex": true, "-lname": true, "-ilname": true, "-inum": true, "-samefile": true,
}

func (a *analyzer) checkFind(args []string) (string, bool) {
	i := 1
	for i < len(args) {
		w := args[i]
		if w == "-H" || w == "-L" || w == "-P" || strings.HasPrefix(w, "-O") {
			i++
			continue
		}
		if w == "-D" {
			i += 2
			continue
		}
		break
	}
	var starts []string
	for i < len(args) && !strings.HasPrefix(args[i], "-") && args[i] != "(" && args[i] != "!" {
		starts = append(starts, args[i])
		i++
	}
	deletes, filtered := false, false
	for j := i; j < len(args); j++ {
		w := args[j]
		if findFilterPredicates[w] {
			filtered = true
		}
		if w == "-delete" {
			deletes = true
		}
		if (w == "-exec" || w == "-execdir" || w == "-ok" || w == "-okdir") && j+1 < len(args) {
			switch commandName(args[j+1]) {
			case "rm", "shred", "unlink":
				deletes = true
			}
		}
	}
	if !deletes || filtered {
		return "", false
	}
	for _, s := range starts {
		p, ok := a.resolve(s, a.partial)
		if ok && (len(pathElems(p)) <= 1 || p == homeDirPath || isCriticalPath(p)) {
			return ruleFindDelete, true
		}
	}
	return "", false
}

func (a *analyzer) checkMv(args []string) (string, bool) {
	var operands []string
	hasTargetDir := false
	endOpts := false
	for i := 1; i < len(args); i++ {
		w := args[i]
		switch {
		case !endOpts && w == "--":
			endOpts = true
		case !endOpts && (w == "-t" || w == "--target-directory" || w == "-S" || w == "--suffix"):
			if w == "-t" || w == "--target-directory" {
				hasTargetDir = true
			}
			i++
		case !endOpts && strings.HasPrefix(w, "--target-directory="):
			hasTargetDir = true
		case !endOpts && strings.HasPrefix(w, "-") && len(w) > 1:
		default:
			operands = append(operands, w)
		}
	}
	sources := operands
	if !hasTargetDir && len(operands) > 0 {
		sources = operands[:len(operands)-1]
	}
	for _, s := range sources {
		p, ok := a.resolve(s, a.partial)
		if !ok {
			continue
		}
		elems := pathElems(p)
		// mv /, mv /etc, mv /* ...; mv /usr/* ...; mv ~ or /home/alice
		if len(elems) <= 1 ||
			(isAllGlob(elems[len(elems)-1]) && isCriticalPath(p)) ||
			(len(elems) == 2 && elems[0] == "home") {
			return ruleMvCritical, true
		}
	}
	return "", false
}

func (a *analyzer) checkPerm(name string, args []string) (string, bool) {
	recursive := false
	var operands []string
	endOpts := false
	for _, w := range args[1:] {
		switch {
		case !endOpts && w == "--":
			endOpts = true
		case !endOpts && strings.HasPrefix(w, "--"):
			if w == "--recursive" {
				recursive = true
			}
			if strings.HasPrefix(w, "--reference=") {
				operands = append(operands, "") // placeholder for mode/owner
			}
		case !endOpts && strings.HasPrefix(w, "-") && len(w) > 1 && !(name == "chmod" && len(operands) == 0 && isSymbolicModeFlag(w)):
			if strings.ContainsRune(w[1:], 'R') {
				recursive = true
			}
		default:
			operands = append(operands, w)
		}
	}
	if len(operands) < 2 {
		return "", false
	}
	for _, t := range operands[1:] {
		p, ok := a.resolve(t, a.partial)
		if !ok {
			continue
		}
		if p == "/" || (recursive && isCriticalPath(p)) {
			return rulePermissions, true
		}
	}
	return "", false
}

// isSymbolicModeFlag reports whether a "-..." word is a chmod symbolic mode like -x or -rw.
func isSymbolicModeFlag(w string) bool {
	if len(w) < 2 {
		return false
	}
	for _, r := range w[1:] {
		if !strings.ContainsRune("rwxXst", r) {
			return false
		}
	}
	return true
}
