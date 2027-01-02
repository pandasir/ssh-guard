# sftp-drawer-ux Specification

## Purpose

Provide a responsive, native right-side SFTP drawer alongside the SSH terminal with interactive path navigation, virtualized browsing, drag-and-drop single-file uploads, overwrite-only modal confirmation, visual transfer progress, and safe remote folder creation and renaming.

## Requirements

### Requirement: Resizable right-side SFTP drawer layout
When SFTP is open in a connected SSH pane, the application SHALL display that pane's remote file drawer to the right of the terminal workspace with a draggable divider so the SSH workspace retains full vertical height, and SHALL keep SFTP actions hidden in local tabs.

#### Scenario: Open SFTP drawer beside terminal
- **WHEN** the user opens SFTP from a connected SSH workspace
- **THEN** the drawer appears beside the terminal workspace and uses the active pane's connection and directory. Switching panes shows the newly active pane's own drawer state. Dragging the divider adjusts the relative widths of the terminal workspace and the drawer

#### Scenario: Reset drawer width
- **WHEN** the user double-clicks the drawer's split handle
- **THEN** the drawer returns to its default width

#### Scenario: Local tab hides SFTP drawer
- **WHEN** the user switches to a local terminal tab
- **THEN** the SFTP drawer and its toggle are hidden and the local terminal occupies the full workspace width

### Requirement: Interactive path navigation with breadcrumbs and direct input
The SFTP drawer SHALL present the current remote path as clickable breadcrumbs, support switching to an editable path input for direct directory navigation, and provide quick actions for parent directory, initial home directory, and refresh.

#### Scenario: Navigate via breadcrumb segment
- **WHEN** the user clicks an ancestor segment in the path breadcrumbs
- **THEN** the drawer loads and displays that ancestor remote directory

#### Scenario: Navigate via direct path input
- **WHEN** the user switches the path bar into edit mode, enters a remote POSIX path, and submits
- **THEN** the drawer navigates to the requested directory or displays an error while preserving the last valid listing

#### Scenario: Return to initial working directory
- **WHEN** the user activates the home action after navigating into another directory
- **THEN** the drawer loads the session's initial remote working directory

### Requirement: Virtualized file listing with filtering, sorting, and metadata
The SFTP drawer SHALL render all loaded entries (up to the 2,000-entry safety cap) in a continuously scrollable virtualized list without manual page buttons, distinguish entry types with icons, format regular file sizes in human-readable units, and support in-directory filtering, hidden-file toggling, and sorting with directories pinned first.

#### Scenario: Filter and toggle hidden files
- **WHEN** the user enters a search query or toggles the hidden-files switch
- **THEN** the visible list updates immediately in memory without issuing a new SFTP request, and dotfiles are shown only when hidden files are enabled

#### Scenario: Sort entries with directories first
- **WHEN** the user changes the sort criterion (name, size, or modified time) or sort direction
- **THEN** directories remain grouped above non-directory entries and each group is ordered by the active criterion

#### Scenario: Large directory listing without pagination
- **WHEN** a directory contains more than 50 entries
- **THEN** the user can scroll smoothly through all loaded entries without clicking previous/next page buttons, and a truncation notice is shown if the 2,000-entry limit was reached

### Requirement: Direct file and folder row interactions
The SFTP drawer SHALL support selecting rows via pointer or `Up`/`Down` arrow keys, opening directories or eligible small text files via double-click or `Enter`, returning to the parent directory via `Backspace`, revealing quick row actions on hover, and opening a context menu for common file and directory actions.

#### Scenario: Keyboard navigation moves selection and opens entries
- **WHEN** the SFTP file list has focus and the user presses `Down` or `Up` arrow keys and then `Enter`
- **THEN** the selection advances or retreats through visible rows, and pressing `Enter` enters a selected directory or opens an eligible regular text file in the remote editor

#### Scenario: Double-click enters a directory
- **WHEN** the user double-clicks a directory row while the drawer is idle
- **THEN** the drawer navigates into that directory

#### Scenario: Copy full remote path
- **WHEN** the user invokes the copy-path action from a row hover control or context menu
- **THEN** the entry's full remote POSIX path is copied to the system clipboard and a brief confirmation is shown

#### Scenario: Non-transferable entry actions
- **WHEN** a row represents a symbolic link or special file
- **THEN** downloading and editing are unavailable for that row while copying its remote path remains available

### Requirement: Native single-file drag-and-drop upload
The SFTP drawer SHALL accept a single local regular file dropped from the operating system file manager onto the drawer, visually highlighting the target remote directory during drag-over and binding the upload to the displayed connection and directory.

