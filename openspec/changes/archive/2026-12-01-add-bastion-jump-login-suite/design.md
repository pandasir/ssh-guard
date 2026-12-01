# Design

## Context

参见 [proposal.md](proposal.md) 了解业务背景与问题动机。当前代码基线为 v1.0.1（`508b341`）：
- `internal/sshproxy/route.go` 通过 `connectSSHRoute` 顺序拨号多跳 `host_jumps`，仅使用 `client.DialContext("tcp", addr)`，且每次打开标签均重新建立完整跳板链、关闭标签时整链释放。
- `internal/sshproxy/session.go` 在 `DialSession` 中申请最终端点的 `xterm-256color` PTY 并立即启动 `CastRecorder` 与 `CommandGuard`。
- `internal/sshproxy/local_agent.go` 目前仅在握手期使用本机 SSH Agent 签名并随即关闭连接，不支持 `agent.ForwardToAgent`。
- `internal/store/migrations.go` 当前有 6 个顺序迁移（`PRAGMA user_version = 6`），`vault_backup.go`、`vault_restore.go` 与 `vault_rotate.go` 覆盖 `hosts` 与 `ssh_keys` 表的信封加密字段。
- `internal/desktopui/app.go` 需严守 `GOMEMLIMIT=28 MiB`、弹窗焦点隔离（`hasBlockingModal` / `terminalShouldAutoFocus`）与 `LockVault` 有序清理（先中断异步任务、释放会话，再清零 KEK）。

## Goals / Non-Goals

**Goals:**
- 在不破坏存量 `tcp_jump` 与直连行为的前提下，统一扩展 `route_mode`（`tcp_jump` | `pty_jump` | `proxy_command`）的路由与会话生命周期。
- 提供纯内存、并发安全、锁库即时归零的跳板连接复用池，解决 2FA/OTP 跳板重复认证。
- 在 `pty_jump` 模式下保证自动登录期间零明文凭据写入 `.cast` 录像、超时/失配安全回退人工接管。
- 以显式可执行路径与参数数组（零 `sh -c`）接入标准 stdio `ProxyCommand` 网关，支持 SSH 与 SFTP 并杜绝僵尸子进程。
- 提供跳板机视角筛选、临时内网 Ad-hoc 直连（零主机库污染、零残留临时密码）与逐跳链路诊断（含禁用 TCP 转发时一键切至 `pty_jump`）。
- 显式 `forward_agent` 严格满足默认关闭、TOFU 后挂载与 `AGENT_FWD` 审计。

**Non-Goals:**
- 不实现本地 Unix Socket / Named Pipe 形态的跨进程 OpenSSH `ControlMaster`（避免本机越权复用攻击面）。
- 不支持任意 Shell 脚本或 `sh -c` 形式的 `ProxyCommand` 字符串执行。
- 不在本阶段实现带认证的上游 HTTP/SOCKS5 代理（归属 Phase 4 v1.4.0）、`.cast` 录像静态加密（归属 Phase 3 v1.3.0）或分屏/终端搜索（归属 Phase 2 v1.2.0）。
- `pty_jump` 模式不强行伪造原生 SFTP 子系统（受限于跳板机禁用 TCP 转发，SFTP 面板在 `pty_jump` 会话中提示不可用）。

## Decisions

### 1. 数据模型与 SQLite Schema 迁移（`user_version = 7`）
- **决策**：在 `internal/store/migrations.go` 追加第 7 个迁移 `bastionJumpSuiteSchema`，在 `hosts` 表新增：
  - `route_mode TEXT NOT NULL DEFAULT 'tcp_jump' CHECK (route_mode IN ('tcp_jump', 'pty_jump', 'proxy_command'))`
  - `is_bastion INTEGER NOT NULL DEFAULT 0 CHECK (is_bastion IN (0, 1))`
  - `forward_agent INTEGER NOT NULL DEFAULT 0 CHECK (forward_agent IN (0, 1))`
  - `pty_jump_config TEXT NOT NULL DEFAULT ''`（JSON 序列化声明式模板名、步骤列表、目标提示符匹配表达式与超时设置，不含任何明文凭据）
  - `proxy_cmd_bin TEXT NOT NULL DEFAULT ''` 与 `proxy_cmd_args TEXT NOT NULL DEFAULT ''`（JSON 字符串数组，显式参数，不含 Shell 拼接）
  - `enc_pty_secret_dek / enc_pty_secret_data`（二级密码信封密文）与 `enc_pty_totp_dek / enc_pty_totp_data`（TOTP Base32 密钥信封密文），满足 `(dek = '') = (data = '')` 约束。
