## ADDED Requirements

### Requirement: Modal focus isolation and ordered vault shutdown
The desktop application SHALL prevent the active terminal from stealing keyboard focus whenever any modal dialog or interactive authentication prompt is open, and SHALL cancel and await in-flight vault backup or password-rotation operations before clearing the in-memory master key during lock or shutdown.

#### Scenario: Terminal yields focus to newly added dialogs
- **WHEN** an active terminal tab is open and the user opens the vault dialog, label manager, OpenSSH import preview, SSH key manager, port-forwarding panel, or interactive authentication prompt
- **THEN** the terminal SHALL NOT auto-focus and keyboard input SHALL remain in the active dialog

#### Scenario: Lock or exit waits for active vault operation before zeroizing KEK
- **WHEN** a vault export or master-password rotation is running and the user locks the vault or exits the application
- **THEN** the application SHALL cancel and wait for the operation goroutine to finish before locking and zeroizing the in-memory vault key

### Requirement: Safe credential editing, validation order, and async file-picker guards
The desktop application SHALL validate non-secret form fields before clearing entered secret buffers, SHALL clear any previously stored private-key passphrase when replacing an inline private key with an unencrypted key, and SHALL discard asynchronous private-key picker results if the modal closed, switched hosts, or the vault locked.

#### Scenario: Non-secret validation error preserves pasted secrets
- **WHEN** the user pastes a password or private key in the host or shared-key dialog and submits with an invalid host address, port, proxy address, or keepalive value
- **THEN** the dialog SHALL display the validation error without wiping the entered secret inputs

#### Scenario: Replacing inline private key with unencrypted key clears stale passphrase
- **WHEN** the user edits an existing inline-private-key host, supplies a new private key, and leaves the passphrase empty
- **THEN** the saved host SHALL clear any previously stored encrypted passphrase

#### Scenario: Stale private-key picker callback is ignored
- **WHEN** the vault locks or the host modal closes or switches target while the OS private-key file picker is open
- **THEN** returning a file from the picker SHALL NOT populate any host form state

### Requirement: OpenSSH Config wildcard matching for slash-containing host aliases
The OpenSSH Config importer SHALL match `*` and `?` patterns against full host aliases including `/` characters so top-level and wildcard `Host *` directives apply consistently.

#### Scenario: Slash-containing alias inherits wildcard routing directives
- **WHEN** an OpenSSH config defines `Host *` with `ProxyJump` or `ProxyCommand` and a concrete entry `Host prod/web`
- **THEN** previewing the import SHALL apply the `Host *` directives to `prod/web` and flag unsupported routing as pending

### Requirement: Structured host modal, scannable sidebar, and discoverable workflows
The desktop application SHALL organize the host editor into three sections (`连接与认证`, `路由与网络`, `分组与备注`), SHALL place host search above a compact single-row group/tag filter bar with card-level group, tag, and routing badges, and SHALL expose quick entries to SSH key management and OpenSSH config import.

#### Scenario: Host modal hides contradictory direct-connection flag when jumps exist
- **WHEN** the user configures one or more jump hosts in the `路由与网络` section of the host modal
- **THEN** the modal SHALL hide the direct-connection confirmation checkbox so saving cannot silently discard the jump chain

#### Scenario: Sidebar displays host metadata and filter reset
- **WHEN** hosts have assigned groups, tags, or jump/proxy routes and the user selects a group or tag filter
- **THEN** host cards SHALL display their group, tag chips, and routing badge, and the filter bar SHALL provide a one-click reset control

### Requirement: Port-forwarding visibility, copyable bind addresses, and dialog ergonomics
The workspace top bar SHALL indicate the count of active port forwards, the port-forwarding panel SHALL show an empty state, live status indicators, a copy-address action for running tunnels, and conditional remote-binding confirmation, and all management dialogs SHALL provide disabled button styling, empty states, staged guidance, accurate restore error messages, and Enter-to-submit keyboard handling.

#### Scenario: Active port forwards surface in top bar and support address copy
- **WHEN** one or more port-forwarding rules are running in the active SSH tab
- **THEN** the workspace top bar SHALL show the active forward count and each running rule SHALL offer a one-click copy action for its bound listen address

#### Scenario: Cancelling vault file picker keeps dialog open and restore errors name backup password
- **WHEN** the user cancels the OS file picker inside the vault export or restore dialog, or enters an incorrect backup password during restore
- **THEN** the dialog SHALL remain open on cancel and SHALL report that the backup password is incorrect rather than the current master password
