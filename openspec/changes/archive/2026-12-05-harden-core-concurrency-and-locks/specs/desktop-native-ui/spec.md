# Spec Delta

## MODIFIED Requirements

### Requirement: Non-blocking reconnect and session teardown with focus restoration
The desktop application SHALL keep the UI thread responsive when reconnecting or closing a stalled SSH session, and SHALL restore keyboard focus to the terminal pane after reconnecting an SSH tab or restarting a local terminal.

#### Scenario: Closing or reconnecting a hung SSH dial does not freeze the UI
- **WHEN** an SSH connection attempt is stalled in network dialing or SFTP teardown and the user clicks reconnect or closes the tab
- **THEN** the UI updates immediately without synchronously blocking on dial or SFTP cleanup completion, and background cleanup releases the old resources safely

#### Scenario: Terminal regains focus after reconnect or local restart
- **WHEN** the user clicks the top-bar reconnect or restart button on a disconnected tab
- **THEN** keyboard focus returns automatically to that tab's terminal view once active

#### Scenario: Closing a tab or pane preserves surviving background tabs' state
- **WHEN** multiple tabs are open (including a surviving Tab 0 with an active snippet draft, open remote text editor, or SFTP directory follow) and the user closes another active tab or pane
- **THEN** focus transitions to the next surviving tab without falsely treating Tab 0 as the departing active tab, leaving Tab 0's snippet, editor, and SFTP follow state intact

#### Scenario: Vault lock and shutdown teardown avoid UI-thread lock inversion
- **WHEN** the user locks the vault or exits the application while background session or SFTP goroutines are in flight and may invoke UI callbacks
- **THEN** teardown invalidates pending UI callbacks and waits for background cleanup without deadlocking the UI thread against those callbacks

#### Scenario: SFTP preflight and follow worker contexts always cancel on exit
- **WHEN** an SFTP transfer preflight or SFTP directory-follow worker finishes after the window has closed or before its UI dispatch callback executes
- **THEN** the worker cancels its context unconditionally so no timer or context resource leaks
