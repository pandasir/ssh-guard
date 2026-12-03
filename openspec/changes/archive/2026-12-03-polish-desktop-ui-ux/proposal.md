# Proposal

## Why

A comprehensive audit of the native desktop UI (`internal/desktopui/`) uncovered functional interaction bugs (broken macOS shortcuts due to `platform` string mismatch, split-picker focus theft, incomplete sibling modal dismissal, clipped recordings table actions, secret-wiping validation errors, and unsafe batch-select/blind-snippet execution) alongside high-frequency UX friction and `AGENTS.md` anti-bloat violations. Addressing all four tiers (P0–P3) in one cohesive pass restores macOS keyboard ergonomics, prevents accidental data loss or mis-execution, streamlines terminal and SFTP workflows, and unifies dialog chrome across the app.

## What Changes

- **P0 — Functional Bugs & Safety Guards**:
  - Fix macOS platform detection (`darwin` / `darwin/*`) via an `isDarwin()` helper so `Cmd+F`, `Cmd+Shift+P`, `Cmd+D`, `Cmd+Shift+D`, `Cmd+Alt+Left/Right`, and split tooltips work properly on macOS.
  - Add `splitPicker.open` to `hasOtherBlockingModal`, make `closeSiblingModals()` close all non-security-blocking modals (including snippets, split picker, find bar, export/retention, and replay), and align menu item enablement.
  - Fix recordings table column widths so all columns (including actions) fit within the 860px modal without horizontal clipping, and right-align the recordings header buttons.
  - Preserve entered secrets on local validation/save errors in `host_modal.go` and `vault_dialog.go` until submission succeeds; fix multi-question `interactive_auth.go` so pressing Enter only submits on the final field.
  - Add dirty-state tracking, in-editor discard confirmation on explicit close, `Cmd+S`/`Ctrl+S` save shortcut, and conflict "重新加载" in the SFTP remote text editor (preserving immediate plaintext cleanup on lock/disconnect/pane switch).
  - Scope SFTP batch "全选" to `visibleEntries()`, add inline retry on failed initial SFTP directory load, show command previews and distinct button hierarchy in Snippets before execution, add confirmation for destructive port-forward rule removal and "关闭所有会话", and avoid blocking the UI thread on reconnect/close channel waits.
- **P1 — High-Frequency Keyboard & Modal Ergonomics**:
  - Redesign the terminal find bar as a compact top-right floating bar with `Aa`, `.*`, `↑`, `↓`, `×` controls, `Cmd+G`/`Cmd+Shift+G` navigation, `colDanger` regex errors, and disabled nav buttons when no matches exist.
  - Add keyboard flows: Snippets palette arrow-key selection + Enter + `Esc`-to-list in edit mode; SFTP file list `↑`/`↓` navigation + `Enter` to open files; `Cmd+1..9` / `Cmd+Shift+[/]` tab switching and `Cmd+W` (close focused pane) vs `Cmd+Shift+W` (close workspace tab); Enter-to-submit in `quick_jump_modal.go` and `host_modal.go`; automatic terminal refocus after reconnect/restart.
  - Enhance operational modals: live countdown timer and boxed monospace preview in `guard_confirmation.go`; copyable fingerprint, key-type-aware `ssh-keygen` hint, danger-styled MITM card, and queue badge in `tofu_modal.go`; Replay restart button + `Space` pause/resume + progress indicator; audit detail tooltips and Enter-on-all-filters + reset; localized colored states, "全部允许覆盖", "返回修改", and smooth per-file progress in SFTP batch transfer; persist view preferences (terminal font size and sidebar visibility).
- **P2 — Information Density & `AGENTS.md` Anti-Bloat Alignment**:
  - Remove duplicate host/tab labels across adjacent areas (`SFTP · <host>`, `本地终端 #1` duplication, repeated host names in disconnect/error status bar, duplicate About/Check-for-Updates in macOS Help menu).
  - Move persistent instructional/protocol copy (`私有临时文件安全传输`, `拖入单文件上传`, `SFTP v3...`, `OSC 133 A/B`, repetitive `加密并保存`, quick-jump feature blurb, unlock reassurance after initialization) into progressive-disclosure tooltips or concise single-line labels.
  - Compact the SFTP "跟随终端目录" row into a path-bar icon toggle, hide inapplicable top-bar buttons when idle, and expose missing menu shortcuts (Split, Pane, SFTP, Port Forwarding, Tab Switching).
- **P3 — Visual & Component Consistency**:
  - Standardize all disabled buttons on `applyDisabledButton`, extract shared modal header and error banner helpers, replace the `⚙` Unicode button in the sidebar with an SVG icon, unify byte formatting on `formatByteSize`, and clear `pendingToasts` on vault lock.

## Capabilities

### New Capabilities
- *(none — all changes extend existing desktop UI and SFTP drawer capabilities)*

### Modified Capabilities
- `desktop-native-ui`: Fixes macOS shortcut platform matching, expands modal focus isolation and sibling-modal exclusivity, adds non-blocking reconnect/close cleanup, refines terminal find bar, snippets command preview & keyboard navigation, multi-question interactive auth, secret-preserving validation, TOFU/guard/replay/audit/forward modal ergonomics, destructive confirmations, view preference persistence, and `AGENTS.md` chrome/copy restraint.
- `sftp-drawer-ux`: Adds initial-load error recovery with retry, compact path-bar follow toggle, keyboard list navigation, visible-only batch selection, localized batch outcome states, review bulk-overwrite/back navigation, smooth batch progress, and remote text editor dirty-close protection, save shortcut, and conflict reload.

## Impact

- **Code**: `internal/desktopui/` (nearly all UI view files, `theme_tokens.go`, `app.go`, `workspace.go`, `workspace_tabs.go`, `sidebar.go`, `menu.go`, `session_tab.go`, `terminal_find.go`, `snippets_panel.go`, `forward_panel.go`, `host_modal.go`, `quick_jump_modal.go`, `vault_dialog.go`, `unlock_view.go`, `audit_replay.go`, `guard_confirmation.go`, `tofu_modal.go`, `interactive_auth.go`, `sftp_panel.go`, `sftp_batch_panel.go`, `sftp_editor.go`, `sftp_mutation.go`) plus lightweight persistence for UI preferences (font size, sidebar visibility) in local app config/store.
- **Tests**: Update and expand unit tests in `internal/desktopui/*_test.go` covering macOS platform string (`darwin/arm64`), modal focus isolation, form secret preservation, batch visible selection, editor dirty close, and layout/shortcut regressions.
- **Compatibility**: No breaking changes to vault encryption, SQLite host schema, SSH/SFTP protocols, or recording formats.
