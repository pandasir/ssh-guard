# Spec Delta

## MODIFIED Requirements

### Requirement: Modal focus isolation and ordered vault shutdown
The desktop application SHALL prevent the active terminal from stealing keyboard focus whenever any modal dialog, split-pane picker, or interactive prompt is open, SHALL close sibling non-security modals to avoid stacking, SHALL clear pending toasts on lock, and SHALL cancel and await in-flight vault, diagnostic, and proxy operations before zeroizing the master key.

#### Scenario: Terminal yields focus to newly added dialogs
- **WHEN** an active terminal tab is open and the user opens the vault dialog, label manager, OpenSSH import preview, SSH key manager, port-forwarding panel, interactive authentication prompt, quick-jump modal, jump-chain diagnostic modal, or split-pane host picker
- **THEN** the terminal SHALL NOT auto-focus and keyboard input SHALL remain in the active dialog

#### Scenario: Opening a sibling management modal closes previously open non-security modals
- **WHEN** the user opens a management dialog (such as host editor, snippets panel, audit viewer, recordings viewer, or vault dialog) while another non-security modal, find bar, or replay modal is open
- **THEN** the application closes the previously open sibling modal so dialogs do not overlap

#### Scenario: Lock or exit waits for active vault operation before zeroizing KEK
- **WHEN** a vault export, master-password rotation, jump-chain diagnostic, pooled jump connection, ProxyCommand session, or queued toast notification is active and the user locks the vault or exits the application
- **THEN** the application clears pending toasts so session details do not appear over the lock screen, cancels and waits for in-flight operations, drains pooled jump connections, terminates ProxyCommand child processes, and wipes temporary quick-jump credentials before locking and zeroizing the in-memory vault key

### Requirement: Safe credential editing, validation order, and async file-picker guards
The desktop application SHALL validate all form fields and credential inputs before clearing entered secret buffers in both the host editor and vault management dialogs, SHALL clear any previously stored private-key passphrase when replacing an inline private key with an unencrypted key, and SHALL discard asynchronous private-key picker results if the modal closed, switched hosts, or the vault locked.

#### Scenario: Non-secret validation error preserves pasted secrets
- **WHEN** the user enters a password, private key, passphrase, or master password in the host editor or vault dialog and submission fails local validation or credential parsing
- **THEN** the dialog SHALL display the validation error without wiping the entered secret inputs until submission succeeds or the dialog closes

#### Scenario: Replacing inline private key with unencrypted key clears stale passphrase
- **WHEN** the user edits an existing inline-private-key host, supplies a new private key, and leaves the passphrase empty
- **THEN** the saved host SHALL clear any previously stored encrypted passphrase

#### Scenario: Stale private-key picker callback is ignored
- **WHEN** the vault locks or the host modal closes or switches target while the OS private-key file picker is open
- **THEN** returning a file from the picker SHALL NOT populate any host form state

### Requirement: Menu-driven terminal clear, font zoom, sidebar toggle, and About dialog
The desktop application SHALL support clearing the active terminal screen and scrollback, adjusting and persisting terminal font size across open and newly created tabs, toggling and persisting host sidebar visibility, exposing workspace navigation actions in the menu bar without duplicating macOS application-menu items in the Help menu, and viewing application metadata in a native About dialog.

#### Scenario: Clearing screen or scrollback acts on the active terminal tab
- **WHEN** an unlocked user invokes "清屏" or "清除回滚历史" from the Terminal menu with an active terminal tab and no blocking modal open
- **THEN** the active terminal clears its screen or scrollback buffer without disconnecting the session or altering other open tabs

#### Scenario: Terminal font size zoom updates open tabs and persists for new tabs
- **WHEN** an unlocked user invokes zoom in, zoom out, or reset font size from the Terminal menu
- **THEN** the application updates the terminal font size within bounded limits (`10pt` to `28pt`, default `14pt`), applies the updated font size immediately to all open terminal tabs, persists the preference locally, and restores it on subsequent launches

#### Scenario: Toggling host sidebar reclaims workspace width and syncs menu checkmark
- **WHEN** an unlocked user toggles "显示主机侧边栏" from the View menu
- **THEN** the left host sidebar hides or reappears immediately so the terminal workspace expands to fill the available width, the menu item's checked state stays synchronized, and the visibility preference persists across restarts

