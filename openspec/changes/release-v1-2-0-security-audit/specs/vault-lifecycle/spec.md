# 保险库生命周期增量规格

## MODIFIED Requirements

### Requirement: Atomic master password rotation
应用 SHALL 要求已解锁用户重新验证当前主密码并确认新主密码，以新 KEK 重包所有受保护凭据、加密录像和自定义守卫规则的 DEK。在全部包装和验证元数据成功提交后，应用 SHALL 清零旧 KEK 并锁库。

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
- **WHEN** 保存守卫规则或创建录像的操作与主密码轮换或锁库交错
- **THEN** 操作在轮换前作为受保护记录一并提交，或取消并报告失效。应用不会留下只能用旧主密码读取的新记录

## ADDED Requirements

### Requirement: Shared SSH user certificate in vault backup and restore
应用 SHALL 在离线保险库备份中保留共享私钥附带的 OpenSSH 用户证书，并在恢复时保留该配对。未带证书的早期备份 SHALL 继续可恢复。

#### Scenario: A certificate-bearing key is backed up and restored
- **WHEN** 用户从包含共享私钥和用户证书的已解锁保险库导出，再恢复到未初始化的保险库
- **THEN** 证书与原共享密钥及主机引用一起恢复，并在连接时按当前有效期验证。备份包仍排除录像、审计历史和本机 Agent 内容
