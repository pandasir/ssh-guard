# Design

## Context

`internal/desktopui/` implements the native desktop UI on top of `mygo/ui` and `mygo/plugins/terminal`, following strict security/memory constraints (immediate secret zeroization on commit/close/lock, no idle redraw loops on the lock screen, bounded terminal scrollback, and `AGENTS.md` anti-bloat rules). See `proposal.md` for motivation and `specs/` for behavioral contracts.

## Goals / Non-Goals

**Goals:**
- Fix platform detection, focus isolation, sibling modal exclusivity, layout clipping, secret-wiping validation errors, and UI-thread blocking cleanly with minimal structural churn.
- Establish reusable UI primitives (`isDarwin()`, `modalHeader()`, `errorBanner()`, `applyDisabledButton()`, SVG icon consistency) so future views stay uniform by default.
- Preserve all security and privacy invariants (secret clearing on success/close/lock, immediate plaintext editor cleanup on lock/disconnect/pane switch, SFTP v3 TOCTOU disclosure via tooltip, non-auto-focusing lock screen for idle framebuffer reclamation).

**Non-Goals:**
- Changing the underlying `mygo` framework or terminal emulator library.
- Altering SQLite schema, vault encryption, SSH/SFTP wire protocols, or `.cast` recording formats.
- Redesigning the visual color palette or introducing light-mode theming.

## Decisions

### 1. Platform helper `App.isDarwin()` instead of string equality
- **Decision**: Add `func (a *App) isDarwin() bool { return a.platform == "darwin" || strings.HasPrefix(a.platform, "darwin/") }` on `App` and replace all `a.platform == "darwin"` / `a.platform != "darwin"` comparisons across `workspace.go`, `workspace_tabs.go`, `sftp_editor.go`, and `menu.go`.
- **Rationale**: `App` initializes `platform` as `runtime.GOOS + "/" + runtime.GOARCH` (`"darwin/arm64"`), whereas unit tests often stub `"darwin"`. Supporting both keeps tests working while fixing production Apple Silicon/Intel macOS builds.
- **Alternative considered**: Storing a separate `goos string` field. Rejected because existing tests mutate `app.platform` directly.

### 2. Centralized modal exclusivity & focus-blocking predicate
- **Decision**: Include `a.splitPicker.open` in `hasOtherBlockingModal(active)`. Expand `closeSiblingModals()` to close every non-security-blocking modal (`snippets`, `splitPicker`, `terminalFind`, `auditExport`, `recordingExport`, `recordingRetention`, `stopReplay`) while never closing security prompts (`tofuOpen`, `authPrompt`, `guardPrompt`, `vaultDialog` while busy). Update `openSnippetPanel()` to close sibling modals (unless a security prompt is active) so the menu item and `Cmd+Shift+P` behave predictably.
- **Rationale**: Eliminates modal stacking and terminal focus theft from a single source of truth.

### 3. Non-blocking reconnect and pane teardown
- **Decision**: In `reconnectTab` and `closePanes`, cancel active dial/snippet/SFTP contexts, detach the old pane/connection state from UI slices immediately, and await `dialDone`, `snippetDone`, and bounded SFTP cleanup inside a background goroutine (except during full vault lock / app shutdown, which continues to await deterministically before zeroizing KEK as required by the vault lifecycle spec).
- **Rationale**: Prevents UI freezes when a user closes or reconnects a stalled TCP/SSH handshake while preserving deterministic shutdown ordering on lock/exit.

### 4. Secret-preserving validation order
- **Decision**: In `host_modal.go`, validate all non-secret fields AND parse/encrypt credential inputs into temporary buffers before calling `f.clearSecrets()` (only clearing form state on successful persistence or modal close/lock). In `vault_dialog.go`, run local length/match checks before `d.clearInputs()`, clearing plaintext inputs right before invoking Argon2id/crypto operations.
- **Rationale**: Satisfies both the usability requirement (typos do not wipe pasted secrets) and the security requirement (plaintext secrets are cleared upon commit, cancel, close, or lock).

### 5. SFTP remote text editor dirty-close guard vs. security cleanup
- **Decision**: Track `initialVersion := editor.content.Version()` and `confirmDiscard bool` on the editor state. When the user clicks close or presses `Esc` while `editor.content.Version() != editor.initialVersion`, toggle an inline confirmation bar (`"有未保存修改，确认放弃？" [继续编辑] [放弃并关闭]`) instead of immediately discarding. On vault lock, disconnect, reconnect, or active-pane switch, bypass the prompt and immediately close + wipe plaintext buffers as required by `sftp-drawer-ux`.
- **Rationale**: Protects against accidental `Esc` / backdrop data loss without introducing blocking prompts into security teardown paths.

### 6. Local JSON file for non-sensitive UI preferences
- **Decision**: Persist `termFontSize` (`10..28`) and `sidebarHidden` (`bool`) in `<dataDir>/ui_prefs.json` using `internal/privatefile` atomic writes, loaded during `NewApp` with safe fallback to defaults (`14pt`, `false`) if absent or corrupted.
- **Rationale**: Avoids a SQLite schema migration and works before vault unlock without mixing non-secret UI layout preferences into encrypted vault tables.
- **Alternative considered**: Adding a SQLite `ui_prefs` table. Rejected as unnecessary migration overhead for two non-sensitive UI values.

### 7. Shared chrome helpers in `theme_tokens.go`
- **Decision**: Add `modalHeader(c, title, onClose)` (unified title + compact `×` close button), `errorBanner(c, msg)` (consistent `colDangerBg`/`colDangerBorder` container), and an SVG gear icon `iconSettingsSVG` (replacing Unicode `⚙` in `sidebar.go`). Migrate all raw `.Disabled(...)` button sites to `applyDisabledButton(...)`.
- **Rationale**: Ensures visual consistency across all ~15 dialogs with minimal code duplication.

### 8. Compact terminal find bar & SFTP path-bar follow toggle
- **Decision**: Anchor `renderTerminalFind` at `Top(8).Right(12)` with `MaxWidth(440)` using compact icon/symbol buttons (`Aa`, `.*`, `↑`, `↓`, `×` with accessible labels/tooltips), defaulting to `"ignore-case"` or preserving current mode, and increase searching poll interval from `1ms` to `20ms`. Move SFTP's "跟随终端目录" checkbox into `renderSFTPPathBar` as an `iconToolButton` with active accent tint and Tooltip.
- **Rationale**: Prevents find bar crowding in split panes and reduces SFTP drawer top chrome from 5 stacked rows to 4.

## Risks / Trade-offs

- **[Risk] Background teardown in `closePanes` racing with subsequent `LockVault`** → **Mitigation**: Track detached teardown goroutines in an `App`-level `sync.WaitGroup` (or cancel channel) that `LockVault` / shutdown awaits with its existing bounded timeout before zeroizing KEK.
- **[Risk] Existing unit tests asserting exact old Chinese copy or button labels (e.g., `"加密并保存"`, `"区分大小写"`, `"SFTP · "`, `"本地终端 #1"`)** → **Mitigation**: Audit and update `internal/desktopui/*_test.go` alongside each UI change and run `go test ./internal/desktopui/...` to verify zero regressions.
- **[Risk] `Cmd+W` behavior change in split workspaces** → **Mitigation**: Update menu labels clearly (`关闭当前窗格` / `关闭整个标签页`) and map `Cmd+W` to active pane close (closing the tab when only 1 pane remains) and `Cmd+Shift+W` to full workspace tab close.
