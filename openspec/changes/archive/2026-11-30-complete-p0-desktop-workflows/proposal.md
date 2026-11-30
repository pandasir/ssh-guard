# Proposal

## Why

竞品报告将主机迁移、企业认证、内网连通、SFTP 文件管理、保险库迁移和 Linux 桌面列为日常使用的六组 P0 缺口。当前仓库已有主机检索、密码或私钥直连、指纹校验和安全的单文件 SFTP 传输，这次变更从这些入口补齐完整使用流程。[SSH-Guard 竞品对比与功能差距分析（2026）](https://sites.google.com/d/1KpjNTy2rG9j0vh_J1oJ_BU0KHiQV_YOO/p/1W9gzb6fMfq0bLDVAjfc9qwOsjPW9xbHQ/edit?pli=1)

## What Changes

- **主机迁移与组织**：支持主机分组、标签和 OpenSSH Config 导入。导入先预览，再按用户选择写入，覆盖 `Host`、`HostName`、`User`、`Port`、`IdentityFile` 及可解析的 `ProxyJump`。
- **凭据与企业认证**：增加可多主机引用和集中轮换的加密私钥库、本机 SSH Agent（Unix socket、Windows OpenSSH 命名管道和 Pageant）以及服务端驱动的 Keyboard-Interactive 多轮认证。
- **内网连通**：支持多跳跳板、会话级 `-L`、`-R`、`-D` TCP 转发、显式配置的 HTTP CONNECT/SOCKS5 上游代理和按主机设置的 SSH KeepAlive。转发逐条手动启动，监听请求限回环，应用冷启动及未启用转发时保持零服务监听。
- **SFTP 文件管理**：在现有抽屉补齐二次确认的远程普通文件删除、八进制权限修改，以及多文件和目录递归上传、下载。批量传输沿用逐文件原子发布、显式覆盖确认和取消机制。
- **保险库迁移与轮换**：提供带独立备份密码的离线加密导出，支持向全新或未初始化的应用恢复连接配置、凭据和信任记录。修改主密码时以事务重包现有 DEK，保留凭据密文。
- **Linux 桌面发布**：交付 amd64 和 arm64 原生桌面压缩包、校验值、对应的手动更新和主页下载入口，并在两种架构运行桌面冒烟验证。

本期采用单层分组和多标签、回环 TCP 转发、无需认证的显式上游代理、新库恢复及 Linux 双架构压缩包。报告列为可选的 macOS Intel 留待后续。备份面向连接与信任数据，录像和审计历史延续各自的管理入口。P1 终端效率与 P2 安全增强沿用报告的优先级。

## Capabilities

### New Capabilities

- `ssh-network-routing`：按主机配置的跳板链、上游代理和 SSH 心跳，以及按会话启停的 TCP 转发。
- `vault-lifecycle`：离线加密备份、新库恢复和事务式主密码轮换。

### Modified Capabilities

- `desktop-native-ui`：增加分组、标签、导入预览和密钥库界面，扩展认证、逐跳信任提示和保险库入口，明确原生应用的监听边界。
- `ssh-session-core`：扩展握手凭据来源、Keyboard-Interactive、本机 Agent 和逐跳主机密钥校验。
- `sftp-file-transfer`：增加远程删除、权限修改和安全的递归批量传输。
- `sftp-drawer-ux`：增加批量选择、操作确认、进度和逐项结果。
- `desktop-packaging`：补齐 Linux 原生构建、发布及签名更新产物。
- `product-homepage`：提供架构正确的 Linux 下载和安装说明，并注明零监听承诺的适用条件。

## Impact

- `internal/store` 和 `internal/crypto` 涉及 SQLite 迁移、凭据引用、备份格式和密钥事务。
- `internal/sshproxy` 和 `internal/desktopui` 涉及握手、传输、会话资源、文件选择和保险库操作入口。
- `mygo.json`、`Makefile`、发布工作流、下载页和 README 同步 Linux 支持及网络边界文案。
- 现有主机 ID、内联凭据、命令守卫设置和同一端点的已信任指纹随升级保留。转发和代理由用户为连接显式启用。
