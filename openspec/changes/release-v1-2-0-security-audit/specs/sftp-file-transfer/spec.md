# SFTP 文件操作审计增量规格

## ADDED Requirements

### Requirement: SFTP single and batch operation auditing
应用 SHALL 审计已受理的单项上传、下载、删除、改权、重命名和远端建目录，并逐项审计已启动批次中的所有已计划条目。每条记录 SHALL 关联主机、会话、操作、时间、远端路径、结果、适用的实际传输字节数，以及批次和条目标识。

#### Scenario: Single operations produce one outcome each
- **WHEN** 用户启动单项 `SFTP_UPLOAD`、`SFTP_DOWNLOAD`、`SFTP_DELETE`、`SFTP_CHMOD`、`SFTP_RENAME` 或 `SFTP_MKDIR` 操作
- **THEN** 审计为该次操作保留一条记录。重命名同时保留原路径和目标路径，改权记录请求模式，传输记录已复制的字节数，结果反映操作是否成功发布或应用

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
