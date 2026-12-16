package termhighlight

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func makeColMap(s string) []int {
	cols := make([]int, len(s))
	col := 0
	for i := 0; i < len(s); {
		r, sz := utf8.DecodeRuneInString(s[i:])
		for k := 0; k < sz; k++ {
			cols[i+k] = col
		}
		if r > 0x7f {
			col += 2
		} else {
			col++
		}
		i += sz
	}
	return cols
}

func findSpanForSubstr(t *testing.T, line, sub string, spans []Span) (Span, bool) {
	t.Helper()
	idx := strings.Index(line, sub)
	if idx < 0 {
		t.Fatalf("substring %q not found in %q", sub, line)
	}
	colMap := makeColMap(line)
	wantStart := colMap[idx]
	for _, sp := range spans {
		if sp.StartCol == wantStart {
			return sp, true
		}
	}
	return Span{}, false
}

func TestBuiltinLinuxSchemeTokens(t *testing.T) {
	eng := CompileEngine(SchemeLinux, nil)
	line := `2026-12-05T23:22:10Z ERROR connect 192.168.1.10:443 fe80::1 aa:bb:cc:dd:ee:ff https://example.com/a /var/log/syslog --retry-max "denied" 0xdeadbeef 42ms 550e8400-e29b-41d4-a716-446655440000 not`
	spans := eng.HighlightLine(line, makeColMap(line), nil)

	checks := []struct {
		token string
		slot  uint8
		bold  bool
		ul    bool
	}{
		{"2026-12-05T23:22:10Z", 9, false, false},
		{"ERROR", 2, true, false},
		{"192.168.1.10:443", 7, false, false},
		{"fe80::1", 7, false, false},
		{"aa:bb:cc:dd:ee:ff", 7, false, false},
		{"https://example.com/a", 5, false, true},
		{"/var/log/syslog", 5, false, false},
		{"--retry-max", 4, false, false},
		{`"denied"`, 6, false, false},
		{"0xdeadbeef", 15, false, false},
		{"42ms", 15, false, false},
		{"550e8400-e29b-41d4-a716-446655440000", 7, false, false},
		{"not", 2, false, false},
	}

	for _, tc := range checks {
		sp, ok := findSpanForSubstr(t, line, tc.token, spans)
		if !ok {
			t.Errorf("missing span for token %q", tc.token)
			continue
		}
		if sp.Style.ColorSlot != tc.slot || sp.Style.Bold != tc.bold || sp.Style.Underline != tc.ul {
			t.Errorf("token %q: got style %+v, want slot=%d bold=%v ul=%v", tc.token, sp.Style, tc.slot, tc.bold, tc.ul)
		}
	}
}

func TestBuiltinLogsAndNetworkAndOffSchemes(t *testing.T) {
	// Logs scheme: skips CLI flags, highlights syslog timestamp and WARN.
	logsEng := CompileEngine(SchemeLogs, nil)
	logLine := "Dec  5 23:22:10 host WARN --not-a-flag timeout"
	logSpans := logsEng.HighlightLine(logLine, makeColMap(logLine), nil)
	if _, ok := findSpanForSubstr(t, logLine, "Dec  5 23:22:10", logSpans); !ok {
		t.Errorf("logs scheme missed syslog timestamp")
	}
	if sp, ok := findSpanForSubstr(t, logLine, "WARN", logSpans); !ok || sp.Style.ColorSlot != 4 {
		t.Errorf("logs scheme missed WARN: %+v", sp)
	}
	if _, ok := findSpanForSubstr(t, logLine, "--not-a-flag", logSpans); ok {
		t.Errorf("logs scheme should not highlight CLI flags")
	}

	// Network scheme: highlights interfaces, CIDR, and UP/DOWN/ESTABLISHED.
	netEng := CompileEngine(SchemeNetwork, nil)
	netLine := "Gi0/1 eth0 10.0.0.1/24 UP DOWN BGP ESTABLISHED"
	netSpans := netEng.HighlightLine(netLine, makeColMap(netLine), nil)
	for _, tok := range []string{"Gi0/1", "eth0", "10.0.0.1/24", "UP", "DOWN", "BGP", "ESTABLISHED"} {
		if _, ok := findSpanForSubstr(t, netLine, tok, netSpans); !ok {
			t.Errorf("network scheme missed token %q", tok)
		}
	}

	// Off scheme: returns zero spans even with custom rules.
	offEng := CompileEngine(SchemeOff, []CustomRule{{
		Name: "err", Pattern: "ERROR", MatchMode: MatchModeLiteral, SchemeScope: SchemeAll, ColorSlot: SlotDanger, Enabled: true,
	}})
	if got := offEng.HighlightLine("ERROR 1.2.3.4", makeColMap("ERROR 1.2.3.4"), nil); len(got) != 0 {
		t.Fatalf("off scheme produced %d spans, want 0", len(got))
	}
}

