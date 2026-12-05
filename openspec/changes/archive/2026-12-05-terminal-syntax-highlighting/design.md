# Design

## Context

See `proposal.md` for motivation and scope.

SSH-Guard renders SSH and local shell panes through `github.com/egoist/mygo/plugins/terminal` (backed by Ghostty VT), with a small pinned patch (`patches/mygo-v0.10.0.patch`) applied via `scripts/with-mygo-patch`. Inside `plugins/terminal/paint.go`:

- `updateRows()` hashes each visible row (`rowKey` via `maphash`) and reuses cached `rowCache` entries across frames, even when rows scroll vertically.
- `buildRow()` runs only on newly visible or dirty rows, resolving each cell's `vt.Style` (`FG`, `BG`, `Bold`, `Italic`, `Underline`, `Strikethrough`, `Overline`) into `resolved` and applying WCAG minimum contrast (`contrasted()`).
- `vt.Terminal.AltScreen()` exposes whether the alternate screen buffer (`vim`, `htop`, `less`, `tmux`) is active.
- Terminal preferences are persisted in SQLite (`internal/store/`) and applied across open panes via `internal/desktopui/terminal_prefs.go`, which already defines 6 ANSI color schemes (`default`, `light`, `high-contrast`, `solarized-dark`, `catppuccin-mocha`, `tokyo-night`).

## Goals / Non-Goals

**Goals:**

- Keep the `mygo` patch minimal (~80–120 LOC) and generic so all lexer logic, presets, custom rules, and UI live inside `ssh-guard`.
- Achieve near-zero steady-state overhead by running highlighting only inside `buildRow()` for dirty/newly visible rows and leveraging `mygo`'s existing `rowCache`.
- Preserve raw PTY bytes, clipboard copy text, audit recordings, and existing ANSI colors by default.
- Resolve highlight colors from the active terminal's ANSI 16-color palette so every preset remains readable across all 6 dark and light themes.
- Support built-in schemes (`linux`, `logs`, `network`, `off`), user-defined RE2/keyword rules, JSON import/export, and precedence-ordered scheme binding (session override > host > host tag > global default).

**Non-Goals:**

- Stream-level ANSI SGR byte injection in `TabConn` or `sshproxy`.
- Multi-line stateful TextMate grammars, code folding (`.fold`), command outlines (`.outline`), or nested rainbow brackets.
- Direct `.lexer` file parser compatibility with WindTerm's proprietary format.

## Decisions

### 1. Thin `mygo` Render Hook vs. Stream Rewriting

- **Decision**: Extend `patches/mygo-v0.10.0.patch` with a minimal `RowHighlighter` hook invoked inside `buildRow()`, rather than rewriting PTY output in `TabConn`.
- **Interface**:
  ```go
  // In github.com/egoist/mygo/plugins/terminal
  type HighlightStyle struct {
      ColorSlot  uint8 // 0 = unchanged, 1..16 = ANSI palette index+1
      BgSlot     uint8 // 0 = unchanged, 1..16 = ANSI palette index+1
      Bold       bool
      Italic     bool
      Underline  bool
      OverrideFG bool  // when false, only applies if cell has default FG (s.FG.Kind == 0)
      OverrideBG bool  // when false, only applies if cell has default BG (!hasBg)
  }

  type HighlightSpan struct {
      StartCol int // inclusive cell column
      EndCol   int // exclusive cell column
      Style    HighlightStyle
  }

  type RowHighlighter interface {
      Version() uint64
      AllowAltScreen() bool
      HighlightRow(text string, colOfByte []int, dst []HighlightSpan) []HighlightSpan
  }
  ```
- **Cache invalidation**: `view` stores `hlVersion uint64` and `hlAlt bool`. When `hl.Version()` or `altScreen` changes, `prev = nil` forces a clean viewport rebuild—identical to how `colors != v.colors` already invalidates `rowCache`.
- **Overlay precedence**: `buildRow()` merges `HighlightSpan` styles into each cell's `resolved` style before shaping runs. Selection highlights (`line.sel`) and search matches (`v.matches`) continue to render on top in `draw()`, preserving higher visual priority.
- **Rationale**: Non-destructive to PTY bytes, recording, and clipboard; immune to TCP packet fragmentation; automatically skips unchanged rows on scroll; and allows instant live toggling on already-rendered output.
- **Alternative considered**: Injecting ANSI escape codes in `TabConn` (`internal/desktopui/session_tab.go`). Rejected because it breaks cursor positioning in TUI apps, requires tracking/restoring arbitrary SGR states across fragmented chunks, cannot retroactively toggle existing screen content, and risks corrupting recordings or selection.

