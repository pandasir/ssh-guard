# SFTP 文件传输增量规格

## ADDED Requirements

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

## MODIFIED Requirements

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
