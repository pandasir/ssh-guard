# Spec Delta

## MODIFIED Requirements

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

## ADDED Requirements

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
