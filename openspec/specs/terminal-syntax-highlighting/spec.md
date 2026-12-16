# terminal-syntax-highlighting Specification

## Purpose

Provides non-destructive, render-layer WindTerm-style terminal syntax highlighting with built-in operational presets, theme-adaptive semantic colors, custom keyword and regex rules, and global, tag, host, and per-session scheme bindings.

## Requirements

### Requirement: Non-destructive render-layer syntax highlighting
The terminal renderer SHALL apply syntax highlighting purely at render time without modifying the underlying PTY byte stream, clipboard copy content, session audit logs, or session recordings.

#### Scenario: Copying highlighted text preserves plain characters
- **WHEN** a user copies terminal text that has syntax highlight colors applied
- **THEN** the clipboard receives the exact uncolored plain text emitted by the remote or local shell

#### Scenario: Toggling highlighting updates already-rendered terminal output immediately
- **WHEN** the user switches the active pane's highlight scheme or toggles highlighting off while output is visible on screen
- **THEN** the visible viewport repaints immediately with the new highlight state without requiring new PTY output

### Requirement: Built-in WindTerm-style highlight schemes
The system SHALL provide built-in highlight schemes for `linux`, `logs`, `network`, and `off` that automatically highlight common operational tokens including log levels, negation/failure words, IPv4/IPv6 and MAC addresses, URLs, Unix file paths, timestamps, UUIDs, numbers/hex literals, quoted strings, and CLI flags.

#### Scenario: Linux scheme highlights mixed shell output
- **WHEN** a terminal pane using the `linux` scheme displays plain monochrome output containing an IPv4 address, a Unix path, a CLI flag, and an `ERROR` token
- **THEN** each recognized token is rendered with its corresponding semantic highlight style

#### Scenario: Network scheme highlights device interface and protocol states
- **WHEN** a terminal pane using the `network` scheme displays router or switch output containing interface names, IP/CIDR addresses, and `UP` or `DOWN` link states
- **THEN** interface identifiers, addresses, and link states receive distinct semantic highlight styles

#### Scenario: Off scheme disables all syntax highlighting
- **WHEN** the active highlight scheme for a pane is `off`
- **THEN** neither built-in nor custom syntax highlight styles are applied to the pane

### Requirement: Native ANSI color preservation and alt-screen safeguard
By default, syntax highlighting SHALL apply foreground color only to cells that use the terminal's default foreground color, and SHALL suspend highlighting while the terminal is in alternate screen mode unless alt-screen highlighting is explicitly enabled.

#### Scenario: Existing ANSI colors are preserved by default
- **WHEN** a remote command such as `ls --color` or `git diff` emits explicit ANSI foreground colors on tokens that also match a built-in highlight rule
- **THEN** the renderer preserves the command's original ANSI foreground color instead of overwriting it

#### Scenario: Alternate screen TUI applications suspend syntax highlighting by default
- **WHEN** the user opens a full-screen alternate-screen application such as `vim` or `htop` with default alt-screen settings
- **THEN** syntax highlighting is suspended for the alternate screen and resumes automatically upon returning to the primary screen

#### Scenario: Custom rule with force override replaces existing ANSI foreground color
- **WHEN** a user-defined highlight rule has foreground override enabled and matches a token carrying an explicit ANSI foreground color
- **THEN** the custom rule's foreground style takes precedence over the cell's existing ANSI color

### Requirement: Theme-adaptive semantic color mapping
Highlight rules SHALL reference semantic color slots resolved from the active terminal color scheme's ANSI palette so highlighted text remains legible across all dark, light, and high-contrast terminal themes.

#### Scenario: Switching terminal color scheme updates highlight colors automatically
- **WHEN** the user switches the terminal color scheme from dark to light while syntax highlighting is active
- **THEN** highlighted tokens repaint using the light theme's corresponding semantic palette colors without losing readability

