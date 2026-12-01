# ssh-session-core Specification

## Purpose

Provides a transport-agnostic SSH session engine and streaming session recording capability shared by both the offline Web edition and the native desktop edition, enforcing consistent zero-trust credential handling, host key verification, high-risk command interception, and audit logging.

## Requirements

### Requirement: Just-in-time credential decryption and immediate memory zeroization
The SSH session core SHALL decrypt stored host and shared credentials only for their individual SSH handshake and SHALL overwrite the decrypted credential buffers immediately after that handshake attempt completes, regardless of its outcome.

#### Scenario: Successful SSH handshake clears decrypted credentials
- **WHEN** a client initiates a session for a host with encrypted password or private key credentials and the vault is unlocked
- **THEN** the core decrypts the host secret and optional passphrase in memory, completes the SSH dial, and immediately zeroizes all temporary plaintext credential buffers before entering interactive I/O

#### Scenario: Failed handshake or locked vault never leaves plaintext credentials behind
- **WHEN** a session handshake fails due to authentication error, network timeout, or host key rejection
- **THEN** the core immediately zeroizes all temporary decrypted credential buffers and returns a structured error to the caller

#### Scenario: Locked vault rejects session creation
- **WHEN** a client attempts to start a session while the vault is locked
- **THEN** the core rejects the request without dialing the remote server

#### Scenario: Shared credential is decrypted for its own hop
- **WHEN** a hop or destination authenticates with a reference to a shared private key
- **THEN** the core resolves the reference from the unlocked vault and wipes temporary plaintext buffers before opening the next hop or starting interactive I/O

### Requirement: Strict TOFU and anti-MITM host key verification
The SSH session core SHALL reject unknown or changed server host keys for each SSH endpoint, through a proxy or a jump host as well as on direct connections. Trust SHALL bind the saved host and its address and port, and structured errors SHALL identify the endpoint that was verified.

#### Scenario: First connection requires TOFU approval
- **WHEN** dialing an endpoint that has no stored trusted host key fingerprint
- **THEN** the handshake aborts before proceeding to another hop or opening a shell and returns an untrusted-host-key error containing the server key type, SHA-256 fingerprint, and base64-encoded public key

#### Scenario: Changed server host key triggers MITM block and CRITICAL audit log
- **WHEN** dialing an endpoint whose presented public key does not match the stored trusted fingerprint or public key
- **THEN** the handshake aborts, records a `CRITICAL` severity `MITM_ALERT` audit log entry for that endpoint with expected and actual fingerprints, and returns a host-key-mismatch error containing both fingerprints

#### Scenario: Matching stored host key proceeds to PTY shell
- **WHEN** dialing a target host whose presented public key matches the stored trusted fingerprint and public key and any configured jump hosts have passed verification
- **THEN** following authentication, the target handshake succeeds, requests an `xterm-256color` PTY with the caller's initial terminal dimensions, starts the remote shell, and records a `CONNECT` audit log entry

#### Scenario: Editing the host endpoint does not reuse its prior trust
- **WHEN** a saved host's address or port changes, or a proxy connection returns a different key from the pinned endpoint key
- **THEN** the edited endpoint follows first-use verification and a mismatch on an unchanged endpoint is blocked and audited

### Requirement: Unified bidirectional terminal stream with merged output and PTY resize
An established SSH session SHALL expose a unified bidirectional stream that delivers both remote `stdout` and `stderr` to consumers, forwards interactive input to remote `stdin`, and synchronizes terminal window dimension changes.

#### Scenario: Remote stdout and stderr are both delivered and recorded
- **WHEN** the remote SSH session writes output to either `stdout` or `stderr`
- **THEN** all bytes are delivered through the session output stream and recorded as `"o"` events in the active asciinema v2 `.cast` recording

#### Scenario: Terminal resize synchronizes remote PTY dimensions
- **WHEN** the consumer notifies the session of updated valid `cols` and `rows` values greater than zero
- **THEN** the session forwards a PTY window-change request to the remote SSH server

### Requirement: High-risk command interception with inline warning and audit trail
When command guard is enabled for a host, the SSH session core SHALL provide best-effort client-side fat-finger protection by tracking interactive line edits and analyzing submitted shell commands on newline submission, blocking commands matching built-in high-risk rules before execution while suspending interception inside alternate-screen full-screen programs (such as `vim` or `less`).

#### Scenario: High-risk command is blocked and reported inline
- **WHEN** a user submits a command matching a high-risk rule (including variants with long flags, path normalization, `~`/`$HOME`, `cd` context, wrappers such as `sudo`/`env`/`bash -c`, `systemctl reboot`, `nft flush ruleset`, or `wipefs`) on a guard-enabled host
- **THEN** the core forwards any preceding complete safe commands from the same input chunk, sends `0x03` (Ctrl+C) to remote `stdin` instead of executing the blocked submission, records a `WARN` severity `BLOCKED_CMD` audit log entry, writes a visible red warning banner to both the `.cast` recording and the session output stream, and invokes any registered block notification callback with the matched rule name and command

#### Scenario: Alternate-screen applications suspend interception
- **WHEN** remote PTY output enters an alternate screen buffer (e.g., `ESC[?1049h`)
- **THEN** the guard suspends input interception until the remote PTY exits the alternate screen buffer so full-screen editors and pagers are not interrupted

