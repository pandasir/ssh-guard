# Spec Delta

## ADDED Requirements

### Requirement: Host routing mode selection and interactive PTY bastion auto-login
应用 SHALL 为每台主机支持显式路由模式 `route_mode`（`tcp_jump`、`pty_jump` 或 `proxy_command`，默认为 `tcp_jump`）。在 `pty_jump` 模式下，应用 SHALL 先通过已验证的跳板机建立交互式 PTY 会话，并按声明式 Expect/Send 步骤自动完成堡垒机交互，内置 JumpServer 直连、菜单选号与二级 `ssh` 模板。

#### Scenario: Interactive PTY bastion logs into target shell automatically
- **WHEN** 用户连接配置为 `pty_jump` 模式且包含有效 Expect/Send 步骤与内置模板的主机，且跳板机通过身份验证与 TOFU 校验
- **THEN** 应用按顺序匹配远端提示符并发送目标标识或从已解锁保险库按需解密的二级凭据/TOTP，在匹配目标 Shell 提示符后交付可交互终端，并立即清零临时明文凭据缓冲区

#### Scenario: PTY auto-login times out or prompt mismatches
- **WHEN** `pty_jump` 自动交互过程中发生提示符不匹配、步骤超时或远端拒绝二级认证
- **THEN** 应用中止自动脚本、清零临时明文凭据，并安全回退为人工接管当前跳板机 PTY 会话，同时向用户展示失败步骤与原因

#### Scenario: Existing hosts preserve TCP jump routing on upgrade
- **WHEN** 应用升级并加载存量数据库中的主机记录
- **THEN** 存量主机默认保持 `route_mode = tcp_jump`，既有直连与多跳 TCP 转发行为不变

### Requirement: In-memory jump connection multiplexing pool
应用 SHALL 在进程内维护纯内存、按跳板主机与路由指纹索引的引用计数 SSH 连接池（不创建本地控制 Socket 文件）。当多个目标会话共享同一已建立跳板通道时，应用 SHALL 复用该跳板连接发起后续拨号以减少重复 2FA/OTP 认证。

#### Scenario: Subsequent targets reuse pooled 2FA jump connection
- **WHEN** 用户通过同一 2FA 跳板机连续打开第 2 至第 N 个内网目标会话，且该跳板连接仍存活
- **THEN** 应用复用连接池中的既有跳板客户端建立目标通道，无需重新输入跳板机 OTP，并递增该池项引用计数

#### Scenario: Idle pooled jump closes after grace period
- **WHEN** 复用同一跳板连接的所有子会话全部关闭，且在空闲宽限期（默认 60 秒）内无新会话复用
- **THEN** 应用自动关闭并移除该池化跳板连接，释放对应网络与协程资源

#### Scenario: Broken pooled jump is evicted and vault lock drains pool immediately
- **WHEN** 池化跳板连接发生远端断连或心跳失效，或用户触发手动/自动锁库或退出应用
- **THEN** 断连时应用立即剔除失效池项并提示重连；锁库或退出时应用立即关闭所有池化连接并将连接池计数归零

### Requirement: Controlled ProxyCommand first-hop stdio transport
应用 SHALL 支持在 `proxy_command` 模式下通过外部 CLI 进程的标准输入输出建立首跳 SSH 传输，以接入 AWS SSM、Cloudflare Tunnel、Teleport 等零信任网关，并支持在该传输上运行完整 SSH 终端与 SFTP 会话。应用 SHALL 严格采用显式可执行路径与参数数组启动子进程，禁止通过 Shell 拼接执行，且仅允许 `%h`、`%p`、`%r` 安全占位符替换。

#### Scenario: Controlled ProxyCommand establishes SSH and SFTP over stdio
- **WHEN** 用户为 `proxy_command` 主机配置合法的外部可执行程序与参数数组（含 `%h`/`%p`/`%r` 占位符）并发起连接
- **THEN** 应用仅对允许占位符做参数替换、直接以参数数组启动子进程并在其 stdio 上完成 SSH 握手、TOFU 校验、终端交互及 SFTP 操作

#### Scenario: Unsafe command configuration is rejected and child process exits on teardown
- **WHEN** 配置包含空可执行路径、不支持的占位符，或活跃会话关闭、断线、取消握手或锁库
- **THEN** 非法配置在启动前即被拒绝；会话结束或锁库时应用立即终止并回收对应子进程，不残留僵尸进程

### Requirement: Hop-by-hop jump chain diagnostics
应用 SHALL 提供逐跳链路诊断能力，按路由顺序对每一跳与目标端点依次检测 DNS 解析、TCP 连通、SSH 握手、TOFU 主机指纹状态及 `direct-tcpip` 转发能力，并逐跳输出结构化结果。

#### Scenario: Diagnostics detect disabled TCP forwarding on a jump host
- **WHEN** 用户对跳板链路执行诊断，且某一跳板机因禁用 `AllowTcpForwarding` 返回 `administratively prohibited`（或等价转发拒绝）
- **THEN** 诊断结果精准标注该失败跳点与禁用 TCP 转发原因，并提示该跳板机不适用于纯 TCP 隧道转发而建议切换为交互式 PTY 跳板模式

#### Scenario: Diagnostics cancel cleanly on close or vault lock
- **WHEN** 诊断正在进行中而用户取消诊断、关闭窗口或锁定保险库
- **THEN** 应用立即取消诊断上下文并关闭全部临时测试连接，不留存后台探测协程
