package sshproxy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"ssh-guard/internal/store"
)

var ErrSnippetPrompt = errors.New("等待远端 shell 的 OSC 133 主提示符就绪")
var ErrSnippetBlocked = errors.New("命令片段已被命令守卫拦截")

// CompleteCommandLine checks the single-line limit and the guard lexer's
// continuation markers. The session still checks the actual submission.
func CompleteCommandLine(command string) bool {
	line := []byte(command)
	if store.ValidateSnippetCommand(line) != nil {
		return false
	}
	// The input editor skips decoding errors. Refuse lossy suggestions that
	// would silently change when read back from its rune buffer.
	if bytes.ContainsRune(line, utf8.RuneError) {
		return false
	}
	tokens, incomplete := lexShell(command)
	return !incomplete && len(tokens) != 0
}

type snippetPrompt struct {
	mu         sync.Mutex
	generation uint64
	revision   uint64 // also changes on edits within the same prompt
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
		p.revision++
		p.primary, p.ready, p.dirty = true, false, false
	case 'P':
		// P can also mark a redraw of the edit line. Such redraws must
		// not re-arm a prompt that already accepted keyboard input.
		for option := range bytes.SplitSeq(options, []byte(";")) {
			switch string(option) {
			case "k=s":
				p.revision++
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
			p.revision++
			p.ready = true
		}
		p.primary = false
	case 'C', 'D':
		p.generation++
		p.revision++
		p.primary, p.ready, p.dirty = false, false, false
	}
}

func (p *snippetPrompt) markInput() {
	p.mu.Lock()
	p.revision++
	p.dirty = true
	p.mu.Unlock()
}

func (p *snippetPrompt) current() (uint64, bool, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.generation, p.ready, p.dirty
}

func (p *snippetPrompt) reserve(generation uint64, revision *uint64) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.generation != generation || !p.ready || p.dirty || revision != nil && p.revision != *revision {
		return false
	}
	p.revision++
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
	s.observeCommandMarker(payload)
}

func (s *LiveSession) observeCommandMarker(payload []byte) commandMarker {
	if s.ptyJumpMode && (!s.ptyTargetReady.Load() || s.ptyManualTakeover.Load()) {
		return commandMarker{}
	}
	s.prompt.observe(payload)
	ev, done := s.cmdTracker.observe(payload)
	var mark commandMarker
	if s.history != nil && bytes.HasPrefix(payload, []byte("133;")) {
		_, ready, dirty := s.prompt.current()
		var completed *CommandCompletion
		if done {
			completed = &ev
		}
		mark = s.history.observeMarker(payload, ready && !dirty, completed)
	}
	s.observeWorkingDirectory(payload)
	if done && s.onCommandDone != nil {
		s.onCommandDone(ev)
	}
	return mark
}

func (s *LiveSession) snippetInShell() bool {
	if !s.TerminalContextReady() || s.guard == nil {
		return false
	}
	s.guard.mu.Lock()
	defer s.guard.mu.Unlock()
	return !s.guard.altScreen
}

func (s *LiveSession) SnippetReady() bool {
	// A prompt redraw can arrive while a submission is still awaiting a
	// decision. Check the same pending state as ApplySnippet without making
	// the UI wait for a network write or an audit transaction.
	if !s.writeMu.TryLock() {
		return false
	}
	defer s.writeMu.Unlock()
	if s.activeSnippetLocked() != nil || s.guardPending != nil {
		return false
	}
	_, ready, dirty := s.prompt.current()
	return ready && !dirty && s.snippetInShell()
}

// CompletionContext identifies a stable input target without reading any
// keystrokes. Only primary prompts may also supply a command prefix.
func (s *LiveSession) CompletionContext() (revision uint64, primary, ok bool) {
	if !s.writeMu.TryLock() {
		return 0, false, false
	}
	defer s.writeMu.Unlock()
	if s.activeSnippetLocked() != nil || s.guardPending != nil || !s.snippetInShell() {
		return 0, false, false
	}
	s.prompt.mu.Lock()
	defer s.prompt.mu.Unlock()
	return s.prompt.revision, s.prompt.ready, true
}

func (s *LiveSession) snippetCurrent(input *snippetInput) bool {
	return input.ctx.Err() == nil && s.snippetPromptCurrent(input)
}

