# Spec Delta

## ADDED Requirements

### Requirement: Bastion routing configuration and PTY secondary secrets in vault lifecycle
应用 SHALL 将主机新增的跳板路由配置（`route_mode`、`is_bastion`、`forward_agent`、`pty_jump` 模板与声明式步骤、`proxy_command` 可执行程序与参数数组）及 `pty_jump` 关联的信封加密二级凭据/TOTP 密钥完整纳入离线加密备份导出、未初始化保险库恢复与主密码原子轮换事务。

#### Scenario: Offline export and restore preserve bastion routing and PTY secondary credentials
- **WHEN** 用户导出包含 `pty_jump`（含二级密码或 TOTP 密钥）、`proxy_command`、`is_bastion` 与 `forward_agent` 配置的保险库，并在未初始化保险库中执行恢复
- **THEN** 恢复后的主机完整保留全部路由模式、参数数组、跳板机角色标记及可用新主密码解密的二级凭据/TOTP，且备份密文中不包含临时 Ad-hoc 会话凭据

#### Scenario: Master password rotation rewraps PTY secondary credential DEKs atomically
- **WHEN** 已解锁用户执行主密码轮换，且保险库中存在配置了信封加密二级密码或 TOTP 密钥的 `pty_jump` 主机
- **THEN** 轮换事务同步使用新 KEK 重包全部 `pty_jump` 二级凭据 DEK；轮换提交后新主密码可正常解密，旧主密码失效；若事务中途失败或被锁库取消则全部保持提交前状态
