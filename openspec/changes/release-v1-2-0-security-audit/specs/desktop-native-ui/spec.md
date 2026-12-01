# 原生桌面增量规格

## MODIFIED Requirements

### Requirement: Native audit log viewer, recording browser, data directory reveal, and streaming replay
The desktop application SHALL provide native tabular views for audit logs and session recordings, a button to reveal the local data directory in the OS file manager, and a native read-only streaming player for encrypted recordings and legacy `.cast` files. Playback SHALL be available only while the vault is unlocked.

#### Scenario: Viewing audit logs and recordings renders native virtualized tables
- **WHEN** the user opens the audit logs or recordings view
- **THEN** the desktop app queries the local SQLite store and renders severity-coded audit logs (newest first) or recorded sessions with size and timestamp in native tables

#### Scenario: Native streaming playback honors recording dimensions, pause, and speed controls
- **WHEN** the unlocked user starts playback of an encrypted recording or a legacy `.cast` session
- **THEN** the desktop app opens a read-only non-blinking native terminal sized to the asciinema header's `width` and `height`, streams output events incrementally according to elapsed timestamps with throttled progress-label updates, and supports pause/resume, playback speed selection (`1x`, `2x`, `4x`), progress display, and clean resource disposal with OS memory reclamation on close

#### Scenario: Opening data directory launches native OS file manager
- **WHEN** the user clicks the data directory action in the sidebar
- **THEN** the desktop app ensures the configured data directory exists and reveals it in macOS Finder, Windows Explorer, or the Linux desktop file manager

#### Scenario: Lock or shutdown stops replay and rejects stale results
- **WHEN** the vault locks or the app shuts down while a replay is active or paused
- **THEN** the application cancels the replay, releases terminal and recording resources before vault teardown, and ignores late playback updates

## ADDED Requirements

### Requirement: Recording retention and explicit plaintext export
应用 SHALL 允许已解锁用户按保留天数、总容量或两者配置本地录像保留策略。应用 SHALL 通过标明明文风险和目标路径的二次确认导出标准 `.cast`，并在完整校验后发布私有文件。

#### Scenario: Local retention deletes the oldest eligible recordings
- **WHEN** 用户启用保留策略且已完成的受管录像超过所设期限或容量
- **THEN** 应用先清理逾期录像，再按结束时间从旧到新清理至容量目标，涵盖受管的旧明文录像。录制中、回放中和导出中的文件暂缓清理，删除失败会显示可重试状态

#### Scenario: Upgraded installations retain existing recordings by default
- **WHEN** 用户升级已有录像的 v1.1.0 数据目录且尚未启用保留策略
- **THEN** 应用列出已有录像供回放，保留所有历史文件

#### Scenario: Plaintext export requires a fresh confirmation
- **WHEN** 用户选择已完成录像、保存路径并确认明文风险及任何覆盖操作
- **THEN** 应用以流式方式生成可供 asciinema 播放的文件，在类 Unix 上以 `0600` 创建暂存文件，在 Windows 上使用等效私有 ACL，并在验证完成后原子发布。取消、锁库、损坏或写入失败会清理本次暂存并保留原目标

### Requirement: Private audit search and redacted export
应用 SHALL 在已解锁的原生审计视图支持按主机、事件、时间与关键词组合筛选，通过分页查看完整匹配历史，并按同一筛选条件流式导出 CSV 或 NDJSON。

#### Scenario: Export covers matching history and omits sensitive fields
- **WHEN** 用户导出包含新旧记录的筛选结果
- **THEN** 导出涵盖所有匹配页，使用显式字段白名单。SFTP 结构化结果可含主机、事件、远端路径、字节数、时间和结果。凭据、任意旧日志详情及本地文件路径不会导出，CSV 中可能被表格软件执行的字段按文字输出

#### Scenario: Failed or invalidated export cleans up its temporary file
- **WHEN** 导出被取消、锁库、退出或写入失败
- **THEN** 应用结束未完成操作，移除其私有暂存文件并保留原目标。Unix 上导出文件权限为 `0600`，Windows 使用等效私有 ACL

### Requirement: Native command guard policy and per-tab confirmation
应用 SHALL 提供内置动作配置、自定义正则规则新增编辑删除、按主机白名单配置及原生单次确认。保存时 SHALL 校验正则及大小限制，并为当前标签的待确认命令让渡终端焦点。

#### Scenario: Guard configuration is validated and takes effect on reconnect
- **WHEN** 用户保存规则或主机白名单
- **THEN** 应用拒绝无效或超限规则并保留原配置，成功保存的策略用于该主机下次连接。现有连接继续使用建立时的策略

#### Scenario: Pending confirmation belongs to the originating tab
- **WHEN** 命令触发确认，用户查看提示或切换标签
- **THEN** 提示在原标签以不可执行的文本展示解析后的完整命令和命中规则。其他标签可继续交互，切回后仅可操作仍有效的请求，取消或超时在原标签合适时归还焦点

### Requirement: Native SSH certificate and hardware signing feedback
应用 SHALL 在共享密钥界面提供 OpenSSH 用户证书导入、查看和移除，并在密钥及连接界面显示证书有效期和到期状态。应用 SHALL 在触发硬件签名的连接标签里显示可取消的等待状态。

#### Scenario: Certificate editing preserves key pairing
- **WHEN** 用户为共享密钥导入证书或替换有证书附带的私钥
- **THEN** 应用检查证书与目标私钥的配对，拒绝不匹配的组合。连接前给出已过期或尚未生效的明确提示，有限有效期显示到期时间和剩余时长

#### Scenario: Hardware signing progress is scoped to its attempt
- **WHEN** OpenSSH Agent 开始请求硬件签名
- **THEN** 原标签状态栏提示用户按密钥要求触碰或操作硬件并允许取消。成功、拒绝和取消均结束等待，旧尝试的回调无法覆盖其他标签或新尝试的状态
