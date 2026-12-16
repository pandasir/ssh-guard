# Spec Delta

## MODIFIED Requirements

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

## ADDED Requirements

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
