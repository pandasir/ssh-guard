# Spec Delta

## MODIFIED Requirements

### Requirement: Multi-tab native SSH terminal workspace with bounded scrollback
The desktop application SHALL support opening multiple concurrent SSH sessions (including multiple tabs or panes to the same host) in native terminal views with bounded per-session scrollback memory, non-blinking default cursors for idle framebuffer reclamation, on-demand native terminal engine loading, and explicit omission of the Web edition's left timestamp/line-number gutter.

#### Scenario: Opening a host creates a tab with immediate connection feedback and bounded memory
- **WHEN** the user connects to a host from the sidebar
- **THEN** a new terminal tab is created and activated immediately, displays connection status inside the terminal, configures a bounded per-terminal scrollback limit matching the configured tier (`256 KiB` default, or user-selected `1 MiB` / `2 MiB`) and non-blinking default cursor, buffers output through a bounded self-shrinking stream, and attaches to the live SSH session upon handshake completion

#### Scenario: Closing a tab releases native terminal emulator resources
- **WHEN** the user closes a terminal tab or disconnects one of its SSH sessions
- **THEN** the affected SSH sessions are closed and their native terminal emulator instances are explicitly disposed so native off-heap scrollback memory is released

#### Scenario: Native desktop terminal omits the left timestamp and line-number gutter
- **WHEN** a user views an active SSH session in the native desktop application
- **THEN** the terminal canvas fills the tab workspace without rendering the Web edition's left timestamp/line-number gutter

#### Scenario: Idle terminal session stops periodic redraws to allow framebuffer reclamation
- **WHEN** an active terminal tab has keyboard focus and receives no input or remote output for more than 2 seconds
- **THEN** the terminal does not trigger periodic cursor-blink redraws, allowing the native rendering host to become idle and reclaim transient framebuffers and text shaping caches

#### Scenario: Native terminal library loads lazily on first terminal or replay use
- **WHEN** the desktop application launches into the vault lock screen or unlocked host inventory before opening any terminal tab or recording replay
- **THEN** the native terminal dynamic library is not loaded until the user first connects to a host or starts a session replay

## ADDED Requirements

### Requirement: Terminal interaction and appearance preferences
The desktop application SHALL provide a native Terminal Preferences modal to configure and persist Copy-on-Select, right-click action (context menu, direct paste, or copy-or-paste), terminal ANSI color scheme (including dark presets and a light canvas while keeping desktop window and menu chrome dark), monospace font family, line height (`1.0` to `1.5`), cursor shape (block, bar, or underline), and per-session scrollback tier (`256 KiB`, `1 MiB`, or `2 MiB`).

#### Scenario: Updating live terminal preferences applies to open and new tabs
- **WHEN** an unlocked user changes Copy-on-Select, ANSI color scheme, font family, or line height in Terminal Preferences and saves
- **THEN** the updated preferences persist locally, apply immediately to open terminal tabs, and are restored for new tabs on subsequent launches while keeping application chrome dark

#### Scenario: Changing scrollback tier or cursor shape discloses scope and applies cleanly
- **WHEN** an unlocked user selects a larger bounded scrollback tier (`1 MiB` or `2 MiB`) or changes cursor shape or right-click action
- **THEN** the dialog displays memory-impact guidance via tooltip for larger scrollback tiers, persists the selection, and applies the updated configuration to newly created terminal panes without disrupting active sessions

### Requirement: Multiline paste preview confirmation
When the user pastes clipboard text containing one or more line breaks into a terminal pane, the desktop application SHALL intercept the paste before sending it to the PTY and display a compact confirmation modal showing the total line count and the first three lines.

#### Scenario: Confirming or cancelling a multiline paste preserves safety and focus
- **WHEN** the user triggers paste with multi-line clipboard content in an active SSH or local terminal pane
- **THEN** the application displays the preview modal without immediately writing to the PTY; confirming sends the text through the pane's normal input path (including Command Guard for SSH panes), and cancelling, switching panes, or locking the vault discards the pending paste buffer and restores terminal focus when still active

#### Scenario: Single-line paste bypasses the preview modal
- **WHEN** the user pastes single-line text containing no newline characters
- **THEN** the application sends the text directly without opening the multiline preview modal

### Requirement: Single-pane zoom in split terminal tabs
The desktop application SHALL allow temporarily zooming the focused pane to fill the workspace area in a split SSH tab via keyboard shortcut (`Cmd+Shift+Enter` on macOS, `Ctrl+Shift+Enter` on Windows/Linux) or menu action without disconnecting sibling panes.

#### Scenario: Toggling zoom expands and restores split layout without interrupting sessions
- **WHEN** the user invokes single-pane zoom in a workspace tab containing two or more split panes
- **THEN** the focused pane expands to occupy the full terminal workspace area while sibling panes remain connected in the background, and invoking zoom again restores the previous split layout and pane focus

#### Scenario: Closing the zoomed pane restores remaining sibling panes
- **WHEN** the user closes a currently zoomed pane in a split tab
- **THEN** zoom mode clears automatically and the remaining sibling panes render in their split layout

### Requirement: Host-tag visual safeguard indicators
The desktop application SHALL display a subtle color-coded top accent strip (`2px`) on the terminal pane and a matching tint on the tab indicator when the connected host carries recognized environment tags (`prod`/`production` in danger red; `staging`/`stage`/`pre` in warning amber), without adding marketing copy or redundant text badges.

#### Scenario: Connecting to a production-tagged host renders subtle danger visual cue
- **WHEN** the user opens or focuses an SSH pane for a host tagged `prod` or `production`
- **THEN** the terminal pane displays a subtle `2px` danger-red top accent strip and matching tab cue without duplicating the host name or adding text banners

#### Scenario: Hosts without environment tags keep default neutral chrome
- **WHEN** the user opens an SSH pane for a host with no `prod` or `staging` tag, or opens a local terminal tab
- **THEN** no environment warning strip is rendered

### Requirement: Confirmed external URL opening from terminal
When the user activates a hyperlink (OSC 8) or plain-text URL in a terminal pane via `Cmd+Click` (macOS) or `Ctrl+Click` (Windows/Linux), the desktop application SHALL display a confirmation modal showing the target URL before launching the operating system browser.

#### Scenario: Confirming a clicked terminal URL launches the OS browser
- **WHEN** the user `Cmd/Ctrl+Click`s an `http://` or `https://` link in an active terminal pane and confirms in the modal
- **THEN** the application opens the URL via the OS handler and returns focus to the terminal; cancelling or locking the vault closes the modal without opening the URL

### Requirement: Background long-running command completion indicators
The desktop application SHALL surface a subtle completion indicator on inactive tabs when a command running longer than 10 seconds finishes (via OSC 133 exit status), or when a terminal emits a bell or OSC 9/777 notification while the tab is inactive, and SHALL support an optional native desktop notification toggle in Terminal Preferences.

#### Scenario: Inactive tab shows completion dot and clears on focus
- **WHEN** an inactive SSH tab finishes a command running longer than 10 seconds with exit code `0` or non-zero
- **THEN** the tab displays a subtle success (green) or failure (red) indicator dot and optionally emits a native notification if enabled; switching focus to that tab clears the indicator dot
