package termhighlight

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

type compiledRule struct {
	rule  CustomRule
	re    *regexp.Regexp
	style Style
}

// Engine holds a compiled syntax-highlighting configuration for a single scheme.
// It is immutable after creation and safe for concurrent reads.
type Engine struct {
	scheme  string
	customs []compiledRule
}

// ValidateCustomRule checks a user-defined highlight rule before saving or importing.
func ValidateCustomRule(r CustomRule) error {
	pat := strings.TrimSpace(r.Pattern)
	if pat == "" {
		return fmt.Errorf("高亮规则匹配内容不能为空")
	}
	if len(pat) > MaxPatternLength {
		return fmt.Errorf("高亮规则匹配内容过长（最多 %d 字节）", MaxPatternLength)
	}
	switch r.MatchMode {
	case MatchModeLiteral, MatchModeRegex:
	default:
		return fmt.Errorf("不支持的匹配模式 %q", r.MatchMode)
	}
	switch r.SchemeScope {
	case SchemeAll, SchemeLinux, SchemeLogs, SchemeNetwork:
	default:
		return fmt.Errorf("不支持的生效方案 %q", r.SchemeScope)
	}
	if _, ok := PaletteSlotForColor(r.ColorSlot); !ok {
		return fmt.Errorf("不支持的语义色 %q", r.ColorSlot)
	}
	if r.MatchMode == MatchModeRegex {
		expr := pat
		if r.IgnoreCase {
			expr = "(?i:" + expr + ")"
		}
		if _, err := regexp.Compile(expr); err != nil {
			return fmt.Errorf("无效正则表达式：%w", err)
		}
	}
	return nil
}

// NormalizeCustomRule trims and fills defaults for a custom rule.
func NormalizeCustomRule(r CustomRule) CustomRule {
	r.Name = strings.TrimSpace(r.Name)
	r.Pattern = strings.TrimSpace(r.Pattern)
	if r.Name == "" {
		r.Name = r.Pattern
		if len(r.Name) > 32 {
			r.Name = r.Name[:32]
		}
	}
	if r.MatchMode == "" {
		r.MatchMode = MatchModeLiteral
	}
	if r.SchemeScope == "" {
		r.SchemeScope = SchemeAll
	}
	if r.ColorSlot == "" {
		r.ColorSlot = SlotWarning
	}
	return r
}

// CompileEngine compiles a highlight engine for the given scheme and custom rules.
// Invalid custom rules are skipped (call ValidateCustomRule on user input before saving).
func CompileEngine(scheme string, rules []CustomRule) *Engine {
	norm := NormalizeScheme(scheme)
	eng := &Engine{scheme: norm}
	if norm == SchemeOff {
		return eng
	}

	var active []CustomRule
	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		if r.SchemeScope != SchemeAll && r.SchemeScope != norm {
			continue
		}
		if err := ValidateCustomRule(r); err != nil {
			continue
		}
		active = append(active, r)
	}
	sort.SliceStable(active, func(i, j int) bool {
		if active[i].Priority != active[j].Priority {
			return active[i].Priority > active[j].Priority
		}
		return active[i].ID < active[j].ID
	})
	if len(active) > MaxActiveCustomRules {
		active = active[:MaxActiveCustomRules]
	}

	eng.customs = make([]compiledRule, 0, len(active))
	for _, r := range active {
		slot, _ := PaletteSlotForColor(r.ColorSlot)
		expr := r.Pattern
		if r.MatchMode == MatchModeLiteral {
			expr = regexp.QuoteMeta(expr)
		}
		if r.IgnoreCase {
			expr = "(?i:" + expr + ")"
		}
		re, err := regexp.Compile(expr)
		if err != nil {
			continue
		}
		eng.customs = append(eng.customs, compiledRule{
			rule: r,
			re:   re,
			style: Style{
				ColorSlot:  slot,
				Bold:       r.Bold,
				Italic:     r.Italic,
				Underline:  r.Underline,
				Dim:        r.Dim,
				OverrideFG: r.OverrideFG,
			},
		})
	}
	return eng
}

// Scheme returns the normalized scheme ID of this engine.
func (e *Engine) Scheme() string {
	if e == nil {
		return SchemeOff
	}
	return e.scheme
}