#### Scenario: Drop a single regular file to upload
- **WHEN** the user drags a single local regular file over the connected SFTP drawer and drops it
- **THEN** the drawer shows a drop-zone overlay naming the target directory during drag-over and initiates upload preflight for that file into the displayed directory upon drop

#### Scenario: Drop multiple files or a directory
- **WHEN** the user drops more than one item or drops a directory onto the drawer
- **THEN** the application does not start a transfer and directs the user to the batch upload action

### Requirement: Overwrite-only modal transfer confirmation
The application SHALL start uploading immediately without an extra confirmation prompt when preflight confirms the remote target does not exist, and SHALL require explicit confirmation in a modal dialog whenever an upload or download would replace an existing regular file.

#### Scenario: Upload to non-existent remote destination
- **WHEN** the user selects or drops a local regular file whose remote target path does not exist
- **THEN** the upload starts immediately without showing a confirmation prompt

#### Scenario: Overwrite existing destination
- **WHEN** preflight detects that the selected remote upload target or local download target already exists
- **THEN** the application opens a modal confirmation dialog showing the exact destination and permission/ownership replacement notice, and starts the transfer only if the user confirms

#### Scenario: Cancel overwrite modal
- **WHEN** the user cancels or dismisses the overwrite confirmation modal
- **THEN** no transfer starts and the existing destination remains untouched

### Requirement: Visual transfer progress dock
During an active upload or download, the SFTP drawer SHALL display a dedicated bottom transfer dock showing transfer direction, file name, a visual progress bar, percentage, human-readable transferred and total sizes, and a cancel button.

#### Scenario: Active transfer progress updates
- **WHEN** a file upload or download is in progress
- **THEN** the bottom transfer dock updates the progress bar and human-readable byte counts as data streams and allows cancelling without blocking terminal interaction

### Requirement: Create remote directory
The SFTP drawer SHALL allow the user to create a new subdirectory inside the currently displayed remote directory through a modal prompt, reusing the tab's authenticated SSH connection and single-operation SFTP lifecycle.

#### Scenario: Create valid directory
- **WHEN** the user opens the new-folder dialog, enters a valid single-segment directory name, and confirms
- **THEN** the application creates the remote directory, refreshes the current listing, and displays an error without altering the listing if the server rejects creation

#### Scenario: Reject invalid directory name
- **WHEN** the user submits an empty name, `.`, `..`, or a name containing `/` or control characters
- **THEN** the dialog rejects the input locally without sending an SFTP request

### Requirement: Rename remote entry without silent overwrite
The SFTP drawer SHALL allow the user to rename a remote file or directory in the current directory through a modal prompt using non-overwriting SFTP rename semantics.

#### Scenario: Rename entry to unused name
- **WHEN** the user invokes rename on an entry, enters a valid new single-segment name, and confirms
- **THEN** the application renames the entry within the current directory and refreshes the listing

#### Scenario: Rename target already exists
- **WHEN** the user attempts to rename an entry to a name that already exists in the current directory
- **THEN** the operation fails safely without overwriting the existing target and displays an actionable error

### Requirement: Safe batch-list mutation and clear batch selection presentation
The SFTP drawer SHALL safely remove any queued local source from the batch upload list without panicking during list rendering, SHALL render batch row checkboxes without duplicating the entry filename, and SHALL visually highlight the batch-mode toggle when active.

#### Scenario: Removing a non-last queued upload item succeeds safely
- **WHEN** the batch upload dialog lists two or more local paths and the user clicks remove on a non-last item
- **THEN** the item SHALL be removed cleanly without panicking and the remaining items SHALL render intact

#### Scenario: Batch mode renders single filename and active toggle state
- **WHEN** the user enables batch mode in the SFTP drawer
- **THEN** the header batch button SHALL display an active selected style and each selectable row SHALL display its filename once alongside an accessible checkbox

### Requirement: Batch transfer feedback, review clarity, and chmod ergonomics
The SFTP drawer SHALL scope batch "全选" strictly to currently visible entries, SHALL surface localized semantic status labels and interpolated per-file progress during batch execution, SHALL provide a bulk-overwrite toggle and back-to-selection action in batch review, SHALL emit a toast upon batch completion, and SHALL provide quick octal presets, live `rwx` permission preview, and error clearing on edit in the permissions dialog.

#### Scenario: Batch Select All respects active filter and hidden-files toggle
- **WHEN** the user has filtered the SFTP directory listing or hidden dotfiles and clicks "全选" in batch mode
- **THEN** only entries currently visible in the listing are selected for batch download

#### Scenario: Batch review supports bulk overwrite approval and returning to source selection
- **WHEN** a batch preflight review detects multiple overwrite conflicts or the user wants to adjust selected upload sources
- **THEN** the review dialog provides a "全部允许覆盖" toggle for conflicting items and a "返回修改" action that returns to the upload source list without discarding queued paths

