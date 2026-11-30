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