### Requirement: Custom keyword and regex highlight rules with JSON import and export
The system SHALL allow unlocked users to create, edit, enable or disable, reorder by priority, delete, and JSON import/export custom highlight rules supporting literal keyword or linear-time regular expression matching, case sensitivity, scheme scope, semantic color slot, text attributes (bold, italic, underline, dim), and foreground override.

#### Scenario: Valid custom regex rule highlights matching terminal output
- **WHEN** an unlocked user saves an enabled custom regex rule scoped to `all` or the active scheme
- **THEN** matching tokens in open and newly created terminal panes render with the custom rule's style and take priority over overlapping built-in rules

#### Scenario: Invalid regular expression is rejected with clear feedback
- **WHEN** a user attempts to save or import a custom rule containing an invalid regular expression
- **THEN** the system rejects the invalid rule, displays a clear validation error, and leaves existing active rules unchanged

#### Scenario: Exporting and importing custom rules preserves rule definitions
- **WHEN** a user exports custom highlight rules to JSON and imports that file into another vault or after resetting rules
- **THEN** the imported rules restore their pattern, match mode, scope, color slot, text attributes (including dim), priority, and enabled state

### Requirement: Hierarchical scheme binding and persistence
The system SHALL resolve each terminal pane's active highlight scheme using the precedence order: per-tab runtime override, host-level binding, host-tag binding, and global default, and SHALL persist global settings, custom rules, and host/tag bindings in the local SQLite database and encrypted vault backups.

#### Scenario: Host binding overrides tag binding and global default
- **WHEN** the global default is `linux`, a host carries a tag bound to `logs`, and the host itself is bound to `network`
- **THEN** opening a session to that host activates the `network` scheme

#### Scenario: Tag binding overrides global default when host inherits
- **WHEN** a host has its highlight scheme set to inherit and carries a tag bound to `logs`
- **THEN** opening a session to that host activates the `logs` scheme

#### Scenario: Per-tab runtime override applies without mutating saved bindings
- **WHEN** a user toggles or switches the highlight scheme for an active terminal tab
- **THEN** the change applies immediately to that tab only and does not alter the persisted host, tag, or global binding

#### Scenario: Local shell tabs inherit global default and support runtime override
- **WHEN** a user opens a local login-shell tab
- **THEN** the tab uses the global default highlight scheme and supports per-tab runtime switching or toggling

### Requirement: Soft-wrapped logical-line syntax highlighting
The render-layer syntax highlighter SHALL scan consecutive soft-wrapped viewport rows as a single logical line and map matched spans back onto each contributing physical row so tokens split across soft wrap boundaries highlight continuously without breaking at the viewport edge.

#### Scenario: Long URL or path wrapped across multiple rows highlights continuously
- **WHEN** a terminal pane displays a long URL, Unix file path, or custom regex match that soft-wraps across two or more consecutive viewport rows
- **THEN** both the first row and all continuation rows render the complete token with its highlight style

#### Scenario: Hard line breaks terminate logical-line highlight assembly
- **WHEN** two consecutive rows are separated by a hard newline rather than a soft wrap
- **THEN** the highlighter scans each row independently and does not match tokens across the hard line break

### Requirement: Dim text attribute for de-emphasizing low-priority tokens
The render-layer syntax highlighter SHALL support a `Dim` (Faint) text attribute that reduces foreground opacity in the renderer, applied by built-in log/operational presets to de-emphasize secondary noise tokens (such as timestamps and `DEBUG`/`TRACE` markers) and available to custom highlight rules.

#### Scenario: Built-in presets dim timestamps and debug markers
- **WHEN** a terminal pane using the `logs` or `linux` scheme displays plain monochrome log output containing an ISO timestamp or `DEBUG` token
- **THEN** the timestamp or `DEBUG` token renders with reduced foreground intensity while preserving legibility and plain clipboard copy content

#### Scenario: Custom rule with dim attribute renders dimmed output
- **WHEN** an unlocked user creates or imports an enabled custom highlight rule with the `dim` attribute checked
- **THEN** matching tokens in active terminal panes render with the dimmed foreground appearance
