# Design

## Context

See `proposal.md` for motivation and scope. All four workstreams target existing concurrency, lock-ordering, and state-transition invariants across `internal/sshproxy`, `internal/store`, `internal/crypto`, and `internal/desktopui` while preserving the application's tight desktop memory budget (`GOGC=25`, `GOMEMLIMIT=28 MiB`) and zero-breaking-change compatibility guarantees.

Key existing constraints:
- `internal/store/store.go` uses SQLite in WAL mode with `s.db.SetMaxOpenConns(1)` for serialized writes and a separate read-only `s.auditReader` pool.
- `internal/crypto/vault.go` protects the in-memory KEK with `sync.RWMutex` (`v.mu`) and tracks unlock generations via `v.revision`.
- `internal/desktopui/app.go` mutates UI state on the main UI thread (`a.win.Update` in GUI mode, `a.uiMu` in headless tests) and tracks in-flight teardown goroutines via `a.teardownWG`.

## Goals / Non-Goals

**Goals:**
- Eliminate lock-order deadlocks and long lock-hold stalls in `LiveSession`, `App` teardown, and `Vault.CommitAt`.
- Prevent `SQLITE_BUSY` failures from WAL deferred-to-write lock upgrades and eliminate single-connection stalls during `ExportVault`.
- Ensure `JumpPool` keys accurately reflect effective upstream proxy transport, coalesce dials resiliently on leader cancellation, and deduplicate/scope keepalive probes on pooled jump connections.
- Fix `closePanes` tab-selection corruption and SFTP/follow context cancellation leaks.

**Non-Goals:**
- No schema migrations, backup file format changes, or new UI modals/controls.
- Performance refactors outside concurrency/locking (e.g., SFTP channel pooling, `ObserveOutput` fast-path scanning, `App` God-object decomposition) are tracked separately.

## Decisions

### 1. `LiveSession` Lock Ordering & Guard Confirmation I/O (`internal/sshproxy/session.go`)
- **Decision**:
  1. In `LiveSession.Close()`, call `_ = s.out.Close()` *before* acquiring `s.writeMu.Lock()`, so any `Write()` blocked on `memStream` backpressure wakes immediately with `io.ErrClosedPipe`.
  2. In `LiveSession.Write()`, defer `s.reportBlockedCommand(blockedRule, blockedCommand)` (audit DB write + recording output + `s.out.Write(banner)`) until *after* `s.writeMu.Unlock()`, matching the existing deferred notification pattern for `onGuardBlock`/`onGuardConfirm`.
  3. In `LiveSession.ResolveGuardConfirmation()`, introduce an in-flight state flag on `guardPending` (`resolving bool`). Under `writeMu`, validate request ID/state, mark `resolving = true`, copy needed metadata, and **unlock `writeMu`** before calling `s.store.RecordGuardOverride(ctx, ...)`. Re-acquire `writeMu` afterward to re-check `transportDone`, deadline, snippet currency, and whether `Close()` cleared `guardPending`; only then clear `guardPending` and write `payload` to `s.stdin`. If `RecordGuardOverrideSendFailure` is needed on error, run it after releasing `writeMu`.
- **Rationale**: Prevents `Close()` from ever blocking on a backpressured output consumer or a slow SQLite override audit write, while preserving the single-use confirmation and snippet-currency invariants.
- **Alternatives considered**: Making `memStream.Write` non-blocking (dropping output) — rejected because terminal output and blocked-command warnings must remain lossless while the session is open.

### 2. UI Teardown Lock-Inversion Safety, `closePanes` Fix & Context Hygiene (`internal/desktopui`)
- **Decision**:
  1. **`closePanes` fix (`session_tab.go`)**: Set `a.activeTab = -1` (instead of `0`) after deleting closed panes so `selectSessionTab` (`activeSessionTab()` already handles `< 0`) never mistakes surviving Tab 0 for the departing active tab.
  2. **Epoch-gated `runUI` & non-inverting teardown (`app.go`, `session_tab.go`)**: Store `unlockEpoch` as an `atomic.Uint64` (or mirror it atomically). Add a helper `runUIEpoch(epoch uint64, fn func())` used by session/SFTP/async callbacks that checks `a.unlockEpoch.Load() != epoch` *before* calling `a.win.Update` or locking `a.uiMu`, and re-checks inside `fn`. During `LockVault()` and `shutdown()`, bump `unlockEpoch` first, initiate all cancellations/closes, and in headless mode release `a.uiMu` around `awaitTeardowns(...)` and `jumpPool.DrainAll()` before re-acquiring to finish state wipe. In GUI mode, move `awaitTeardowns` + `jumpPool.DrainAll` off the blocking UI callback path or ensure no goroutine tracked by `teardownWG` performs a blocking `runUI` call after `unlockEpoch` increments.
  3. **SFTP context cancellation (`sftp_panel.go`, `sftp_follow.go`)**: Move `defer cancel()` out of `a.runUI(func() { ... })` directly into the worker goroutine body (`preflightRemoteTransfer`, `followSFTPDirectory`), matching `loadRemoteFiles`.
- **Rationale**: Bumping the atomic epoch immediately short-circuits stale background callbacks before they can contend on the UI loop or `uiMu`, eliminating the 10-second teardown hang.
- **Alternatives considered**: Dropping `awaitTeardowns` completely on `LockVault` — rejected because `vault-lifecycle` requires in-flight session/SFTP work to converge before KEK zeroization.

