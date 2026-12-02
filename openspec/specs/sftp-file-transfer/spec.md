# sftp-file-transfer Specification

## Purpose

Enable local-first browsing and safe single-file transfer over an existing authenticated SSH session in the native desktop workspace.

## Requirements

### Requirement: SFTP is scoped to an authenticated SSH tab
The application SHALL provide SFTP only within a connected SSH pane using that pane's authenticated connection, without opening a separate network listener or requesting stored credentials again.

#### Scenario: Open remote files on a connected host
- **WHEN** the unlocked user opens remote files in a connected SSH pane
- **THEN** the application opens an SFTP channel on that connection and displays the server's initial working directory

#### Scenario: SFTP is unavailable without a live SSH connection
- **WHEN** the active terminal is local or its SSH pane is disconnected or connecting, or the vault is locked
- **THEN** the remote files action is unavailable and no SFTP connection is initiated

#### Scenario: Server lacks SFTP support
- **WHEN** the server rejects the SFTP subsystem
- **THEN** the application displays an actionable error and the SSH terminal remains usable

### Requirement: Navigate remote directories
The application SHALL display the current remote path and directory entries and allow the user to enter directories, navigate to the parent, and refresh the listing without blocking the terminal.

#### Scenario: Listing and navigation
- **WHEN** the user opens a directory or navigates to its parent
- **THEN** the application displays its path and entries with names, types, sizes for files, and modification times when available. It clearly marks the listing if it reaches the 2,000-entry safety limit

#### Scenario: Listing fails
- **WHEN** the server rejects a directory listing or the connection fails
- **THEN** the application displays the error and does not present the failed directory as a successfully loaded listing

#### Scenario: Symbolic links and special files
- **WHEN** a listing contains symbolic links or special files
- **THEN** the application identifies them without following them automatically and rejects them as transfer sources or overwrite targets when observed during validation

### Requirement: Upload and download regular files
The application SHALL support uploading a selected local regular file to the displayed remote directory and downloading a selected remote regular file to a user-selected local path using native file selection. Directory trees SHALL use the batch transfer flow.

#### Scenario: Successful upload
- **WHEN** the user selects a local regular file and confirms upload to the current remote directory
- **THEN** the application transfers its contents, reports success, and refreshes the directory listing

#### Scenario: Successful download
- **WHEN** the user selects a remote regular file and chooses a local destination
- **THEN** the application transfers its contents and reports success at the chosen path

#### Scenario: Unsupported source type
- **WHEN** the user selects a directory in the single-file flow or selects a symbolic link or other unsupported file type for transfer
- **THEN** the application directs directory transfers to the batch flow, rejects any unsupported type observed in preflight, and checks the opened source handle is a regular file before copying. The UI documents that SFTP v3 cannot guarantee that remote paths stay unchanged between requests

### Requirement: Bind transfers to the selected connection and paths
The application SHALL bind each transfer to the SSH connection and original directory or file selected before opening a local picker. It SHALL display the destination when confirming an overwrite.

#### Scenario: Session or directory changes while a picker is open
- **WHEN** the user returns from a native picker after switching tabs, changing directories, or reconnecting
- **THEN** the operation uses the original live connection and paths or is rejected if that connection or selection is stale. It never targets the newly active tab or directory

### Requirement: Protect existing destinations and partial transfers
The application SHALL require explicit confirmation before replacing an existing regular file and SHALL avoid exposing an incomplete transfer as the destination file.

#### Scenario: Existing destination
- **WHEN** the selected destination already exists as a regular file
- **THEN** the application asks for confirmation and leaves it unchanged if the user declines

#### Scenario: New destination appears during transfer
- **WHEN** a destination that was absent at confirmation is created before publication
- **THEN** the application does not overwrite it and reports a conflict

#### Scenario: Confirmed replacement
- **WHEN** the user confirms replacement of an existing destination
- **THEN** before confirmation, the application identifies the exact destination and explains that the path may change and the replacement uses the staged file’s permissions and ownership. It publishes only after the complete transfer succeeds

#### Scenario: Transfer fails or is cancelled
- **WHEN** a transfer fails or is cancelled before publication
- **THEN** any pre-existing destination remains unchanged and the application attempts to remove its temporary partial file, reporting the path if cleanup fails

#### Scenario: Result of remote publication is unknown
- **WHEN** the client submits the final remote publish operation but loses the reply or the connection, or receives no reply within 15 seconds
- **THEN** it reports that the result is unknown, identifies the destination, and instructs the user to reconnect and verify. It does not retry publication automatically

#### Scenario: Safe replacement is unavailable
- **WHEN** the server or local filesystem cannot provide the guarantees needed to publish safely
- **THEN** the transfer fails visibly without destructive in-place overwrite. Known missing capabilities are reported before staging or sending file contents

