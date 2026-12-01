# SSH-Guard v1.2.0 零信任与审计

## Why

已发布的 v1.1.0 加强了跳板机连接，SSH 会话输出仍以明文录像落盘，SFTP 操作也缺少可检索的统一审计。v1.2.0 将保险库保护扩展到新录像，补齐文件操作审计，并让用户按主机配置命令防误操作策略及使用短寿命 SSH 证书或硬件密钥。

## What Changes

- 开启新 SSH 录像的默认流式加密，支持按保留天数和容量清理、解锁后原生回放，以及经二次确认的明文 `.cast` 导出。已有明文 `.cast` 继续可回放，用户启用保留策略前不会自动删除历史录像。
- 保留内置命令守卫的默认硬阻断，增加自定义正则规则、按主机白名单和单次确认放行。取消或超时丢弃提交，确认放行写入 `OVERRIDE_CMD` 审计。
- 审计单项及批量 SFTP 上传、下载、删除、权限修改、重命名和远端目录创建，保留逐项结果，包括取消、跳过与远端结果未知。审计视图支持主机、事件、时间和关键词组合查询，以及脱敏 CSV / NDJSON 导出。
- 在共享 SSH 密钥上支持配对 OpenSSH 用户证书，连接前提示证书失效并在界面显示有效期。通过本机 OpenSSH Agent 使用 FIDO2 安全密钥，显示可取消的硬件签名等待状态。
- **BREAKING（本地数据格式）** 新录像保存为 `.cast.enc`，第三方 asciinema 播放器通过用户主动导出的 `.cast` 读取。升级使用前向 SQLite 迁移，降级需恢复升级前的数据副本。含 SSH 用户证书的保险库备份需要 v1.2.0 或更新版本恢复。

以路线图 Phase 2 确定版本范围，以实际发布的 v1.1.0 为实现基线。分屏、终端搜索等原 Phase 1 的效率功能，以及原 Phase 3 的生态扩展，留待各自的版本规划。[SSH-Guard 分阶段改造方案](https://sites.google.com/view/ssh-guard-v1-1-v1-3-v1-0-1/full-page-embed?read_current=1)

## Capabilities

### New Capabilities

复用现有能力目录。

### Modified Capabilities

- `ssh-session-core` — 加密录像、命令规则与单次确认，以及 SSH 用户证书和本机 Agent 硬件签名。
- `desktop-native-ui` — 录像管理、审计查询与导出、守卫确认及证书和硬件签名状态。
- `sftp-file-transfer` — SFTP 文件操作的结果审计与逐项关联。
- `vault-lifecycle` — 新增受保护材料参与主密码轮换，共享密钥附带的证书随配置备份及恢复。

## Impact

- 影响 `internal/crypto` 的流式密文格式、`internal/store` 的增量迁移和轮换、`internal/sshproxy` 的会话及 SFTP 操作，以及 `internal/desktopui` 的原生交互与锁库清理。
- 复用已固定版本的 Go SSH 库、SQLite、本机 OpenSSH Agent、现有原生 UI 和签名发布链路。发布验收覆盖 28 MiB Go 内存目标、`CGO_ENABLED=0`、冷启动零监听和无后台联网。
