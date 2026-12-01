# Tasks

## 1. 数据模型迁移与保险库生命周期扩展

- [x] 1.1 在 `internal/store/migrations.go` 追加 `user_version = 7` 迁移，为 `hosts` 表增加 `route_mode`、`is_bastion`、`forward_agent`、`pty_jump_config`、`proxy_cmd_bin`、`proxy_cmd_args` 及信封加密字段 `enc_pty_secret_*` / `enc_pty_totp_*`，并在 `internal/store/store_test.go` 验证旧版本库升级后存量主机默认保持 `route_mode='tcp_jump'`、`is_bastion=0`、`forward_agent=0`
- [x] 1.2 在 `internal/store/store.go` 与 `internal/store/host_route.go` 扩展 `Host` 结构体、CRUD 读写及路由校验，并补充单元测试验证新字段的持久化与编辑留空保留既有密文语义
- [x] 1.3 更新 `internal/store/vault_backup.go`、`internal/store/vault_restore.go` 与 `internal/store/vault_rotate.go`，将新增路由字段及 `enc_pty_secret_*` / `enc_pty_totp_*` 纳入离线加密导出/恢复与主密码原子轮换，并通过 `go test -race ./internal/store/...` 验证备份往返、旧备份兼容与轮换后新旧主密码行为

## 2. 进程内跳板连接复用池（Jump Multiplexing）

- [x] 2.1 新建 `internal/sshproxy/jump_pool.go`，实现按 `(hostID, routeHash)` 索引的纯内存引用计数 `*ssh.Client` 复用池（含并发 `inFlight` 去重、默认 60s 空闲宽限期自动关闭、断连自动剔除与 `DrainAll()` 立即释放），并编写 `jump_pool_test.go` 在 `-race` 下验证 5 并发/顺序会话仅触发 1 次 2FA 拨号、空闲回收、断连剔除与 `DrainAll` 归零
- [x] 2.2 在 `internal/sshproxy/route.go` 与 `internal/sshproxy/session.go` 接入 `BridgeConfig.JumpPool`，使 `LiveSession` 仅在关闭时释放跳板池引用而不提前断开复用跳板，并通过 `go test -race ./internal/sshproxy -run TestJumpPool` 验证多目标共享同一跳板及关标签无泄露

## 3. 交互式 PTY 跳板机与堡垒机自动登录（`pty_jump`）

- [x] 3.1 新建 `internal/sshproxy/pty_jump.go`，实现声明式 Expect/Send 步骤校验与状态机、RFC 6238 TOTP 生成器及 3 套内置模板（JumpServer 直连、菜单选号、二级 `ssh`），并编写 `pty_jump_test.go` 验证模板匹配、超时/失配安全回退人工接管及敏感缓冲 `Zeroize`
- [x] 3.2 在 `internal/sshproxy/session.go` 为 `LiveSession` 增加 `recordingActive` 与 `guardActive` 门禁，使 `pty_jump` 自动登录期间暂停写入 `.cast` 录像并延后激活 `CommandGuard`，待匹配目标提示符或回退人工接管后再启用；通过单测验证 `.cast` 文件零明文密码/OTP 落盘

## 4. 受控 `ProxyCommand` 零信任网关首跳传输

- [x] 4.1 新建 `internal/sshproxy/proxy_cmd.go`（含 Unix 进程组与 Windows 跨平台子进程终止逻辑），实现显式 `(bin, args)` 参数数组校验、仅允许 `%h`/`%p`/`%r`/`%%` 的安全替换与 `net.Conn` stdio 适配器，严禁 `sh -c` 拼接；编写 `proxy_cmd_test.go` 验证非法占位符拒绝、SSH 与 SFTP 端到端通信及关闭/取消/锁库时零僵尸子进程
- [x] 4.2 在 `internal/sshproxy/route.go` 与 `internal/sshproxy/upstream_proxy.go` 集成 `route_mode = proxy_command` 首跳传输路径，并验证 `ProxyCommand` 与既有 TOFU/MITM 校验、KeepAlive 及端口转发协同工作

## 5. 显式 Agent Forwarding 与逐跳链路诊断

- [x] 5.1 在 `internal/sshproxy/local_agent.go` 与 `internal/sshproxy/session.go` 实现默认关闭的主机级 `forward_agent`，确保仅在目标主机通过 TOFU/MITM 校验后挂载 `agent.ForwardToAgent`、写入 `AGENT_FWD` 审计日志并在断连/锁库时关闭本机 Agent 通道；补充单测验证未开启与 TOFU 失败主机绝不暴露本机 Agent
- [x] 5.2 新建 `internal/sshproxy/route_diag.go`，实现无副作用逐跳诊断（DNS / TCP / SSH 握手 / 只读 TOFU 状态 / `direct-tcpip` 探测），精准识别 `administratively prohibited` 并支持上下文取消即时回收连接；编写 `route_diag_test.go` 覆盖正常多跳、禁用 TCP 转发检测与中途取消清理

## 6. 原生桌面 UI：跳板机视角、快速直连与诊断交互

- [x] 6.1 扩展 `internal/desktopui/host_modal.go` 与 `internal/desktopui/jump_chain.go`，新增 `route_mode` 切换、`is_bastion` 开关、带风险提示的 `forward_agent` 开关、`pty_jump` 模板/步骤表单、`proxy_command` 命令与参数数组表单，以及「测试跳板链路」弹窗（检测到禁用 TCP 转发时提供一键切换 `pty_jump`），并在 `desktopui_test.go` 验证表单校验顺序（保留已粘贴凭据）与模式切换
- [x] 6.2 扩展 `internal/desktopui/sidebar.go` 支持跳板机标识徽章与按跳板机筛选/展开其下属目标主机视图，并补充 UI 测试验证筛选与一键重置
- [x] 6.3 新建 `internal/desktopui/quick_jump_modal.go` 并接入 `sidebar.go`、`workspace.go` 与 `session_tab.go`，支持通过跳板机输入临时 `user@ip[:port]` 与认证方式快速开标签（不污染主机列表、保留临时 TOFU/CommandGuard/`.cast`、关闭后零残留临时密码）及一键「保存为主机」，并编写单元测试覆盖临时直连与保存为主机流程
- [x] 6.4 更新 `internal/desktopui/app.go`，持有并注入 `JumpPool`，将临时直连弹窗与链路诊断弹窗纳入 `hasBlockingModal` 与 `terminalShouldAutoFocus`，在 `LockVault` 与 `Shutdown` 中先取消异步诊断、清零临时直连凭据、调用 `JumpPool.DrainAll()` 并关闭所有标签再清零 KEK；补充竞态与焦点隔离单测

## 7. 跨模块集成验收与工程红线门禁

- [x] 7.1 运行 `go test -race ./...` 确认全仓库零竞态、零失败
- [x] 7.2 运行 `go tool mygo vet .` 与 `go test -v ./internal/desktopui -run TestMem` 确认静态检查通过且符合 `GOMEMLIMIT=28 MiB` 内存预算及无协程/子进程泄露