### Requirement: Restrict staging file access
The application SHALL exclusively create staging files with access restricted to the transferring user from creation. If the destination cannot meet that requirement, the application SHALL fail before copying contents.

#### Scenario: Destination file is staged privately
- **WHEN** a transfer creates a staging file
- **THEN** it requests owner-only access from creation and verifies the applicable permissions before copying bytes. The published file inherits the staging file's permissions, ownership and ACL, which can differ from those of a replaced file

### Requirement: Transfer progress and cancellation
The application SHALL display transfer direction, file name, byte progress and final status, and allow the user to cancel an active transfer without blocking terminal interaction.

#### Scenario: User cancels a transfer
- **WHEN** the user cancels an in-progress upload or download
- **THEN** before submission of the final publish operation, the client stops starting new I/O and attempts bounded cleanup. After submission, the result reflects the acknowledgement or unknown outcome. If a server is unresponsive, the UI reports after at most two seconds that cancellation could not be confirmed, with the temporary path when known

### Requirement: SFTP lifecycle and privacy
The application SHALL close the SFTP channel and cancel its operations when its SSH tab disconnects or closes, the host is deleted, the vault locks, or the application exits; SFTP payloads SHALL NOT be included in terminal recordings.

#### Scenario: Vault locks during transfer
- **WHEN** the vault locks while a transfer is active
- **THEN** the application invalidates all transfers immediately, allows at most two seconds total for remote cleanup across tabs, and closes the transports to interrupt pending I/O before completing lock

#### Scenario: Disconnect and reconnect
- **WHEN** the SSH connection ends during browsing or transfer and the user reconnects
- **THEN** the old operations terminate and any new SFTP access uses a newly opened channel rather than resuming the prior transfer

#### Scenario: SFTP content is not recorded
- **WHEN** files are browsed, uploaded, or downloaded alongside a recorded SSH session
- **THEN** the file payloads are not written to the session's `.cast` recording

### Requirement: Consistent descendant blocking on duplicate-target directory collisions
When planning a batch upload or download encounters a directory whose target path collides with an earlier item in the same batch, the planner SHALL mark that directory failed and SHALL mark all of its descendant items blocked so preview results match execution behavior.

#### Scenario: Case-colliding or same-basename directories block descendants during planning
- **WHEN** a batch plan includes two directories resolving to the same target path (such as case-colliding remote directories on macOS/Windows or two local directories with the same basename)
- **THEN** the second directory SHALL be marked with a duplicate-target issue and all of its children SHALL be marked blocked rather than presented as valid transfers or overwrite conflicts

### Requirement: Confirmed remote file deletion
应用 SHALL 允许用户在已连接的 SSH 标签中，经展示原主机和完整路径的二次确认后，删除当前目录中的单个远端普通文件。应用 SHALL 验证目标路径和类型，拒绝已观察到的符号链接、目录、特殊文件或失效选择。

#### Scenario: Deletion is confirmed or declined
- **WHEN** 用户请求删除远端普通文件
- **THEN** 只有确认后才发送删除请求，成功后刷新原目录。取消确认时不发出删除请求

#### Scenario: A remote mutation loses its acknowledgement
- **WHEN** 删除或权限修改请求已发送，但连接中断或未在有界等待内收到服务端确认
- **THEN** 应用标记结果未知并显示原路径，提示重新连接后核对，不自动重试

### Requirement: Octal remote file and directory permissions
应用 SHALL 允许用户查看并在确认后更新远端普通文件或目录的标准读、写、执行权限。接受三位八进制或带一个前导零的四位表示，并显示当前模式与提交模式。

#### Scenario: User changes a supported mode
- **WHEN** 用户对同一个已验证条目确认输入 `640`、`0640` 或其他有效权限
- **THEN** 应用只提交该条目的权限变化，不递归，不新增特殊权限位。若目标已有特殊权限位，确认页明确显示本次会清除它们。成功后刷新权限

#### Scenario: Mode or target is invalid
- **WHEN** 权限含非八进制字符或试图设置特殊位，或者目标已失效或被发现为符号链接或特殊文件
- **THEN** 应用不提交修改，保留用户可见的校验错误

### Requirement: Bounded recursive batch transfer
应用 SHALL 支持在同一已认证会话内向所选远端目录上传多项本地文件和目录，以及将选定的多个远程文件和目录下载到同一指定本地目录。遍历 SHALL 有界并保留安全的相对目录结构。每个文件 SHALL 沿用现有的私有暂存、覆盖确认和原子发布保障。

#### Scenario: A batch includes nested and empty directories
- **WHEN** 用户确认包含普通文件、嵌套目录及空目录的上传或下载
- **THEN** 应用在选定根下重建目录层级，逐文件发布并报告逐项结果，终端仍可交互

