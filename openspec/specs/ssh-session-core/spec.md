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
- **THEN** all bytes are delivered through the session output stream and, while recording is active, recorded as asciinema v2 `"o"` events in the encrypted recording

#### Scenario: Terminal resize synchronizes remote PTY dimensions
- **WHEN** the consumer notifies the session of updated valid `cols` and `rows` values greater than zero
- **THEN** the session forwards a PTY window-change request to the remote SSH server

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

### Requirement: Guarded snippet insertion and execution
SSH 会话 SHALL 对 Snippets 的填入和直接执行应用目标主机的有效守卫规则及审计确认，即使该主机关掉了手工输入拦截。片段 SHALL 为有界单条命令，拒绝内嵌换行和终端控制字符。片段守卫审计 SHALL 记录决定和关联元数据，避免落盘明文命令。

#### Scenario: Insert performs preflight and waits for submission
- **WHEN** 用户将有效片段填入已通过 OSC 133 主提示符校验的目标窗格
- **THEN** 守卫先检查片段并拦截硬阻断命中。通过预检时显示可编辑的本地草稿，提交前不写 PTY。后续实际提交按编辑后的命令执行守卫，命中确认规则时使用原会话一次性确认

#### Scenario: Execute follows the original guard outcomes
- **WHEN** 用户明确选择在就绪的目标 shell 直接执行片段
- **THEN** 守卫许可时提交一次，硬阻断时显示原因并记录拦截，要求确认时只有原会话的有效请求及成功写入的放行审计可以释放一次原提交

#### Scenario: No submission from an ineligible or stale pane
- **WHEN** 目标处于认证、PTY 跳板引导、全屏应用、待确认、断连或锁库状态，或应用无法确认 OSC 133 主提示符已就绪及输入为空
- **THEN** 应用拒绝未开始的操作或丢弃过期操作，避免向错误的 shell 发送片段或 Enter。尚在有效连接中的暂存片段取消时清除对应未提交输入

### Requirement: Session-scoped OSC 7 working-directory hints
SSH 会话 SHALL 从已认证目标的 PTY 输出识别有界的 OSC 7 目录提示，并绑定到产生提示的会话和连接代次。解析只提供目录提示，终端输出和现有录像链路继续正常工作。

#### Scenario: Valid control string produces a directory hint
- **WHEN** 目标 PTY 发出合法 file URI 格式的 OSC 7，包括跨输出块或使用 BEL、ST 结束的序列
- **THEN** 应用接受与当前会话目标匹配或省略主机名的 URI，并发出解码后合法的绝对 POSIX 路径

#### Scenario: Invalid and stale hints have no navigation effect
- **WHEN** 序列破损、超限、包含控制字符、使用不受支持的 URI 形式、指向其他主机，或来自认证、PTY 跳板引导阶段或已失效连接
- **THEN** 应用忽略提示，不改变 SFTP 目录或启动新的连接

### Requirement: Session-scoped OSC 133 command completion metadata
The SSH session core SHALL observe bounded OSC 133 command lifecycle sequences (`133;C` command execution start and `133;D[;<exit_code>]` command completion) on the authenticated target PTY output stream and emit session-scoped completion metadata (execution duration and optional exit code) without altering the terminal byte stream or recording pipeline.

#### Scenario: Command start and exit code are reported with elapsed duration
- **WHEN** an authenticated SSH session receives `OSC 133;C` followed later by `OSC 133;D;0` or `OSC 133;D;1`
- **THEN** the session emits a completion event bound to that session carrying the elapsed duration and parsed exit code while leaving terminal output and `.cast.enc` recording unchanged

#### Scenario: Malformed or oversized OSC 133 sequences are ignored safely
- **WHEN** the PTY stream contains a malformed, incomplete, or oversized (`> 4 KiB`) OSC 133 sequence
- **THEN** the bounded observer ignores the sequence without allocating unbounded memory, blocking the PTY pump, or disrupting existing OSC 7 directory tracking
