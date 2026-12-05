# Tasks

## 1. MyGo Render-Layer Highlight Hook

- [x] 1.1 Extend `patches/mygo-v0.10.0.patch` with `HighlightStyle`, `HighlightSpan`, `RowHighlighter`, and `Terminal.SetHighlighter` wired into `paint.go`'s `updateRows()`/`buildRow()` (respecting default FG preservation, `OverrideFG`, `AltScreen()`, version-based `rowCache` invalidation, and selection/search z-order) and verify `go run ./scripts/with-mygo-patch test github.com/egoist/mygo/plugins/terminal -run '^TestSSHGuard' -count=1 -v` passes.
- [x] 1.2 Add native patch unit tests covering dirty-row cache invalidation on scheme/version change, ANSI FG preservation vs. `OverrideFG`, wide UTF-8 column alignment, and alt-screen suspension, update `patches/README.md`, and verify the patch test suite passes via `go run ./scripts/with-mygo-patch test github.com/egoist/mygo/plugins/terminal -count=1`.

## 2. Core Syntax Highlighting Engine (`internal/termhighlight`)

- [x] 2.1 Implement the `internal/termhighlight` package with semantic color slot definitions (`danger`, `warning`, `success`, `info`, `accent`, `string`, `number`, `muted`) mapped to ANSI 16 palette indices and built-in single-line tokenizers for `linux`, `logs`, `network`, and `off` schemes; verify unit tests cover log levels, negation words, IPv4/IPv6/MAC, URLs, paths, timestamps, UUIDs, numbers/hex, quoted strings, CLI flags, and network states via `go test ./internal/termhighlight -v`.
- [x] 2.2 Implement custom rule compilation (literal & RE2 regex, case sensitivity, scheme scope, priority, `OverrideFG`, pattern length/count caps), span overlap resolution (custom > built-in), JSON import/export validation, and per-row scan benchmarks; verify unit tests and benchmarks pass via `go test ./internal/termhighlight -bench=. -benchmem`.

## 3. SQLite Persistence & Vault Backup Integration (`internal/store`)

- [x] 3.1 Add the additive SQLite schema migration in `internal/store/migrations.go` (`hosts.highlight_scheme`, `tag_highlight_schemes`, `highlight_rules`) and implement CRUD + scheme resolution helpers in `internal/store/highlight_rules.go`; verify migration and CRUD unit tests pass via `go test ./internal/store -run 'Highlight|Migration' -v`.
- [x] 3.2 Include `highlight_rules`, `tag_highlight_schemes`, and `hosts.highlight_scheme` in encrypted vault backup and restore (`internal/store/vault_backup.go`, `internal/store/vault_restore.go`) with backward-compatible restore of older backups; verify backup/restore round-trip tests pass via `go test ./internal/store -run 'Backup|Restore|Highlight' -v`.

## 4. Desktop UI Integration & Session Wiring (`internal/desktopui`)

- [x] 4.1 Wire `termhighlight` into `SessionTab` (`internal/desktopui/session_tab.go`) with 4-level scheme resolution (`per-tab override > host > host tag > global default`), live invalidation on preference/rule/theme changes, and local shell tab support; verify unit tests in `internal/desktopui` confirm precedence and live repaint triggering.
- [x] 4.2 Extend Terminal Preferences (`internal/desktopui/terminal_prefs.go`) with default highlight scheme selector, alt-screen toggle, and entry to the custom highlight rules & tag-binding modal (supporting CRUD, priority reorder, validation errors, JSON import/export, and vault-lock cleanup); verify UI state and persistence tests pass via `go test ./internal/desktopui -run 'TerminalPrefs|Highlight' -v`.
- [x] 4.3 Add the host-level highlight scheme selector to Host Editor (`internal/desktopui/host_modal.go`) and add the `Syntax Highlighting` menu/submenu + `Cmd+Shift+H` / `Ctrl+Shift+H` quick toggle shortcut in `internal/desktopui/menu.go` and workspace handlers; verify menu state, shortcut toggle, and focus-retention tests pass via `go run ./scripts/with-mygo-patch test ./internal/desktopui -run 'Highlight|Menu|HostModal' -count=1`.

## 5. End-to-End Integration Verification

- [x] 5.1 Run the full test suite (`go run ./scripts/with-mygo-patch test ./...`) and confirm zero regressions in terminal search, ANSI rendering, vault backup/restore, and steady-state memory tests.