#### Scenario: Guard disabled allows input pass-through
- **WHEN** command guard is disabled for the target host
- **THEN** all input bytes are forwarded directly to remote `stdin` without interception

### Requirement: Idempotent session shutdown and lifecycle audit completion
Closing an SSH session SHALL safely release all underlying network, PTY, and recording resources exactly once, even when triggered concurrently by remote exit and local cancellation.

#### Scenario: Concurrent close performs cleanup once without leaks
- **WHEN** a session terminates remotely while the local client also invokes close
- **THEN** the session flushes and closes the `.cast` file once, updates the recording metadata with end timestamp and final byte size, writes a single `DISCONNECT` audit log entry, and closes both the SSH session channel and the underlying SSH TCP client connection

### Requirement: Streaming asciinema v2 recording reader
The core SHALL support streaming playback parsing of asciinema v2 (`.cast`) recordings line by line so clients can replay large recordings without loading the entire file into memory as a single decoded payload.

#### Scenario: Streaming reader yields header and ordered output events
- **WHEN** a caller opens a valid `.cast` recording file via the streaming reader
- **THEN** the reader parses and returns the header (including recorded `width` and `height`) first and subsequently yields timestamped `"o"` output events incrementally until EOF

### Requirement: Authentication using the local SSH agent
The SSH session core SHALL support an explicitly selected local agent transport via `SSH_AUTH_SOCK` on macOS and Linux and via OpenSSH named pipe or Pageant on Windows. Agent forwarding SHALL be disabled by default and SHALL only be enabled when explicitly opted in per host after the target host passes strict TOFU/MITM verification, recording an `AGENT_FWD` audit event.

#### Scenario: An agent signs for the selected host
- **WHEN** an available selected agent provides a matching signing identity for a host with agent forwarding disabled
- **THEN** the application completes authentication using the agent without copying a private key into the application vault, does not expose the local agent to the remote host, and releases the agent connection when the handshake ends

#### Scenario: Opt-in agent forwarding attaches only after host key verification
- **WHEN** a host explicitly enables `forward_agent` and completes strict TOFU/MITM verification and authentication
- **THEN** the core attaches local SSH agent forwarding to the verified session, writes an `AGENT_FWD` audit log entry, and tears down the forwarding bridge when the session closes or the vault locks

#### Scenario: Untrusted or mismatched host never receives agent forwarding
- **WHEN** a host with `forward_agent` enabled fails TOFU approval or triggers a MITM host key mismatch
- **THEN** the handshake aborts before any agent forwarding channel is registered or exposed to the remote peer

#### Scenario: The selected agent fails or is cancelled
- **WHEN** the agent is absent, returns no usable identity, rejects the request or stalls until the connection is cancelled
- **THEN** the handshake releases the agent resources and reports failure for the affected endpoint. Only authentication methods explicitly configured for that endpoint may be attempted

### Requirement: Server-driven keyboard-interactive authentication
The SSH session core SHALL support SSH Keyboard-Interactive by itself and as a configured follow-up to public-key or password authentication. It SHALL relay multiple challenge rounds and echo flags to the originating UI, with challenge answers confined to the active handshake and excluded from credential storage, logs and recordings.

#### Scenario: A server requires a second authentication step
- **WHEN** a remote endpoint accepts a key as one factor and asks for an OTP or other challenge in subsequent rounds
- **THEN** the application responds to the rounds in order and finishes authentication only after the server accepts the required factors

#### Scenario: A challenge is cancelled
- **WHEN** the user cancels the prompt, the attempt times out, the tab is closed, or the vault locks
- **THEN** the core aborts authentication, releases partial connection resources, and discards outstanding responses without opening a PTY

### Requirement: PTY auto-login recording and command-guard gating
During `pty_jump` automated bastion interaction, the SSH session core SHALL suspend `.cast` output recording and defer command-guard interception until the target shell prompt is matched or manual takeover begins, ensuring automated passwords and OTP inputs are never written to recording files.

#### Scenario: Secrets sent during PTY auto-login never reach .cast recording
- **WHEN** the core executes Expect/Send steps containing decrypted secondary passwords or TOTP codes on a `pty_jump` session
- **THEN** zero bytes from the auto-login phase are written to the `.cast` file, temporary secret buffers are zeroized immediately after transmission, and recording plus command-guard activate only after reaching the target shell prompt

#### Scenario: Manual fallback resumes safe interactive session without leaked secrets
- **WHEN** PTY auto-login times out or encounters an unexpected prompt and falls back to manual user control
- **THEN** no secret entered by the automated script has been persisted to `.cast`, temporary secret buffers are wiped, and the user receives live PTY control with command-guard and recording resumed for subsequent interactive work

### Requirement: Ephemeral ad-hoc quick-jump sessions
The SSH session core SHALL support opening an ephemeral SSH session to an unsaved `user@host[:port]` target through a trusted bastion host using a shared vault key, local SSH agent, or one-time password, enforcing ephemeral TOFU verification, command guard, and `.cast` recording while keeping temporary credentials strictly in memory.

#### Scenario: Ad-hoc session authenticates and zeroizes temporary password
- **WHEN** a user starts a quick-jump session to an unsaved internal target through a trusted bastion with a one-time password
- **THEN** the core completes the jump route and target handshake, performs ephemeral TOFU verification for the target endpoint, activates command guard and `.cast` recording, and immediately zeroizes the temporary password buffer after handshake and on session close without modifying saved host records
