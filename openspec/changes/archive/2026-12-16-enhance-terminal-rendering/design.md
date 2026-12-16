# Design

## Context

See `proposal.md` for motivation and capability scope.

Currently:
- `internal/desktopui/session_tab.go` constructs `terminal.Terminal` via `github.com/egoist/mygo/plugins/terminal` (`v0.10.0`) with `PaddingColor` left at zero (`PaddingBackground`), `MinimumContrast` left at `0`, `Font.Thicken` / `Font.Features` unset, and `TabConn` implementing only `Resize(cols, rows int) error`.
- `internal/desktopui/workspace_tabs.go` renders split panes (up to 4) via `renderTerminalSplit` -> `renderTerminalPane`, distinguishing the focused pane only via its thin title strip text color.
- `patches/mygo-v0.10.0.patch` adds `HighlightStyle`, `RowHighlighter`, and `prepareRowHighlight` in `plugins/terminal/highlight.go`, invoking the highlighter row-by-row inside `buildRow()` using `vt.RenderState`. `HighlightStyle` currently encodes 5 bit flags (`Bold`, `Italic`, `Underline`, `OverrideFG`, `OverrideBG`). Meanwhile, `plugins/terminal/search.go` (in the same patch) already uses `rs.RowWrapped()` to join soft-wrapped rows into logical lines, and `plugins/terminal/paint.go` already supports faint/dim foreground rendering via `r.fg.Alpha(0.5)`.

## Goals / Non-Goals

**Goals:**
- Expose high-value rendering options already built into `mygo@v0.10.0` (`PaddingExtend`, `MinimumContrast`, `Font.Thicken`, `Font.Features`, `ResizePixels`) with zero extra third-party dependencies and full runtime reactivity where supported.
- Provide subtle, zero-clutter inactive-pane dimming in multi-pane split tabs that preserves pointer click-to-focus ergonomics and never interferes with single-pane or zoomed views.
- Extend `patches/mygo-v0.10.0.patch` cleanly so render-layer highlighting handles soft-wrapped logical lines across viewport rows and supports `Dim` (Faint) without regressing scrollback memory or `rowCache` hit rates.

**Non-Goals:**
- Enabling Kitty graphics protocol inline images (`ImageLimit` stays `-1` for security and memory discipline).
- Exposing the entire multi-hundred Ghostty theme catalog or adding custom theme editors in this change.
- Adding OSC 133 visual command blocks or scrollbar match markers (deferred to a future iteration).

## Decisions

