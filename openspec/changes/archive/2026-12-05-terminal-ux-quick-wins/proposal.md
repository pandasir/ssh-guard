# Proposal

## Why

SSH-Guard v1.3.2 already has a sub-millisecond native `libghostty-vt` terminal engine and zero-WebView security foundation, but daily terminal ergonomics still lag behind modern native terminals (Ghostty, iTerm2, WezTerm). Meanwhile, `mygo@v0.10.0` already exposes built-in hooks (`CopyOnSelect`, `RightClick`, `OnPaste`, `OpenLink`, `OnBell`, `OnNotify`, `GhosttyTheme`, `Font`, `Cursor`) that SSH-Guard has not wired up yet. Wiring these zero-patch capabilities together with pane zoom, tag-based production visual safeguards, and configurable bounded scrollback tiers delivers immediate day-to-day UX gains while staying strictly within SSH-Guard's security model and low-memory budget.

## What Changes

- **Terminal interaction & clipboard ergonomics**: Add persisted user preferences for Copy-on-Select and right-click behavior (context menu, direct paste, or copy-or-paste), plus a compact multiline paste preview confirmation dialog (via `OnPaste`) that shows total line count and the first 3 lines before sending newline-containing text to the PTY.
- **Single-pane zoom & production visual safeguards**: Add a single-pane zoom toggle (`Cmd+Shift+Enter` on macOS, `Ctrl+Shift+Enter` on Windows/Linux) for split SSH tabs to temporarily expand the focused pane without disconnecting sibling panes. Add subtle tag-driven visual cues (2px top accent bar and tab indicator tint for `prod`/`staging` tags) adhering to the anti-bloat workspace chrome rules.
- **Clickable terminal links & SFTP path navigation**: Wire `terminal.Options.OpenLink` so `Cmd/Ctrl+Click` on OSC 8 hyperlinks or URLs requires explicit confirmation before opening in the OS browser, while `Cmd/Ctrl+Click` on a remote file path in a connected SSH pane opens and navigates that pane's SFTP drawer to the target directory.
- **Terminal appearance & configurable bounded scrollback**: Add a native Terminal Preferences modal (from the Terminal menu) to configure and persist terminal ANSI color schemes (curated Ghostty presets including a light terminal canvas while keeping desktop window/menu chrome dark), monospace font family, line height (`1.0`–`1.5`), cursor shape (`block` / `bar` / `underline`, preserving non-blinking default), and per-session scrollback memory tier (`256 KiB` default / `1 MiB` / `2 MiB` with memory-impact tooltip).
- **Background long-running command notifications**: Extend the bounded OSC observer in `sshproxy` to track OSC 133 command execution duration and exit status (`133;C` → `133;D`), and wire `OnBell` / `OnNotify` (OSC 9 / 777) in `desktopui` to display subtle tab completion dots (green/red) and optional system notifications when a command running longer than 10 seconds finishes in an inactive tab.
- **Out of Scope (deferred to follow-up changes)**: MyGo patch extensions (OSC 133 prompt-block jumping, viewport regex keyword highlighting, custom word-selection boundaries), multi-pane guarded broadcast input, exponential-backoff auto-reconnect, disk-spill scrollback, Trzsz/Zmodem, and Windows GPU toggle.

## Capabilities

### New Capabilities

_(None — all requirements extend existing desktop UI, SFTP drawer, and SSH session core capabilities.)_

### Modified Capabilities

- `desktop-native-ui`: Add terminal preferences persistence (Copy-on-Select, right-click action, ANSI color scheme, font family/line height, cursor shape, bounded scrollback tier), multiline paste preview confirmation, single-pane zoom in split tabs, tag-based production visual safeguards, URL click confirmation, and background command completion indicators/notifications.
- `sftp-drawer-ux`: Support opening and navigating the active SSH pane's SFTP drawer to a remote path clicked via `Cmd/Ctrl+Click` in the terminal.
- `ssh-session-core`: Extend the bounded `terminalOSC` observer to emit session-scoped OSC 133 command completion events (duration and exit code) without altering the PTY stream or recording pipeline.

## Impact

- **Desktop UI (`internal/desktopui/`)**: `app.go` (expanded `uiPreferences` schema & persistence), `session_tab.go` (wiring `terminal.Options` hooks & live preference application), `workspace.go` & `workspace_tabs.go` (single-pane zoom state, tag accent bar, completion dots, paste/URL confirmation modals), `menu.go` (Terminal Preferences entry & Zoom menu item), `sftp_panel.go` / `sftp_follow.go` (path-click navigation entry), plus a new `terminal_prefs.go` modal.
- **SSH Session Core (`internal/sshproxy/`)**: `terminal_osc.go` & `session.go` (session-scoped OSC 133 command lifecycle & exit-code callback).
- **Dependencies & Patches**: **Zero changes** to `patches/mygo-v0.10.0.patch` or `go.mod`; relies exclusively on existing `mygo@v0.10.0` APIs.
- **Memory & Security**: Default `256 KiB` scrollback and steady-state memory budget (`<= 32 MiB`) remain unchanged by default; higher scrollback tiers are explicit opt-in with tooltip disclosure. Multiline paste preview and URL confirmation run strictly in-memory and clear on vault lock or pane switch.
