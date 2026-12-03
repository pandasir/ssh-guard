# Tasks

## 1. Shared Primitives, Platform Detection & Modal Lifecycle

- [x] 1.1 Add `App.isDarwin()` helper in `internal/desktopui/app.go` and replace all `a.platform == "darwin"` / `!= "darwin"` checks in `workspace.go`, `workspace_tabs.go`, `sftp_editor.go`, and `menu.go`; verify with a unit test using `platform: "darwin/arm64"` that `Cmd+F`, `Cmd+Shift+P`, `Cmd+D`, `Cmd+Shift+D`, and `Cmd+Alt+Left/Right` bind to Command and tooltips show macOS symbols.
- [x] 1.2 Add `modalHeader`, `errorBanner`, and `iconSettingsSVG` helpers in `internal/desktopui/theme_tokens.go`, replace the sidebar `⚙` glyph in `sidebar.go`, and migrate all raw `.Disabled(...)` buttons across `sftp_editor.go`, `vault_dialog.go`, `audit_replay.go`, `guard_confirmation.go`, `tofu_modal.go`, `snippets_panel.go`, and `sftp_panel.go` to `applyDisabledButton`; verify with `go test ./internal/desktopui/...`.
- [x] 1.3 Add `a.splitPicker.open` to `hasOtherBlockingModal` in `workspace.go`, expand `closeSiblingModals()` in `app.go` to close all non-security modals (snippets, split picker, find bar, export/retention, replay), align `openSnippetPanel()` and `menuIDSnippets` enablement, and clear `a.pendingToasts` inside `LockVault`; verify with unit tests in `desktopui_test.go` / `workspace_tabs_test.go` that split picker blocks terminal auto-focus, sibling modals do not stack, and pending toasts are cleared on lock.
- [x] 1.4 Detach dial/snippet/SFTP teardown in `reconnectTab` and `closePanes` (`session_tab.go`) onto a tracked background goroutine (awaited with bounded timeout on `LockVault`/shutdown) and set `a.terminalFocus = tab.term` after reconnect/restart; verify with unit tests that closing/reconnecting a stalled dial returns immediately without blocking and restores focus.
- [x] 1.5 Persist `termFontSize` and `sidebarHidden` in `<dataDir>/ui_prefs.json` via `internal/privatefile` atomic writes and load them in `NewApp`; verify with a unit test that preferences survive app re-instantiation and fall back safely when missing or invalid.

## 2. Form Safety, Destructive Confirmations & Operational Modals

- [x] 2.1 Preserve entered secrets in `host_modal.go` and `vault_dialog.go` until validation and credential parsing succeed (clearing only on commit, close, or lock), add Enter-to-submit in `host_modal.go` and `quick_jump_modal.go`, key host-modal scroll by `f.activeTab`, highlight active PTY template buttons, and keep vault dialog form height stable while busy; verify with tests in `desktopui_test.go`, `vault_dialog_test.go`, and `bastion_ui_test.go`.
- [x] 2.2 Fix multi-question Enter submission in `interactive_auth.go` so Enter submits only on the final question (and label zero-question confirmation `"继续"`), and box `challenge.Instruction` in an inset container; verify with tests in `interactive_auth_test.go`.
- [x] 2.3 Add live remaining-seconds countdown and bordered monospace command preview box to `guard_confirmation.go`; verify with tests in `guard_confirmation_test.go`.
- [x] 2.4 Add one-click fingerprint copy button, key-type-aware `ssh-keygen` verification command, danger border/background styling for MITM mismatch, and queued-prompt count indicator to `tofu_modal.go`; verify with tests in `tofu_stale_test.go` / `desktopui_test.go`.
- [x] 2.5 Add 2-step inline confirmation for `"移除规则"` and a `"新建规则"` section divider in `forward_panel.go`, remove duplicate bottom `"关闭"` button, adapt listen-address labels for `-L`/`-R`/`-D`, persist `remoteOK` per session, and add a confirmation dialog for `"关闭所有会话"` in `menu.go`; verify with tests in `forward_panel_test.go` and `desktopui_test.go`.

## 3. Terminal Find, Snippets Palette & Audit/Replay Ergonomics