func (s *LiveSession) snippetPromptCurrent(input *snippetInput) bool {
	generation, ready, _ := s.prompt.current()
	return ready && generation == input.generation && s.snippetInShell()
}

// Reap stale edits on the input side so the output pump never waits for
// writeMu. A pending guard decision owns its payload until resolved or cancelled.
func (s *LiveSession) activeSnippetLocked() *snippetInput {
	if s.snippet != nil && s.guardPending == nil && !s.snippetCurrent(s.snippet) {
		s.finishSnippetLocked(s.snippet, true)
	}
	return s.snippet
}

func (s *LiveSession) newSnippetEditor() *CommandGuard {
	editor := NewCommandGuard(true)
	editor.policy = s.guard.policy
	return editor
}

// ApplySnippet inserts a single tracked line or submits it through the session
// guard. Cancelling ctx invalidates pending edits and confirmations.
func (s *LiveSession) ApplySnippet(ctx context.Context, command []byte, execute bool) error {
	return s.applySnippet(ctx, command, execute, nil)
}

// ApplyCommandDraft pins the prompt observed when the user chose Insert. The
// worker must never rebind an older suggestion to a newer primary prompt.
func (s *LiveSession) ApplyCommandDraft(ctx context.Context, command []byte, revision uint64) error {
	return s.applySnippet(ctx, command, false, &revision)
}

func (s *LiveSession) applySnippet(ctx context.Context, command []byte, execute bool, revision *uint64) error {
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
	if ctx.Err() != nil || s.activeSnippetLocked() != nil || s.guardPending != nil {
		return ErrSnippetPrompt
	}
	generation, ready, dirty := s.prompt.current()
	if !ready || dirty || !s.snippetInShell() {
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
	if ctx.Err() != nil || !s.prompt.reserve(generation, revision) {
		return ErrSnippetPrompt
	}
	input := &snippetInput{ctx: ctx, generation: generation}
	if execute {
		payload := make([]byte, len(command)+1)
		copy(payload, command)
		payload[len(command)] = '\r'
		if !s.snippetCurrent(input) {
			clear(payload)
			s.prompt.release(generation)
			return ErrSnippetPrompt
		}
		if result.Confirm {
			s.armSnippetLocked(input)
			notification = s.queueGuardConfirmationLocked(result, input, payload)
			return nil
		}
		defer clear(payload)
		return writeSnippetBytes(s.stdin, payload)
	}
	input.editor = s.newSnippetEditor()
	input.editor.Feed(command)
	if !s.snippetCurrent(input) {
		input.editor.resetLocked()
		s.prompt.release(generation)
		return ErrSnippetPrompt
	}
	s.armSnippetLocked(input)
	if revision != nil {
		s.commandDraft.Store(input)
	}
	return nil
}

// The UI routes Enter and paste before the queued write takes writeMu.
func (s *LiveSession) currentCommandDraft() *snippetInput {
	input := s.commandDraft.Load()
	if input != nil && !s.snippetCurrent(input) {
		return nil
	}
	return input
}

func (s *LiveSession) HasCommandDraft() bool { return s.currentCommandDraft() != nil }

// CommandDraftAction captures this exact draft for the terminal input queue.
// A stale queued edit is discarded, never forwarded to a subsequent shell.
func (s *LiveSession) CommandDraftAction(text string, enter bool) func() {
	input := s.currentCommandDraft()
	if input == nil {
		return nil
	}
	return func() {
		s.writeMu.Lock()
		if s.activeSnippetLocked() != input || s.guardPending != nil {
			s.writeMu.Unlock()
			return
		}
		var notify *GuardConfirmation
		if enter {
			notify = s.writeSnippetEditLocked([]byte{'\r'})
		} else if text != "" && utf8.ValidString(text) && len(text) <= store.MaxSnippetCommandBytes &&
			!strings.ContainsFunc(text, func(r rune) bool {
				return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' || r == utf8.RuneError
			}) && len(string(input.editor.line))+len(text) <= store.MaxSnippetCommandBytes {
			input.editor.Feed([]byte(text))
		}
		s.writeMu.Unlock()
		if notify != nil {
			s.onGuardConfirm(*notify)
		}
	}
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
	s.commandDraft.Store(nil)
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
	input := s.activeSnippetLocked()
	if input == nil || input.editor == nil || s.guardPending != nil {
		return "", false
	}
	editor := input.editor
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
