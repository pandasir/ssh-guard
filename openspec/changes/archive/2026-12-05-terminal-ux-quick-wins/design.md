# Design

## Context

See `proposal.md` for motivation and scope, and `specs/*/spec.md` for behavioral contracts.

SSH-Guard Desktop (`v1.3.2`) embeds `github.com/egoist/mygo@v0.10.0/plugins/terminal` (`libghostty-vt`) via `TabConn` in `internal/desktopui/session_tab.go`, persists UI preferences in `uiPreferences` (`internal/desktopui/app.go`), manages up to 4 independent panes per workspace tab in `internal/desktopui/workspace_tabs.go`, and observes bounded OSC payloads (`<= 4 KiB`) in `internal/sshproxy/terminal_osc.go`.

A key codebase constraint is that `mygo@v0.10.0` already exposes `Options.CopyOnSelect`, `Options.RightClick`, `Options.OnPaste`, `Options.OpenLink`, `Options.OnBell`, `Options.OnNotify`, `Options.Font` (`Family`, `LineHeight`), `Options.Cursor`, and `GhosttyTheme` without modifying `patches/mygo-v0.10.0.patch`. Meanwhile, `desktop-native-ui` mandates dark application window/menu chrome (`mygo.Theme.SetSource(mygo.ThemeDark)`), zero plaintext disk spill for terminal contents, and a tight steady-state memory budget (`<= 32 MiB`).

## Goals / Non-Goals

**Goals:**
- Deliver all Phase 1 terminal ergonomics with **zero MyGo patches** by wiring existing `mygo@v0.10.0` terminal hooks.
- Keep default memory footprint unchanged (`256 KiB` scrollback, non-blinking cursor, `<= 0.3 MiB` incremental overhead) while supporting opt-in bounded scrollback tiers (`256 KiB` / `1 MiB` / `2 MiB`).
- Keep all pending transient state (multiline paste buffer, clicked URL, completion dots, zoom state) strictly scoped to its originating pane/session and cleared on pane switch or vault lock.
- Follow `AGENTS.md` anti-bloat rules: communicate environment safeguards and completion status via subtle color cues (`2px` strip, small status dot) and hover tooltips rather than text banners.

**Non-Goals:**
- Patching `mygo@v0.10.0` (deferred to Phase 2: OSC 133 prompt jumping, viewport regex highlighting, custom word boundaries).
- Changing desktop window/menu chrome to light mode (only the terminal canvas ANSI theme supports light presets).
- Seamless disk-spill scrollback (replaced by configurable bounded memory tiers + existing encrypted recording export/replay).

## Decisions

### 1. Zero-Patch Terminal Preferences Schema (`app.go` + `terminal_prefs.go`)
- **Decision**: Extend `uiPreferences` JSON with backwards-compatible fields (zero-value defaults preserve v1.3.2 behavior):
  - `term_copy_on_select` (`bool`, default `false`)
  - `term_right_click` (`string`: `"menu"` | `"paste"` | `"copy_or_paste"`, default `"menu"`)
  - `term_color_scheme` (`string`: `"default"` | `"light"` | `"high-contrast"` | `"solarized-dark"` | `"catppuccin-mocha"`, default `"default"`)
  - `term_font_family` (`string`, default `""` -> system monospace)
  - `term_line_height` (`float32`, clamped `1.0..1.5`, default `1.0`)
  - `term_cursor_style` (`string`: `"block"` | `"bar"` | `"underline"`, default `"block"`)
  - `term_scrollback_kb` (`int`: `256` | `1024` | `2048`, default `256`)
  - `term_notify_long_cmd` (`bool`, default `true`)
- **Live vs. New-Tab Application**: `SetCopyOnSelect`, `SetTheme`, and `SetFont` (covering `Size`, `Family`, `LineHeight`) exist on `*terminal.Terminal` and will be applied immediately to all open tabs on save. `Scrollback`, `Cursor`, and `RightClick` are creation-time `terminal.Options` in `mygo@v0.10.0`; they persist immediately and apply to newly opened panes (disclosed concisely via tooltip in the modal).
- **ANSI Themes**: Map curated scheme IDs to `terminal.DarkTheme()`, `terminal.LightTheme()`, and `terminal.GhosttyTheme(...)` (with safe fallback to `DarkTheme()` if a preset name is absent).
- **Alternative Considered**: Adding runtime setters for `Cursor`/`RightClick`/`Scrollback` via a MyGo patch. Rejected for Phase 1 to keep patch surface at zero.

