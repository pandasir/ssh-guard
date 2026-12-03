# Spec Delta

## MODIFIED Requirements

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

## ADDED Requirements

### Requirement: SFTP initial load error recovery and uncluttered drawer chrome
The SFTP drawer SHALL distinguish a failed initial directory load from an in-progress load by displaying an error empty state with an inline retry action, and SHALL keep drawer headers, footers, and transfer docks free of redundant host titles or static instructional taglines.

#### Scenario: Failed initial directory load shows retryable error state
- **WHEN** opening the SFTP drawer fails to list the initial remote directory before any valid path is loaded
- **THEN** the drawer body displays an error empty state with a "重试" button instead of remaining stuck on "正在加载远程目录…"

#### Scenario: Drawer chrome omits redundant host title and static taglines
- **WHEN** the SFTP drawer is open or actively transferring a file
- **THEN** the drawer header does not repeat the active host name already displayed in the tab strip, the footer omits static drag-hint copy, and the transfer dock omits static security-tagline copy
