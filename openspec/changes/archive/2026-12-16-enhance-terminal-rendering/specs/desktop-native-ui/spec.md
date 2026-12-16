# Spec Delta

## MODIFIED Requirements

### Requirement: Terminal interaction and appearance preferences
The desktop application SHALL provide a native Terminal Preferences modal to configure and persist Copy-on-Select, right-click action, terminal ANSI color scheme (keeping window and menu chrome dark), monospace font family, line height (`1.0` to `1.5`), WCAG minimum contrast (`1.0`, `3.0`, `4.5`, or `7.0`), macOS font thickening, OpenType ligatures (`calt`/`liga`), cursor shape, and bounded scrollback tier (`256 KiB`, `1 MiB`, or `2 MiB`).

#### Scenario: Updating live terminal preferences applies to open and new tabs
- **WHEN** an unlocked user changes Copy-on-Select, ANSI color scheme, font family, line height, minimum contrast, font thickening, or ligatures in Terminal Preferences and saves
- **THEN** the updated preferences persist locally, apply immediately to open terminal tabs, and are restored for new tabs on subsequent launches while keeping application chrome dark

#### Scenario: Changing scrollback tier or cursor shape discloses scope and applies cleanly
- **WHEN** an unlocked user selects a larger bounded scrollback tier (`1 MiB` or `2 MiB`) or changes cursor shape or right-click action
- **THEN** the dialog displays memory-impact guidance via tooltip for larger scrollback tiers, persists the selection, and applies the updated configuration to newly created terminal panes without disrupting active sessions

## ADDED Requirements

### Requirement: Seamless TUI padding extension and pixel-aware PTY resize
Native SSH and local terminal panes SHALL extend edge cell backgrounds across terminal padding when full-screen TUI applications paint their own background, and SSH panes SHALL forward pixel dimensions derived from cell geometry alongside column and row counts on terminal resize.

#### Scenario: Full-screen TUI background extends cleanly to terminal edges
- **WHEN** a user runs a full-screen TUI application (such as `vim`, `tmux`, or `htop`) that paints a non-default row background
- **THEN** the terminal extends edge cell backgrounds across the surrounding padding instead of showing a mismatched default-background border

#### Scenario: Resizing an SSH terminal pane forwards pixel geometry
- **WHEN** an SSH terminal pane is resized or changes font metrics
- **THEN** the SSH session receives a `window-change` request containing both the updated character dimensions (`cols`, `rows`) and corresponding pixel dimensions (`width_px`, `height_px`)

### Requirement: Inactive split-pane dimming
In a workspace tab displaying two or more split terminal panes (not in single-pane zoom mode), the desktop application SHALL render a subtle dimming overlay over non-focused panes so the active keyboard target is immediately distinguishable without adding extra text labels or banners.

#### Scenario: Non-focused panes dim in multi-pane split layout
- **WHEN** a workspace tab displays two or more split panes and focus moves from pane A to pane B
- **THEN** pane B renders at full brightness while pane A and any other sibling panes display a subtle dim overlay

#### Scenario: Single-pane tabs and zoomed panes stay undimmed
- **WHEN** a workspace tab contains only one pane or is currently zoomed to a single pane
- **THEN** no inactive-pane dimming overlay is rendered over the visible terminal
