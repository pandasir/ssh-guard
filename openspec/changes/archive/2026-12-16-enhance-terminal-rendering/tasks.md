# Tasks

## 1. Native Terminal Rendering Polish & Pixel-Aware Resize

- [x] 1.1 Extend `terminalPreferences` (`internal/desktopui/terminal_prefs.go` and `ui_prefs` persistence in `internal/desktopui/app.go`) with `MinimumContrast` (`1.0`, `3.0`, `4.5`, `7.0`), `FontThicken` (`bool`), and `FontLigatures` (`bool`, default `true`), wire them to `terminal.Font` and `terminal.Terminal.SetMinimumContrast`, expose controls in the Terminal Preferences modal, and verify normalization, persistence, and live update via `go run ./scripts/with-mygo-patch test ./internal/desktopui -run TestTerminalPrefs -count=1`.
- [x] 1.2 Enable `PaddingColor: terminal.PaddingExtend` and pass `MinimumContrast` in `newSSHPane` and `newLocalTerminalInstance` (`internal/desktopui/session_tab.go`), and verify terminal initialization options via unit tests in `internal/desktopui`.
- [x] 1.3 Implement `ResizePixels(cols, rows, cellWidth, cellHeight int) error` on `sshproxy.LiveSession` (`internal/sshproxy/session.go`) sending RFC 4254 `window-change` pixel dimensions (with fallback to `WindowChange` when cell pixels are zero) and on `TabConn` (`internal/desktopui/session_tab.go`), and verify with unit tests in `internal/sshproxy` and `internal/desktopui`.

## 2. Inactive Split-Pane Visual Dimming

- [x] 2.1 Render a subtle non-interactive dim overlay over non-focused panes in `renderTerminalPane` (`internal/desktopui/workspace.go` / `workspace_tabs.go`) only when the workspace tab has two or more split panes and is not zoomed, and verify via `go run ./scripts/with-mygo-patch test ./internal/desktopui -run 'TestWorkspaceTabs|TestSplit' -count=1` that single-pane and zoomed layouts stay undimmed and clicking a dimmed pane still focuses it.

## 3. MyGo Patch: Soft-Wrapped Logical-Line Highlighting & Dim Style

- [x] 3.1 Update `patches/mygo-v0.10.0.patch` (`plugins/terminal/highlight.go`, `paint.go`) to add `Dim bool` (bit `32` in `SetHighlightFunc`, applying foreground alpha dimming in `applyHighlight`) and assemble consecutive soft-wrapped viewport rows (`rs.RowWrapped()`, bounded by 2048 bytes) into logical lines for `RowHighlighter` while keeping single-row fast path and sound `rowCache` keys.
- [x] 3.2 Add native patch tests in `patches/mygo-v0.10.0.patch` (`plugins/terminal/highlight_test.go`) covering soft-wrapped multi-row highlight continuity, hard-newline separation, `Dim` alpha rendering, and alt-screen/cache invalidation, and verify with `go run ./scripts/with-mygo-patch test github.com/egoist/mygo/plugins/terminal -run '^TestSSHGuard' -count=1 -v`.

## 4. Syntax Highlight Engine, Storage, and UI Integration for Dim

- [x] 4.1 Add `Dim bool` to `termhighlight.Style` and `termhighlight.CustomRule` (`internal/termhighlight/`), apply `Dim: true` to low-priority noise tokens (timestamps and `DEBUG`/`TRACE` markers) in built-in `logs`/`linux` presets, and verify with `go test ./internal/termhighlight -count=1`.
- [x] 4.2 Add an idempotent SQLite migration for `highlight_rules.dim` (`internal/store/migrations.go`, `internal/store/highlight_rules.go`, backup/restore serialization) and verify legacy upgrade, CRUD, and vault backup round-trips via `go test ./internal/store -run 'TestHighlight|TestMigration|TestVault' -count=1`.
- [x] 4.3 Wire the `Dim` bit (`flags |= 32`) in `internal/desktopui/terminal_highlight.go`, add a `淡化 (Dim)` checkbox to the Custom Highlight Rules editor modal and JSON import/export, and verify via `go run ./scripts/with-mygo-patch test ./internal/desktopui -run TestTerminalHighlight -count=1`.

## 5. End-to-End Verification

- [x] 5.1 Run the full test suite (`go run ./scripts/with-mygo-patch test ./...`) and `patches/README.md` patch tests, and confirm no regressions in memory, race, or UI behavior.
