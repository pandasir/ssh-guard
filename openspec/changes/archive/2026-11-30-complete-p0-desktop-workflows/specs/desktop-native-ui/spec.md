# Spec Delta

## MODIFIED Requirements

### Requirement: Zero-WebView native desktop application shell
The desktop edition SHALL render the vault, host sidebar, terminal workspace, host editor, TOFU/MITM alerts, audit logs and recording replay with native controls and a platform-adaptive rendering backend. It SHALL launch no embedded WebView and expose no built-in HTTP/WebSocket service. Any local TCP listener opened by the app SHALL be a user-started SSH forwarding listener bound to loopback.

#### Scenario: Cold launch operates without WebView or local listening ports
- **WHEN** the user launches the SSH-Guard desktop application
- **THEN** the application opens a native window directly in-process using the platform-appropriate rendering backend (low-memory CPU rasterization with native OS blitting by default on Windows, and native GPU rendering on macOS), starts zero WebView child processes, and binds zero local TCP ports

#### Scenario: Windows rendering backend defaults to low-memory CPU mode with GPU opt-in
- **WHEN** the desktop application starts on Windows with `MYGO_GPU` unset
- **THEN** the application defaults to `MYGO_GPU=0` so Direct3D/DXGI GPU drivers are not loaded, honors an explicit `MYGO_GPU=1` override when users opt into GPU rendering, and reflects the active rendering mode in the workspace status bar

### Requirement: Queued TOFU and MITM verification dialogs with in-tab reconnect
The desktop application SHALL present queued modal verification prompts for untrusted or mismatched host keys across concurrent connection attempts and allow trusting and reconnecting inside the originating tab. Prompts SHALL identify the affected jump or destination by host label and endpoint.

#### Scenario: Concurrent TOFU/MITM events are queued without overwriting active prompts
- **WHEN** two tabs concurrently encounter untrusted or mismatched host keys
- **THEN** the first verification modal is shown immediately with key type and fingerprint details (plus expected fingerprint and high-severity warning for MITM mismatch), and the second prompt is queued and displayed once the first modal is resolved or dismissed

#### Scenario: Confirming host key trust persists fingerprint and reconnects in place
- **WHEN** the user confirms trusting the presented host key in the modal
- **THEN** the desktop app persists the trusted host key for the verified endpoint only, writes a `TOFU_TRUST` audit log entry for that host, refreshes host trust status in the sidebar, and automatically reconnects inside the same terminal tab

#### Scenario: Stale fingerprint prompts are discarded
- **WHEN** the originating attempt is no longer current, the affected endpoint has changed, or the vault locks before approval
- **THEN** the prompt is dismissed and cannot write a trust record or start a connection

## ADDED Requirements

### Requirement: Host groups and tags
桌面应用 SHALL 支持已解锁用户管理单层主机分组和多标签，按分组、标签或现有搜索过滤主机。每台主机 SHALL 可处于一个分组或未分组状态。

#### Scenario: Upgrade preserves existing inventory
- **WHEN** 用户首次打开现有版本的数据
- **THEN** 原主机保留名称、现有搜索行为、认证方式、加密凭据、命令守卫设置及同一端点的指纹，并出现在未分组列表

#### Scenario: Group and tag changes preserve hosts
- **WHEN** 用户重命名或删除分组或标签
- **THEN** 重命名后原关联保留。删除分组后其下主机移入未分组，删除标签后仅移除标签关联

### Requirement: Previewed OpenSSH configuration import
桌面应用 SHALL 支持从 `~/.ssh/config` 或用户选择的文件导入 `Host`、`HostName`、`User`、`Port`、`IdentityFile` 及可解析的 `ProxyJump`。导入 SHALL 先预览别名、端点、凭据选择和冲突，再原子写入已确认项。

#### Scenario: Import concrete aliases and optional credentials
- **WHEN** 配置包含具体别名、适用的通配符默认项、一个或多个身份文件及由保存项可解析的跳板
- **THEN** 应用列出具体别名及其有效设置。用户可显式选一个身份文件加密导入密钥库，或将该主机留为待配置认证。跳板引用仅指向已保存或本次一并确认的主机

#### Scenario: Conflicts or unsupported directives are visible
- **WHEN** 配置项与现有主机冲突，包含缺失身份文件、未解析的跳板，或使用未支持的指令或路径替换
- **THEN** 预览给出原因，默认跳过冲突且不覆盖现有条目或凭据。存在未解析跳板或其他影响连接路由的未支持设置时，仅能在用户显式补全路由后连接。解析、预览和写入均不运行命令、读取 Include 文件或联系网络

### Requirement: Reusable private key management
桌面应用 SHALL 允许已解锁用户创建、命名和替换保险库中的共享私钥及可选口令，并将同一密钥引用到多台主机。密钥库 SHALL 在存在主机引用时阻止删除，并显示受影响的引用。

#### Scenario: Replacing a shared key updates future connections
- **WHEN** 用户替换两台主机引用的共享密钥
- **THEN** 应用显示受影响的主机，确认成功后两台主机后续连接使用新密钥，已有连接不重启

### Requirement: Interactive SSH authentication controls
桌面应用 SHALL 支持为主机选择本机 Agent 及 Keyboard-Interactive 认证，并在连接过程中显示与当前标签、跳点和握手关联的认证提示。

#### Scenario: Interactive prompts ask for a password and OTP
- **WHEN** 服务端在一个或多个认证轮次发来带回显设置的提示
- **THEN** 界面按服务端回显标志显示输入，支持确认与取消，在提交或取消时清除输入。断连、锁库和切换连接代次时旧提示失效，其他标签不能提交旧提示

#### Scenario: Agent is unavailable
- **WHEN** 用户为主机选择了本机 Agent，但指定 Agent 无法连接或无可用身份
- **THEN** 界面显示对应平台的修复提示，不在未配置其他认证方式时自动尝试其他凭据

### Requirement: Native vault backup restore and rotation entry points
桌面应用 SHALL 为已解锁用户提供加密导出和修改主密码入口，并在未初始化的启动界面提供恢复入口。密码输入 SHALL 在提交、取消、锁库或关闭时清除。

#### Scenario: Rotation reuses the lock lifecycle
- **WHEN** 已解锁用户确认主密码轮换
- **THEN** 应用说明成功后会关闭活跃会话。提交成功后执行已有锁库清理并显示可使用新主密码解锁的反馈

#### Scenario: An initialized vault is protected from replacement
- **WHEN** 已有保险库的用户打开解锁界面或已解锁工作区
- **THEN** 恢复入口不可用于替换现有保险库，导出和轮换仅在解锁后可用
