package sshproxy

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"time"

	"ssh-guard/internal/store"
)

// History only considers one editable line at a shell prompt. OSC 133;C
// confirms submission. For plain shells require a prompt AND an exact echo
// ending in a newline, so an unechoed answer never becomes a command.
type shellHistory struct {
	mu                sync.Mutex
	closed, disabled  bool
	integrated, ready bool
	generation        uint64
	editor            CommandGuard
	echo, pending     []byte
	promptTail        []byte
	writes            chan []byte
	done              chan struct{}
}

// Use a bounded writer independent of the SSH output pump. Closing the
// session drains accepted writes before vault rotation or teardown.
func newShellHistory(cfg BridgeConfig) *shellHistory {
	if cfg.OnHistoryChange == nil || cfg.Host.ID <= 0 || cfg.Host.RouteMode == store.RoutePTYJump {
		return nil
	}
	h := &shellHistory{writes: make(chan []byte, 16), done: make(chan struct{}), disabled: cfg.HistoryDisabled}
	// Avoid retaining optional handshake callbacks and temporary credentials
	// for the full lifetime of the writer.
	st, vault, report := cfg.Store, cfg.Vault, cfg.OnHistoryChange
	host := store.Host{ID: cfg.Host.ID, Address: cfg.Host.Address, Port: cfg.Host.Port, Username: cfg.Host.Username}
	h.editor.enabled = true
	go func() {
		defer close(h.done)
		for cmd := range h.writes {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			err := st.AppendCommand(ctx, vault, host, cmd)
			cancel()
			clear(cmd)
			report(err)
		}
	}()
	return h
}

func (h *shellHistory) reset() {
	h.generation++
	h.ready = false
	h.editor.resetLocked()
	clear(h.echo)
	h.echo = h.echo[:0]
	clear(h.pending)
	h.pending = nil
	clear(h.promptTail)
	h.promptTail = h.promptTail[:0]
}

func (h *shellHistory) close() {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.closed = true
	h.reset()
	close(h.writes)
	h.mu.Unlock()
	<-h.done
}

func (s *LiveSession) SetHistoryEnabled(enabled bool) {
	if h := s.history; h != nil {
		h.mu.Lock()
		disabled := !enabled
		if h.disabled != disabled {
			h.disabled = disabled
			h.reset()
		}
		h.mu.Unlock()
	}
}

func (h *shellHistory) confirm() {
	if len(h.pending) > 0 && store.HistoryEligible(h.pending) {
		select {
		case h.writes <- h.pending:
			h.pending = nil
		default: // History is best effort. Never stall the terminal.
		}
	}
	h.reset()
}

func (h *shellHistory) observeMarker(payload []byte, primary bool) {
	if h == nil || len(payload) < 5 || !bytes.HasPrefix(payload, []byte("133;")) || len(payload) > 5 && payload[5] != ';' {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.disabled || h.closed {
		return
	}
	switch payload[4] {
	case 'A', 'D':
		h.integrated = true
		h.reset()
	case 'B':
		if primary {
			h.integrated = true
			h.reset()
			h.ready = true
		}
	case 'C':
		if h.integrated {
			h.confirm()
		}
	}
}

func (h *shellHistory) observeOutput(data []byte, alt bool) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.disabled || h.closed {
		return
	}
	if alt {
		h.reset()
		return
	}
	if h.integrated {
		return
	}
	if h.ready || h.pending != nil {
		line, _, ended := bytes.Cut(data, []byte{'\n'})
		if len(h.echo)+len(line) > store.MaxHistoryBytes+1 {
			h.reset()
		} else {
			h.echo = append(h.echo, line...)
			if ended {
				if h.pending != nil && bytes.Equal(bytes.TrimSuffix(h.echo, []byte{'\r'}), h.pending) {
					h.confirm()
				} else {
					h.reset()
				}
			}
		}
	}
	if !h.ready && h.pending == nil {
		// Prompt and bracketed-paste enable sequences can span SSH frames.
		const tail = 32
		data = data[max(0, len(data)-tail):]
		h.promptTail = append(h.promptTail, data...)
		if len(h.promptTail) > tail {
			copy(h.promptTail, h.promptTail[len(h.promptTail)-tail:])
			clear(h.promptTail[tail:])
			h.promptTail = h.promptTail[:tail]
		}
		end := bytes.TrimSuffix(h.promptTail, []byte("\x1b[?2004h"))
		if len(end) >= 2 && end[len(end)-1] == ' ' && strings.IndexByte("$#%", end[len(end)-2]) >= 0 {
			h.reset()
			h.ready = true
		}
	}
}

func (h *shellHistory) input(p []byte, blocked bool) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.disabled || !h.ready {
		return
	}
	if !h.integrated && len(h.editor.line) == 0 && len(h.echo) > 0 {
		// A password prompt or program output may have replaced the shell
		// prompt before the first keystroke. Only allow mode toggles here.
		if !bytes.Equal(h.echo, []byte("\x1b[?2004h")) {
			h.reset()
			return
		}
		clear(h.echo)
		h.echo = h.echo[:0]
	}
	text, submit, valid := snippetEdit(p)
	if blocked || !valid || len(text) > store.MaxHistoryBytes {
		h.reset()
		return
	}
	h.editor.Feed(text)
	if len(h.editor.line) > store.MaxHistoryBytes || h.editor.unknown || h.editor.partial {
		h.reset()
		return
	}
	if submit != 0 {
		if !snippetEditorReliable(&h.editor) || len(h.editor.line) == 0 {
			h.reset()
			return
		}
		h.pending = []byte(string(h.editor.line))
		h.editor.resetLocked()
		h.ready = false
	}
}

// CommandPrefix is used only for a currently identified shell prompt. Its
// generation prevents a suggestion moving to a new identical-looking prompt.
func (s *LiveSession) CommandPrefix() (prefix string, generation uint64, ok bool) {
	h := s.history
	if h == nil || !s.writeMu.TryLock() {
		return "", 0, false
	}
	defer s.writeMu.Unlock()
	if s.guardPending != nil || s.snippet != nil || !s.snippetInShell() {
		return "", 0, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.ready || h.closed || h.disabled || h.editor.cur != len(h.editor.line) || !snippetEditorReliable(&h.editor) {
		return "", 0, false
	}
	return string(h.editor.line), h.generation, true
}
