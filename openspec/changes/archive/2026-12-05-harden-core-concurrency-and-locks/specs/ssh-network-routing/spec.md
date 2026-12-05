# Spec Delta

## MODIFIED Requirements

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