#### Scenario: Completed batch upload notifies user despite directory reload
- **WHEN** a batch upload finishes and triggers a remote directory refresh
- **THEN** the application SHALL emit a toast summarizing succeeded, skipped, and failed items so completion feedback is not lost, and completed results display localized Chinese status labels with semantic colors

#### Scenario: Batch execution shows smooth progress across files
- **WHEN** a batch transfer processes files in flight
- **THEN** the progress bar interpolates in-flight file bytes smoothly across items

#### Scenario: Permissions dialog provides quick presets and keyboard submission
- **WHEN** the user opens the change-permissions dialog on a remote entry and edits the octal input or clicks a preset (`600`, `644`, `755`)
- **THEN** the dialog auto-focuses the octal input, clears stale validation errors on change, displays a live `rwx` permission preview alongside the octal value, supports Enter-to-submit, and uses primary confirmation styling

### Requirement: Native SFTP batch selection and progress
SFTP 抽屉 SHALL 提供添加多个本地文件或目录的批量上传入口、多选远端文件和目录的批量下载入口，以及显示当前项、已处理项数和逐项结果的可取消进度区域。

#### Scenario: Select and start a batch
- **WHEN** 用户选定批次及目标目录并启动
- **THEN** 抽屉显示该批次的主机和目标位置，遇到覆盖时列出确切目标供用户选择。进度显示当前项和已处理项，期间终端保持可用

#### Scenario: A file picker becomes stale
- **WHEN** 用户从文件选择器返回前，连接、抽屉目录或对应保险库状态已失效
- **THEN** 应用放弃该批次，不将旧选择用于新标签或目录

#### Scenario: A batch ends with mixed outcomes
- **WHEN** 批次完成或终止
- **THEN** 抽屉展示逐项结果和失败原因，对未知结果给出原目标路径供核对

### Requirement: Visible controls for remote deletion and permission editing
SFTP 抽屉 SHALL 为普通文件提供删除入口，为普通文件和目录提供权限编辑入口。删除确认 SHALL 显示主机和完整路径，权限确认 SHALL 显示原模式和新模式。

#### Scenario: Rows expose only applicable mutations
- **WHEN** 当前目录同时包含普通文件、目录、符号链接和其他条目
- **THEN** 普通文件提供删除和权限修改，目录提供权限修改。符号链接和其他特殊类型保留复制路径入口且无上述修改入口

### Requirement: Native remote text editor
SFTP 抽屉 SHALL 提供绑定原主机、窗格、会话和完整远端路径的原生小文件编辑器，展示未保存修改状态、人类可读的字节占用与 `Cmd+S`/`Ctrl+S` 保存快捷键，在用户显式关闭未保存内容时提供放弃确认，并在远端变更冲突时提供「重新加载」入口；锁库、断连或切换窗格仍立即清除明文缓冲。

#### Scenario: Open and save a small remote file
- **WHEN** 用户从活动 SSH 窗格双击或回车打开符合限制的普通文本文件，并通过按钮或 `Cmd+S`/`Ctrl+S` 确认保存
- **THEN** 编辑器显示绑定的目标、人类可读字节计数与保存结果，保存沿用远端原子替换及审计规则。专用下载入口继续可用

#### Scenario: Explicit close with unsaved edits prompts before discarding
- **WHEN** 用户修改了远端文件内容后点击关闭或按 `Esc`
- **THEN** 编辑器展示未保存状态提示并要求确认放弃修改，未确认前保留编辑内容；锁库、断连或切换活动窗格时仍立即关闭并清除明文缓冲

#### Scenario: Remote conflict offers inline reload
- **WHEN** 保存前检测到远端文件已变化导致保存被拒绝
- **THEN** 编辑器提供「重新加载」操作，允许用户直接重新读取最新远端内容而无需关闭重开

#### Scenario: Ineligible files retain their download workflow
- **WHEN** 双击的普通文件超过 1 MiB 或检测为不支持的文本格式
- **THEN** 抽屉解释编辑限制并提供下载入口。识别为符号链接或特殊文件时，维持已有的安全限制

#### Scenario: The editor remains bound to its original connection
- **WHEN** 用户取消或关闭编辑器、切换活动窗格、断开或重连原会话，或锁库
- **THEN** 编辑器结束并清除明文缓冲，不会将数据提交到其他窗格或新连接。未完成操作按现有取消规则报告

### Requirement: Toggleable follow-terminal-directory mode
SFTP 抽屉 SHALL 在路径栏内以紧凑图标开关提供按窗格控制的 OSC 7 目录跟随（配 Hover Tooltip），默认关闭且不占用独立整行高度。跟随只作用于已打开的活动 SSH 窗格抽屉。

