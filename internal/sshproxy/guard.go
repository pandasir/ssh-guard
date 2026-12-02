package sshproxy

import (
	"bytes"
	"sync"
	"unicode/utf8"
)

// CommandGuard is a best-effort "fat finger" protection layer. It mirrors the
// remote shell's readline buffer from the raw keystrokes the user sends,
// and on Enter analyzes the reconstructed command line for catastrophic
// operations (see guard_analyzer.go).
//
// It is NOT a security boundary: anything whose effect only exists on the
// remote side (history recall, aliases, functions, scripts, variables) cannot
// be seen from the input stream. Known limitations are handled conservatively:
//   - Tab completion / yank insert unknown text: targets are treated as
//     prefixes of the real path ("partial" mode).
//   - History recall / undo replace the line with unknown text: the line is
//     not checked.
//   - Full-screen programs (alternate screen: vim, less, top...) suspend the
//     guard so their keystrokes are never misinterpreted or interrupted.
type CommandGuard struct {
	mu      sync.Mutex
	enabled bool
	policy  *guardPolicy

	line    []rune
	cur     int
	pending string // previous continuation lines (each terminated by '\n')

	partial   bool // unknown text was inserted (Tab, Ctrl+Y, Alt+.)
	unknown   bool // whole line replaced by unknown text (history, undo) or overflow
	inPaste   bool // inside bracketed paste (ESC[200~ ... ESC[201~)
	altScreen bool

	esc     escState
	escBuf  []byte
	utf8Buf []byte
	outTail []byte
}

// GuardResult describes how a chunk of user input should be handled.
type GuardResult struct {
	// Forward is the number of leading input bytes that are safe to send to
	// the remote side. When Blocked is false it always equals len(input).
	Forward    int
	Blocked    bool
	Rule       string
	Command    string
	Confirm    bool
	RuleIDs    []string
	Submission byte
}

type escState uint8

const (
	escNone escState = iota
	escStart
	escCSI
	escSS3
	escOSC
	escOSCEsc
)

const (
	maxGuardLineRunes  = 16 * 1024
	maxGuardPendingLen = 64 * 1024
	maxEscBuf          = 32
)

var (
	altScreenEnter = [][]byte{[]byte("\x1b[?1049h"), []byte("\x1b[?1047h"), []byte("\x1b[?47h")}
	altScreenExit  = [][]byte{[]byte("\x1b[?1049l"), []byte("\x1b[?1047l"), []byte("\x1b[?47l")}
)

func NewCommandGuard(enabled bool) *CommandGuard {
	return &CommandGuard{enabled: enabled}
}

