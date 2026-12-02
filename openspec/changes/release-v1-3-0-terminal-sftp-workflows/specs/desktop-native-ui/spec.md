# 原生桌面交互增量规格

## ADDED Requirements

### Requirement: Find in the active terminal pane
应用 SHALL 在已解锁的终端工作区提供原生搜索，范围为活动窗格的当前屏幕及可用回滚历史，支持区分大小写、忽略大小写和正则。搜索 SHALL 使用已有的有界回滚数据，无完整历史副本。

#### Scenario: Search, navigate and return focus
- **WHEN** 用户在 SSH 或本地终端使用 macOS 的 Cmd+F、Windows/Linux 的 Ctrl+F 或终端菜单打开搜索
- **THEN** 输入焦点留在浮动搜索条，命中被高亮并显示当前项与总数，上下跳转可定位匹配结果。无结果或正则无效时界面给出明确状态。Esc 清除搜索并在没有阻塞弹窗时归还终端焦点

#### Scenario: Search is cleared when its terminal scope changes
- **WHEN** 用户切换标签或活动窗格、关闭或重连源终端，或保险库锁定
- **THEN** 查询、计数和高亮立即清除，晚到的结果不会恢复旧状态或在其他终端显示

#### Scenario: Full-buffer search meets the latency target
- **WHEN** 在发布验收记录的参考机器上使用固定的 UTF-8 输出夹具，分别搜索满 256 KiB 回滚历史
- **THEN** 三种模式代表性命中和未命中查询的扫描完成时间 p95 各低于 15 ms，且搜索期间无完整历史文本副本

### Requirement: Independent SSH panes in a terminal tab
应用 SHALL 在 SSH 标签中支持水平和垂直分屏，单标签最多四个窗格。每个窗格 SHALL 有独立的 SSH 会话、输入、焦点和生命周期，并持有独立的有界回滚、守卫、录像及 SFTP 状态。

#### Scenario: Split into the same host or another host
- **WHEN** 用户将活动 SSH 窗格分屏并选择相同或不同主机
- **THEN** 原窗格继续运行，新窗格独立连接并遵循目标认证、信任和审计规则。符合现有复用条件时共享跳板传输中的已认证连接。达到四个窗格后，分屏入口禁用

#### Scenario: Window actions and prompts stay scoped to the pane
- **WHEN** 用户切换活动窗格，或一个窗格产生认证、主机信任或守卫请求
- **THEN** 输入、清屏、重连、端口转发及 SFTP 作用于各自绑定的窗格。提示标识原窗格及目标主机，重新选择活动窗格不会改写既有请求的目标

#### Scenario: Pane and workspace cleanup are isolated
- **WHEN** 用户关闭一个窗格、关闭标签、删除相关主机、锁库或退出
- **THEN** 应用结束对应范围的握手、会话、转发、SFTP 与录像，释放终端实例并丢弃迟到回调。关闭单窗格保留同标签的其他窗格，关闭最后一个窗格移除标签。四窗格长期运行及反复关闭通过内存和竞态回归

### Requirement: Offline snippet management and insertion
应用 SHALL 提供快捷键和原生入口来管理、检索和应用离线 Snippets，支持标题、标签及可选主机或分组关联。命令只在已解锁且目标窗格有效的流程中读取。

#### Scenario: Insert or execute a snippet in the selected SSH pane
- **WHEN** 用户在已连接的 SSH 窗格通过面板选择当前上下文可用的片段和操作
- **THEN** 应用显示目标，并由该会话的命令守卫处理。填入模式等待手动提交，执行模式在守卫许可后提交。取消、切窗格、断连、重连或锁库使尚未提交的操作与确认失效

#### Scenario: Snippet inputs remain isolated
- **WHEN** 用户打开或关闭 Snippets 面板、编辑命令或等待单次确认
- **THEN** 终端对面板及提示让渡焦点，片段明文和待确认数据在相应流程结束或锁库时清除，旧回调不得重新显示内容或提交命令

### Requirement: Native quick-unlock enrollment and fallback
应用 SHALL 在支持并已设置系统生物识别的设备上提供默认关闭的快捷解锁。开启须由用户显式选择、重新验证主密码并完成系统验证。主密码解锁入口 SHALL 始终可用。

#### Scenario: Unlock via explicit native verification
- **WHEN** 用户在锁库界面主动选择已启用的 Touch ID 或 Windows Hello，并在有效期内通过系统验证
- **THEN** 应用解锁并沿用现有工作区和自动锁库流程。凭证失败、取消、硬件或平台不可用、轮换后失效或超出有效期时显示主密码流程，迟到的成功结果不会解锁

### Requirement: Focus and cleanup for terminal productivity tools
应用 SHALL 将搜索、Snippets 和 SFTP 编辑器纳入原生工作区的输入焦点和锁库清理流程。

