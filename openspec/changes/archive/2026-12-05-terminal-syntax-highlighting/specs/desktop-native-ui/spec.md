# Spec Delta

## ADDED Requirements

### Requirement: Terminal syntax highlighting preferences and custom rule management UI
The desktop application SHALL expose default highlight scheme selection, alt-screen highlighting toggle, tag-level scheme bindings, and custom highlight rule management (create, edit, toggle, reorder, delete, and JSON import/export) from Terminal Preferences without adding permanent badges or promotional copy to the main workspace chrome.

#### Scenario: Changing default highlight scheme in Terminal Preferences updates open panes
- **WHEN** an unlocked user changes the default syntax highlight scheme or alt-screen toggle in Terminal Preferences and saves
- **THEN** the settings persist locally and apply immediately to open panes that inherit the global default

#### Scenario: Managing custom rules and tag bindings closes cleanly on vault lock
- **WHEN** the user opens the custom highlight rules modal from Terminal Preferences and the vault is locked manually or by idle timeout
- **THEN** the modal closes immediately and unsaved rule input is discarded

### Requirement: Host-level highlight scheme selector and quick session toggle
The desktop application SHALL provide a highlight scheme selector (inherit or explicit scheme) inside the Host Editor modal and a quick toggle and scheme switcher for the focused terminal pane via the native application menu and keyboard shortcut (`Cmd+Shift+H` on macOS, `Ctrl+Shift+H` on Windows/Linux).

#### Scenario: Configuring a host highlight scheme in Host Editor persists for future sessions
- **WHEN** an unlocked user selects an explicit highlight scheme for a host in the Host Editor modal and saves
- **THEN** the host's highlight scheme is persisted and applied when connecting to that host

#### Scenario: Pressing the highlight toggle shortcut switches the focused pane immediately
- **WHEN** the user presses `Cmd+Shift+H` (macOS) or `Ctrl+Shift+H` (Windows/Linux) while a terminal pane is focused
- **THEN** the focused pane immediately toggles between `off` and its resolved highlight scheme without disrupting keyboard focus or session I/O