- [x] 3.1 Redesign `terminal_find.go` as a compact top-right floating bar (`MaxWidth(440)`) with `Aa`, `.*`, `↑`, `↓`, `×` controls (with tooltips/labels), `Cmd+G`/`Cmd+Shift+G` navigation, re-focus on repeated `Cmd+F`, `colDanger` regex error styling, disabled prev/next when `Total == 0`, and `20ms` search polling; verify with tests in `terminal_find_test.go`.
- [x] 3.2 Upgrade `snippets_panel.go` to show single-line monospace command previews, visually differentiate `"填入"` vs `"执行"`, support Up/Down arrow + Enter palette selection, add `ui.Field` labels + Enter submit + `Esc`-to-list in edit mode, omit trailing `" · "` when tags are empty, distinguish empty library vs empty search, explain local/disconnected disabled state, and move OSC 133 details behind a tooltip/help toggle; verify with tests in `snippets_panel_test.go`.
- [x] 3.3 Fix `audit_replay.go` recordings table column widths to fit inside the 860px modal without clipping and right-align header buttons; add Enter-to-search across all audit filters, a filter reset button, page indicator, and tooltips on truncated audit detail cells; add `Space` pause/resume and a `"重播"` restart button on replay completion, remove raw `recID`/`WxH` from the replay title, and format sizes with `formatByteSize`; verify with tests in `audit_search_test.go` and `replay_control_test.go`.

## 4. SFTP Drawer, Batch Transfer & Remote Text Editor

- [x] 4.1 Fix initial load failure state in `sftp_panel.go` to show an error empty state with `"重试"` instead of staying stuck on `"正在加载远程目录…"`, move `"跟随终端目录"` into a compact path-bar icon toggle with Tooltip, add `Up`/`Down` arrow selection and `Enter`-to-open on regular files, and remove redundant `"SFTP · <host>"`, footer `"拖入单文件上传"`, and dock `"私有临时文件安全传输"` copy; verify with tests in `sftp_panel_test.go` and `sftp_follow_test.go`.
- [x] 4.2 Fix `sftp_batch_panel.go` `"全选"` to iterate `panel.visibleEntries()`, map result states to localized Chinese labels with semantic colors (`colSuccess`/`colDanger`/`colWarn`), add `"全部允许覆盖"` and `"返回修改"` in review, and interpolate in-flight file bytes into the batch progress bar; verify with tests in `sftp_batch_panel_test.go`.
- [x] 4.3 Add dirty tracking (`initialVersion`), in-editor discard confirmation on explicit close/`Esc` (preserving immediate cleanup on lock/disconnect/pane switch), `Cmd+S`/`Ctrl+S` save shortcut, `"重新加载"` on `needsReopen` remote conflict, `formatByteSize` byte display with over-limit danger styling, and tooltip-based atomic-replace caveat in `sftp_editor.go`; verify with tests in `sftp_editor_test.go`.
- [x] 4.4 Update `sftp_mutation.go` to clear `m.err` on input/preset change, render a live `rwx` permission preview beside the octal input, add concise irreversible warning on delete, and move the SFTP v3 path-stability notice into a progressive-disclosure tooltip; verify with tests in `sftp_mutation_test.go`.

## 5. Workspace Chrome, Menu Bar & Anti-Bloat Polish

- [x] 5.1 Add tab-switching shortcuts (`Cmd+1..9`, `Cmd+Shift+[`/`]`) and split `Cmd+W` (close focused pane) vs `Cmd+Shift+W` (close workspace tab) in `workspace.go` and `menu.go`; add menu items for Split, Pane Cycling, Port Forwarding, Remote Files, and Tab Navigation; disable terminal-mutating menu items when a blocking modal is open; remove duplicate About/Check-for-Updates from the macOS Help menu and standardize menu ellipses to `…`; verify with tests in `desktopui_test.go` and `workspace_tabs_test.go`.
- [x] 5.2 Clean up redundant labels and anti-bloat copy across `session_tab.go`, `workspace.go`, `sidebar.go`, `host_modal.go`, `quick_jump_modal.go`, `unlock_view.go`, and `app.go` (drop `#1` on single local tabs, remove repeated host names from status bar, hide inapplicable top-bar buttons when idle, add empty-filter reset button in sidebar, trim repetitive `"加密并保存"` / quick-jump blurb / post-init unlock subtitle, replace internal `"libghostty-vt"` toast text, and set `~/.ssh` default path in `pickCertificateNative`); verify with tests in `redesign_test.go` and `desktopui_test.go`.

## 6. Integration Verification

- [x] 6.1 Run full `go test ./...` and verify all desktop UI, SFTP, and store tests pass cleanly without regressions or race warnings (`go test -race ./internal/desktopui/...`).

## Workflow follow-up

- Review the completed implementation against `AGENTS.md` Anti-Bloat Rules and both delta specs.
- Archive the change with `/openspec-archive-change` once implementation and review are complete.