- **理由**：将所有新增字段放在 `hosts` 表内可复用既有 `readHost`、外键级联、`vault_backup.go` 的 `backupHost` 序列化以及 `vault_rotate.go` 的分批 DEK 重包逻辑（扩展 `rotateCredentialTable` 或在 `hosts` 批次中同步重包 `enc_pty_secret_dek` / `enc_pty_totp_dek`）。
- **备选方案**：拆分为独立 `host_pty_steps` 与 `host_proxy_commands` 子表。因单台主机配置体积小且始终随主机整体读写，拆表只会增加事务、备份记录类型与迁移复杂度，故不采用。

### 2. 进程内跳板连接复用池（`internal/sshproxy/jump_pool.go`）
- **决策**：引入由 `desktopui.App` 持有并注入 `BridgeConfig.JumpPool` 的 `JumpPool` 结构，按 `JumpPoolKey{HostID, RouteHash}` 索引池项（`RouteHash` 对完整前置路由的端点、认证类型、上游代理、ProxyCommand 及凭据指纹摘要哈希，确保路由或密钥变更后不会误复用旧连接）。
- **引用计数与生命周期**：
  - 每个池项维护 `client *ssh.Client`、`refs int`、`idleTimer *time.Timer`、`broken atomic.Bool` 与 `closeOnce sync.Once`。
  - 使用 `singleflight` 风格的 `inFlight` 等待通道防止同一跳板并发开多标签时重复触发多次 2FA 弹窗。
  - `LiveSession` 不再直接 `Close()` 池化跳板客户端，而是持有 `releaseJump func()` 回调；`LiveSession.closeTransport()` 仅关闭非池化的最终目标连接并调用 `releaseJump()` 递减引用计数。
  - 引用归零后启动默认 60s 空闲定时器；定时器到期前若被新会话 `Acquire` 则取消定时器；若底层 `client.Wait()` 提前返回或 KeepAlive 失败，则立即标记失效并从池中剔除，提示受影响会话重连。
  - `JumpPool.DrainAll()` 在 `LockVault` 与 `Shutdown` 时被同步调用，取消所有 `idleTimer` 并立即关闭全部池化 `*ssh.Client`，确保锁库瞬间计数归零。
- **备选方案**：全局包级单例 `JumpPool`。单例会污染并发单元测试与多 `App` 实例隔离，故采用实例注入方式。

### 3. 交互式 PTY 跳板自动登录与录像/守卫门禁（`internal/sshproxy/pty_jump.go`）
- **决策**：
  - 声明式步骤模型：`PTYJumpConfig{Template, TargetPromptRegex, StepTimeoutSec, Steps []PTYJumpStep}`，每步包含 `Expect`（正则或子串匹配）、`SendKind`（`literal` | `target_host` | `target_user_host` | `secret` | `totp`）、`Value`、`AppendNewline`。
  - 内置 3 套模板：`jumpserver_direct`（登录跳板后匹配菜单提示并发送目标标识/选号）、`menu_select`（按步骤匹配菜单并输入序号与二级认证）、`secondary_ssh`（登录跳板后执行 `ssh <user>@<host> -p <port>` 并处理密码/TOTP 提示）。
  - TOTP 生成采用标准 RFC 6238 HMAC-SHA1（6 位 / 30 秒），标准库 `crypto/hmac` + `crypto/sha1` + `encoding/base32` 实现，不引入额外第三方依赖。
  - **零信任录制门禁**：在 `LiveSession` 中引入原子/互斥控制的 `recordingActive` 与 `guardActive` 门禁。`pty_jump` 建链时先以 `recordingActive=false, guardActive=false` 启动 PTY 泵流并运行 Expect/Send 状态机；敏感步骤（`secret` / `totp`）按需从 `Vault` 解密字节缓冲，写入 `stdin` 后立即 `crypto.Zeroize`；仅当匹配到 `TargetPromptRegex`（或超时/失配进入人工接管并清空所有临时凭据缓冲后）才打开 `recordingActive=true` 与 `guardActive=true`。在自动登录阶段，前端终端仅展示脱敏进度提示或经过状态机过滤的远端提示，绝不将自动输入的密码/OTP 写入 `.cast`。
  - **回退机制**：任何步骤超时、正则编译异常或收到人工取消信号时，状态机立即退出并清零临时凭据，将活跃 PTY 控制权无缝移交用户手动操作，并在终端内联输出醒目提示。

