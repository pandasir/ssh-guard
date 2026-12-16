package termhighlight

import "strings"

const (
	SchemeInherit = ""
	SchemeLinux   = "linux"
	SchemeLogs    = "logs"
	SchemeNetwork = "network"
	SchemeOff     = "off"
	SchemeAll     = "all"

	MatchModeLiteral = "literal"
	MatchModeRegex   = "regex"

	MaxScanBytes         = 2048
	MaxPatternLength     = 512
	MaxActiveCustomRules = 64
)

// Semantic color slot names resolved from the active terminal ANSI 16 palette.
const (
	SlotDanger  = "danger"
	SlotWarning = "warning"
	SlotSuccess = "success"
	SlotInfo    = "info"
	SlotAccent  = "accent"
	SlotString  = "string"
	SlotNumber  = "number"
	SlotMuted   = "muted"
)

// SchemeOption describes a selectable highlight scheme.
type SchemeOption struct {
	ID    string
	Label string
}

// BuiltinSchemes lists all concrete highlight schemes in display order.
var BuiltinSchemes = []SchemeOption{
	{ID: SchemeLinux, Label: "Linux / Shell"},
	{ID: SchemeLogs, Label: "日志（Logs）"},
	{ID: SchemeNetwork, Label: "网络设备（Network）"},
	{ID: SchemeOff, Label: "关闭"},
}

// ColorSlotOption describes a selectable semantic color slot for custom rules.
type ColorSlotOption struct {
	ID         string
	Label      string
	PaletteIdx uint8 // 1-based ANSI 16 palette index (1..16)
}

// ColorSlots lists all supported semantic color slots.
var ColorSlots = []ColorSlotOption{
	{ID: SlotDanger, Label: "危险红", PaletteIdx: 2},   // ANSI 1 (Red)
	{ID: SlotWarning, Label: "警告黄", PaletteIdx: 4},  // ANSI 3 (Yellow)
	{ID: SlotSuccess, Label: "成功绿", PaletteIdx: 3},  // ANSI 2 (Green)
	{ID: SlotInfo, Label: "信息青", PaletteIdx: 7},     // ANSI 6 (Cyan)
	{ID: SlotAccent, Label: "强调蓝", PaletteIdx: 5},   // ANSI 4 (Blue)
	{ID: SlotString, Label: "字符紫", PaletteIdx: 6},   // ANSI 5 (Magenta)
	{ID: SlotNumber, Label: "数值亮青", PaletteIdx: 15}, // ANSI 14 (Bright Cyan)
	{ID: SlotMuted, Label: "次要灰", PaletteIdx: 9},    // ANSI 8 (Bright Black)
}

// Style describes render-time style attributes for a highlighted span.
type Style struct {
	ColorSlot  uint8 // 0 = unchanged, 1..16 = ANSI palette index + 1
	BgSlot     uint8
	Bold       bool
	Italic     bool
	Underline  bool
	Dim        bool
	OverrideFG bool
	OverrideBG bool
}

// Span is a half-open column range [StartCol, EndCol) on a single terminal row.
type Span struct {
	StartCol int
	EndCol   int
	Style    Style
}

// CustomRule defines a user-managed keyword or regex highlight rule.
type CustomRule struct {
	ID          int64  `json:"id,omitempty"`
	Name        string `json:"name"`
	Pattern     string `json:"pattern"`
	MatchMode   string `json:"match_mode"`   // "literal" | "regex"
	IgnoreCase  bool   `json:"ignore_case"`
	SchemeScope string `json:"scheme_scope"` // "all" | "linux" | "logs" | "network"
	ColorSlot   string `json:"color_slot"`
	Bold        bool   `json:"bold"`
	Italic      bool   `json:"italic"`
	Underline   bool   `json:"underline"`
	Dim         bool   `json:"dim,omitempty"`
	OverrideFG  bool   `json:"override_fg"`
	Priority    int    `json:"priority"`
	Enabled     bool   `json:"enabled"`
}

// NormalizeScheme returns a valid concrete scheme ID, defaulting unknown values to SchemeLinux.
func NormalizeScheme(id string) string {
	switch strings.ToLower(strings.TrimSpace(id)) {
	case SchemeLinux:
		return SchemeLinux
	case SchemeLogs:
		return SchemeLogs
	case SchemeNetwork:
		return SchemeNetwork
	case SchemeOff:
		return SchemeOff
	default:
		return SchemeLinux
	}
}

// NormalizeBindingScheme returns a valid binding scheme ID ("" for inherit, or a concrete scheme).
func NormalizeBindingScheme(id string) string {
	s := strings.ToLower(strings.TrimSpace(id))
	if s == "" {
		return SchemeInherit
	}
	switch s {
	case SchemeLinux, SchemeLogs, SchemeNetwork, SchemeOff:
		return s
	default:
		return SchemeInherit
	}
}

// IsValidScheme reports whether id is one of the concrete built-in scheme IDs.
func IsValidScheme(id string) bool {
	switch id {
	case SchemeLinux, SchemeLogs, SchemeNetwork, SchemeOff:
		return true
	default:
		return false
	}
}

// PaletteSlotForColor resolves a semantic slot name to a 1-based ANSI 16 palette slot.
func PaletteSlotForColor(name string) (uint8, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case SlotDanger:
		return 2, true
	case SlotWarning:
		return 4, true
	case SlotSuccess:
		return 3, true
	case SlotInfo:
		return 7, true
	case SlotAccent:
		return 5, true
	case SlotString:
		return 6, true
	case SlotNumber:
		return 15, true
	case SlotMuted:
		return 9, true
	default:
		return 0, false
	}
}

// ResolveEffectiveScheme resolves the active scheme with precedence:
// runtimeOverride > hostScheme > tagSchemes (first sorted bound tag) > globalDefault.
func ResolveEffectiveScheme(runtimeOverride, hostScheme string, hostTags []string, tagBindings map[string]string, globalDefault string) string {
	if s := NormalizeBindingScheme(runtimeOverride); s != SchemeInherit {
		return s
	}
	if s := NormalizeBindingScheme(hostScheme); s != SchemeInherit {
		return s
	}
	if len(hostTags) > 0 && len(tagBindings) > 0 {
		bestTag := ""
		bestScheme := ""
		for _, tag := range hostTags {
			key := strings.ToLower(strings.TrimSpace(tag))
			if key == "" {
				continue
			}
			if bound, ok := tagBindings[key]; ok {
				if norm := NormalizeBindingScheme(bound); norm != SchemeInherit {
					if bestTag == "" || key < bestTag {
						bestTag = key
						bestScheme = norm
					}
				}
			}
		}
		if bestScheme != "" {
			return bestScheme
		}
	}
	return NormalizeScheme(globalDefault)
}
