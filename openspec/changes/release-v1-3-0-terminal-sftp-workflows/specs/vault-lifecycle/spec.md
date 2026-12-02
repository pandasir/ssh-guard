# 保险库生命周期增量规格

## ADDED Requirements

### Requirement: Encrypted snippet storage and portable backup
应用 SHALL 在离线保险库中用独立的信封密文保存 Snippets 命令，且只对已解锁的保险库执行受保护的读写。含片段的版本化加密备份 SHALL 保留命令、标题、标签及主机和分组关联。

#### Scenario: Upgrade and restore preserve existing configurations
- **WHEN** 用户升级 v1.2.0 数据库，或将早期受支持备份恢复至未初始化保险库
- **THEN** 原配置及凭据仍可用，片段列表初始为空，用户可创建新片段

#### Scenario: Backup and restore preserve snippets
- **WHEN** 用户导出含片段的保险库，并以独立备份密码恢复到未初始化的 v1.3.0 或更新版本
- **THEN** 恢复原有片段、作用域引用及可用命令，新主密码可以解密命令。篡改、截断、版本或引用不合法时，整次恢复不留下部分数据

#### Scenario: Rotate snippet DEKs atomically
- **WHEN** 保险库含片段，用户完成主密码轮换
- **THEN** 同一事务重包片段 DEK，片段命令密文保持原样，新主密码可读取全部片段。失败或取消使片段及其他受保护记录一并保持提交前状态

### Requirement: Device-bound and expiring quick unlock
保险库 SHALL 以 Argon2id 验证的主密码作为信任根。快捷解锁材料 SHALL 由设备及系统用户绑定的原生生物识别保护，仅在用户重新验证主密码并通过系统验证后签发。便携备份 SHALL 排除快捷解锁材料。

#### Scenario: Successful biometric verification opens the matching vault
- **WHEN** 用户通过适用的本机 Touch ID 或 Windows Hello，且凭证属于当前保险库、系统用户与主密码代次
- **THEN** 应用可解包加密态 KEK 并解锁当前保险库。磁盘始终没有明文主密码、KEK 或解包密钥

#### Scenario: Expiry requires fresh master-password verification
- **WHEN** 距最近一次主密码验证已满 8 小时、可信有效期不可判定、系统验证失败或用户取消
- **THEN** 当前尝试回退主密码，快捷解锁不能续期或延长该 8 小时上限

#### Scenario: Revocation is effective before another unlock
- **WHEN** 用户关闭快捷解锁、提交主密码轮换、恢复保险库或系统生物识别材料失效
- **THEN** 旧凭证立即无法解锁，迟到的系统结果无效。清理受保护材料失败时也保持逻辑失效，再次启用须验证当前主密码和系统生物识别

## MODIFIED Requirements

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