### 2. Hybrid Fast Single-Line Lexer in `internal/termhighlight`

- **Decision**: Implement a two-stage single-line highlighter in `internal/termhighlight`:
  1. **Built-in tokenizers (Go hand-written scanners + fast byte prechecks)** for high-frequency WindTerm-style tokens:
     - Log levels & status keywords (`ERROR`, `FATAL`, `PANIC`, `FAIL`, `EXCEPTION`, `WARN`, `WARNING`, `INFO`, `OK`, `SUCCESS`, `ACTIVE`, `DEBUG`, `TRACE`)
     - Negation / denial keywords (`not`, `no`, `false`, `denied`, `refused`, `timeout`, `unreachable`, `down`, `closed`)
     - Network & identifiers: IPv4 (with optional `:port` / `/cidr`), IPv6, MAC addresses, HTTP/HTTPS/SSH URLs, absolute Unix file paths (`/etc/...`, `/var/log/...`), UUIDs
     - Structured literals: ISO-8601 / syslog timestamps, hex values (`0x...`), numbers/sizes (`128MB`, `99.5%`), quoted strings (`"..."`, `'...'`), CLI flags (`--long-flag`, `-f`)
     - Network-scheme extras (for `network` preset): interface names (`eth0`, `ens192`, `Gi0/1`, `vlan10`), BGP/OSPF/Link states (`UP`, `DOWN`, `ESTABLISHED`, `IDLE`)
  2. **Custom user rules** compiled with Go standard `regexp` (RE2, linear-time guaranteed, zero ReDoS risk), supporting literal keyword or regex mode, case-insensitive flag, target scheme (`all` or specific scheme), priority ordering, and `OverrideFG` flag.
- **Span conflict resolution**: Higher-priority spans win on overlapping columns: `User Custom Rules (sorted by priority)` > `Built-in Semantic Rules (ordered from specific to general: URL > IP/MAC/UUID/Timestamp > Log/Status/Negation > Path/Flag/String > Number)`.
- **Performance guardrails**: Cap per-row scanned length at `2048` bytes and cap active custom rules at `64` per session; reuse scratch buffers (`dst []HighlightSpan`, row UTF-8 bytes, and byte-to-column map) per `view` to avoid per-frame allocations.
- **Alternative considered**: Running 30+ independent regular expressions on every cell row. Rejected because Go's `regexp` is fast individually, but 30+ passes per dirty row under `cat` / `yes` floods would noticeably increase CPU and GC pressure; hand-written scanners with ASCII dispatch tables handle common tokens in a single pass.

### 3. Theme-Adaptive Semantic Palette Mapping

- **Decision**: Rules specify a **semantic color slot** (`danger`, `warning`, `success`, `info`, `accent`, `string`, `number`, `muted`) rather than hardcoded RGB values. Each slot maps to a standard ANSI 16-color index (`1..16`) resolved from `v.colors.Palette` inside `paint.go`:
  - `danger` -> Red (`1`) / Bright Red (`9`)
  - `warning` -> Yellow (`3`) / Bright Yellow (`11`)
  - `success` -> Green (`2`) / Bright Green (`10`)
  - `info` -> Cyan (`6`) / Bright Cyan (`14`)
  - `accent` -> Blue (`4`) / Bright Blue (`12`) or Magenta (`5`)
  - `muted` -> Bright Black (`8`)
- **Rationale**: All 6 built-in themes (`default`, `light`, `high-contrast`, `solarized-dark`, `catppuccin-mocha`, `tokyo-night`) already curate legible ANSI 16 palettes, and `paint.go` automatically runs `contrasted()` if minimum contrast is enabled.

### 4. Scheme Resolution Precedence & Persistence

- **Decision**: Resolve the active highlight scheme for any terminal pane using a strict 4-level hierarchy:
  1. **Per-tab runtime override** (in-memory only, set via terminal context menu or application menu `View / Terminal -> Syntax Highlighting`).
  2. **Host binding** (`hosts.highlight_scheme` column, `''` means inherit).
  3. **Host tag binding** (`tag_highlight_schemes` table mapping `tag_id -> scheme_id`; when a host has multiple bound tags, deterministic alphabetical tag-name order selects the winner).
  4. **Global default** (`settings` key `terminal_highlight_scheme`, defaulting to `linux`, plus `terminal_highlight_alt_screen` defaulting to `false`).
  - Local shell tabs skip levels 2–3 and use `runtime override > global default`.