### 4. 受控 `ProxyCommand` 首跳传输（`internal/sshproxy/proxy_cmd.go`）
- **决策**：
  - 配置结构为 `ProxyCmdBin string` + `ProxyCmdArgs []string`。保存与执行前均校验 `ProxyCmdBin` 非空且不含控制字符/换行；遍历 `ProxyCmdArgs` 仅允许 `%h`（目标主机）、`%p`（目标端口）、`%r`（用户名）与 `%%`（字面 `%`），发现其他 `%` 序列直接报错拒绝；绝不调用 `/bin/sh -c` 或 `cmd /c`。
  - 实现 `proxyCmdConn` 适配器封装子进程 `stdin` / `stdout` 为 `net.Conn`（`Read` 读子进程 stdout，`Write` 写子进程 stdin，`Close` 关闭管道、取消上下文并调用进程终止 + `cmd.Wait()` 回收），并将子进程 `stderr` 有限缓冲（如 4 KiB 环形缓冲）用于诊断握手失败原因。
  - 跨平台子进程清理：Unix 上设置独立进程组（`Setpgid: true`）并在清理时终止进程组，Windows 上使用 `exec.CommandContext` + `Kill` 并在 `Close()` 中带超时等待退出，杜绝僵尸进程。
  - 将 `proxyCmdConn` 直接作为首跳 `transportDialer` 接入 `connectSSHRoute`：因此后续的 SSH 握手、TOFU/MITM 校验、多跳链、KeepAlive、端口转发与 SFTP 子系统均天然复用，无需重复实现。

### 5. 显式 `forward_agent` 与逐跳链路诊断（`local_agent.go` / `route_diag.go`）
- **决策（Agent Forwarding）**：
  - 仅在 `host.ForwardAgent == true` 且目标主机 `connectSSHEndpoint`（含 `NewStrictHostKeyCallback` TOFU/MITM 校验与认证）全部成功后，在 `DialSession` 打开 `session` 之后、调用 `session.Shell()` 之前：连接本机 SSH Agent，调用 `agent.ForwardToAgent(client, agentClient)` 与 `agent.RequestAgentForwarding(session)`，随后立即写入 `AGENT_FWD`（`WARN` 级别）审计日志，并将该本地 Agent 连接的关闭钩子注册到 `LiveSession.closeTransport()`。
  - 多跳场景下仅对显式开启 `forward_agent` 的最终目标会话启用转发，绝不向未授权的中间跳板自动暴露 Agent。
- **决策（逐跳链路诊断 `route_diag.go`）**：
  - 提供独立无副作用的 `DiagnoseRoute(ctx, cfg, onStep)` 函数，按 `ResolveRoute` 顺序对每一跳依次执行：① DNS 解析（直连首跳且非 IP 时）；② TCP / 上游代理 / ProxyCommand 首跳连通；③ SSH 握手与 TOFU 状态检查（只读比对 `known_hosts`，不自动写入信任）；④ 若存在下一跳，主动向当前跳板发起一次到下一跳端点的 `direct-tcpip` 探测（`client.DialContext`），精确捕获 OpenSSH 返回的 `administratively prohibited` 错误并设置 `TCPForwardingDenied = true`。
  - 诊断全过程独立于 `JumpPool`，结束后（含取消/锁库）立即关闭全部临时连接。UI 弹窗检测到 `TCPForwardingDenied` 时渲染「一键切换至交互式 PTY 跳板模式」按钮。