#### Scenario: A path is unsafe or enumeration is incomplete
- **WHEN** 批次遇到超限、无法完整列出目录、观察到链接或特殊文件、重叠选择、越界路径或不兼容的本地文件名
- **THEN** 应用拒绝相关项并给出原因。目标路径不得越出选定目录，达到枚举限制时不得把未完整枚举的目录报告为成功

#### Scenario: Conflicts or partial success occur
- **WHEN** 批量预检遇到既有目标，或传输中出现取消、失败或断线
- **THEN** 只覆盖明确确认的普通文件，保持未授权目标原状。已成功发布的文件和已创建的目录按原状保留，应用报告成功、跳过、失败、取消及结果未知的条目，不自动重试结果未知的发布

### Requirement: SFTP single and batch operation auditing
应用 SHALL 审计已受理的单项上传（含编辑保存）、下载、删除、改权、重命名和远端建目录，并逐项审计已启动批次中的所有已计划条目。每条记录 SHALL 关联主机、会话、操作、时间、远端路径、结果、适用的实际传输字节数，以及批次和条目标识。

#### Scenario: Single operations produce one outcome each
- **WHEN** 用户启动编辑保存或单项 `SFTP_UPLOAD`、`SFTP_DOWNLOAD`、`SFTP_DELETE`、`SFTP_CHMOD`、`SFTP_RENAME` 或 `SFTP_MKDIR` 操作
- **THEN** 审计为该次操作保留一条记录。重命名同时保留原路径和目标路径，改权记录请求模式，传输记录已复制的字节数，编辑保存归入 `SFTP_UPLOAD`，结果反映操作是否成功发布或应用

#### Scenario: Batch history includes skipped and cancelled items without duplicates
- **WHEN** 批量上传或下载包含成功、冲突跳过、前置目录失败、取消或结果未知的条目
- **THEN** 每个条目只产生一条关联到原批次的记录，结果与批次反馈一致。批量创建远端目录记为 `SFTP_MKDIR`，下载侧目录项归到 `SFTP_DOWNLOAD`

#### Scenario: Transport failure retains an unknown result when necessary
- **WHEN** 传输发布或远端变更请求发出后连接丢失，应用无法确认远端是否执行
- **THEN** 审计记录结果未知并保留原远端目标供核对。对于远端变更已确认但暂存清理失败的操作，记录实际变更结果及可区分的清理失败状态

#### Scenario: Audit failure is visible and never reports an unverified outcome
- **WHEN** 审计意图无法持久化，或操作中断后无法持久化、确认最终结果
- **THEN** 应用对前者提示错误并阻止对应副作用，对后者保留可查的待确认记录并提示错误。应用再次打开数据目录且可判定原操作已结束时，将遗留未决条目显示为结果未知

#### Scenario: Audit metadata is limited to operation context
- **WHEN** SFTP 操作涉及本地路径、网络错误、文件内容或认证配置
- **THEN** 新审计数据只记录结构化操作元数据及可公开的结果原因，不保存本地路径、传输内容、凭据或原始错误文本

### Requirement: Bounded and private remote text editing
应用 SHALL 通过原认证 SFTP 会话读写不超过 1 MiB 的 UTF-8 普通文本文件，限制实际读取及保存字节数，并将本地编辑内容保留在应用内存中。

#### Scenario: Reject unsupported or oversized contents
- **WHEN** 读取或保存超过 1 MiB，文件在读取中超限，原路径已不再是可编辑的普通文件，或内容无法安全视为 UTF-8 文本
- **THEN** 应用中止编辑或拒绝保存，保留原目标，并提供适用的下载或重新读取入口

#### Scenario: Confirmed edit uses private atomic replacement
- **WHEN** 用户确认保存，目标仍匹配打开时的文件，且服务器支持 `posix-rename@openssh.com` v1
- **THEN** 应用使用同目录受限权限（`0600`）的暂存文件，写完后原子替换原目标，并走上传审计。文件正文不会写入本地暂存文件、命令审计或终端录像

#### Scenario: Changed or unsupported targets are protected
- **WHEN** 保存前发现目标变化、删除、换为链接或特殊文件，或服务器无法提供私有暂存及原子替换
- **THEN** 应用中止并提示刷新或重新打开，尽可能清理已创建的远端暂存文件，不降级为直接覆盖

#### Scenario: Cancellation and uncertain atomic publication are visible
- **WHEN** 保存取消、连接失效或远端替换请求发出后回执丢失
- **THEN** 应用按实际阶段报告取消、失败或结果未知，提供原目标供核对，避免向重连会话自动重试。编辑器关闭时清除可控明文缓冲
