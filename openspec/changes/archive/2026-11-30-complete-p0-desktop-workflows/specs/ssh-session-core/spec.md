# Spec Delta

## MODIFIED Requirements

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

## ADDED Requirements

### Requirement: Authentication using the local SSH agent
The SSH session core SHALL support an explicitly selected local agent transport via `SSH_AUTH_SOCK` on macOS and Linux and via OpenSSH named pipe or Pageant on Windows. Agent signing SHALL be confined to authentication for the verified endpoint and SHALL NOT be forwarded to remote hosts.

#### Scenario: An agent signs for the selected host
- **WHEN** an available selected agent provides a matching signing identity
- **THEN** the application completes authentication using the agent without copying a private key into the application vault and releases the agent connection when the handshake ends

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
