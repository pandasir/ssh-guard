# SSH-Guard v1.3.0 终端与 SFTP 高频交互

## Why

v1.2.0 已提供跳板复用、会话录像加密与 SFTP 审计。日常 SSH 工作仍需要在多个标签间切换、手工查找输出和重复输入命令，编辑远端小文件也需要下载再上传。v1.3.0 在现有原生桌面工作区补齐这些操作，并让用户可选择使用系统生物识别快速解锁保险库。

## What Changes

- 为当前终端窗格提供 Cmd/Ctrl+F 搜索，支持区分大小写、忽略大小写、正则、匹配计数和上下跳转。搜索 256 KiB 满回滚缓冲的目标为低于 15 ms。
- SSH 标签支持水平和垂直布局，单标签最多四个窗格，可连接相同或不同的主机。各窗格独立运行 SSH 会话、守卫、加密录像和 SFTP，符合现有条件的连接复用同一跳板传输。
- 新增离线 Snippets，按标题、标签、主机或分组检索，支持填入命令行和直接执行。命令保存为信封密文，两种方式均经过命令守卫，命中确认策略时沿用一次性审计放行。片段随保险库加密导出、恢复及主密码轮换。
- 支持在 SFTP 抽屉双击编辑不超过 1 MiB 的普通文本文件，保存使用私有暂存、原子替换和上传审计。提供可关闭的 OSC 7 目录跟随，绑定当前 SSH 窗格。
- 为支持的平台提供默认关闭的 Touch ID / Windows Hello 快捷解锁。主密码仍是保险库信任根，生物识别失败、失效或达到 8 小时上限时要求主密码。
- **BREAKING（本地数据格式）** Snippets 使用前向 SQLite 迁移，降级需使用升级前的数据副本。含 Snippets 的备份需要 v1.3.0 或更新版本恢复，旧备份继续可恢复。

本变更对应报告的 Phase 1，基线为 v1.2.0 源码 `739621a`。v1.2.0 标签及 FIDO2 真机验收、v1.4.0 网络与漫游、v1.5.0 分发属于各自阶段。[SSH-Guard v1.2 至 v1.5 路线图](https://sites.google.com/view/ssh-guardv12v15/full-page-embed)

## Capabilities

### New Capabilities

复用现有能力目录。

### Modified Capabilities

- `desktop-native-ui` — 搜索、分屏、Snippets 与快捷解锁的原生界面，以及窗格焦点、锁库清理和内存验收。
- `ssh-session-core` — Snippets 的守卫提交和按窗格绑定的单次确认，以及用于目录跟随的会话输出观测。
- `sftp-drawer-ux` — 活动窗格的抽屉交互、远端文本编辑和可关闭的目录跟随。
- `sftp-file-transfer` — 绑定认证会话的有界文本读取、私有原子保存及 SFTP 审计。
- `vault-lifecycle` — Snippets 的加密存储、备份、恢复及重包，以及本机快捷解锁材料的签发和失效。

## Impact

- 涉及 `internal/desktopui`、`internal/sshproxy`、`internal/store` 与 `internal/crypto`，并评估固定版本 MyGo / Ghostty 的搜索能力和打包兼容性。
- 维持四个发布目标的原生构建、`CGO_ENABLED=0`、28 MiB 稳态 Go 内存目标，以及冷启动零监听和零静默联网。快捷解锁在原生发布包中按系统能力启用。
