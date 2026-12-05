# Proposal

## Why

During daily SSH operations—inspecting logs (`tail -f`, `journalctl`, `dmesg`), reviewing configuration files, checking network interfaces, or troubleshooting remote hosts—most CLI output arrives as plain monochrome text without ANSI color codes. Adding WindTerm-style real-time syntax highlighting directly in the native terminal rendering layer lets operators immediately spot errors, warnings, IP addresses, paths, timestamps, flags, and custom keywords without altering remote shells, corrupting TUI apps, or polluting session recordings.

## What Changes

- **Render-Layer Highlighting Hook**: Extend the pinned `mygo` terminal patch (`patches/mygo-v0.10.0.patch`) with a thin, generic row-highlighting hook integrated into `paint.go`'s dirty-row cache (`rowCache`), preserving raw PTY streams, clipboard text, audit recordings, and existing ANSI colors.
- **Built-in WindTerm-Style Highlight Schemes**: Introduce a `termhighlight` engine with built-in presets (`Linux / Shell`, `Logs`, `Network`, and `Off`) covering log levels (`ERROR`/`WARN`/`INFO`/`DEBUG`), negation/failure keywords, IPv4/IPv6/MAC addresses, URLs, file paths, timestamps, UUIDs, numbers/hex, quoted strings, and CLI flags (`--flag` / `-x`).
- **Theme-Adaptive Semantic Colors**: Map highlight styles to semantic slots resolved from the active terminal ANSI 16-color palette (dark, light, high-contrast, Solarized Dark, Catppuccin Mocha, Tokyo Night) so highlights remain legible across all color schemes.
- **ANSI Preservation & Alt-Screen Safeguards**: By default, apply syntax highlighting only to cells using the terminal's default foreground color (unless a rule explicitly opts into override), and automatically suspend highlighting on the alternate screen (`vim`, `htop`, `tmux`) with an optional toggle for tools like `less`.
- **Custom Rules & Scheme Binding**: Persist user-defined keyword/regex highlight rules (with RE2 linear-time guarantees, optional case sensitivity, style attributes, and priority) in SQLite, support JSON import/export, and allow binding a default highlight scheme globally, per host, or by host tag, plus quick per-tab toggling.
- **Restrained Native UI Integration**: Surface scheme selection, quick toggle, and custom rule management inside existing Terminal Preferences, Host Editor, and terminal context/application menus without adding toolbar clutter or redundant badges.

### Out of Scope (Phase 1)

- Cross-line stateful TextMate lexers, code folding (`.fold`), sidebar command outline (`.outline`), and nested rainbow brackets.
- Direct parsing of WindTerm's proprietary `.lexer` file format (JSON rule import/export is used instead).

## Capabilities

### New Capabilities

- `terminal-syntax-highlighting`: Non-destructive, render-layer terminal syntax highlighting with built-in WindTerm-style presets (Linux, Logs, Network, Off), custom keyword/regex rule management, theme-adaptive semantic colors, ANSI/alt-screen safeguards, and global/host/tag scheme binding.

### Modified Capabilities

- `desktop-native-ui`: Extend Terminal Preferences, Host Editor, and terminal menu/context controls to select default or per-host/tag highlight schemes, toggle highlighting per active session, and manage custom highlight rules while upholding anti-bloat UI principles.

## Impact

- **Terminal Rendering (`patches/mygo-v0.10.0.patch`)**: Adds a lightweight row-highlighting interface and dirty-row invalidation hook in `plugins/terminal/paint.go` while keeping all lexer/rule logic inside `ssh-guard`.
- **Highlighting Engine (`internal/termhighlight/`)**: New package implementing the fast single-line lexer, built-in schemes, RE2 custom rule compiler, and semantic palette resolver.
- **Persistence (`internal/store/`)**: New SQLite migration and CRUD helpers for custom highlight rules, global highlight preferences, and per-host/tag scheme bindings (included in encrypted vault backup/restore where applicable).
- **Desktop UI (`internal/desktopui/`)**: Updates to `terminal_prefs.go`, `host_modal.go`, `session_tab.go`, and `menu.go` for scheme switching, quick toggle, and custom rule editing.
- **Performance & Memory**: Bounded to visible dirty rows via `mygo`'s existing `rowCache` hash reuse; no background PTY stream buffering and no impact on recording/audit streams.
