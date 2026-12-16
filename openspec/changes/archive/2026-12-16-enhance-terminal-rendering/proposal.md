# Proposal

## Why

`ssh-guard` already ships a native `libghostty-vt` + MyGo GPU/CPU terminal with split panes and render-layer WindTerm-style syntax highlighting, but leaves several high-impact rendering ergonomics unexposed or incomplete: full-screen TUI applications show mismatched padding borders, low-contrast remote ANSI text can be hard to read, font thickening and OpenType ligatures are not configurable, split panes lack inactive-pane dimming to prevent typing into the wrong host, and render-layer syntax highlighting currently stops at physical row boundaries and lacks a Dim/Faint style for de-emphasizing noisy tokens. Addressing these gaps raises daily readability, visual polish, and multi-pane operational safety with minimal complexity.

## What Changes

- **Native rendering polish (zero-patch MyGo / Ghostty capabilities)**:
  - Enable `terminal.PaddingExtend` by default on SSH and local terminal panes so full-screen TUI applications (`vim`, `tmux`, `htop`, `lazygit`) extend edge cell backgrounds seamlessly across terminal padding.
  - Expose WCAG minimum contrast (`MinimumContrast`), font thickening (`Font.Thicken` on macOS), and font ligature toggle (`Font.Features` controlling `calt`/`liga`) in Terminal Preferences with immediate live application to open panes and local persistence.
  - Implement `ResizePixels(cols, rows, cellWidth, cellHeight int) error` on `TabConn` and forward pixel dimensions in SSH `window-change` requests so remote TUI programs and pixel mouse reporting receive accurate cell geometry.
- **Inactive split-pane visual dimming**:
  - Apply a subtle, configurable-free or restrained dim overlay to non-focused panes in multi-pane split tabs (while keeping single-pane tabs and zoomed panes undimmed) so active keyboard focus is immediately obvious across concurrent SSH sessions.
- **Render-layer syntax highlighting enhancements**:
  - Extend the MyGo terminal render-layer highlight hook (`patches/mygo-v0.10.0.patch`) to assemble soft-wrapped logical lines across consecutive viewport rows so long URLs, Unix paths, UUIDs, and log tokens spanning soft-wrapped rows highlight continuously without breaking at wrap boundaries.
  - Add `Dim` (Faint) attribute support to `HighlightStyle`, `termhighlight.Style`, built-in schemes (e.g., de-emphasizing timestamps / `DEBUG` noise), and custom highlight rules (including UI toggle and JSON import/export).

## Capabilities

### New Capabilities
<!-- None; all enhancements extend existing durable desktop UI and terminal syntax highlighting capabilities. -->

### Modified Capabilities
- `desktop-native-ui`: Extend `Terminal interaction and appearance preferences` with WCAG minimum contrast, font thickening, and ligature controls; enable seamless TUI padding extension and pixel-aware PTY resize reporting; add inactive split-pane dimming under `Independent SSH panes in a terminal tab`.
- `terminal-syntax-highlighting`: Extend render-layer syntax highlighting to preserve token matches across soft-wrapped logical lines and support a `Dim` (Faint) text attribute in built-in presets and custom highlight rules.

## Impact

- **Desktop UI & preferences**: `internal/desktopui/session_tab.go`, `internal/desktopui/terminal_prefs.go`, `internal/desktopui/terminal_prefs_test.go`, `internal/desktopui/app.go` (UI prefs persistence), `internal/desktopui/workspace_tabs.go`, `internal/desktopui/workspace.go`, `internal/desktopui/terminal_highlight.go`.
- **SSH session resize**: `internal/sshproxy/session.go` (pixel-aware `window-change` payload alongside existing `Resize`).
- **Syntax highlight engine & persistence**: `internal/termhighlight/` (`termhighlight.go`, `lexer.go`, `rules.go`, tests) and `internal/store/highlight_rules.go` / `migrations.go` (additive `dim` column on custom highlight rules with safe default `0`).
- **MyGo terminal patch**: `patches/mygo-v0.10.0.patch` (`highlight.go`, `paint.go`, `highlight_test.go`) for soft-wrapped logical-row highlighting and `Dim`/`Faint` style bit.
