package ai

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"ssh-guard/internal/sshproxy"
)

var ErrSummaryRange = errors.New("empty or invalid recording interval")

type SummaryInterval struct {
	Start, End float64
}

func (r SummaryInterval) Valid() bool {
	return r.Start >= 0 && r.End > r.Start && !math.IsInf(r.End, 0)
}

func second(t float64) string { return strconv.FormatFloat(t, 'f', -1, 64) + "s" }

func (r SummaryInterval) String() string { return "[" + second(r.Start) + ", " + second(r.End) + ")" }

// SummaryEvidence binds each numbered line in the final preview to the first
// visible output that contributed to it. Only these local timestamps are cited.
type SummaryEvidence struct {
	Preview  string
	interval SummaryInterval
	lines    []summaryLine
}

type summaryLine struct {
	at   float64
	text string
}

// ExtractSummary consumes the entire reader, including the authenticated end of
// an encrypted recording. The caller closes it before displaying the preview.
func ExtractSummary(ctx context.Context, reader *sshproxy.CastReader, interval SummaryInterval, redact func(string) (string, error)) (SummaryEvidence, error) {
	if !interval.Valid() {
		return SummaryEvidence{}, ErrSummaryRange
	}
	var s summaryCapture
	defer func() {
		clear(s.text[:cap(s.text)])
		clear(s.prefix[:cap(s.prefix)])
	}()
	var last float64
	for {
		if err := ctx.Err(); err != nil {
			return SummaryEvidence{}, err
		}
		ev, err := reader.NextChecked(ctx)
		if err == io.EOF {
			break
		}
		if err != nil {
			return SummaryEvidence{}, err
		}
		if ev.Time < last {
			return SummaryEvidence{}, ErrSensitive
		}
		last = ev.Time
		if ev.Time >= interval.End {
			s.after(ev.Data)
			continue
		}
		for _, r := range ev.Data {
			if s.control.consume(r) {
				continue
			}
			if ev.Time < interval.Start {
				s.before(r)
				continue
			}
			if err := s.capture(r, ev.Time); err != nil {
				return SummaryEvidence{}, err
			}
		}
	}
	s.trackKey(string(s.text[s.lineStart:]))
	selected := string(s.text)
	if s.control != visible || s.unsafeSelection(string(s.prefix), selected, s.suffix) {
		return SummaryEvidence{}, ErrSensitive
	}
	if len(bytes.TrimSpace(s.text)) == 0 {
		return SummaryEvidence{}, ErrSummaryRange
	}
	if err := ctx.Err(); err != nil {
		return SummaryEvidence{}, err
	}
	// Redact once so split fields, multi-line keys and repeated host identities
	// are handled before inserting any evidence IDs or time labels.
	text, err := redact(selected)
	if err != nil {
		return SummaryEvidence{}, err
	}
	result := SummaryEvidence{interval: interval}
	var preview strings.Builder
	for line := range strings.SplitSeq(text, "\n") {
		if len(s.times) == 0 && line == "" {
			break
		}
		if len(s.times) == 0 {
			return SummaryEvidence{}, ErrSensitive
		}
		at := s.times[0]
		s.times = s.times[1:]
		if strings.TrimSpace(line) == "" {
			continue
		}
		result.lines = append(result.lines, summaryLine{at, line})
		fmt.Fprintf(&preview, "[%d · %s] %s\n", len(result.lines), second(at), line)
		if preview.Len() > MaxTextBytes {
			return SummaryEvidence{}, ErrPreviewSize
		}
	}
	if len(result.lines) == 0 {
		return SummaryEvidence{}, ErrSummaryRange
	}
	result.Preview = preview.String()
	return result, nil
}

type summaryCapture struct {
	selectionContext
	control, afterControl escapeState
	prefix, text          []byte
	lineStart             int
	times                 []float64
	suffix                string
	afterDone             bool
}

// Retain bounded boundary context solely to reject a credential split by the
// selection. Neither the unfinished line nor a preceding folded header is sent.
func (s *summaryCapture) before(r rune) {
	if r == '\n' {
		s.beforeLine(string(s.prefix))
		s.prefix = s.prefix[:0]
	} else if len(s.prefix) < MaxTextBytes {
		s.prefix = utf8.AppendRune(s.prefix, r)
	}
}

// A URL's userinfo may end after the interval. Look only for the terminating
// @ before the next authority delimiter, without retaining any outside bytes.
func (s *summaryCapture) after(data string) {
	if s.afterDone || s.lineStart == len(s.text) {
		return
	}
	for _, r := range data {
		if s.afterControl.consume(r) {
			continue
		}
		switch r {
		case '@':
			s.suffix = "@"
		case '/', '?', '#', ' ', '\t', '\n':
		default:
			continue
		}
		s.afterDone = true
		return
	}
}

func (s *summaryCapture) capture(r rune, at float64) error {
	if len(s.text) == 0 && (s.inKey || len(s.prefix) >= MaxTextBytes) {
		return ErrSensitive
	}
	// Bound the intermediate data independently of the much smaller limit on
	// the redacted preview. Empty lines count toward the work budget too.
	if len(s.text) >= 2<<20 || len(s.times) > MaxTextBytes {
		return ErrPreviewSize
	}
	if len(s.text) == s.lineStart && !s.inKey {
		s.times = append(s.times, at)
	}
	s.text = utf8.AppendRune(s.text, r)
	if r == '\n' {
		s.trackKey(string(s.text[s.lineStart:]))
		s.lineStart = len(s.text)
	}
	return nil
}

// ANSI sequences can span arbitrary recording events. String controls carry
// private payloads (e.g. a title, a URL or clipboard data) until BEL or ST.
type escapeState uint8

const (
	visible escapeState = iota
	escape
	intermediate
	csi
	osc
	controlString
	stringEscape
)

func (s *escapeState) consume(r rune) bool {
	if *s == osc || *s == controlString || *s == stringEscape {
		switch {
		case r == '\u009c' || r == '\a' && *s == osc || r == '\\' && *s == stringEscape:
			*s = visible
		case r == '\x1b':
			*s = stringEscape
		case *s == stringEscape:
			*s = controlString
		}
		return true
	}
	switch {
	case r == '\x1b':
		*s = escape
	case r == '\u009b' || *s == escape && r == '[':
		*s = csi
	case r == '\u009d' || *s == escape && r == ']':
		*s = osc
	case r == '\u0090' || r == '\u0098' || r == '\u009e' || r == '\u009f' || *s == escape && strings.ContainsRune("PX^_", r):
		*s = controlString
	case *s == escape || *s == intermediate:
		if r >= 0x20 && r <= 0x2f {
			*s = intermediate
		} else {
			*s = visible
		}
	case *s == csi:
		if r >= 0x40 && r <= 0x7e {
			*s = visible
		}
	default:
		return r < 0x20 && r != '\n' && r != '\t' || r >= 0x7f && r <= 0x9f
	}
	return true
}