#### Scenario: Lock or exit while a new interaction is open
- **WHEN** 用户在搜索、Snippets、SFTP 编辑器或相关异步操作存在时锁库或退出
- **THEN** 应用使回调失效，取消并收敛任务，清除查询、命令和文件内容的可控缓冲，然后清零内存中的 KEK

## MODIFIED Requirements

### Requirement: Multi-tab native SSH terminal workspace with bounded scrollback
The desktop application SHALL support opening multiple concurrent SSH sessions (including multiple tabs or panes to the same host) in native terminal views with bounded per-session scrollback memory, non-blinking default cursors for idle framebuffer reclamation, on-demand native terminal engine loading, and explicit omission of the Web edition's left timestamp/line-number gutter.

#### Scenario: Opening a host creates a tab with immediate connection feedback and bounded memory
- **WHEN** the user connects to a host from the sidebar
- **THEN** a new terminal tab is created and activated immediately, displays connection status inside the terminal, configures a bounded per-terminal scrollback limit (default 256 KiB) and non-blinking default cursor, buffers output through a bounded self-shrinking stream, and attaches to the live SSH session upon handshake completion

#### Scenario: Closing a tab releases native terminal emulator resources
- **WHEN** the user closes a terminal tab or disconnects one of its SSH sessions
- **THEN** the affected SSH sessions are closed and their native terminal emulator instances are explicitly disposed so native off-heap scrollback memory is released

#### Scenario: Native desktop terminal omits the left timestamp and line-number gutter
- **WHEN** a user views an active SSH session in the native desktop application
- **THEN** the terminal canvas fills the tab workspace without rendering the Web edition's left timestamp/line-number gutter

#### Scenario: Idle terminal session stops periodic redraws to allow framebuffer reclamation
- **WHEN** an active terminal tab has keyboard focus and receives no input or remote output for more than 2 seconds
- **THEN** the terminal does not trigger periodic cursor-blink redraws, allowing the native rendering host to become idle and reclaim transient framebuffers and text shaping caches

#### Scenario: Native terminal library loads lazily on first terminal or replay use
- **WHEN** the desktop application launches into the vault lock screen or unlocked host inventory before opening any terminal tab or recording replay
- **THEN** the native terminal dynamic library is not loaded until the user first connects to a host or starts a session replay

### Requirement: Cross-platform native application menu bar with consistent dark chrome
The desktop application SHALL register a native OS application menu bar exposing common session, editing, terminal, view, security, and help actions with platform-appropriate structure and platform-aware keyboard shortcuts, and SHALL enforce dark native window and menu appearance across desktop platforms.

#### Scenario: Application launches with platform-appropriate native menu bar and dark chrome
- **WHEN** the user launches SSH-Guard Desktop on macOS, Windows, or Linux
- **THEN** the application installs a native OS menu bar tailored to the platform (including the macOS application and Window menus on macOS, and placing Quit under Session and About under Help on Windows/Linux), and sets application-level dark appearance so Windows title bars, menu bars, and popup menus match the dark workspace regardless of the OS light/dark setting

#### Scenario: Custom menu shortcuts avoid colliding with interactive terminal control keys
- **WHEN** the user works inside an active SSH or local terminal tab on Windows or Linux
- **THEN** standard terminal control sequences (such as `Ctrl+C`, `Ctrl+W`, `Ctrl+R`, `Ctrl+K`, and `Ctrl+B`) continue to reach the terminal session rather than being intercepted by custom application menu shortcuts, while custom menu actions use `Cmd`-based shortcuts on macOS and `Ctrl+Shift` / `Ctrl+Alt`-based shortcuts on Windows and Linux. `Ctrl+F` is reserved for finding text in an active terminal workspace when the application can open the find bar

### Requirement: Native command guard policy and per-tab confirmation
应用 SHALL 提供内置动作配置、自定义正则规则新增编辑删除、按主机白名单配置及原生单次确认。保存时 SHALL 校验正则及大小限制，并为当前窗格的待确认命令让渡终端焦点。

#### Scenario: Guard configuration is validated and takes effect on reconnect
- **WHEN** 用户保存规则或主机白名单
- **THEN** 应用拒绝无效或超限规则并保留原配置，成功保存的策略用于该主机下次连接。现有连接继续使用建立时的策略

#### Scenario: Pending confirmation belongs to the originating tab
- **WHEN** 命令触发确认，用户查看提示、切换标签或活动窗格
- **THEN** 提示在原标签和窗格以不可执行的文本展示解析后的完整命令和命中规则。其他标签或窗格可继续交互，切回后仅可操作仍有效的请求。Snippets 尚未提交的操作与确认按其窗格切换规则失效，取消或超时在合适时归还原窗格焦点