func TestCustomRulesPriorityOverlapAndValidation(t *testing.T) {
	if err := ValidateCustomRule(CustomRule{
		Name: "bad", Pattern: "[unclosed", MatchMode: MatchModeRegex, SchemeScope: SchemeAll, ColorSlot: SlotDanger,
	}); err == nil {
		t.Fatal("expected invalid regex error")
	}
	if err := ValidateCustomRule(CustomRule{
		Name: "long", Pattern: strings.Repeat("a", MaxPatternLength+1), MatchMode: MatchModeLiteral, SchemeScope: SchemeAll, ColorSlot: SlotDanger,
	}); err == nil {
		t.Fatal("expected max pattern length error")
	}

	rules := []CustomRule{
		{
			ID: 1, Name: "low-prio", Pattern: "ERROR", MatchMode: MatchModeLiteral,
			SchemeScope: SchemeAll, ColorSlot: SlotInfo, Priority: 1, Enabled: true,
		},
		{
			ID: 2, Name: "high-prio", Pattern: "ERROR", MatchMode: MatchModeLiteral,
			SchemeScope: SchemeAll, ColorSlot: SlotString, Bold: true, OverrideFG: true, Priority: 10, Enabled: true,
		},
		{
			ID: 3, Name: "logs-only", Pattern: "REQ-[0-9]+", MatchMode: MatchModeRegex, IgnoreCase: true,
			SchemeScope: SchemeLogs, ColorSlot: SlotWarning, Priority: 5, Enabled: true,
		},
	}

	eng := CompileEngine(SchemeLinux, rules)
	line := "中文 ERROR req-123"
	spans := eng.HighlightLine(line, makeColMap(line), nil)

	// High-priority custom rule wins over both low-priority custom rule and built-in ERROR rule.
	sp, ok := findSpanForSubstr(t, line, "ERROR", spans)
	if !ok {
		t.Fatalf("missing ERROR span in %+v", spans)
	}
	if sp.Style.ColorSlot != 6 || !sp.Style.OverrideFG || !sp.Style.Bold {
		t.Fatalf("ERROR span got %+v, want high-priority SlotString+Bold+OverrideFG", sp.Style)
	}
	// logs-only rule should not fire in linux scheme.
	if _, ok := findSpanForSubstr(t, line, "req-123", spans); ok {
		t.Fatalf("logs-only rule should not match in linux scheme")
	}

	// Now compile for logs scheme: logs-only regex should match case-insensitively.
	logsEng := CompileEngine(SchemeLogs, rules)
	logSpans := logsEng.HighlightLine(line, makeColMap(line), nil)
	if sp, ok := findSpanForSubstr(t, line, "req-123", logSpans); !ok || sp.Style.ColorSlot != 4 {
		t.Fatalf("logs-only regex did not match in logs scheme: %+v", logSpans)
	}
}

func TestRulesJSONRoundTrip(t *testing.T) {
	in := []CustomRule{
		{
			ID: 99, Name: "Prod Alert", Pattern: `ALERT-\d+`, MatchMode: MatchModeRegex,
			IgnoreCase: true, SchemeScope: SchemeAll, ColorSlot: SlotDanger, Bold: true, OverrideFG: true, Priority: 20, Enabled: true,
		},
	}
	data, err := ExportRulesJSON(in)
	if err != nil {
		t.Fatalf("ExportRulesJSON: %v", err)
	}
	out, err := ImportRulesJSON(data)
	if err != nil {
		t.Fatalf("ImportRulesJSON: %v", err)
	}
	if len(out) != 1 || out[0].ID != 0 || out[0].Pattern != in[0].Pattern || !out[0].OverrideFG || out[0].Priority != 20 {
		t.Fatalf("unexpected imported rules: %+v", out)
	}
	if _, err := ImportRulesJSON([]byte(`{"version":1,"rules":[{"pattern":"[bad","match_mode":"regex","scheme_scope":"all","color_slot":"danger"}]}`)); err == nil {
		t.Fatal("expected invalid regex import to fail")
	}
}