### 1. Native Terminal Rendering Preferences & Defaults
- **Padding extension**: Set `PaddingColor: terminal.PaddingExtend` unconditionally on both SSH (`newSSHPane`) and local (`newLocalTerminalInstance`) terminals. `PaddingExtend` only extends rows whose every cell has an explicit non-default background (full-screen TUIs like `vim`/`tmux`/`htop`), leaving normal shell output untouched.
- **Minimum contrast (`MinimumContrast`)**: Expose discrete WCAG presets in `terminalPreferences` (`0` / `1.0` off, `3.0` mild, `4.5` WCAG AA, `7.0` WCAG AAA; default `1.0` / off so existing theme colors stay unchanged unless opted in). Apply live via `tab.term.SetMinimumContrast(ratio)` in `applyTerminalPreferences()`.
- **Font thickening & ligatures**:
  - Add `FontThicken bool` (default `false`; UI control shown on macOS or annotated as macOS-only since `mygo` ignores it on Linux/Windows) mapped to `terminal.Font.Thicken`.
  - Add `FontLigatures bool` (default `true` to preserve existing font behavior when unset; when `false`, pass `Features: []string{"-calt", "-liga"}` to `terminal.Font.Features`, matching Ghostty's `font-feature = -calt, -liga`).
  - Both apply live via `tab.term.SetFont(font)`.
- **Alternative considered**: Exposing arbitrary free-form OpenType feature strings. Rejected to avoid UI clutter and invalid tag confusion; a clean boolean toggle covers 95% of coding-font ligature use cases.

### 2. Pixel-Aware SSH PTY Resize (`ResizePixels`)
- Implement `ResizePixels(cols, rows, cellWidth, cellHeight int) error` on `TabConn` (keeping `Resize(cols, rows int) error` for compatibility).
- Store `cellW, cellH` alongside `cols, rows` in `TabConn` so `Attach()` forwards the latest pixel geometry when a session connects.
- On `sshproxy.LiveSession`, add `ResizePixels(cols, rows, cellW, cellH int) error`:
  - When `cellW > 0 && cellH > 0`, send RFC 4254 `window-change` payload (`cols`, `rows`, `cols*cellW`, `rows*cellH` as `uint32`s via `s.session.SendRequest("window-change", false, ssh.Marshal(...))`).
  - Fall back to `s.session.WindowChange(rows, cols)` when pixel dimensions are zero.
- **Alternative considered**: Only calling `x/crypto/ssh`'s `WindowChange(h, w)`. That hardcodes `WidthPx = 0, HeightPx = 0`, which breaks `TIOCGWINSZ` pixel queries and SGR 1016 pixel mouse positioning.

### 3. Inactive Split-Pane Dimming
- Render a non-interactive translucent dark overlay (`ui.RGBA(0, 0, 0, 0.22)` or theme-adaptive subtle veil) positioned `Absolute().Fill()` over the terminal pane container in `renderTerminalPane` **only when**:
  - `active.workspace != nil && active.workspace.root.count() >= 2`
  - `active.workspace.zoomed == nil`
  - `active != a.activeSessionTab()`
- Ensure the overlay uses `PointerEvents(false)` (or sits inside the existing `ObserveInput` wrapper without intercepting clicks/scrolls) so clicking anywhere on a dimmed pane immediately focuses it and passes pointer events through cleanly.
- **Alternative considered**: Modifying `terminal.Theme` per pane when focus changes. Rejected because calling `SetTheme()` invalidates every `rowCache` entry on every focus switch, causing unnecessary full-pane re-shaping and redraw churn. A GPU-composited translucent overlay costs essentially zero CPU and preserves `rowCache`.

### 4. Soft-Wrapped Logical-Line Highlighting in `mygo-v0.10.0.patch`
- **Problem**: `updateRows()` currently iterates rows sequentially and calls `buildRow()` -> `prepareRowHighlight(cells, cols, hl)` on a single physical row. When a long token (URL, path, JSON, regex) wraps onto row `y+1` (signaled by `rs.RowWrapped()` on row `y`), each row is scanned in isolation and the token breaks.
- **Approach**:
  - In `updateRows()` (only when `hl != nil` and highlighting is active for this frame, i.e., not muted by alt-screen), perform a lightweight pre-pass (or bounded lookahead/group pass) over the visible viewport rows using `rs.RowWrapped()` to partition rows `[0..rows)` into logical-line groups `[startY..endY]` (capped at a small safety bound, e.g., `MaxScanBytes = 2048` bytes per logical line, matching `termhighlight.MaxScanBytes`).
  - For single-row logical lines (`startY == endY`, the common case), keep the exact zero-extra-work fast path (`rowCache` lookup by `rowKey` -> `buildRow`).
  - For multi-row soft-wrapped groups (`endY > startY`):
    1. Build the logical-line byte buffer and parallel `(rowOffset, col)` mapping across `startY..endY` (reusing view scratch slices).
    2. Run `hl.HighlightRow(text, logicalColOfByte, scratch)` once per logical line, where `logicalColOfByte` encodes monotonic logical column indices `(y - startY)*cols + x`.
    3. Slice each returned `HighlightSpan` back into per-row `[StartCol, EndCol)` segments for rows `startY..endY`.
    4. Mix a small logical-highlight signature (e.g., hash of the row's assigned highlight spans + `hlVersion`) into `rowKey` for wrapped rows so `rowCache` stays sound when an earlier or later wrapped row changes without forcing full-screen rebuilds on non-wrapped rows.
- **Alternative considered**: Passing raw `vt.RenderState` into `termhighlight`. Rejected to keep `termhighlight` completely decoupled from `mygo`/`vt` internals and testable in pure Go.

### 5. `Dim` (Faint) Highlight Attribute
- Extend `HighlightStyle` in `patches/mygo-v0.10.0.patch` with `Dim bool`, mapped to bit `32` (`flags & 32 != 0`) in `SetHighlightFunc` (preserving backward compatibility with existing bit flags `1, 2, 4, 8, 16`).
- In `applyHighlight()` (`plugins/terminal/highlight.go`), when `hl.Dim` is true, apply `st.fg = st.fg.Alpha(0.55)` and `st.shapeFg = st.shapeFg.Alpha(0.55)` (after contrast calculation, matching `paint.go`'s `s.Faint` semantics while keeping readability slightly gentler at `0.55`).
- Add `Dim bool` to `termhighlight.Style` and `termhighlight.CustomRule` (`json:"dim,omitempty"`).
- In built-in presets (`internal/termhighlight/lexer.go`): apply `Dim: true` to timestamps and `DEBUG`/`TRACE` log-level tokens (in `logs` and `linux` schemes) so secondary noise recedes visually while errors, warnings, IPs, paths, and URLs stand out.
- Persist `dim INTEGER NOT NULL DEFAULT 0` on `highlight_rules` via an idempotent additive SQLite migration (`ALTER TABLE highlight_rules ADD COLUMN dim INTEGER NOT NULL DEFAULT 0`) and expose a `淡化 (Dim)` checkbox in the Custom Highlight Rule editor modal (`internal/desktopui/terminal_highlight.go`).

## Risks / Trade-offs

- **[Risk] Soft-wrapped logical-line assembly adds per-frame work during high-throughput output** -> Mitigation: Only group rows when `rs.RowWrapped()` is true (non-wrapped lines take the existing fast path), reuse scratch buffers on `view`, and cap logical-line assembly at `2048` bytes (`termhighlight.MaxScanBytes`).
- **[Risk] Inactive-pane overlay could block mouse click-to-focus or scroll events** -> Mitigation: Verify in `mygo/ui` how overlay elements pass pointer events (use non-hit-testing overlay or draw after children via `ui.Painter` / `PointerEvents(false)`), and add a `desktopui` test verifying clicking an inactive pane still activates it.
- **[Risk] `SendRequest("window-change", ...)` pixel payload compatibility with older SSH servers** -> Mitigation: RFC 4254 §6.7 defines `window-change` with 4 `uint32` fields (`cols, rows, width_px, height_px`); sending valid non-zero pixel dimensions is strictly RFC-compliant, and `Resize(cols, rows)` remains as fallback when cell dimensions are unavailable.
- **[Risk] SQLite schema migration for `highlight_rules.dim` and vault backup restore compatibility** -> Mitigation: Use an idempotent `ALTER TABLE` migration with `DEFAULT 0`, and default missing `dim` fields in legacy JSON backups/imports to `false`.

## Migration Plan

1. Apply additive SQLite migration adding `dim` column (default `0`) to `highlight_rules`; existing databases and vault backups upgrade seamlessly with zero data loss.
2. New `terminalPreferences` JSON fields (`minimum_contrast`, `font_thicken`, `font_ligatures`) default cleanly (`1.0` / off, `false`, `true`) when absent from existing `ui_prefs` records.
3. Update `patches/mygo-v0.10.0.patch` and run `go run ./scripts/with-mygo-patch test github.com/egoist/mygo/plugins/terminal -run '^TestSSHGuard' -count=1 -v` alongside the full `ssh-guard` test suite.