### 6. 跳板机视角与临时内网快速直连（`sidebar.go` / `quick_jump_modal.go`）
- **决策**：
  - 侧边栏新增 `bastionFilter int64`（可选某台 `is_bastion=true` 的主机，过滤出 `slices.Contains(h.JumpIDs, bastionFilter)` 的下属目标主机，并支持一键重置）。
  - 临时快速直连弹窗（`quick_jump_modal.go`）输入目标 `user@host[:port]` 与认证模式（共享密钥库 `SSHKeyID` / 本机 Agent / 临时密码）。提交后构造内存态 `store.Host{ID: 0, JumpIDs: []int64{bastion.ID}, GuardEnabled: true, ...}` 与一次性内存密码切片，立即清空弹窗输入字段；连接过程复用 `JumpPool` 中的跳板连接，目标端点执行临时 TOFU 校验（通过弹窗确认但仅绑定当前临时会话，不写入持久化 `known_hosts` 除非用户后续「保存为主机」），保留 `CommandGuard` 与 `.cast` 录像（`HostID = 0`、`HostName = "[临时] user@ip"`）。
  - 在临时会话的标签页顶栏提供「保存为主机」按钮，点击后预填 `hostFormState`（地址、端口、用户名、跳板机 ID、认证方式不含临时密码）并打开主机编辑弹窗。
  - 将 `a.quickJumpOpen` 与 `a.routeDiag != nil` 纳入 `hasBlockingModal()` 与 `terminalShouldAutoFocus()`，并在 `LockVault()` / `Shutdown()` 中取消 `routeDiag` 上下文、清零 `quickJump` 临时密码、调用 `a.jumpPool.DrainAll()`。

## Risks / Trade-offs

- **[Risk] 堡垒机提示符千差万别导致 `pty_jump` 匹配不稳定** → 提供 3 套覆盖主流场景的内置模板（JumpServer 直连、菜单选号、二级 `ssh`）并允许用户自定义 Expect/Send 正则与步骤超时；失配或超时时无损回退人工接管且绝不泄露凭据到 `.cast`。
- **[Risk] 跳板连接池在锁库或断网时出现竞态或 goroutine 泄露** → 池项使用互斥锁 + `sync.Once` + 显式引用计数，所有拨号均绑定可取消 `context.Context`，`LockVault` 同步调用 `DrainAll()` 并在单测中强制通过 `go test -race ./...` 与 `mem_*_test.go`。
- **[Risk] `ProxyCommand` 子进程在 Windows/macOS 异常退出时残留僵尸进程** → Unix 使用 `Setpgid` 终止整组，Windows 使用 `Kill` + `Wait` 回收，且在 `proxy_cmd_test.go` 中用 mock 子进程验证关闭标签、握手取消与锁库场景下进程 100% 退出。
- **[Risk] 显式 `forward_agent` 带来远程主机借用本机 Agent 签名的安全风险** → 默认关闭、开启时强风险提示、严格限制仅在 TOFU/MITM 校验通过后才挂载、记录 `WARN` 级 `AGENT_FWD` 审计日志，且会话关闭或锁库立即断开 Agent 通道。
- **[Risk] `GOMEMLIMIT=28 MiB` 预算受新增池化连接与状态机影响** → 池化连接仅保留轻量 `*ssh.Client` 不预开 PTY/终端缓冲，PTY 状态机输出缓冲限定小上限（如 16 KiB 滑动窗口），ProxyCommand `stderr` 截断在 4 KiB 内，确保稳态内存符合门禁。

## Migration Plan

1. 升级启动时 `store.Open` 自动在事务中执行 `PRAGMA user_version = 7` 迁移，存量主机自动获得默认值 `route_mode='tcp_jump'`、`is_bastion=0`、`forward_agent=0`，原有直连、多跳 `ProxyJump`、上游代理、密钥与指纹数据零变更。
2. 离线备份格式保持向后兼容：旧版本备份恢复到 v1.1.0 时缺失字段自动落回默认值；v1.1.0 导出的备份完整包含新增路由字段与 `pty_jump` 信封密文。
3. 回滚策略：若需降级至 v1.0.1，需提前使用备份导出或保留升级前数据库副本（SQLite `user_version` 校验会拒绝低版本二进制直接打开高版本库）。
