# Changelog

All notable changes to SSH-Guard Desktop are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and each release heading (`## <version>`) is automatically extracted into the
signed in-app update manifest (`update-<target>.json`) during `go tool mygo build`.

## 1.2.0

- 会话录像采用分帧认证加密，支持流式回放、经确认的明文导出、故障恢复与可选保留策略，兼容历史明文录像。
- 高危命令守卫支持自定义规则、主机例外及带审计的单次确认；SFTP 文件操作新增逐项审计、组合筛选和脱敏导出。
- 共享 SSH 密钥可附带 OpenSSH 用户证书；离线备份保留证书配对。通过本机 Agent 的硬件身份签名显示等待状态并支持取消。

## 1.1.0

- 全场景跳板机与堡垒机登录体系：支持禁用 `AllowTcpForwarding` 的交互式 PTY 跳板（含 JumpServer 等模板、二次密文与 TOTP）、`ProxyCommand` 零信任网关接入（如 AWS SSM / Cloudflared / Teleport）、跳板连接复用池与路由诊断
- 跳板机快捷工作流：支持将主机标记为跳板机角色、筛选查看其下属目标主机，以及免建卡片的「临时直连」弹窗
- 侧边栏主机列表重构：改为可折叠分组 + 紧凑双行列表，支持状态圆点与图标徽章（守卫/认证/跳板/活跃会话）、双击或悬停 `▶` 快速连接、右键及 `⋯` 操作菜单

## 1.0.1

- 主机管理：支持分组与多标签组织、侧栏组合筛选，以及 OpenSSH Config 导入预览（`Host`、`HostName`、`User`、`Port`、`IdentityFile` 与可解析的 `ProxyJump`）
- 凭据与企业认证：新增可多主机引用的加密 SSH 密钥库、本机 SSH Agent（Unix socket、Windows OpenSSH 命名管道与 Pageant）以及服务端驱动的 Keyboard-Interactive 多轮认证
- 内网连通：支持多跳跳板、按主机配置的 HTTP CONNECT / SOCKS5 上游代理与 SSH KeepAlive，以及会话内手动启停的 `-L` / `-R` / `-D` TCP 转发（默认零监听）
- SFTP 文件管理：补齐多文件与目录递归批量上传下载、远程普通文件二次确认删除与八进制权限修改
- 保险库迁移：新增带独立备份密码的离线加密导出、向全新数据目录恢复，以及事务式更换主密码
- 新增 Linux amd64 / arm64 原生桌面归档，并在 Ubuntu 24.04 X11 上完成双架构启动冒烟验证
- 修复 SFTP 批量列表移除非末尾项的越界 panic、锁库/退出与保险库异步操作的 KEK 清零竞态、新增弹窗未让渡终端焦点、编辑内联私钥残留旧口令密文、OpenSSH 含 `/` 的 Host 别名漏匹配 `Host *`、SFTP 批量规划同名目录冲突未阻断子项等问题
- 打磨主机表单分栏、侧栏筛选条与主机卡片、端口转发面板、SFTP 批量与权限弹窗、密钥库/导入/保险库弹窗的布局与状态反馈

## 1.0.0

- SFTP 由底部固定条改为可拖拽调整宽度的右侧抽屉（双击分割线复位），不再压缩终端纵向行数
- 新增可点击路径面包屑与直接输入路径跳转、返回上级/`~`/刷新、目录内即时过滤、隐藏文件开关与名称/大小/修改时间排序（目录置顶）
- 文件列表改为虚拟滚动，支持双击进入目录、`Enter`/`Backspace` 键盘导航、悬停快捷操作与右键菜单
- 支持从系统文件管理器直接拖入单个文件上传、仅在覆盖已有文件时弹出确认、底部可视化进度与一键取消
- 新增远程新建文件夹与非覆盖重命名，并保留私有 `0600` 暂存、原子发布与「结果未知」提示等安全边界

## 0.9.0

- 升级高危命令防误操作守卫：重写终端行编辑状态机（支持方向键、Home/End、Ctrl+A/E/K/U/W、Bracketed Paste 与 Tab 补全保守校验，修复 SS3 方向键残留字符问题）
- 引入轻量级 Shell 语法分析器：覆盖长参数、`~`/`$HOME`、`cd` 上下文、`sudo`/`env`/`bash -c`/`eval` 包装、`find -delete`、`mv`、`wipefs`、`systemctl reboot`、`nft flush ruleset` 与多行 heredoc
- 新增全屏切屏感知（`ESC[?1049h/l`）：在 `vim`、`less`、`top` 等全屏程序中自动暂停守卫避免误拦；多行粘贴命中时先安全转发前置正常命令再阻断高危行

## 0.8.0

- 全新深海暗夜原生桌面端视觉重构：升级午夜蓝主画布、高光渐变按钮、细描边层次与静态 SVG 矢量图标体系
- 重构主机侧边栏卡片（默认 22 端口精简展示、指纹矢量图标、认证方式徽章）与底部 4 栏纵向图标导航栏（录像、审计、数据目录、锁定）
- 重绘空态工作区 Hero 视图（径向深蓝光晕背景、毛玻璃质感 `>_` 终端徽标与发光主操作按钮），并统一解锁页及全部原生弹窗视觉风格

## 0.7.0

- 新增「关于 SSH-Guard」内嵌手动检查更新、Ed25519 签名校验与 bsdiff 增量在线更新（macOS `.app` 与 Windows NSIS 安装版支持一键下载验签并安全重启）
- 新增原生菜单栏「检查更新...」快捷入口（锁屏与解锁态均可使用，零后台静默联网，自动走系统代理 / `HTTPS_PROXY`）
- Windows 单文件便携版及只读安装目录自动降级为检查版本提示与更新日志，并支持一键跳转 GitHub Releases 下载
- 重启更新前自动提示活跃终端会话数量，并先执行安全关闭会话、清零内存 KEK 与关闭数据库流程

## 0.6.0

- 新增跨平台原生应用菜单栏（macOS 应用/会话/编辑/终端/视图/安全/窗口/帮助，Windows/Linux 暗色原生菜单与无冲突快捷键）
- 新增菜单驱动的清屏、清除回滚历史、终端字号缩放（10pt–28pt）、侧边栏显隐切换与原生「关于 SSH-Guard」弹窗

## 0.5.0

- 新增本地登录 Shell 多标签终端，支持独立编号、Shell 标题同步与退出后原地重启
- 优化无头测试与退出阶段 `uiMu` 同步，修复关闭竞态

## 0.4.0

- 迁移至纯 Go 原生桌面架构（MyGo + Ghostty `libghostty-vt`，零 WebView、零本地监听端口）
- 引入 28 MiB 稳态内存预算、懒加载终端引擎与 Windows 离线单文件绿色版

## 0.3.0

- 优化多标签 SSH 生命周期与终端行号/时间戳稳定性

## 0.2.0

- 新增多标签 SSH 会话支持

## 0.1.0

- 首个跨平台发布版本，支持零信任信封加密保险库、TOFU/MITM 校验、高危命令守卫与 `.cast` 会话录像
