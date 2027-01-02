package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"runtime"
	"strings"
	"testing"

	"ssh-guard/internal/sshproxy"
)

const summaryHeader = `{"version":2,"width":80,"height":24,"title":"private header"}` + "\n"

func summaryFrame(at float64, kind, data string) string {
	line, _ := json.Marshal([]any{at, kind, data})
	return string(line) + "\n"
}

func summaryRedact(text string) (string, error) { return Redact(text, []string{"test-host"}) }

func summaryFixture(t *testing.T, frames string) (SummaryEvidence, error) {
	t.Helper()
	reader, err := sshproxy.NewCastReader(strings.NewReader(summaryHeader + frames))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	return ExtractSummary(t.Context(), reader, SummaryInterval{60, 90}, summaryRedact)
}

func TestSummaryOutputRangeAndFrameBoundaries(t *testing.T) {
	data := summaryFrame(59.9, "o", "before\n\x1b]52;private") +
		summaryFrame(60, "o", "clipboard\aerror \x1b[3") +
		summaryFrame(60.1, "o", "1mtest-host\x1b[0m\r\nAuthoriz") +
		summaryFrame(60.2, "i", "keyboard") +
		summaryFrame(61, "o", "ation: Bearer private\n\x1bPprivate\x1b") +
		summaryFrame(62, "o", "\\-----BEGIN OPENSSH PRI") +
		summaryFrame(63, "o", "VATE KEY-----\nprivate key body\n-----END OPENSSH PRIVATE KEY-----\n") +
		summaryFrame(89.999, "o", "verified\n") + summaryFrame(90, "o", "after")
	evidence, err := summaryFixture(t, data)
	const want = "[1 · 60s] error ⟦HOST_1⟧\n[2 · 60.1s] ⟦REDACTED⟧\n[3 · 62s] ⟦REDACTED⟧\n[4 · 89.999s] verified\n"
	if err != nil || evidence.Preview != want {
		t.Fatalf("wrong evidence: %q (%v)", evidence.Preview, err)
	}
}

func TestSummaryRejectsUnsafeIntervalsAndBrokenRecordings(t *testing.T) {
	for _, interval := range []SummaryInterval{{-1, 3}, {5, 5}, {10, 3}} {
		if interval.Valid() {
			t.Fatal("invalid interval accepted")
		}
	}
	for _, frames := range []string{
		summaryFrame(59, "o", "Authorization: Bearer ") + summaryFrame(60, "o", "private"),
		summaryFrame(59, "o", "Authorization:\r\n") + summaryFrame(60, "o", " Basic private"),
		summaryFrame(59, "o", "tok") + summaryFrame(60, "o", "en=private"),
		summaryFrame(59, "o", "-----BEGIN PRIVATE KEY-----\n") + summaryFrame(60, "o", "private\n") + summaryFrame(90, "o", "-----END PRIVATE KEY-----"),
		summaryFrame(60, "o", "partial\x1b]unterminated"),
		summaryFrame(61, "i", "input only") + summaryFrame(90, "o", "outside"),
		summaryFrame(61, "o", strings.Repeat("x", MaxTextBytes)),
		summaryFrame(61, "o", "valid") + summaryFrame(100, "o", "outside") + "malformed\n",
	} {
		if evidence, err := summaryFixture(t, frames); err == nil || evidence.Preview != "" {
			t.Fatal("invalid recording produced evidence")
		}
	}
	reader, err := sshproxy.NewCastReader(strings.NewReader(summaryHeader + summaryFrame(61, "o", "ok")))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ExtractSummary(ctx, reader, SummaryInterval{60, 90}, summaryRedact); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled read resumed", err)
	}
}

func TestSummaryRejectsCredentialsCutByInterval(t *testing.T) {
	for _, tc := range []struct{ before, selected, after string }{
		{"", "open https://alice:Example", "@example.org/path"},
		{"https://alice:", "Example", "\x1b[32m@host/path"},
		{"https://a:b@host/ https://alice:", "Example@example.org", ""},
		{"secret: !!str |\n  first\n", "  Example\n", ""},
		{"api_key = '''\nfirst\n", "Example\n", "'''\n"},
	} {
		frames := summaryFrame(59, "o", tc.before) + summaryFrame(89.9, "o", tc.selected) +
			summaryFrame(90, "i", "ignored\n") + summaryFrame(90, "o", "\x1b[0") + summaryFrame(91, "o", "m"+tc.after)
		if evidence, err := summaryFixture(t, frames); !errors.Is(err, ErrSensitive) || evidence.Preview != "" {
			t.Errorf("accepted a credential crossing the interval: %v", err)
		}
	}
	frames := summaryFrame(85, "o", "open https://example.org:8443") + summaryFrame(90, "o", "/@outside")
	if evidence, err := summaryFixture(t, frames); err != nil || evidence.Preview != "[1 · 85s] open https://example.org:8443\n" {
		t.Fatal("unselected output changed the evidence", err)
	}
}