func TestResolveEffectiveSchemePrecedence(t *testing.T) {
	tags := map[string]string{"zeta": SchemeNetwork, "alpha": SchemeLogs}
	// 1. Runtime override wins over everything
	if got := ResolveEffectiveScheme(SchemeOff, SchemeNetwork, []string{"alpha"}, tags, SchemeLinux); got != SchemeOff {
		t.Fatalf("runtime override: got %q, want off", got)
	}
	// 2. Host binding wins over tag and global
	if got := ResolveEffectiveScheme("", SchemeNetwork, []string{"alpha"}, tags, SchemeLinux); got != SchemeNetwork {
		t.Fatalf("host binding: got %q, want network", got)
	}
	// 3. Tag binding wins over global; deterministic alphabetical order ("alpha" < "zeta")
	if got := ResolveEffectiveScheme("", "", []string{"zeta", "alpha"}, tags, SchemeLinux); got != SchemeLogs {
		t.Fatalf("tag binding: got %q, want logs", got)
	}
	// 4. Global fallback
	if got := ResolveEffectiveScheme("", "", []string{"unbound"}, tags, SchemeLogs); got != SchemeLogs {
		t.Fatalf("global fallback: got %q, want logs", got)
	}
}

func BenchmarkHighlightLineLinux(b *testing.B) {
	eng := CompileEngine(SchemeLinux, nil)
	line := `2026-12-05T23:22:10Z ERROR worker 10.20.30.40:8080 failed request https://api.internal/v1/jobs /var/log/worker.log --timeout 500ms "connection refused"`
	cols := makeColMap(line)
	var dst []Span
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dst = eng.HighlightLine(line, cols, dst[:0])
	}
}

func BenchmarkHighlightLineWithCustomRules(b *testing.B) {
	eng := CompileEngine(SchemeLinux, []CustomRule{
		{ID: 1, Name: "req", Pattern: `REQ-[0-9]+`, MatchMode: MatchModeRegex, SchemeScope: SchemeAll, ColorSlot: SlotWarning, Priority: 10, Enabled: true},
		{ID: 2, Name: "pod", Pattern: `pod-[a-z0-9-]+`, MatchMode: MatchModeRegex, SchemeScope: SchemeAll, ColorSlot: SlotAccent, Priority: 5, Enabled: true},
	})
	line := `2026-12-05T23:22:10Z WARN pod-api-7f9b8c REQ-99421 10.0.1.55:443 latency 182ms`
	cols := makeColMap(line)
	var dst []Span
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dst = eng.HighlightLine(line, cols, dst[:0])
	}
}

func TestDimHighlightBuiltinsAndCustomRule(t *testing.T) {
	eng := CompileEngine(SchemeLogs, []CustomRule{
		{
			Name:        "Heartbeat",
			Pattern:     "HEARTBEAT",
			MatchMode:   MatchModeLiteral,
			SchemeScope: SchemeAll,
			ColorSlot:   SlotMuted,
			Dim:         true,
			Priority:    100,
			Enabled:     true,
		},
	})
	line := "2026-12-05T23:22:10Z DEBUG HEARTBEAT ERROR"
	cols := makeColMap(line)
	spans := eng.HighlightLine(line, cols, nil)

	findSpan := func(substr string) (Span, bool) {
		idx := len(line)
		for i := 0; i+len(substr) <= len(line); i++ {
			if line[i:i+len(substr)] == substr {
				idx = i
				break
			}
		}
		for _, sp := range spans {
			if sp.StartCol == idx && sp.EndCol >= idx+len(substr) {
				return sp, true
			}
		}
		return Span{}, false
	}

	for _, dimTok := range []string{"2026-12-05T23:22:10Z", "DEBUG", "HEARTBEAT"} {
		sp, ok := findSpan(dimTok)
		if !ok || !sp.Style.Dim {
			t.Fatalf("expected %q to have Dim=true, got ok=%v span=%+v", dimTok, ok, sp)
		}
	}
	errSpan, ok := findSpan("ERROR")
	if !ok || errSpan.Style.Dim || !errSpan.Style.Bold {
		t.Fatalf("expected ERROR to stay bold and not dimmed, got ok=%v span=%+v", ok, errSpan)
	}
}
