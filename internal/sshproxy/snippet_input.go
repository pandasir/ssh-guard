package sshproxy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"unicode"
	"unicode/utf8"

	"ssh-guard/internal/store"
)

var ErrSnippetPrompt = errors.New("等待远端 shell 的 OSC 133 主提示符就绪")
var ErrSnippetBlocked = errors.New("命令片段已被命令守卫拦截")

type snippetPrompt struct {
	mu         sync.Mutex
	generation uint64
	primary    bool
	ready      bool
	dirty      bool
}

func (p *snippetPrompt) observe(payload []byte) {
	if !bytes.HasPrefix(payload, []byte("133;")) {
		return
	}
	command, options, _ := bytes.Cut(payload[4:], []byte(";"))
	if len(command) != 1 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	switch command[0] {
	case 'A':
		p.generation++
		p.primary, p.ready, p.dirty = true, false, false
	case 'P':
		// P can also mark a redraw of the edit line. Such redraws must
		// not re-arm a prompt that already accepted keyboard input.
		for option := range bytes.SplitSeq(options, []byte(";")) {
			switch string(option) {
			case "k=s":
				p.primary, p.ready = false, false
				return
			case "k=i":
				if !p.dirty && !p.ready {
					p.primary = true
				}
			}
		}
	case 'B':
		if p.primary && !p.dirty {
			p.ready = true
		}
		p.primary = false
	case 'C', 'D':
		p.generation++
		p.primary, p.ready, p.dirty = false, false, false
	}
}

func (p *snippetPrompt) markInput() {
	p.mu.Lock()
	p.dirty = true
	p.mu.Unlock()
}

func (p *snippetPrompt) current() (uint64, bool, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.generation, p.ready, p.dirty
}

func (p *snippetPrompt) reserve(generation uint64) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.generation != generation || !p.ready || p.dirty {
		return false
	}
	p.dirty = true
	return true
}

func (p *snippetPrompt) release(generation uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.generation == generation && p.ready {
		p.dirty = false
	}
}

type snippetInput struct {
	ctx        context.Context
	stop       func() bool
	generation uint64
	editor     *CommandGuard
}

func (s *LiveSession) observeTerminalOSC(payload []byte) {
	if s.ptyJumpMode && (!s.ptyTargetReady.Load() || s.ptyManualTakeover.Load()) {
		return
	}
	s.prompt.observe(payload)
	if s.history != nil && bytes.HasPrefix(payload, []byte("133;")) {
		_, ready, dirty := s.prompt.current()
		s.history.observeMarker(payload, ready && !dirty)
	}
	s.observeWorkingDirectory(payload)
	if ev, ok := s.cmdTracker.observe(payload); ok && s.onCommandDone != nil {
		s.onCommandDone(ev)
	}
}

func (s *LiveSession) snippetInShell() bool {
	if !s.guardActive.Load() || s.guard == nil || s.ptyJumpMode && (!s.ptyTargetReady.Load() || s.ptyManualTakeover.Load()) {
		return false
	}
	select {
	case <-s.done:
		return false
	case <-s.transportDone:
		return false
	default:
	}
	s.guard.mu.Lock()
	defer s.guard.mu.Unlock()
	return !s.guard.altScreen
}

func (s *LiveSession) SnippetReady() bool {
	_, ready, dirty := s.prompt.current()
	return ready && !dirty && s.snippetInShell()
}

func (s *LiveSession) snippetCurrent(input *snippetInput) bool {
	return input.ctx.Err() == nil && s.snippetPromptCurrent(input)
}

func (s *LiveSession) snippetPromptCurrent(input *snippetInput) bool {
	generation, ready, _ := s.prompt.current()
	return ready && generation == input.generation && s.snippetInShell()
}

func (s *LiveSession) newSnippetEditor() *CommandGuard {
	editor := NewCommandGuard(true)
	editor.policy = s.guard.policy
	return editor
}

// ApplySnippet inserts a single tracked line or submits it through the session
// guard. Cancelling ctx invalidates pending edits and confirmations.
func (s *LiveSession) ApplySnippet(ctx context.Context, command []byte, execute bool) error {
	if err := store.ValidateSnippetCommand(command); err != nil {
		return err
	}
	var notification *GuardConfirmation
	s.writeMu.Lock()
	defer func() {
		s.writeMu.Unlock()
		if notification != nil {
			s.onGuardConfirm(*notification)
		}
	}()
	generation, ready, dirty := s.prompt.current()
	if ctx.Err() != nil || !ready || dirty || !s.snippetInShell() || s.snippet != nil || s.guardPending != nil {
		return ErrSnippetPrompt
	}
	if s.snippetPolicyErr != nil {
		return fmt.Errorf("无法校验片段守卫规则: %w", s.snippetPolicyErr)
	}
	probe := s.newSnippetEditor()
	defer probe.resetLocked()
	probe.Feed(command)
	result, err := submitSnippetEditor(probe, '\r')
	if err != nil {
		return err
	}
	if result.Blocked && (!result.Confirm || s.onGuardConfirm == nil) {
		s.reportBlockedCommand(result.Rule, "命令片段")
		return fmt.Errorf("%w：%s", ErrSnippetBlocked, result.Rule)
	}
	if ctx.Err() != nil || !s.prompt.reserve(generation) {
		return ErrSnippetPrompt
	}
	input := &snippetInput{ctx: ctx, generation: generation}
	if execute {
		payload := make([]byte, len(command)+1)
		copy(payload, command)
		payload[len(command)] = '\r'
		if result.Confirm {
			s.armSnippetLocked(input)
			notification = s.queueGuardConfirmationLocked(result, input, payload)
			return nil
		}
		defer clear(payload)
		if !s.snippetCurrent(input) {
			return ErrSnippetPrompt
		}
		return writeSnippetBytes(s.stdin, payload)
	}
	input.editor = s.newSnippetEditor()
	if !s.snippetCurrent(input) {
		return ErrSnippetPrompt
	}
	input.editor.Feed(command)
	s.armSnippetLocked(input)
	return nil
}

