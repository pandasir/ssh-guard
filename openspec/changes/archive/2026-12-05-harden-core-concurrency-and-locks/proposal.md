# Proposal

## Why

Core stability review of `sshproxy`, `store`/`crypto`, and `desktopui` surfaced concrete concurrency, lock-ordering, and state-transition defects that can cause session deadlocks, `SQLITE_BUSY` failures under WAL concurrency, wrong jump-proxy reuse, and background tab state corruption during normal multi-tab and vault operations. Hardening these core invariants now eliminates silent reliability hazards before further feature work builds on top of them.

## What Changes

- **SSH Session Lock Ordering & Non-Blocking Guard I/O (`internal/sshproxy`)**:
  - Break the `LiveSession.Close()` vs `LiveSession.Write()` deadlock when `memStream` is full (close output stream before acquiring `writeMu` and emit blocked-command output/audit outside `writeMu`).
  - Release `writeMu` across blocking DB/audit writes in `ResolveGuardConfirmation` so concurrent session shutdown or cancellation is never stalled for up to 60 seconds.
- **Desktop UI Teardown Safety, Tab Close Integrity & Context Hygiene (`internal/desktopui`)**:
  - Fix `closePanes` resetting `a.activeTab = 0` before refocusing, which erroneously treats surviving Tab 0 as the previously active tab and cancels its snippet, remote editor, and SFTP follow state.
  - Eliminate UI-thread lock-inversion risk during `LockVault()` / `shutdown()` teardown (`awaitTeardowns` / `jumpPool.DrainAll` waiting on goroutines that synchronously call `runUI`).
  - Ensure SFTP preflight and SFTP directory-follow contexts are always cancelled inside the worker goroutine rather than inside deferred `runUI` callbacks that may never execute on window close.
- **SQLite Concurrency & Vault Lock Contention (`internal/store`, `internal/crypto`)**:
  - Prevent `ExportVault` from holding the sole SQLite connection (`MaxOpenConns(1)`) across Argon2id KDF and disk I/O (run read snapshot on `auditReader` or derive KDF before starting the snapshot transaction).
  - Switch read-then-write state-machine transactions (`RotateVault`, `RestoreVault`, `MarkRecordingDeleting`, `RemoveDeletedRecording`) from `BEGIN DEFERRED` to `BEGIN IMMEDIATE` to prevent immediate `SQLITE_BUSY` on WAL write-lock upgrade.
  - Acquire `v.mu.RLock()` instead of `v.mu.Lock()` in `Vault.CommitAt` when `lockAfter == false` so disk/SQLite `fsync` I/O does not block concurrent read-only vault crypto operations.
- **JumpPool Route Isolation, Coalesced Dial Resilience & KeepAlive Scoping (`internal/sshproxy`)**:
  - Align `BuildJumpRouteHash` with effective upstream proxy settings so targets with different proxies never reuse a jump client dialed through the wrong proxy.
  - Prevent a canceled leader caller in coalesced `JumpPool.Acquire` from failing independent waiting callers whose contexts are still active.
  - Deduplicate keepalive probes on shared pooled jump clients and evict only the failed `JumpPoolKey` on keepalive timeout instead of all routes for that host ID.

## Capabilities

### New Capabilities

<!-- None: all changes refine invariants of existing capabilities. -->

### Modified Capabilities

- `ssh-session-core`: Strengthen idempotent session shutdown and command-guard confirmation/interception requirements so closing a session cannot deadlock against backpressured output streams or stall on long-running guard override persistence.
- `ssh-network-routing`: Tighten jump-pool route fingerprinting to include effective upstream proxy configuration, isolate coalesced dial cancellations per caller, and scope pooled jump keepalives and timeout eviction to the specific pooled route key.
- `vault-lifecycle`: Ensure offline vault export does not stall concurrent store operations during KDF/file I/O, enforce immediate write locking on read-then-write vault/retention transactions under WAL mode, and allow non-locking vault commits without blocking concurrent read-only crypto paths.
- `desktop-native-ui`: Preserve surviving background tabs' snippet/editor/SFTP-follow state when closing other panes or tabs, guarantee deadlock-free teardown on vault lock and app shutdown, and ensure SFTP/follow worker contexts are always cancelled on exit.

## Impact

- **Affected Packages**:
  - `internal/sshproxy`: `session.go`, `route.go`, `jump_pool.go`, `keepalive.go`
  - `internal/store`: `vault_backup.go`, `vault_rotate.go`, `vault_restore.go`, `recording_retention.go`
  - `internal/crypto`: `wrap.go`
  - `internal/desktopui`: `app.go`, `session_tab.go`, `sftp_panel.go`, `sftp_follow.go`
- **Tests**: Add targeted regression tests covering `Close`/`Write` backpressure deadlock, `closePanes` surviving-tab preservation, `ExportVault` concurrent DB access, WAL `BEGIN IMMEDIATE` contention, `JumpPool` proxy-key isolation and waiter retry on leader cancel.
- **Compatibility**: No breaking changes to on-disk formats, database schema, vault backup format, or user-facing UI controls.