### 3. SQLite Snapshot Isolation, `BEGIN IMMEDIATE`, and `Vault.CommitAt` Read-Locking (`internal/store`, `internal/crypto`)
- **Decision**:
  1. **`ExportVault` (`vault_backup.go`)**: Run the read-only snapshot transaction on `s.auditReader` (WAL snapshot isolation, matching `ExportAudit` in `audit_export.go`) instead of `s.db`. Even better, derive the Argon2id backup key *before* opening the read transaction (if version detection needs a quick `EXISTS` query, run that short query on `s.auditReader` first, then run Argon2id outside any transaction, then open the `auditReader` read tx to stream records).
  2. **`BEGIN IMMEDIATE` for read-then-write transactions (`vault_rotate.go`, `vault_restore.go`, `recording_retention.go`)**: Introduce a small helper `beginImmediateTx(ctx, s.db)` (using `conn, err := s.db.Conn(ctx)` + `BEGIN IMMEDIATE`, matching `migrations.go:21`) for `RotateVault`, `RestoreVault`, `MarkRecordingDeleting`, and `RemoveDeletedRecording`.
  3. **`Vault.CommitAt` lock mode (`internal/crypto/wrap.go`)**: When `lockAfter == false`, acquire `v.mu.RLock()` / `v.mu.RUnlock()`; when `lockAfter == true`, keep `v.mu.Lock()` / `v.mu.Unlock()`.
- **Rationale**:
  - `s.auditReader` isolates read-only export snapshots from the single write connection `s.db`, so `FinishSFTPAudit` and live session writes never stall behind a 64 MiB Argon2id KDF or disk export.
  - `BEGIN IMMEDIATE` acquires SQLite's `RESERVED` lock upfront and honors `busy_timeout(5000)` instead of failing immediately with `SQLITE_BUSY` on read-to-write upgrade.
  - In `Vault.CommitAt`, all mutators (`Lock`, `Unlock`, `Setup`, and `CommitAt(..., true, ...)`) acquire `v.mu.Lock()`, so `RLock()` when `!lockAfter` preserves strict ordering against lock/rotation while letting concurrent `IsUnlocked`/`EncryptSecret`/`DecryptSecret`/`WrapRecordingKey` proceed during disk/SQLite flush.
- **Alternatives considered**: Increasing `s.db.SetMaxOpenConns(>1)` — rejected because SQLite only supports one writer at a time anyway and Go's `database/sql` pool with `MaxOpenConns(1)` intentionally serializes writer goroutines in-process.

### 4. `JumpPool` Proxy Fingerprinting, Coalesced Cancel Resilience & KeepAlive Deduplication (`internal/sshproxy`)
- **Decision**:
  1. **Proxy-aware route hash (`route.go`, `jump_pool.go`)**: Include the effective first-hop upstream proxy (`cfg.Host.ProxyKind`, `cfg.Host.ProxyAddress`) in `BuildJumpRouteHash` (either as an explicit parameter `BuildJumpRouteHash(hops, proxyKind, proxyAddr)` or by normalizing `hops[0]`'s proxy fields on a local copy when `hops[0].RouteMode != RouteProxyCommand`).
  2. **Coalesced `Acquire` retry on leader cancellation (`jump_pool.go`)**: Track `call.canceledByCaller bool` (set when `errors.Is(err, context.Canceled)` or `ctx.Err() != nil` on the leader). When a waiting caller wakes from `<-call.done` and sees `call.err != nil` with `call.canceledByCaller` while its own `ctx.Err() == nil`, `continue` the loop so it becomes the new leader and dials cleanly.
  3. **Pooled jump keepalive deduplication & scoped eviction (`jump_pool.go`, `keepalive.go`, `route.go`, `session.go`)**:
     - Record each route hop's optional `JumpPoolKey` alongside `routeClients` / `routeHosts`.
     - Add `JumpPool.EvictKey(key JumpPoolKey)` (or mark the specific entry broken and remove only `key`) and call it on keepalive timeout instead of `EvictHost(endpoint.ID)`.
     - Manage keepalive per pooled entry (ref-counted / minimum active interval across attached sessions, or a single active probe loop owned by `jumpPoolEntry` started/updated while `refs > 0` and stopped on release/eviction) so N child sessions sharing one jump host send at most 1 keepalive probe stream instead of N. Non-pooled hops (including target) keep per-session keepalive as today.
- **Rationale**: Eliminates cross-proxy pool pollution, prevents one closing tab from breaking a sibling tab's concurrent jump dial, and enforces the spec invariant of at most one outstanding keepalive probe per managed SSH connection.
- **Alternatives considered**: Disabling jump-pool dial coalescing — rejected because coalescing is required to avoid prompting the user for duplicate 2FA/OTP challenges when opening multiple tabs through the same bastion.

## Risks / Trade-offs

- **Risk: `ExportVault` version check vs snapshot consistency** -> If a snippet or certificate is added between the short pre-KDF `EXISTS` check and the snapshot transaction, the chosen backup format version could be lower than needed. **Mitigation**: Re-verify `hasCertificate`/`hasSnippets` inside the snapshot tx and upgrade `version` via cheap HKDF sub-key derivation from the already-derived Argon2id root key (splitting Argon2id from version-bound HKDF), or reject/retry cleanly if version increased.
- **Risk: Releasing `uiMu` during headless `shutdown`/`LockVault`** -> Another test goroutine could observe intermediate state while `awaitTeardowns` runs. **Mitigation**: Bump `unlockEpoch` and close tabs before releasing `uiMu`, and keep `teardownWG` wait bounded; stale callbacks are dropped by the epoch check.
- **Risk: Pooled jump keepalive interval changes across sessions with different intervals** -> Two sessions sharing a jump host may configure different keepalive intervals (or one disabled, one enabled). **Mitigation**: Track active positive intervals per `jumpPoolEntry` (e.g., slice/map of session tokens to interval) and run a single loop at the smallest active interval; stop the loop when no active session requests keepalive.