// HighlightLine computes non-overlapping column highlight spans for a single terminal row.
// Custom rules take precedence over built-in rules on overlapping byte ranges.
func (e *Engine) HighlightLine(text string, colOfByte []int, dst []Span) []Span {
	if e == nil || e.scheme == SchemeOff || len(text) == 0 || len(colOfByte) == 0 {
		return dst
	}
	scanText := text
	if len(scanText) > MaxScanBytes {
		cut := MaxScanBytes
		for cut > 0 && !utf8.RuneStart(scanText[cut]) {
			cut--
		}
		scanText = scanText[:cut]
	}
	if len(scanText) == 0 {
		return dst
	}

	var claimed []bool
	if len(e.customs) > 0 {
		claimed = make([]bool, len(scanText))
		for _, cr := range e.customs {
			matches := cr.re.FindAllStringIndex(scanText, -1)
			for _, m := range matches {
				bStart, bEnd := m[0], m[1]
				if bStart >= bEnd {
					continue
				}
				if hasClaimed(claimed, bStart, bEnd) {
					continue
				}
				markClaimed(claimed, bStart, bEnd)
				if sp, ok := byteSpanToCols(bStart, bEnd, cr.style, colOfByte); ok {
					dst = append(dst, sp)
				}
			}
		}
	}

	var builtinBuf [32]rawSpan
	rawSpans := scanBuiltin(e.scheme, scanText, builtinBuf[:0])
	for _, rs := range rawSpans {
		if len(claimed) > 0 && hasClaimed(claimed, rs.start, rs.end) {
			continue
		}
		if sp, ok := byteSpanToCols(rs.start, rs.end, rs.style, colOfByte); ok {
			dst = append(dst, sp)
		}
	}
	return dst
}

func hasClaimed(claimed []bool, start, end int) bool {
	for i := start; i < end && i < len(claimed); i++ {
		if claimed[i] {
			return true
		}
	}
	return false
}

func markClaimed(claimed []bool, start, end int) {
	for i := start; i < end && i < len(claimed); i++ {
		claimed[i] = true
	}
}

func byteSpanToCols(bStart, bEnd int, style Style, colOfByte []int) (Span, bool) {
	if bStart < 0 || bStart >= len(colOfByte) || bEnd <= bStart {
		return Span{}, false
	}
	startCol := colOfByte[bStart]
	var endCol int
	if bEnd < len(colOfByte) {
		endCol = colOfByte[bEnd]
		if endCol <= startCol {
			endCol = startCol + 1
		}
	} else {
		lastCol := colOfByte[len(colOfByte)-1]
		// Add 2 in case the final rune on the row is a wide character; paint.go clamps to cols.
		endCol = lastCol + 2
	}
	return Span{StartCol: startCol, EndCol: endCol, Style: style}, true
}

// RuleExportEnvelope is the JSON format for exporting and importing custom highlight rules.
type RuleExportEnvelope struct {
	Version int          `json:"version"`
	Rules   []CustomRule `json:"rules"`
}

// ExportRulesJSON serializes custom highlight rules to indented JSON.
func ExportRulesJSON(rules []CustomRule) ([]byte, error) {
	clean := make([]CustomRule, len(rules))
	for i, r := range rules {
		r.ID = 0
		clean[i] = r
	}
	return json.MarshalIndent(RuleExportEnvelope{
		Version: 1,
		Rules:   clean,
	}, "", "  ")
}

// ImportRulesJSON parses and validates custom highlight rules from JSON.
func ImportRulesJSON(data []byte) ([]CustomRule, error) {
	var env RuleExportEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		return nil, fmt.Errorf("解析规则 JSON 失败：%w", err)
	}
	if env.Version != 1 {
		return nil, fmt.Errorf("不支持的规则导出版本：%d", env.Version)
	}
	if len(env.Rules) > MaxActiveCustomRules*2 {
		return nil, fmt.Errorf("规则数量超过上限（最多 %d 条）", MaxActiveCustomRules*2)
	}
	out := make([]CustomRule, 0, len(env.Rules))
	for idx, r := range env.Rules {
		r = NormalizeCustomRule(r)
		r.ID = 0
		if err := ValidateCustomRule(r); err != nil {
			return nil, fmt.Errorf("第 %d 条规则无效：%w", idx+1, err)
		}
		out = append(out, r)
	}
	return out, nil
}