func (s *LiveSession) armSnippetLocked(input *snippetInput) {
	s.snippet = input
	input.stop = context.AfterFunc(input.ctx, func() {
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
		if s.guardPending != nil && s.guardPending.snippet == input {
			s.cancelGuardPendingLocked()
		} else {
			s.finishSnippetLocked(input, true)
		}
	})
}

func (s *LiveSession) finishSnippetLocked(input *snippetInput, cancel bool) {
	if input == nil || s.snippet != input {
		return
	}
	s.snippet = nil
	input.stop()
	if input.editor != nil {
		input.editor.resetLocked()
	}
	if cancel {
		s.prompt.release(input.generation)
	}
}

func (s *LiveSession) writeSnippetEditLocked(data []byte) *GuardConfirmation {
	input := s.snippet
	if !s.snippetCurrent(input) {
		s.finishSnippetLocked(input, true)
		return nil
	}
	prefix, submission, valid := snippetEdit(data)
	if !valid {
		s.finishSnippetLocked(input, true)
		return nil
	}
	editor := input.editor
	editor.Feed(prefix)
	if !snippetEditorReliable(editor) {
		s.finishSnippetLocked(input, true)
		return nil
	}
	if submission == 0 {
		return nil
	}
	payload := make([]byte, 0, len(editor.line)+1)
	for _, r := range editor.line {
		payload = utf8.AppendRune(payload, r)
	}
	payload = append(payload, submission)
	result, err := submitSnippetEditor(editor, submission)
	if err != nil || !s.snippetCurrent(input) {
		clear(payload)
		s.finishSnippetLocked(input, true)
		return nil
	}
	if result.Blocked {
		if result.Confirm && s.onGuardConfirm != nil {
			return s.queueGuardConfirmationLocked(result, input, payload)
		}
		clear(payload)
		s.reportBlockedCommand(result.Rule, "命令片段")
		s.finishSnippetLocked(input, true)
		return nil
	}
	defer clear(payload)
	s.finishSnippetLocked(input, false)
	_ = writeSnippetBytes(s.stdin, payload)
	return nil
}

// SnippetDraft returns the client-side command line for the active pane
// without routing draft text through the terminal stream or recorder.
func (s *LiveSession) SnippetDraft() (string, bool) {
	if !s.writeMu.TryLock() {
		return "", false
	}
	defer s.writeMu.Unlock()
	if s.snippet == nil || s.snippet.editor == nil || s.guardPending != nil || !s.snippetCurrent(s.snippet) {
		return "", false
	}
	editor := s.snippet.editor
	return string(editor.line[:editor.cur]) + "│" + string(editor.line[editor.cur:]), true
}

func snippetEditorReliable(editor *CommandGuard) bool {
	return !editor.partial && !editor.unknown && !editor.inPaste && editor.esc == escNone &&
		len(editor.utf8Buf) == 0 && editor.pending == ""
}

func submitSnippetEditor(editor *CommandGuard, submission byte) (GuardResult, error) {
	if !snippetEditorReliable(editor) {
		return GuardResult{}, store.ErrInvalidSnippet
	}
	result := editor.Feed([]byte{submission})
	if !snippetEditorReliable(editor) {
		return GuardResult{}, store.ErrInvalidSnippet
	}
	return result, nil
}

func snippetEdit(data []byte) (prefix []byte, submission byte, valid bool) {
	prefix = data
	if last := data[len(data)-1]; last == '\r' || last == '\n' {
		prefix, submission = data[:len(data)-1], last
	}
	for rest := prefix; len(rest) > 0; {
		switch rest[0] {
		case 0x01, 0x02, 0x05, 0x06, 0x08, 0x0b, 0x15, 0x17, 0x7f:
			rest = rest[1:]
		case 0x1b:
			if len(rest) >= 3 && (rest[1] == '[' || rest[1] == 'O') && bytes.IndexByte([]byte("CDHF"), rest[2]) >= 0 {
				rest = rest[3:]
			} else if bytes.HasPrefix(rest, []byte("\x1b[3~")) {
				rest = rest[4:]
			} else {
				return nil, 0, false
			}
		default:
			r, n := utf8.DecodeRune(rest)
			if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' || (r == utf8.RuneError && n == 1) {
				return nil, 0, false
			}
			rest = rest[n:]
		}
	}
	return prefix, submission, true
}

func writeSnippetBytes(w io.Writer, data []byte) error {
	if len(data) == 0 {
		return nil
	}
	n, err := w.Write(data)
	if err == nil && n != len(data) {
		return io.ErrShortWrite
	}
	return err
}
