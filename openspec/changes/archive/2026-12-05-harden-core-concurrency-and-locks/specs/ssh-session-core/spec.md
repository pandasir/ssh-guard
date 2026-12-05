# Spec Delta

## MODIFIED Requirements

### Requirement: High-risk command interception with inline warning and audit trail
When command guard is enabled for a host, the SSH session core SHALL provide best-effort client-side fat-finger protection by tracking interactive line edits and analyzing submitted shell commands on newline submission. It SHALL apply the effective built-in and custom rules before execution and suspend interactive interception inside alternate-screen full-screen programs such as `vim` or `less`. Snippet actions SHALL follow the dedicated guarded snippet requirement.

#### Scenario: High-risk command is blocked and reported inline
- **WHEN** a guard-enabled host uses the default hard-block action and a user submits a matching command, including supported long flags, path normalization, `~`/`$HOME`, `cd` context, wrappers such as `sudo`/`env`/`bash -c`, `systemctl reboot`, `nft flush ruleset` or `wipefs`
- **THEN** the core forwards any preceding complete safe commands from the same chunk, sends Ctrl+C instead of executing the blocked submission, records a `WARN` severity `BLOCKED_CMD` audit entry, writes a red warning to the terminal and active encrypted recording, and invokes any registered block notification with the matched rule name and command

#### Scenario: Alternate-screen applications suspend interception
- **WHEN** remote PTY output enters an alternate screen buffer (e.g., `ESC[?1049h`)
- **THEN** the guard suspends interactive input interception until the remote PTY exits the alternate screen buffer so full-screen editors and pagers are not interrupted

#### Scenario: Guard disabled allows input pass-through
- **WHEN** command guard is disabled for the target host and no snippet insertion is in progress
- **THEN** interactive input bytes are forwarded directly to remote `stdin` without interception

#### Scenario: Host exceptions and rule precedence are deterministic
- **WHEN** a guarded submission matches several rules and the host has exempted selected rules by ID
- **THEN** the guard evaluates the remaining matches, gives any hard block priority over confirmation, and retains the behavior of the built-in rules for hosts with default policy

#### Scenario: Confirmation permits exactly the original submission once
- **WHEN** a submission matches confirmation-only rules and the user confirms while the originating session and request remain valid
- **THEN** the core persists an `OVERRIDE_CMD` entry identifying the host, session, request, matched rules, time and decision before releasing exactly that submission once. Any later pasted lines are discarded and a new submission goes through the rules again

#### Scenario: Cancelled or stale confirmation never sends a submission
- **WHEN** confirmation is cancelled, times out, loses its session, is invalidated by lock or shutdown, or its audit write fails
- **THEN** the core discards the held submission, cancels its pending terminal line when the session is still open, and cannot apply a late confirmation to that session or a replacement connection

#### Scenario: Guard override audit persistence does not stall concurrent session shutdown
- **WHEN** a user confirms a guarded command and audit persistence is slow or blocked while the session is concurrently closed or cancelled
- **THEN** session shutdown proceeds without waiting for the override audit write to finish, and once the audit write returns, the closed session does not transmit the held command

### Requirement: Idempotent session shutdown and lifecycle audit completion
Closing an SSH session SHALL safely release all underlying network, PTY, and recording resources exactly once, even when triggered concurrently by remote exit and local cancellation.

#### Scenario: Concurrent close performs cleanup once without leaks
- **WHEN** a session terminates remotely while the local client also invokes close
- **THEN** the session finalizes and closes the encrypted recording once, updates recording metadata with end timestamp and final byte size, writes a single `DISCONNECT` audit log entry, and closes both the SSH session channel and the underlying SSH TCP client connection. Failed recording finalization is identified separately from a completed recording

#### Scenario: Closing a session does not deadlock against a backpressured output stream
- **WHEN** the terminal consumer pauses reading so the session output buffer is full and an interactive write triggers an inline blocked-command warning concurrently with session close
- **THEN** session close unblocks the output stream and finishes cleanup promptly without deadlocking on the input write path