#### Scenario: Opening About dialog displays application metadata without unlocking vault
- **WHEN** the user activates "关于 SSH-Guard" from the application menu (macOS) or Help menu (Windows/Linux) in either locked or unlocked state
- **THEN** a native About dialog opens displaying the application version, active rendering backend, OS/architecture platform, configured data directory path, and update controls without duplicating About or Check-for-Updates items in the macOS Help menu

### Requirement: Find in the active terminal pane
应用 SHALL 在已解锁的终端工作区右上角提供紧凑浮动原生搜索条，范围为活动窗格的当前屏幕及可用回滚历史，支持忽略大小写、区分大小写和正则。搜索 SHALL 使用已有的有界回滚数据，无完整历史副本，并使用紧凑图标/符号控件避免遮挡分屏输入区。

#### Scenario: Search, navigate and return focus
- **WHEN** 用户在 SSH 或本地终端使用 macOS 的 `Cmd+F`、Windows/Linux 的 `Ctrl+F` 或终端菜单打开搜索
- **THEN** 浮动搜索条在右上角打开并将焦点留在输入框（已打开时再次按快捷键重新聚焦）；命中被高亮并显示当前项与总数，支持 `Enter`/`Cmd+G` 下一处与 `Shift+Enter`/`Cmd+Shift+G` 上一处；无结果时禁用上下跳转，正则无效时以危险色提示；`Esc` 清除搜索并在没有阻塞弹窗时归还终端焦点

#### Scenario: Search is cleared when its terminal scope changes
- **WHEN** 用户切换标签或活动窗格、关闭或重连源终端，或保险库锁定
- **THEN** 查询、计数和高亮立即清除，晚到的结果不会恢复旧状态或在其他终端显示

#### Scenario: Full-buffer search meets the latency target
- **WHEN** 在发布验收记录的参考机器上使用固定的 UTF-8 输出夹具，分别搜索满 256 KiB 回滚历史
- **THEN** 三种模式代表性命中和未命中查询的扫描完成时间 p95 各低于 15 ms，且搜索期间无完整历史文本副本

### Requirement: Offline snippet management and insertion
应用 SHALL 提供快捷键和原生入口来管理、检索和应用离线 Snippets，支持标题、标签、命令单行预览及可选主机或分组关联，支持键盘方向键选择与确认，并在执行按钮与填入按钮之间提供清晰的视觉区分。

#### Scenario: Insert or execute a snippet in the selected SSH pane
- **WHEN** 用户在已连接的 SSH 窗格通过面板浏览片段并选择填入或执行
- **THEN** 列表项展示命令预览以防盲执行，填入与执行在视觉上可区分；用户可使用上下方向键与回车快速应用；目标窗格由该会话的命令守卫处理，填入模式等待手动提交，执行模式在守卫许可后提交；取消、切窗格、断连、重连或锁库使尚未提交的操作与确认失效

#### Scenario: Snippet inputs remain isolated
- **WHEN** 用户打开或关闭 Snippets 面板、编辑命令或等待单次确认
- **THEN** 终端对面板及提示让渡焦点，编辑表单显示明确字段标签并支持回车保存及 `Esc` 返回列表；在本地终端或未连接状态时给出明确不可用提示；片段明文和待确认数据在相应流程结束或锁库时清除

## ADDED Requirements

### Requirement: Platform-aware macOS workspace shortcuts and tab navigation
The desktop application SHALL detect macOS regardless of architecture suffix (e.g., `darwin` or `darwin/arm64`) when binding workspace shortcuts and tooltips, and SHALL provide keyboard shortcuts for switching tabs and distinguishing closing the focused pane from closing an entire split workspace tab.

#### Scenario: macOS shortcuts bind to Command on Apple Silicon and Intel
- **WHEN** the application runs on macOS with a platform identifier such as `darwin/arm64`
- **THEN** terminal find (`Cmd+F`), snippets (`Cmd+Shift+P`), horizontal/vertical split (`Cmd+D` / `Cmd+Shift+D`), and pane cycling (`Cmd+Alt+Left/Right`) register with Command modifiers and display macOS symbols in tooltips

#### Scenario: Tab switching and pane-scoped close shortcuts
- **WHEN** multiple terminal tabs or split panes are open and the user invokes tab-switching shortcuts (`Cmd+1..9` or `Cmd+Shift+[`/`]`) or closes with `Cmd+W` vs `Cmd+Shift+W`
- **THEN** tab switching focuses the requested workspace tab, `Cmd+W` closes only the focused pane (closing the tab if it is the last pane), and `Cmd+Shift+W` closes the entire workspace tab

