# Spec Delta

## MODIFIED Requirements

### Requirement: Modal focus isolation and ordered vault shutdown
The desktop application SHALL prevent the active terminal from stealing keyboard focus whenever any modal dialog or interactive authentication prompt is open, and SHALL cancel and await in-flight vault operations, jump-chain diagnostics, jump connection pool teardown, and ProxyCommand subprocess termination before clearing the in-memory master key during lock or shutdown.

#### Scenario: Terminal yields focus to newly added dialogs
- **WHEN** an active terminal tab is open and the user opens the vault dialog, label manager, OpenSSH import preview, SSH key manager, port-forwarding panel, interactive authentication prompt, quick-jump modal, or jump-chain diagnostic modal
- **THEN** the terminal SHALL NOT auto-focus and keyboard input SHALL remain in the active dialog

#### Scenario: Lock or exit waits for active vault operation before zeroizing KEK
- **WHEN** a vault export, master-password rotation, jump-chain diagnostic, pooled jump connection, or ProxyCommand session is active and the user locks the vault or exits the application
- **THEN** the application SHALL cancel and wait for in-flight operations, drain and close all pooled jump connections, terminate all ProxyCommand child processes, and wipe temporary quick-jump credentials before locking and zeroizing the in-memory vault key

## ADDED Requirements

### Requirement: Bastion host role and sidebar bastion view
桌面应用 SHALL 允许将主机标记为「跳板机角色（`is_bastion`）」，并在侧边栏提供按跳板机筛选或展开查看其下属目标主机的视图，同时在主机卡片上清晰展示跳板机标识与路由模式徽章。

#### Scenario: Filtering or expanding a bastion host reveals its downstream targets
- **WHEN** 用户在侧边栏选择某台已标记为跳板机的主机进行筛选或展开
- **THEN** 侧边栏展示以该跳板机为前置跳点的所有已保存目标主机，并支持一键重置筛选条件

### Requirement: Ad-hoc quick-jump modal and one-click save as host
桌面应用 SHALL 在跳板机卡片操作区与工作区顶栏提供「通过此跳板机临时连接...」弹窗，允许用户输入临时 `user@内网IP[:port]` 并选择认证方式（共享密钥库、本机 Agent 或临时密码）直接开启终端标签，且不污染持久化主机列表，并支持在临时会话内一键「保存为主机」。

#### Scenario: User connects to an unsaved internal IP through a bastion
- **WHEN** 用户从跳板机打开临时连接弹窗，输入有效目标端点与认证信息并提交
- **THEN** 应用立即清零弹窗内的临时密码输入状态、通过该跳板机开启新终端标签、保留临时 TOFU 校验与命令守卫，且不自动向侧边栏主机列表写入记录

#### Scenario: User saves an ad-hoc quick-jump target as a persistent host
- **WHEN** 用户在临时跳板会话中点击「保存为主机」
- **THEN** 应用打开预填该目标端点与前置跳板机关联的主机编辑弹窗，待用户确认后持久化为正式主机条目

### Requirement: Host modal routing mode, PTY template, ProxyCommand, and agent forwarding controls
桌面应用 SHALL 在主机编辑弹窗的「路由与网络」分区提供路由模式切换（`tcp_jump` / `pty_jump` / `proxy_command`）、`is_bastion` 跳板机角色开关与带安全风险提示的 `forward_agent` 开关，并按所选模式条件展示 `pty_jump` 内置模板与声明式 Expect/Send 步骤编辑区或 `proxy_command` 可执行程序与参数数组编辑区。

#### Scenario: Enabling forward_agent displays security risk warning
- **WHEN** 用户在主机编辑弹窗中勾选开启 `forward_agent`
- **THEN** 界面明确提示远程主机可借用本机 SSH Agent 签名的安全风险，且仅在用户显式保存后生效；未开启该开关的主机保持默认关闭

#### Scenario: Switching route mode shows matching configuration controls
- **WHEN** 用户在主机编辑弹窗中选择 `pty_jump` 或 `proxy_command` 模式
- **THEN** 界面分别展示对应模式的内置模板/步骤表单或显式可执行路径与参数数组表单，并在保存前校验必填字段而不清空已粘贴的凭据

### Requirement: Hop-by-hop jump chain diagnostic modal with PTY mode switch
桌面应用 SHALL 在跳板链路配置面板提供「测试跳板链路」入口，以原生弹窗逐跳展示 DNS、TCP、SSH 握手、TOFU 状态与 `direct-tcpip` 转发检测结果；当检测到跳板机禁用 TCP 转发时，弹窗 SHALL 提供一键切换至 `pty_jump` 模式的快捷操作。

#### Scenario: Diagnostic modal offers one-click switch to PTY jump on forwarding denial
- **WHEN** 链路诊断检测到某跳板机返回 `administratively prohibited`（禁用 TCP 转发）
- **THEN** 诊断弹窗高亮标注该跳点原因，并显示「切换至交互式 PTY 跳板模式」按钮；点击后自动将当前主机路由模式切换为 `pty_jump` 并保留已选跳板机
