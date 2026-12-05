# ssh-network-routing Specification

## Purpose

支持用户以显式配置访问需要经过跳板或上游代理的 SSH 主机，并在经过主机指纹验证的会话上按需转发 TCP 流量。所有监听都随用户启停和连接状态清理。

## Requirements

### Requirement: Ordered SSH jump host chains
应用 SHALL 允许用户为目标主机选择有序的已保存跳板机链，并为每一跳和目标主机独立完成身份验证、主机密钥校验和错误归因。

#### Scenario: Target connects through multiple trusted jumps
- **WHEN** 用户连接配置了两台跳板机的主机，且每一跳及目标均通过验证
- **THEN** 应用按配置顺序建链，在目标主机启动原有终端与 SFTP 功能，并将终端命令守卫及录像保留在目标会话

#### Scenario: A jump is invalid or unreachable
- **WHEN** 链中存在环、重复端点、目标自身或失效主机引用，或某一跳认证失败、超时或被取消
- **THEN** 应用报告问题所在的跳点，释放此前已建立的连接，不改走直连路径

### Requirement: Explicit upstream proxy selection
应用 SHALL 支持用户为连接首个 SSH 端点显式配置无需认证的 HTTP CONNECT 或 SOCKS5 TCP 代理。应用 SHALL 将代理视为到该端点的传输，并保持 SSH 端点的指纹校验。

#### Scenario: A proxy and a jump chain are configured together
- **WHEN** 用户为多跳连接配置上游代理
- **THEN** 应用使用代理连接第一台跳板机，由 SSH 链连接后续端点

#### Scenario: No proxy is configured or the configured proxy fails
- **WHEN** 用户未配置代理，或配置的代理不可达、拒绝请求或要求认证
- **THEN** 未配置代理的连接按原路径建立并忽略环境代理。已配置代理的连接显示可定位的错误并停止

### Requirement: Explicit session-scoped TCP forwarding
应用 SHALL 在已认证的目标 SSH 会话内支持 `-L` 本地 TCP、`-R` 远程 TCP、`-D` 动态 SOCKS5 CONNECT 转发。每条规则 SHALL 显示监听侧、地址、端口、目标及状态，由用户在当前会话手动启动或停止。应用发起的监听 SHALL 限于该侧的回环地址。

#### Scenario: User starts and stops forwarding
- **WHEN** 用户在活跃会话分别显式启动有效的 `-L`、`-R` 或 `-D` 规则
- **THEN** `-L` 由本机回环监听并从远端连接指定目标，`-R` 请求远端回环监听并从本机连接指定目标，`-D` 由本机回环监听并从远端连接 SOCKS5 请求的 TCP 目标。界面显示实际启用的规则，停止后释放监听和该规则下的活动连接

#### Scenario: Listener is unsafe, unavailable or rejected
- **WHEN** 规则请求通配或非回环监听地址，端口被占用，或 SSH 服务端拒绝远程监听
- **THEN** 该规则显示错误且不启动。已有会话、终端和其他转发规则继续运行

#### Scenario: User reviews access before starting a listener
- **WHEN** 用户准备启动转发
- **THEN** 界面显示监听位置和访问范围。对远程规则，界面说明服务端必须允许并遵守回环绑定。对本地规则，界面说明本机其他进程也可访问回环端口

#### Scenario: No rule is active or the session ends
- **WHEN** 应用冷启动、打开未启动转发的会话、断线、重新连接、关闭标签、删除相关主机、锁库或退出
- **THEN** 应用不自动启动转发，回收受影响规则的监听和活动连接，且不会将转发流量写入终端录像

### Requirement: Configurable SSH keepalive
应用 SHALL 提供主机级可关闭的 SSH KeepAlive 配置，使用 SSH 协议探测已认证传输，每条受控连接最多保留一个未完成探测。

#### Scenario: Direct or multi-hop session is idle
- **WHEN** 用户启用心跳后连接单跳或多跳主机
- **THEN** 应用按所选间隔在各受控 SSH 连接上检查对端仍在应答，收到协议拒绝回复也视为对端在线。连续三个探测间隔均无响应时，应用报告受影响的跳点并回收该会话链和转发

#### Scenario: Heartbeat is disabled
- **WHEN** 用户使用默认配置或关闭该主机心跳
- **THEN** 应用不发送 KeepAlive 探测，并按既有路径处理断开

#### Scenario: Pooled jump host deduplicates keepalive probes and scopes eviction
- **WHEN** 多个活跃会话共享同一池化跳板连接且启用心跳
- **THEN** 应用对该池化跳板连接最多维持一条并行心跳探测链路而非按会话数成倍发送；当该跳板连接连续超时失效时，应用仅剔除该失效池化路由项，不驱逐同一跳板主机通过其他独立路由建立的正常连接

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

#### Scenario: Distinct upstream proxy routes do not share a pooled jump connection
- **WHEN** 两个目标主机共用同一跳板机但配置了不同的首跳上游代理（或一个直连、一个走代理）
- **THEN** 连接池按包含有效上游代理配置的路由指纹分别索引，不会将通过错误代理建立的跳板连接复用到另一目标

#### Scenario: Cancelling a coalesced jump dial does not abort independent waiters
- **WHEN** 两个会话并发请求同一尚未建立的池化跳板连接，且首发起方在拨号完成前被取消
- **THEN** 仍在等待且自身上下文未取消的后续会话不会直接因首发起方取消而失败，而是重新发起或接续拨号以建立跳板连接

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
