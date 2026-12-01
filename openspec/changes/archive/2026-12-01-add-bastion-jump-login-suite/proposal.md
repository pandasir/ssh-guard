# Proposal

## Why

v1.0.1（`508b341`）的 `internal/sshproxy/route.go` 仅支持基于 `client.DialContext("tcp", addr)` 的标准 TCP 隧道式多跳 `ProxyJump`，在企业真实运维场景中仍存在四类高频阻断痛点：禁用 `AllowTcpForwarding` 的交互式堡垒机（JumpServer / 云厂商堡垒机 / Shell 菜单）无法直连、2FA/OTP 跳板机每开新标签都要重复输入动态码、排查未保存的临时内网 IP 被迫先建主机卡片，以及 AWS SSM / Cloudflared / Teleport `tsh` 等非原生 TCP 零信任网关无法接入。本提案对应 **Phase 1（v1.1.0）：全场景跳板机与堡垒机登录体系**，优先打通全形态跳板机连通能力并守住零信任与资源回收底线，为后续终端分屏与录像加密奠定统一会话基础。

## What Changes

- **交互式 PTY 跳板机与堡垒机自动登录（`pty_jump`）**：
  - 主机新增连接模式 `route_mode`（`tcp_jump` | `pty_jump` | `proxy_command`，默认 `tcp_jump` 保持向后兼容）。
  - 在 `pty_jump` 模式下，先登录已通过 TOFU 校验的跳板机 PTY，按声明式 Expect / Send 步骤自动完成交互（支持菜单提示符匹配、发送目标 IP/主机名、从保险库按需解密二级密码或生成 TOTP 后立即 `Zeroize`），内置 JumpServer 直连（`user@asset`）、菜单选号与二级 `ssh user@ip` 模板。
  - 强安全边界：自动登录执行期间暂停写入 `.cast` 录像并延后激活 `CommandGuard`，避免明文凭据/OTP 落盘；超时或提示符不匹配时安全回退为人工接管。
- **进程内跳板连接复用池（Jump Multiplexing）**：
  - 在内存中维护按 `(hostID, routeHash)` 索引的引用计数 `*ssh.Client` 连接池（纯内存、零本地 Socket 文件），同一 2FA 跳板下打开第 2–N 个目标会话时直接复用既有跳板通道执行 `DialContext`，避免重复输入 OTP。
  - 所有子会话关闭且超过空闲宽限期（默认 60 秒）后自动释放；跳板断连时自动剔除失效池项并提示重连；触发 `LockVault` 或 `Shutdown` 时立即关闭全部池化连接并归零引用计数。
- **跳板机角色视角与临时内网快速直连（Ad-hoc Quick Jump）**：
  - 主机新增「跳板机角色（`is_bastion`）」标记，侧边栏支持按跳板机筛选或展开其下属目标机。
  - 在跳板机卡片与顶栏提供「通过此跳板机临时连接...」弹窗，输入临时 `user@内网IP[:port]` 并选择认证方式（复用共享密钥库 / 本机 Agent / 临时密码）即可直接开启终端标签，不污染持久化主机列表，会话结束后立即清零临时凭据，仍保留临时 TOFU 核对、`CommandGuard` 与 `.cast` 录像，并支持一键「保存为主机」。
- **显式 Agent Forwarding 与逐跳链路诊断**：
  - 新增主机级 `forward_agent` 开关（默认关闭，开启时显示安全风险提示），仅在目标主机通过 TOFU/MITM 校验后挂载 `agent.ForwardToAgent`，并写入 `AGENT_FWD` 审计日志。
  - 在跳板链路配置面板新增「测试跳板链路」功能，逐跳输出 DNS / TCP / SSH 握手 / TOFU / `direct-tcpip` 能力诊断结果；若检测到 `administratively prohibited`，直接提示一键切换至 `pty_jump` 交互式跳板模式。