### 2. Multiline Paste Preview via `Options.OnPaste`
- **Decision**: Register `Options.OnPaste` on both SSH and local terminals. When `d.Text` contains `\n` or `\r`, return `true` (consuming the paste) and open a pane-scoped `pastePreviewDialog` holding the pending text, total line count, and first 3 lines preview. On confirm, clear the dialog and write the text via `tab.term.Paste(text)` (which respects bracketed paste mode and routes through `TabConn.Write` -> `LiveSession.Write`, preserving Command Guard). Single-line text returns `false` so MyGo handles it natively.
- **Safety & Lifecycle**: Clear `pastePreview` immediately on confirm, cancel, pane switch, disconnect, or vault lock.
- **Alternative Considered**: Intercepting paste inside `sshproxy/guard.go`. Rejected because `guard.go` only sees post-encoding PTY bytes (cannot distinguish bracketed paste vs typed input cleanly, and doesn't cover local tabs).

### 3. Single-Pane Zoom (`workspace_tabs.go`)
- **Decision**: Add `zoomed *SessionTab` to `terminalWorkspaceTab`. When `ws.zoomed != nil` and `ws.root.count() >= 2`, `renderWorkspace` renders only `ws.zoomed` instead of traversing the split tree, while keeping all sibling `SessionTab` connections, terminals, and recorders alive in `a.tabs`.
- **Invariants**: Clear `ws.zoomed` automatically whenever the zoomed pane is closed, when `ws.root.count() < 2`, or when the user toggles zoom off (`Cmd+Shift+Enter` / `Ctrl+Shift+Enter` or View/Terminal menu). Switching tabs preserves each workspace tab's zoom state independently.

### 4. Host-Tag Visual Safeguards (`workspace.go` / `workspace_tabs.go`)
- **Decision**: Derive an `envSeverity` helper (`none` | `staging` | `prod`) from the host's attached tags (case-insensitive exact or prefix match on `prod`/`production` -> `prod`; `staging`/`stage`/`pre` -> `staging`, with `prod` taking precedence). Render a `2px` top border strip above the terminal pane canvas (`colDangerDot` for `prod`, `colWarn` for `staging`) and a matching subtle indicator tint on the tab strip item.
- **Alternative Considered**: Full-width colored header banner reading "PRODUCTION HOST". Rejected because it violates `AGENTS.md` anti-bloat and wastes vertical terminal rows.

### 5. Clickable Links & SFTP Path Integration (`OpenLink`)
- **Decision**: Wire `Options.OpenLink(link string) bool` per pane:
  1. If `link` has scheme `http://` or `https://`: open a compact `openURLDialog` showing the full URL; on confirm call `c.OpenURL(url)`. Return `true`. (Reject non-HTTP(S) schemes like `file://` or `javascript:` safely.)
  2. Otherwise, if the pane is a connected SSH pane and `!live.IsPTYJump()`: treat `link` as a candidate remote path. Strip trailing `:line(:col)?` suffix, resolve relative paths (`./`, `../`, or bare relative) against `live.WorkingDirectory().Path` when available (ignoring if unresolvable), validate via `path.Clean` and control-char checks, then open the pane's SFTP drawer if closed and navigate via a helper that checks whether the target is a directory or regular file (navigating to `path.Dir` for files). Return `true`.
  3. Otherwise return `false`.

### 6. Background Long-Running Command Completion (`sshproxy` + `desktopui`)
- **Decision**:
  - In `internal/sshproxy/session.go`, extend the existing `terminalOSC.feed` callback (which already handles `7;` and `133;A/B` for snippets) to track `133;C` (`cmdStartedAt = time.Now()`) and `133;D` / `133;D;<code_int>` (`duration := time.Since(cmdStartedAt)`). Emit `onCommandDone(duration time.Duration, exitCode int, hasCode bool)` when `cmdStartedAt` was set, then reset `cmdStartedAt`.
  - In `internal/desktopui/session_tab.go`, wire `onCommandDone`, `Options.OnBell`, and `Options.OnNotify`. When an event fires for a pane whose workspace tab is **not** currently active (or app window is unfocused when detectable):
    - For `onCommandDone` with `duration >= 10*time.Second`: set `tab.notifyState` (`"ok"` if `exitCode == 0`, `"err"` otherwise) so the tab strip renders a subtle completion dot.
    - For `OnBell` / `OnNotify` on an inactive tab: set `tab.notifyState = "info"` (without overwriting `"err"`).
    - If `term_notify_long_cmd` is enabled, also surface a lightweight non-blocking toast/notification (avoiding sensitive command text—only host display name and exit status).
  - Clear `tab.notifyState` as soon as the tab/pane becomes active.

## Risks / Trade-offs

- **Larger scrollback memory usage** -> Default remains `256 KiB`; `1 MiB` / `2 MiB` are explicit opt-ins with tooltip warning showing 4-pane memory impact. Closing tabs continues to explicitly dispose `terminal.Terminal` off-heap buffers.
- **Remote shell without OSC 133** -> `OnBell` and `OnNotify` (OSC 9/777) still provide background completion cues even when the remote shell lacks OSC 133 shell integration.
- **Ambiguous relative paths on `OpenLink`** -> Only navigate SFTP when the path is absolute or resolvable against a valid OSC 7 working directory; failed `ListRemoteFiles` calls surface a non-blocking status message without disturbing the terminal.
- **MyGo `GhosttyTheme` preset name drift** -> Unit-test every curated preset name against `terminal.GhosttyTheme(name)` so a missing preset is caught at `go test` time.
