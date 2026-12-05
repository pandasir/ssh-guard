# Spec Delta

## MODIFIED Requirements

### Requirement: Offline encrypted vault export
应用 SHALL 允许已解锁用户使用单独输入的备份密码，将主机、分组、标签、连接配置、凭据与引用及主机信任导出为单个带版本且经过完整性认证的加密文件。应用 SHALL 在发布备份前保护临时文件访问权限，并仅在备份写完并通过校验后发布文件。

#### Scenario: Export is portable and private
- **WHEN** 用户确认备份密码与保存路径，且备份成功
- **THEN** 应用生成无需原保险库主密码即可恢复的文件。保险库内容和主机元数据均在密文中，包内无审计历史、录像、外部私钥路径、Agent 内容或一次性认证应答

#### Scenario: Export fails or is cancelled
- **WHEN** 备份在发布前被取消、锁库或写入失败
- **THEN** 应用清理临时文件，保留已有备份目标和本地保险库，并报告失败原因

#### Scenario: Export does not stall concurrent store writes during key derivation and disk I/O
- **WHEN** 用户正在执行离线保险库导出（包含备份密码 KDF 派生与加密写盘），同时后台会话写入审计日志或更新状态
- **THEN** 导出过程不独占主写入连接，并发数据库读写正常完成而不会因导出耗时而超时阻塞

### Requirement: Atomic master password rotation
应用 SHALL 要求已解锁用户重新验证当前主密码并确认新主密码，以新 KEK 重包所有受保护凭据、加密录像、自定义守卫规则和 Snippets 的 DEK。在全部包装和验证元数据成功提交后，应用 SHALL 清零旧 KEK 并锁库。

#### Scenario: Rotation succeeds for all credential types
- **WHEN** 用户确认正确的当前主密码和有效的新主密码
- **THEN** 主机内联密码、私钥、私钥口令和共享密钥库均可用新主密码正常访问，原凭据密文保持原样，旧主密码无法解锁当前保险库。既有离线备份仍用各自的备份密码恢复

#### Scenario: Rotation fails partway or overlaps with lock
- **WHEN** 当前密码校验失败、DEK 包装损坏、写入中断、事务失败，或锁库在轮换提交前取消操作
- **THEN** 应用保持提交前的完整数据版本，原主密码仍可用，清除临时材料并报告结果。并发锁库或退出完成后无明文主密码或 KEK 缓留

#### Scenario: Rotation preserves encrypted recordings and guard rules
- **WHEN** 用户更换主密码且已有加密录像及自定义守卫规则
- **THEN** 同一轮换事务更新它们的密钥包装，录像文件和规则密文原样保留。使用新主密码可回放、导出和读取规则，已有主机白名单及保留策略保持有效

#### Scenario: New protected data cannot commit under a stale vault key
- **WHEN** 保存守卫规则、Snippets 或创建录像的操作与主密码轮换或锁库交错
- **THEN** 操作在轮换前作为受保护记录一并提交，或取消并报告失效。应用不会留下只能用旧主密码读取的新记录

#### Scenario: Read-then-write vault and retention transactions avoid immediate SQLITE_BUSY under WAL concurrency
- **WHEN** 主密码轮换、保险库恢复或录像保留状态更新与其他写事务在 WAL 模式下并发执行
- **THEN** 事务在读取前置条件前即获取写锁并遵守忙等待超时，不因读锁升级写锁而立即失败返回 `SQLITE_BUSY`

#### Scenario: Non-locking vault commits do not block concurrent read-only crypto operations
- **WHEN** 导出备份、审计导出、录像保留清理或普通受保护写入在提交磁盘/数据库落盘期间持有保险库代次校验，同时其他会话执行解锁状态检查或凭据加解密
- **THEN** 并发只读加解密操作不被落盘 I/O 阻塞，同时仍与锁库及主密码轮换严格互斥
