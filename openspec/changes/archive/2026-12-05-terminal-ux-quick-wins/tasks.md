# Tasks

## 1. Terminal Preferences Persistence & Appearance Controls

- [x] 1.1 Extend `uiPreferences` in `internal/desktopui/app.go` with backwards-compatible fields (`term_copy_on_select`, `term_right_click`, `term_color_scheme`, `term_font_family`, `term_line_height`, `term_cursor_style`, `term_scrollback_kb`, `term_notify_long_cmd`), safe clamping/defaults, and unit tests verifying load/save round-trip and legacy JSON compatibility via `go run ./scripts/with-mygo-patch test ./internal/desktopui -run TestTerminalPreferences`
- [x] 1.2 Add curated ANSI theme preset resolver (`terminal_prefs.go`) mapping scheme IDs to `terminal.DarkTheme()`, `terminal.LightTheme()`, and `terminal.GhosttyTheme(...)` with fallback, and verify every preset resolves non-nil in `TestTerminalThemePresets`
- [x] 1.3 Wire persisted preferences into `newSSHPane` and `newLocalTerminalInstance` (`internal/desktopui/session_tab.go`) and apply live-updatable settings (`SetCopyOnSelect`, `SetTheme`, `SetFont`) across open tabs on save; verify with unit tests in `internal/desktopui`
- [x] 1.4 Build the native Terminal Preferences modal (`internal/desktopui/terminal_prefs.go`) with memory-impact tooltip for `1 MiB` / `2 MiB` scrollback tiers and register its entry in `internal/desktopui/menu.go` (Terminal menu, disabled while locked); verify modal rendering, persistence, and vault-lock dismissal via `go run ./scripts/with-mygo-patch test ./internal/desktopui -run TestTerminalPrefsModal`

## 2. Multiline Paste Preview Confirmation

- [x] 2.1 Register `Options.OnPaste` in `internal/desktopui/session_tab.go` to pass single-line pastes through unchanged and intercept newline-containing pastes into a pane-scoped `pastePreviewDialog` (displaying total line count and first 3 lines)
- [x] 2.2 Implement confirm (sending via `tab.term.Paste` to preserve bracketed paste and Command Guard), cancel, focus restoration, and automatic buffer clearing on pane switch, disconnect, or vault lock; verify single-line passthrough, multiline confirm/cancel, and lock cleanup via `go run ./scripts/with-mygo-patch test ./internal/desktopui -run TestMultilinePastePreview`

## 3. Single-Pane Zoom & Host-Tag Visual Safeguards

- [x] 3.1 Add `zoomed *SessionTab` state and `toggleWorkspacePaneZoom` to `internal/desktopui/workspace_tabs.go`, wire `Cmd+Shift+Enter` (macOS) / `Ctrl+Shift+Enter` (Windows/Linux) in `workspace.go` and Terminal menu in `menu.go`, and auto-clear zoom when closing the zoomed pane or when pane count drops below 2; verify layout state transitions and sibling preservation via `go run ./scripts/with-mygo-patch test ./internal/desktopui -run TestPaneZoom`
- [x] 3.2 Implement `hostEnvSeverity` tag classifier (`prod`/`production` -> danger, `staging`/`stage`/`pre` -> warning) and render the subtle `2px` top accent strip on the terminal pane plus matching tab indicator tint in `workspace.go` / `workspace_tabs.go` without redundant text banners; verify classification and rendering via `go run ./scripts/with-mygo-patch test ./internal/desktopui -run TestHostEnvSafeguard`

## 4. Clickable Terminal Links & SFTP Path Integration

- [x] 4.1 Wire `Options.OpenLink` in `internal/desktopui/session_tab.go` to intercept `http://` and `https://` URLs with a compact confirmation modal (`openURLDialog`) before invoking `c.OpenURL`, rejecting unsafe schemes and clearing on cancel or vault lock; verify via `go run ./scripts/with-mygo-patch test ./internal/desktopui -run TestTerminalOpenLinkURL`
- [x] 4.2 Add remote path parsing (stripping `:line:col`, resolving relative paths against OSC 7 `WorkingDirectory`, sanitizing control chars) and SFTP drawer navigation helper in `internal/desktopui/sftp_follow.go` / `sftp_panel.go` so `Cmd/Ctrl+Click` on a remote path in a connected non-`pty_jump` SSH pane opens the pane's SFTP drawer and navigates to the target or parent directory; verify absolute, relative, file-parent fallback, and ineligible-session handling via `go run ./scripts/with-mygo-patch test ./internal/desktopui -run TestTerminalOpenLinkSFTP`

## 5. Background Long-Running Command Completion Notifications

- [x] 5.1 Extend `internal/sshproxy/session.go` (`terminalOSC.feed` handler) to track OSC `133;C` start time and `133;D[;<exit_code>]` completion, invoking a session-scoped callback with elapsed duration and exit code without altering PTY output or `.cast.enc` recording; verify normal, non-zero, and malformed/oversized OSC 133 cases via `go test ./internal/sshproxy -run TestOSC133CommandCompletion`
- [x] 5.2 Wire `onCommandDone` (`>= 10s`), `Options.OnBell`, and `Options.OnNotify` in `internal/desktopui/session_tab.go` to set per-tab completion indicator dots (`ok`/`err`/`info`) on inactive tabs, emit optional non-blocking notification when enabled (without leaking command text), and clear the indicator on tab focus or vault lock; verify via `go run ./scripts/with-mygo-patch test ./internal/desktopui -run TestBackgroundCommandNotify`

## 6. Integration & Memory Regression Verification

- [x] 6.1 Run the full `sshproxy` and `desktopui` test suites (`go test ./internal/sshproxy/...` and `go run ./scripts/with-mygo-patch test ./internal/desktopui/...`), including `v130_memory_test.go`, and verify zero patch modifications to `patches/mygo-v0.10.0.patch` and steady-state memory within the existing budget