#### Scenario: Follow a directory from the active pane
- **WHEN** 用户通过路径栏开关开启跟随，活动窗格在抽屉可导航时报告有效目录
- **THEN** 抽屉通过原连接列出该目录，显示实际路径，不改变其他窗格的目录或自动打开抽屉

#### Scenario: Manual navigation and in-flight actions take precedence
- **WHEN** 用户关闭跟随、切换窗格、进行手动导航或正在编辑、确认或传输
- **THEN** 抽屉忽略或延后旧提示，不打断手头操作，也不把已选目标换成提示目录。无法列出的路径保留当前目录，并给出非阻塞反馈

### Requirement: SFTP initial load error recovery and uncluttered drawer chrome
The SFTP drawer SHALL distinguish a failed initial directory load from an in-progress load by displaying an error empty state with an inline retry action, and SHALL keep drawer headers, footers, and transfer docks free of redundant host titles or static instructional taglines.

#### Scenario: Failed initial directory load shows retryable error state
- **WHEN** opening the SFTP drawer fails to list the initial remote directory before any valid path is loaded
- **THEN** the drawer body displays an error empty state with a "重试" button instead of remaining stuck on "正在加载远程目录…"

#### Scenario: Drawer chrome omits redundant host title and static taglines
- **WHEN** the SFTP drawer is open or actively transferring a file
- **THEN** the drawer header does not repeat the active host name already displayed in the tab strip, the footer omits static drag-hint copy, and the transfer dock omits static security-tagline copy

### Requirement: Navigate SFTP drawer from clicked terminal file paths
When the user `Cmd+Click`s (macOS) or `Ctrl+Click`s (Windows/Linux) a remote file path printed in a connected SSH terminal pane (excluding `pty_jump` sessions where SFTP is unavailable), the application SHALL open that pane's SFTP drawer if closed and navigate to the target directory (or the parent directory when the clicked path refers to a file), reusing the pane's authenticated SSH connection and path safety rules.

#### Scenario: Clicking an absolute remote path opens and navigates the pane SFTP drawer
- **WHEN** the user `Cmd/Ctrl+Click`s a valid absolute path such as `/var/log/nginx/error.log:42` in a connected SSH pane
- **THEN** the application strips any `:line:col` suffix, opens the pane's SFTP drawer if not already open, navigates to the target directory (or parent directory when the target is a regular file), and leaves other panes' SFTP drawers unchanged

#### Scenario: Clicking a path in an ineligible session fails safely
- **WHEN** the user `Cmd/Ctrl+Click`s a file path in a disconnected SSH pane, a `pty_jump` pane, or a local terminal tab, or the remote path cannot be listed
- **THEN** the application does not disrupt the active terminal or alter other panes' SFTP state, and surfaces non-blocking feedback when a connected SFTP lookup fails

### Requirement: 按选区分析远程配置
原生 SFTP 文本编辑器 SHALL 允许用户选取已打开文件中的文本，按原连接的 AI 策略请求解释、检查或修订建议。发送范围 SHALL 限于用户输入的任务和明确选定的脱敏文本。

#### Scenario: 检查指定配置行
- **WHEN** 用户在已打开的配置文件中选中一段文本并请求检查，核对预览后发送
- **THEN** 只发送选区与任务，排除未选行、文件路径和其他文件。分析结果可在编辑器内审阅，原本地缓冲和远端文件均无改动

#### Scenario: 缺少选区或内容超限
- **WHEN** 选区为空、文件仅在只读预览中、正文超出模型请求预算或策略禁止发送
- **THEN** 操作不可用或提示调整范围，禁止自动改用整份文件、替用户读取其他路径或放宽策略

### Requirement: 在原编辑器逐块审阅 AI 建议
编辑器 SHALL 对完整且有效的修订候选显示逐块差异，允许用户分别选取、拒绝，再一次性应用已接受的块到原始本地编辑缓冲。只有显式保存才可写入原远端目标。

#### Scenario: 仅采纳两处修改中的一处
- **WHEN** 用户审阅两处配置变更并仅采纳其中一处
- **THEN** 已选修改进入本地未保存缓冲，可撤销，保留其余内容及用户既有编辑。显式保存沿用文件版本检查、受限暂存、原子替换和上传审计，遇到远端冲突提供重新加载

#### Scenario: 候选无效或来源失效
- **WHEN** 候选越出选区、涉及脱敏占位符、包含无效文本或会使文件超过 1 MiB，或原文件、编辑版本、窗格、会话及策略任一失效
- **THEN** 拒绝本次应用，避免部分修改与远端写入。取消、关闭编辑器、切换窗格、断线或锁库时清除相关 AI 缓冲并丢弃迟到结果
