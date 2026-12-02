# SSH 会话核心增量规格

## MODIFIED Requirements

### Requirement: Unified bidirectional terminal stream with merged output and PTY resize
An established SSH session SHALL expose a unified bidirectional stream that delivers both remote `stdout` and `stderr` to consumers, forwards interactive input to remote `stdin`, and synchronizes terminal window dimension changes.

#### Scenario: Remote stdout and stderr are both delivered and recorded
- **WHEN** the remote SSH session writes output to either `stdout` or `stderr`
- **THEN** all bytes are delivered through the session output stream and, while recording is active, recorded as asciinema v2 `"o"` events in the encrypted recording

#### Scenario: Terminal resize synchronizes remote PTY dimensions
- **WHEN** the consumer notifies the session of updated valid `cols` and `rows` values greater than zero
- **THEN** the session forwards a PTY window-change request to the remote SSH server

### Requirement: High-risk command interception with inline warning and audit trail
When command guard is enabled for a host, the SSH session core SHALL provide best-effort client-side fat-finger protection by tracking interactive line edits and analyzing submitted shell commands on newline submission. It SHALL apply the effective built-in and custom rules before execution and suspend interception inside alternate-screen full-screen programs such as `vim` or `less`.

#### Scenario: High-risk command is blocked and reported inline
- **WHEN** a guard-enabled host uses the default hard-block action and a user submits a matching command, including supported long flags, path normalization, `~`/`$HOME`, `cd` context, wrappers such as `sudo`/`env`/`bash -c`, `systemctl reboot`, `nft flush ruleset` or `wipefs`
- **THEN** the core forwards any preceding complete safe commands from the same chunk, sends Ctrl+C instead of executing the blocked submission, records a `WARN` severity `BLOCKED_CMD` audit entry, writes a red warning to the terminal and active encrypted recording, and invokes any registered block notification with the matched rule name and command

#### Scenario: Alternate-screen applications suspend interception
- **WHEN** remote PTY output enters an alternate screen buffer (e.g., `ESC[?1049h`)
- **THEN** the guard suspends input interception until the remote PTY exits the alternate screen buffer so full-screen editors and pagers are not interrupted

#### Scenario: Guard disabled allows input pass-through
- **WHEN** command guard is disabled for the target host
- **THEN** all input bytes are forwarded directly to remote `stdin` without interception

#### Scenario: Host exceptions and rule precedence are deterministic
- **WHEN** a guarded submission matches several rules and the host has exempted selected rules by ID
- **THEN** the guard evaluates the remaining matches, gives any hard block priority over confirmation, and retains the behavior of the built-in rules for hosts with default policy

#### Scenario: Confirmation permits exactly the original submission once
- **WHEN** a submission matches confirmation-only rules and the user confirms while the originating session and request remain valid
- **THEN** the core persists an `OVERRIDE_CMD` entry identifying the host, session, request, matched rules, time and decision before releasing exactly that submission once. Any later pasted lines are discarded and a new submission goes through the rules again

#### Scenario: Cancelled or stale confirmation never sends a submission
- **WHEN** confirmation is cancelled, times out, loses its session, is invalidated by lock or shutdown, or its audit write fails
- **THEN** the core discards the held submission, cancels its pending terminal line when the session is still open, and cannot apply a late confirmation to that session or a replacement connection

### Requirement: Idempotent session shutdown and lifecycle audit completion
Closing an SSH session SHALL safely release all underlying network, PTY, and recording resources exactly once, even when triggered concurrently by remote exit and local cancellation.

#### Scenario: Concurrent close performs cleanup once without leaks
- **WHEN** a session terminates remotely while the local client also invokes close
- **THEN** the session finalizes and closes the encrypted recording once, updates recording metadata with end timestamp and final byte size, writes a single `DISCONNECT` audit log entry, and closes both the SSH session channel and the underlying SSH TCP client connection. Failed recording finalization is identified separately from a completed recording

## ADDED Requirements

### Requirement: Authenticated streaming encryption for new SSH recordings
New SSH recordings SHALL be written as authenticated `.cast.enc` streams with an independent vault-protected data key per recording. Playback SHALL authenticate frames before returning their contents and require an authenticated end of stream for completion. Legacy `.cast` files SHALL remain readable through the existing streaming parser.

#### Scenario: New recording leaves no plaintext output on disk
- **WHEN** an unlocked SSH session produces recordable output and closes normally
- **THEN** the managed recording and any staging file contain only ciphertext for the asciinema header and output events. The recording replays incrementally and does not contain previously excluded PTY automation or SFTP payloads

#### Scenario: Invalid encrypted recording fails visibly
- **WHEN** recording setup or writing fails, or an encrypted recording is modified, reordered, truncated, missing a valid end frame, or has trailing bytes
- **THEN** the recording is reported as failed or incomplete, playback never presents it as successfully completed, and export never publishes it. A recording failure never falls back to writing plaintext or terminates an otherwise healthy SSH session

### Requirement: OpenSSH user certificates paired with shared private keys
The SSH session core SHALL support an explicitly selected OpenSSH user certificate attached to a shared private key. For SSH handshakes owned by the application, it SHALL validate local certificate type, key pairing and validity before dialing and use the paired key during that endpoint's existing host-verified authentication flow.

#### Scenario: Valid user certificate authenticates without changing endpoint trust
- **WHEN** a configured destination or application-managed jump uses a matching valid user certificate accepted by the server
- **THEN** the certificate is presented with proof of possession from the corresponding private key, and normal TOFU/MITM, per-hop credential cleanup and configured keyboard-interactive behavior still apply

#### Scenario: Certificate cannot be used
- **WHEN** the configured certificate is malformed, mismatched, a host certificate, expired or not yet valid
- **THEN** the affected endpoint gets a certificate-specific error before it is dialed, with no fallback to the uncertified key

### Requirement: Cancellable OpenSSH Agent hardware signing
When the selected local OpenSSH Agent signs with an `sk-ssh-ed25519@openssh.com` or `sk-ecdsa-sha2-nistp256@openssh.com` identity, the SSH session core SHALL signal hardware signing to the originating connection attempt and cancel the attempt by closing its agent connection when cancelled.

#### Scenario: Hardware signing follows endpoint verification
- **WHEN** the verified endpoint selects a hardware identity and the local Agent starts signing with it
- **THEN** the attempt signals waiting for the key and clears the signal on response or failure. A successful signature proceeds through normal SSH authentication without bringing the hardware private key into the vault or enabling agent forwarding

#### Scenario: Hardware signing is cancelled
- **WHEN** the user cancels, the attempt times out, the tab closes or the vault locks while a hardware signature is pending
- **THEN** the affected handshake and local Agent connection are closed, the wait state is cleared and a late result cannot attach a session or update a new attempt
