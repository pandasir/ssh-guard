# sftp-drawer-ux Specification

## Purpose

Provide a responsive, native right-side SFTP drawer alongside the SSH terminal with interactive path navigation, virtualized browsing, drag-and-drop single-file uploads, overwrite-only modal confirmation, visual transfer progress, and safe remote folder creation and renaming.

## Requirements

### Requirement: Resizable right-side SFTP drawer layout
When SFTP is open in a connected SSH tab, the application SHALL display the remote file drawer to the right of the terminal pane with a draggable divider so the terminal retains full vertical height, and SHALL keep SFTP actions hidden in local tabs.

#### Scenario: Open SFTP drawer beside terminal
- **WHEN** the user toggles remote files in a connected SSH tab
- **THEN** the workspace splits horizontally with the terminal on the left and the SFTP drawer on the right, and dragging the divider adjusts their relative widths

#### Scenario: Reset drawer width
- **WHEN** the user double-clicks the split divider between the terminal and the SFTP drawer
- **THEN** the drawer returns to its default width

#### Scenario: Local tab hides SFTP drawer
- **WHEN** the user switches to a local shell tab
- **THEN** the SFTP drawer and remote file toolbar actions are not displayed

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
The SFTP drawer SHALL support selecting rows, opening directories via double-click, revealing quick row actions on hover, and opening a context menu for common file and directory actions.

#### Scenario: Double-click enters a directory
- **WHEN** the user double-clicks a directory row while the drawer is idle
- **THEN** the drawer navigates into that directory

#### Scenario: Copy full remote path
- **WHEN** the user invokes the copy-path action from a row hover control or context menu
- **THEN** the entry's full remote POSIX path is copied to the system clipboard and a brief confirmation is shown

#### Scenario: Non-transferable entry actions
- **WHEN** a row represents a symbolic link or special file
- **THEN** download is unavailable for that row while copying its remote path remains available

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
The SFTP drawer SHALL surface a toast notification upon batch transfer completion, SHALL show a visual progress bar during batch execution and a dismissible result summary, SHALL present a clear item summary in zero-conflict batch reviews with a right-aligned dialog footer, and SHALL provide quick octal presets and a primary confirm action in the permissions dialog.

#### Scenario: Completed batch upload notifies user despite directory reload
- **WHEN** a batch upload finishes and triggers a remote directory refresh
- **THEN** the application SHALL emit a toast summarizing succeeded, skipped, and failed items so completion feedback is not lost

#### Scenario: Permissions dialog provides quick presets and keyboard submission
- **WHEN** the user opens the change-permissions dialog on a remote entry
- **THEN** the octal input SHALL auto-focus, support Enter-to-submit, offer common presets (`600`, `644`, `755`), and use primary confirmation styling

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
