# vault-lifecycle Specification

## Purpose

让用户在离线环境迁移主机配置、加密凭据和主机信任，并在保留现有数据和凭据密文的前提下安全更换本地保险库主密码。

## Requirements

### Requirement: Offline encrypted vault export
应用 SHALL 允许已解锁用户使用单独输入的备份密码，将主机、分组、标签、连接配置、凭据与引用及主机信任导出为单个带版本且经过完整性认证的加密文件。应用 SHALL 在发布备份前保护临时文件访问权限，并仅在备份写完并通过校验后发布文件。

#### Scenario: Export is portable and private
- **WHEN** 用户确认备份密码与保存路径，且备份成功
- **THEN** 应用生成无需原保险库主密码即可恢复的文件。保险库内容和主机元数据均在密文中，包内无审计历史、录像、外部私钥路径、Agent 内容或一次性认证应答

#### Scenario: Export fails or is cancelled
- **WHEN** 备份在发布前被取消、锁库或写入失败
- **THEN** 应用清理临时文件，保留已有备份目标和本地保险库，并报告失败原因

### Requirement: Offline restore into an uninitialized vault
应用 SHALL 从首次启动界面恢复受支持的加密备份，要求备份密码和新的保险库主密码，并在完整校验备份及数据关系后原子写入未初始化的保险库。应用 SHALL 保留凭据、主机及跳板引用和与实际端点关联的信任记录。

#### Scenario: Restore a valid backup on another machine
- **WHEN** 用户在未初始化的应用中选择有效备份，输入备份密码和符合现有要求的新主密码
- **THEN** 应用恢复该备份支持的数据，并返回解锁界面。用户可用新主密码查看配置并用恢复的存储凭据连接，依赖系统 Agent 的主机提示配置本地 Agent

#### Scenario: Restore input is invalid or vault is initialized
- **WHEN** 备份密码错误、文件被篡改或截断、版本不支持、数据关系无效，或目标保险库已有数据
- **THEN** 应用显示可处理的错误，未初始化目标仍可重试，已有数据保持原状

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

### Requirement: Bastion routing configuration and PTY secondary secrets in vault lifecycle
应用 SHALL 将主机新增的跳板路由配置（`route_mode`、`is_bastion`、`forward_agent`、`pty_jump` 模板与声明式步骤、`proxy_command` 可执行程序与参数数组）及 `pty_jump` 关联的信封加密二级凭据/TOTP 密钥完整纳入离线加密备份导出、未初始化保险库恢复与主密码原子轮换事务。

#### Scenario: Offline export and restore preserve bastion routing and PTY secondary credentials
- **WHEN** 用户导出包含 `pty_jump`（含二级密码或 TOTP 密钥）、`proxy_command`、`is_bastion` 与 `forward_agent` 配置的保险库，并在未初始化保险库中执行恢复
- **THEN** 恢复后的主机完整保留全部路由模式、参数数组、跳板机角色标记及可用新主密码解密的二级凭据/TOTP，且备份密文中不包含临时 Ad-hoc 会话凭据

#### Scenario: Master password rotation rewraps PTY secondary credential DEKs atomically
- **WHEN** 已解锁用户执行主密码轮换，且保险库中存在配置了信封加密二级密码或 TOTP 密钥的 `pty_jump` 主机
- **THEN** 轮换事务同步使用新 KEK 重包全部 `pty_jump` 二级凭据 DEK；轮换提交后新主密码可正常解密，旧主密码失效；若事务中途失败或被锁库取消则全部保持提交前状态

### Requirement: Shared SSH user certificate in vault backup and restore
应用 SHALL 在离线保险库备份中保留共享私钥附带的 OpenSSH 用户证书，并在恢复时保留该配对。未带证书的早期备份 SHALL 继续可恢复。

#### Scenario: A certificate-bearing key is backed up and restored
- **WHEN** 用户从包含共享私钥和用户证书的已解锁保险库导出，再恢复到未初始化的保险库
- **THEN** 证书与原共享密钥及主机引用一起恢复，并在连接时按当前有效期验证。备份包仍排除录像、审计历史和本机 Agent 内容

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