### Requirement: Non-blocking reconnect and session teardown with focus restoration
The desktop application SHALL keep the UI thread responsive when reconnecting or closing a stalled SSH session, and SHALL restore keyboard focus to the terminal pane after reconnecting an SSH tab or restarting a local terminal.

#### Scenario: Closing or reconnecting a hung SSH dial does not freeze the UI
- **WHEN** an SSH connection attempt is stalled in network dialing or SFTP teardown and the user clicks reconnect or closes the tab
- **THEN** the UI updates immediately without synchronously blocking on dial or SFTP cleanup completion, and background cleanup releases the old resources safely

#### Scenario: Terminal regains focus after reconnect or local restart
- **WHEN** the user clicks the top-bar reconnect or restart button on a disconnected tab
- **THEN** keyboard focus returns automatically to that tab's terminal view once active

### Requirement: Destructive action confirmations and operational modal ergonomics
The desktop application SHALL confirm destructive session and rule actions, support safe keyboard submission in authentication and connection dialogs, and provide actionable verification and countdown details in security prompts.

#### Scenario: Destructive rule removal and close-all-sessions require confirmation
- **WHEN** the user clicks remove on a saved port-forwarding rule or invokes "关闭所有会话" while active sessions exist
- **THEN** the application requires explicit confirmation before deleting the rule or terminating all active sessions

#### Scenario: Multi-question interactive authentication submits only on the final field
- **WHEN** a server sends a keyboard-interactive challenge containing multiple questions (such as password and OTP) and the user presses Enter in an earlier input
- **THEN** the dialog does not submit empty values for the remaining questions and submits only on the final input or explicit confirm button

#### Scenario: Command-guard confirmation shows countdown and boxed command preview
- **WHEN** a command triggers a confirmation prompt with an expiration deadline
- **THEN** the modal displays a live remaining-seconds countdown and renders the command inside a bordered monospace preview container

#### Scenario: TOFU and MITM modal supports fingerprint copy, key-type hint, and queue visibility
- **WHEN** a TOFU or MITM host-key verification prompt is displayed
- **THEN** the user can copy the fingerprint in one click, the suggested `ssh-keygen` verification command matches the presented key algorithm, MITM mismatches use danger border/background styling, and any additional queued prompts are indicated by count

### Requirement: Recordings table layout fit, audit inspection, and replay controls
The desktop application SHALL size the recordings table and header controls to fit cleanly inside the recordings modal without clipping, make long audit details inspectable, and allow replaying a finished recording without reopening the modal.

#### Scenario: Recordings table columns and header buttons fit inside modal width
- **WHEN** the user opens the recordings modal
- **THEN** all columns including the rightmost action buttons remain fully visible without horizontal clipping, and header actions are right-aligned cleanly

#### Scenario: Audit viewer supports full-detail inspection and keyboard filtering
- **WHEN** the user filters audit logs using any filter input or hovers a truncated detail cell
- **THEN** pressing Enter in any filter input executes the search, a one-click reset action clears filters, and truncated detail text is readable via tooltip

#### Scenario: Replay modal supports Space toggle and one-click restart
- **WHEN** a recording replay is playing, paused, or finished
- **THEN** pressing Space toggles pause/resume while active, and once playback finishes a restart action lets the user replay from the beginning without closing the modal

### Requirement: Anti-bloat workspace chrome and consistent dialog presentation
The desktop application SHALL avoid repeating host or tab identity across adjacent chrome regions, move secondary technical caveats into progressive-disclosure tooltips, and apply consistent disabled button styling, modal headers, error banners, and byte-size formatting across dialogs.

#### Scenario: Adjacent chrome regions avoid redundant host and tab labels
- **WHEN** a single local terminal tab or SSH session tab is active
- **THEN** the tab strip and status bar do not duplicate the same host name or `#1` suffix across adjacent lines, and session-only toolbar actions remain hidden when no active session exists

#### Scenario: Dialogs present consistent chrome and disabled states
- **WHEN** any management or operational dialog displays disabled buttons, validation errors, or byte counts
- **THEN** disabled buttons render dimmed with default cursor, errors use consistent styled feedback, and byte counts use human-readable units