// Feed processes raw terminal input bytes typed or pasted by the user.
func (g *CommandGuard) Feed(data []byte) GuardResult {
	if g == nil || !g.enabled {
		return GuardResult{Forward: len(data)}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.altScreen {
		return GuardResult{Forward: len(data)}
	}

	safeEnd := 0
	for i := 0; i < len(data); i++ {
		b := data[i]

		if g.esc != escNone {
			g.feedEscape(b)
			continue
		}
		if len(g.utf8Buf) > 0 || b >= utf8.RuneSelf {
			g.utf8Buf = append(g.utf8Buf, b)
			if !utf8.FullRune(g.utf8Buf) {
				if len(g.utf8Buf) >= utf8.UTFMax {
					g.utf8Buf = g.utf8Buf[:0]
				}
				continue
			}
			r, _ := utf8.DecodeRune(g.utf8Buf)
			g.utf8Buf = g.utf8Buf[:0]
			if r != utf8.RuneError {
				g.insert(r)
			}
			continue
		}
		if b == 0x1b {
			g.esc = escStart
			g.escBuf = g.escBuf[:0]
			continue
		}

		if g.inPaste {
			switch {
			case b == '\r' || b == '\n':
				g.insert('\n')
			case b == '\t' || b >= 0x20:
				g.insert(rune(b))
			}
			continue
		}

		switch b {
		case '\r', '\n':
			if res, blocked := g.submit(); blocked {
				res.Forward = safeEnd
				if res.Confirm {
					res.Forward = i
					res.Submission = b
				}
				g.resetLocked()
				return res
			}
			if g.pending == "" {
				safeEnd = i + 1
			}
		case 0x01: // Ctrl+A
			g.cur = 0
		case 0x02: // Ctrl+B
			g.moveLeft()
		case 0x03: // Ctrl+C
			g.resetLocked()
		case 0x04: // Ctrl+D
			if g.cur < len(g.line) {
				g.line = append(g.line[:g.cur], g.line[g.cur+1:]...)
			}
		case 0x05: // Ctrl+E
			g.cur = len(g.line)
		case 0x06: // Ctrl+F
			g.moveRight()
		case 0x08, 0x7f: // Backspace
			if g.cur > 0 {
				g.line = append(g.line[:g.cur-1], g.line[g.cur:]...)
				g.cur--
			}
		case 0x09: // Tab completion inserts text we never see
			g.partial = true
		case 0x0b: // Ctrl+K
			g.line = g.line[:g.cur]
		case 0x0e, 0x10, 0x12, 0x13: // Ctrl+N, Ctrl+P, Ctrl+R, Ctrl+S: history
			g.unknown = true
		case 0x14: // Ctrl+T transpose
			g.transpose()
		case 0x15: // Ctrl+U
			g.line = append(g.line[:0], g.line[g.cur:]...)
			g.cur = 0
		case 0x17: // Ctrl+W
			g.killWordBack(true)
		case 0x19: // Ctrl+Y yank
			g.partial = true
		case 0x1f: // Ctrl+_ undo
			g.unknown = true
		default:
			if b >= 0x20 {
				g.insert(rune(b))
			}
		}
	}
	return GuardResult{Forward: len(data)}
}

// ObserveOutput watches remote PTY output for alternate-screen switches so the
// guard is suspended while a full-screen program (vim, less, top...) runs.
func (g *CommandGuard) ObserveOutput(data []byte) {
	if g == nil || len(data) == 0 {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()

	buf := data
	if len(g.outTail) > 0 {
		buf = append(append(make([]byte, 0, len(g.outTail)+len(data)), g.outTail...), data...)
	}
	lastEnter, lastExit := -1, -1
	for _, m := range altScreenEnter {
		if idx := bytes.LastIndex(buf, m); idx > lastEnter {
			lastEnter = idx
		}
	}
	for _, m := range altScreenExit {
		if idx := bytes.LastIndex(buf, m); idx > lastExit {
			lastExit = idx
		}
	}
	switch {
	case lastEnter > lastExit:
		if !g.altScreen {
			g.altScreen = true
			g.resetLocked()
		}
	case lastExit > lastEnter:
		if g.altScreen {
			g.altScreen = false
			g.resetLocked()
		}
	}

	const keep = 7 // len("\x1b[?1049") - enough to stitch a split marker
	if len(buf) > keep {
		buf = buf[len(buf)-keep:]
	}
	g.outTail = append(g.outTail[:0], buf...)
}

// submit evaluates the current line on Enter.
func (g *CommandGuard) submit() (GuardResult, bool) {
	full := g.pending + string(g.line)
	if g.unknown {
		g.resetLocked()
		return GuardResult{}, false
	}
	if bytesTrimSpaceString(full) == "" {
		g.resetLocked()
		return GuardResult{}, false
	}
	if g.policy != nil {
		matches, incomplete := g.policy.match(full, g.partial)
		if len(matches) != 0 {
			selected := matches[0]
			ids := make([]string, 0, len(matches))
			for _, rule := range matches {
				ids = append(ids, rule.id)
				if rule.action == "block" {
					selected = rule
				}
			}
			return GuardResult{Blocked: true, Confirm: selected.action == "confirm", Rule: selected.name, RuleIDs: ids, Command: bytesTrimSpaceString(full)}, true
		}
		if incomplete {
			if len(full) >= maxGuardPendingLen {
				g.resetLocked()
				return GuardResult{}, false
			}
			g.pending = full + "\n"
			g.line = g.line[:0]
			g.cur = 0
			return GuardResult{}, false
		}
		g.resetLocked()
		return GuardResult{}, false
	}
	v := analyzeCommandLine(full, g.partial)
	if v.Hit {
		return GuardResult{Blocked: true, Rule: v.Rule, Command: bytesTrimSpaceString(full)}, true
	}
	if v.Incomplete {
		if len(full) >= maxGuardPendingLen {
			// Too long to track reliably; stop checking this command.
			g.resetLocked()
			return GuardResult{}, false
		}
		g.pending = full + "\n"
		g.line = g.line[:0]
		g.cur = 0
		return GuardResult{}, false
	}
	g.resetLocked()
	return GuardResult{}, false
}

func bytesTrimSpaceString(s string) string {
	return string(bytes.TrimSpace([]byte(s)))
}

func (g *CommandGuard) resetLocked() {
	clear(g.line[:cap(g.line)])
	clear(g.escBuf[:cap(g.escBuf)])
	clear(g.utf8Buf[:cap(g.utf8Buf)])
	g.line = g.line[:0]
	g.cur = 0
	g.pending = ""
	g.partial = false
	g.unknown = false
	g.inPaste = false
	g.esc = escNone
	g.escBuf = g.escBuf[:0]
	g.utf8Buf = g.utf8Buf[:0]
}

func (g *CommandGuard) insert(r rune) {
	if len(g.line) >= maxGuardLineRunes {
		g.unknown = true
		return
	}
	g.line = append(g.line, 0)
	copy(g.line[g.cur+1:], g.line[g.cur:])
	g.line[g.cur] = r
	g.cur++
}

func (g *CommandGuard) moveLeft() {
	if g.cur > 0 {
		g.cur--
	}
}

func (g *CommandGuard) moveRight() {
	if g.cur < len(g.line) {
		g.cur++
	}
}

func isWordRune(r rune) bool {
	return r == '_' || (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r >= utf8.RuneSelf
}

func (g *CommandGuard) wordLeft() {
	for g.cur > 0 && !isWordRune(g.line[g.cur-1]) {
		g.cur--
	}
	for g.cur > 0 && isWordRune(g.line[g.cur-1]) {
		g.cur--
	}
}

func (g *CommandGuard) wordRight() {
	for g.cur < len(g.line) && !isWordRune(g.line[g.cur]) {
		g.cur++
	}
	for g.cur < len(g.line) && isWordRune(g.line[g.cur]) {
		g.cur++
	}
}

// killWordBack deletes the word before the cursor. whitespaceWords selects
// readline's unix-word-rubout (Ctrl+W) instead of backward-kill-word (Alt+Backspace).
func (g *CommandGuard) killWordBack(whitespaceWords bool) {
	start := g.cur
	if whitespaceWords {
		for start > 0 && (g.line[start-1] == ' ' || g.line[start-1] == '\t') {
			start--
		}
		for start > 0 && g.line[start-1] != ' ' && g.line[start-1] != '\t' {
			start--
		}
	} else {
		saved := g.cur
		g.wordLeft()
		start = g.cur
		g.cur = saved
	}
	g.line = append(g.line[:start], g.line[g.cur:]...)
	g.cur = start
}

func (g *CommandGuard) killWordForward() {
	saved := g.cur
	g.wordRight()
	end := g.cur
	g.line = append(g.line[:saved], g.line[end:]...)
	g.cur = saved
}

func (g *CommandGuard) transpose() {
	n := len(g.line)
	if n < 2 || g.cur == 0 {
		return
	}
	if g.cur == n {
		g.line[n-2], g.line[n-1] = g.line[n-1], g.line[n-2]
		return
	}
	g.line[g.cur-1], g.line[g.cur] = g.line[g.cur], g.line[g.cur-1]
	g.cur++
}

func (g *CommandGuard) feedEscape(b byte) {
	switch g.esc {
	case escStart:
		switch b {
		case '[':
			g.esc = escCSI
		case 'O':
			g.esc = escSS3
		case ']':
			g.esc = escOSC
		case 0x1b:
			// ESC ESC: keep waiting for the real sequence.
		default:
			g.esc = escNone
			g.handleAlt(b)
		}
	case escCSI:
		switch {
		case b >= 0x20 && b <= 0x3f:
			if len(g.escBuf) < maxEscBuf {
				g.escBuf = append(g.escBuf, b)
			}
		case b >= 0x40 && b <= 0x7e:
			g.esc = escNone
			g.handleCSI(string(g.escBuf), b)
		default:
			g.esc = escNone
		}
	case escSS3:
		g.esc = escNone
		g.handleSS3(b)
	case escOSC:
		if b == 0x07 {
			g.esc = escNone
		} else if b == 0x1b {
			g.esc = escOSCEsc
		}
	case escOSCEsc:
		g.esc = escNone
	}
}

func csiModifier(params string) string {
	for i := 0; i < len(params); i++ {
		if params[i] == ';' {
			return params[i+1:]
		}
	}
	return ""
}

func csiFirstParam(params string) string {
	for i := 0; i < len(params); i++ {
		if params[i] == ';' {
			return params[:i]
		}
	}
	return params
}

func isWordModifier(mod string) bool {
	return mod == "3" || mod == "5"
}

func (g *CommandGuard) handleCSI(params string, final byte) {
	if g.inPaste && !(final == '~' && csiFirstParam(params) == "201") {
		return
	}
	switch final {
	case 'A', 'B':
		g.unknown = true
	case 'C':
		if isWordModifier(csiModifier(params)) {
			g.wordRight()
		} else {
			g.moveRight()
		}
	case 'D':
		if isWordModifier(csiModifier(params)) {
			g.wordLeft()
		} else {
			g.moveLeft()
		}
	case 'H':
		g.cur = 0
	case 'F':
		g.cur = len(g.line)
	case '~':
		switch csiFirstParam(params) {
		case "1", "7":
			g.cur = 0
		case "4", "8":
			g.cur = len(g.line)
		case "3":
			if isWordModifier(csiModifier(params)) {
				g.killWordForward()
			} else if g.cur < len(g.line) {
				g.line = append(g.line[:g.cur], g.line[g.cur+1:]...)
			}
		case "200":
			g.inPaste = true
		case "201":
			g.inPaste = false
		}
	}
}

func (g *CommandGuard) handleSS3(b byte) {
	if g.inPaste {
		return
	}
	switch b {
	case 'A', 'B':
		g.unknown = true
	case 'C':
		g.moveRight()
	case 'D':
		g.moveLeft()
	case 'H':
		g.cur = 0
	case 'F':
		g.cur = len(g.line)
	}
}

// handleAlt handles Meta/Alt+key (ESC followed by a single byte).
func (g *CommandGuard) handleAlt(b byte) {
	if g.inPaste {
		return
	}
	switch b {
	case 'b', 'B':
		g.wordLeft()
	case 'f', 'F':
		g.wordRight()
	case 'd', 'D':
		g.killWordForward()
	case 0x7f, 0x08:
		g.killWordBack(false)
	case '.', '_', 'y', 'Y', 't', 'T', 'u', 'U', 'l', 'L', 'c', 'C', '\t':
		// yank-last-arg, yank-pop, transpose/case words, completion: unknown result text
		g.partial = true
	case 'r', 'R', '<', '>', 'p', 'P', 'n', 'N':
		// revert-line / history navigation
		g.unknown = true
	}
}