- **Persistence**: Add a new SQLite migration in `internal/store/migrations.go`:
  - `ALTER TABLE hosts ADD COLUMN highlight_scheme TEXT NOT NULL DEFAULT '';`
  - `CREATE TABLE tag_highlight_schemes (tag_id INTEGER PRIMARY KEY REFERENCES tags(id) ON DELETE CASCADE, scheme_id TEXT NOT NULL CHECK (scheme_id IN ('linux','logs','network','off')));`
  - `CREATE TABLE highlight_rules (...)` storing `id`, `name`, `pattern`, `match_mode` (`literal`/`regex`), `ignore_case`, `scheme_scope` (`all`/`linux`/`logs`/`network`), `color_slot`, `bold`, `italic`, `underline`, `override_fg`, `priority`, `enabled`.
  - Include `highlight_rules`, `tag_highlight_schemes`, and `hosts.highlight_scheme` in encrypted vault backup/restore (`internal/store/vault_backup.go` / `vault_restore.go`).

### 5. Anti-Bloat UI Integration

- **Decision**: Follow `AGENTS.md` strictly—no new permanent toolbar badges or status-bar clutter:
  - **Terminal Preferences modal** (`internal/desktopui/terminal_prefs.go`): Add a compact "语法高亮方案" dropdown (`Linux / Shell`, `日志`, `网络设备`, `关闭`), an "在备用屏幕（如 less）启用" checkbox (with tooltip explaining default exclusion of `vim`/`htop`), and a "管理自定义规则…" button opening a focused modal for CRUD + JSON import/export + tag bindings.
  - **Host Editor modal** (`internal/desktopui/host_modal.go`): Add a single "语法高亮" selector (`跟随全局/标签`, `Linux / Shell`, `日志`, `网络设备`, `关闭`).
  - **Quick Toggle**: Add a menu entry under `Terminal` (`语法高亮` submenu + shortcut `Cmd+Shift+H` / `Ctrl+Shift+H` to toggle current pane between active scheme and `off`) without adding extra chrome to the tab bar.

## Risks / Trade-offs

- **[Risk] Upgrading `mygo` later requires rebasing `patches/mygo-v0.10.0.patch`** -> **Mitigation**: Keep the patch surface strictly limited to the `RowHighlighter` interface and ~50 lines in `paint.go`/`terminal.go`, with dedicated native unit tests in `patches/mygo-v0.10.0.patch` verified via `go run ./scripts/with-mygo-patch test`.
- **[Risk] Soft-wrapped long tokens (e.g., a URL wrapping across two visual rows) split across `buildRow()` calls** -> **Mitigation**: Phase 1 scans each visual row independently for maximum cache locality and O(dirty rows) speed; because URLs/IPs/keywords on single rows cover >95% of cases, soft-wrap stitching can be added later inside `updateRows()` without changing the `termhighlight` API if needed.
- **[Risk] Over-aggressive highlighting makes busy terminal output look noisy** -> **Mitigation**: Default to conservative ANSI preservation (`OverrideFG: false`), tune built-in schemes to calm semantic palette slots, and make `Cmd/Ctrl+Shift+H` an instant one-key toggle.
- **[Risk] Invalid or pathological user regexes** -> **Mitigation**: Validate regexes on save/import with `regexp.Compile` (RE2 guarantees linear time), cap pattern length (`<= 512` chars) and active rule count (`<= 64`), and surface clear inline validation errors.

## Migration Plan

1. Append the new SQLite schema migration to `migrations` in `internal/store/migrations.go` (backward-compatible additive migration; existing databases upgrade seamlessly on open with `highlight_scheme = ''` and default global scheme `linux`).
2. Update vault backup/restore schemas to preserve highlight rules and bindings while remaining able to restore older backups cleanly (defaulting missing tables/fields to empty).
3. Update `patches/mygo-v0.10.0.patch` and run `go run ./scripts/with-mygo-patch test github.com/egoist/mygo/plugins/terminal` to confirm existing search and new highlight tests pass.