func TestSummaryUsesOnlyLocalTimesAndEscapesMarkdown(t *testing.T) {
	evidence, err := summaryFixture(t, summaryFrame(60, "o", "bind failed\n")+summaryFrame(70, "o", "restart\n")+summaryFrame(85.5, "o", "HTTP 200 OK\n"))
	if err != nil {
		t.Fatal(err)
	}
	reply := `{"problem":{"id":1,"text":"test-host ![img](https://example.org) <b>"},"cause":{"id":4,"text":"fake"},"action":{"id":2,"text":"999s invented time"},"verification":{"id":2,"text":"success","quote":"200 OK"}}`
	report, err := evidence.Markdown(reply, false, summaryRedact)
	if err != nil || strings.Count(report, "待核实") != 3 || !strings.Contains(report, "[1 · 60s]") {
		t.Fatal(report, err)
	}
	for _, raw := range []string{"test-host", "https://", "![img]", "<b>", "fake", "999s", "success", "bind failed"} {
		if strings.Contains(report, raw) {
			t.Fatalf("unsafe report %q", report)
		}
	}
	verified := `{"verification":{"id":3,"text":"service responds","quote":"200 OK"}}`
	report, err = evidence.Markdown(verified, true, summaryRedact)
	if err != nil || !strings.Contains(report, "[3 · 85.5s]") || !strings.Contains(report, "service responds") || strings.Count(report, "Unverified") != 3 {
		t.Fatal(report, err)
	}
	if report, err := evidence.Markdown(verified[:len(verified)-1], true, summaryRedact); err == nil || report != "" {
		t.Fatal("accepted incomplete response")
	}
}

func TestSummaryRequiresCompleteVerificationResult(t *testing.T) {
	for _, tc := range []struct {
		line, quote string
		valid       bool
	}{
		{"inactive", "active", false},
		{"not active", "active", false},
		{"启动未成功", "成功", false},
		{"HTTP/1.1 200 OK", "00 OK", false},
		{"HTTP 500 NOT OK", "OK", false},
		{"active", "", false},
		{masked, masked, false},
		{"  active  ", "active", true},
		{"Active: active (running)", "Active: active (running)", true},
		{"HTTP/1.1 200 OK", "200 OK", true},
	} {
		evidence, err := summaryFixture(t, summaryFrame(60, "o", "restart\n")+summaryFrame(65, "o", tc.line+"\n"))
		if err != nil {
			t.Fatal(err)
		}
		reply, err := json.Marshal(map[string]any{
			"action":       map[string]any{"id": 1, "text": "重启服务"},
			"verification": map[string]any{"id": 2, "text": "服务已恢复", "quote": tc.quote},
		})
		if err != nil {
			t.Fatal(err)
		}
		report, err := evidence.Markdown(string(reply), false, summaryRedact)
		if err != nil || strings.Contains(report, "服务已恢复") != tc.valid || strings.Contains(report, "[2 · 65s]") != tc.valid {
			t.Errorf("line %q, quote %q: %s (%v)", tc.line, tc.quote, report, err)
		}
	}
}

func TestSummaryStreamingMemory(t *testing.T) {
	frame := summaryFrame(91, "o", strings.Repeat("x", 16<<10))
	inputs := []io.Reader{strings.NewReader(summaryHeader + summaryFrame(60, "o", "selected"))}
	for range 1024 {
		inputs = append(inputs, strings.NewReader(frame))
	}
	reader, err := sshproxy.NewCastReader(io.MultiReader(inputs...))
	if err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	evidence, err := ExtractSummary(t.Context(), reader, SummaryInterval{60, 90}, summaryRedact)
	if err != nil || evidence.Preview != "[1 · 60s] selected\n" {
		t.Fatal("failed large recording", err)
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	runtime.KeepAlive(reader)
	runtime.KeepAlive(evidence)
	if after.HeapAlloc > before.HeapAlloc+8<<20 {
		t.Fatal("retained out-of-range recording data")
	}
}