- **受控 `ProxyCommand` 零信任网关接入**：
  - 支持通过外部 CLI 标准输入输出建立首跳传输（覆盖 `aws ssm start-session`、`cloudflared access ssh`、`tsh proxy ssh`），支持完整 SSH 与 SFTP 会话。
  - 严格使用 `exec.CommandContext(ctx, bin, args...)` 显式参数数组（禁止 `sh -c` 拼接以防命令注入），仅允许 `%h`、`%p`、`%r` 安全占位符替换；子进程随会话关闭、断线或 `LockVault` 立即终止，确保零僵尸进程。
- **数据库迁移、保险库备份/轮换与工程红线**：
  - 扩展 SQLite Schema 存储 `route_mode`、`is_bastion`、`forward_agent`、`pty_jump` 声明式配置及加密二级凭据/TOTP、`proxy_command` 显式命令与参数，并将其完整纳入离线加密备份/恢复与主密码轮换事务。
  - 严格遵守 `GOMEMLIMIT=28 MiB` 内存预算、`go test -race ./...`、`go tool mygo vet .`、新增弹窗焦点隔离（`hasBlockingModal` / `terminalShouldAutoFocus`）与锁库全链路清零红线。

## Capabilities

### New Capabilities

<!-- 本阶段所有能力均自然归属现有 4 个核心规格域，不引入重复或碎片化新能力域。 -->

### Modified Capabilities

- `ssh-network-routing`: 新增 `route_mode`（`tcp_jump` / `pty_jump` / `proxy_command`）、交互式 PTY 跳板机自动登录与安全回退、内存态跳板连接复用池、受控 `ProxyCommand` 首跳传输与逐跳链路诊断能力。
- `ssh-session-core`: 调整本机 SSH Agent 规则以支持默认关闭且需 TOFU 校验后才生效的显式 `forward_agent`（带 `AGENT_FWD` 审计）；新增 PTY 自动登录期间的 `.cast` 录制暂停/恢复门禁，以及基于跳板机的临时内网 Ad-hoc 会话生命周期与临时凭据零残留约束。
- `desktop-native-ui`: 新增跳板机角色标记与侧边栏跳板视角筛选、临时内网快速直连弹窗（含一键保存为主机）、主机弹窗路由模式/PTY 模板/ProxyCommand/Agent Forwarding 配置项、逐跳链路诊断弹窗（含禁用 TCP 转发时一键切换 `pty_jump`），以及新增弹窗焦点隔离与锁库时异步诊断/连接池/子进程清理要求。
- `vault-lifecycle`: 扩展离线加密备份导出、未初始化恢复与主密码原子轮换范围，覆盖新增跳板机路由配置、受控 `ProxyCommand` 配置以及 `pty_jump` 关联的信封加密二级凭据/TOTP 密钥。

## Impact

- **存储与加密层**：`internal/store/migrations.go`、`internal/store/store.go`、`internal/store/host_route.go`、`internal/store/vault_backup.go`、`internal/store/vault_restore.go`、`internal/store/vault_rotate.go`。
- **SSH 路由与会话核心**：`internal/sshproxy/route.go`、`internal/sshproxy/session.go`、`internal/sshproxy/local_agent.go`、`internal/sshproxy/upstream_proxy.go`，以及新增 `internal/sshproxy/pty_jump.go`、`internal/sshproxy/jump_pool.go`、`internal/sshproxy/proxy_cmd.go`、`internal/sshproxy/route_diag.go`。
- **原生桌面 UI 层**：`internal/desktopui/app.go`、`internal/desktopui/host_modal.go`、`internal/desktopui/jump_chain.go`、`internal/desktopui/sidebar.go`、`internal/desktopui/session_tab.go`、`internal/desktopui/workspace.go`，以及新增 `internal/desktopui/quick_jump_modal.go`。
- **兼容性与安全边界**：存量主机默认迁移为 `route_mode='tcp_jump'`、`is_bastion=0`、`forward_agent=0`，不改变既有直连与标准 `ProxyJump` 行为；无新增外部网络轮询或本地监听端口。
