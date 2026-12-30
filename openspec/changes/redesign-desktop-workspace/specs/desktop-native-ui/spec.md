# Spec Delta

## ADDED Requirements

### Requirement: Session tree navigation and stable group identity
桌面工作区 SHALL 以左侧「会话 / 主机」分段导航承载原有终端标签和主机列表。每个顶层会话代表一个逻辑标签，树中子项代表该标签内实际存在的窗格。

#### Scenario: Open and traverse sessions
- **WHEN** 用户新建 SSH 或本地终端，或用原有按序号、上一标签和下一标签的快捷键切换
- **THEN** 应用激活对应顶层会话，侧栏可见时切至会话视图并定位当前项。数字快捷键按当前顶层顺序计算，重新选中分屏组恢复其最近的有效窗格。用户手动隐藏侧栏时可从顶栏选择会话及窗格

#### Scenario: Same-host panes and repeated independent sessions
- **WHEN** 用户在同一主机上建立多个独立标签，再将其中一个拆成左、右上、右下三个窗格
- **THEN** 同机分屏父项显示一次主机名，子项按真实位置排列并可独立聚焦。重复标签使用稳定序号区分，关闭其他标签后存活会话的序号保持稳定。关闭按钮在选中或悬停时出现，明确区分关闭单窗格与整组

#### Scenario: Mixed hosts and background status
- **WHEN** 同组窗格连接不同主机，用户更换焦点、放大、还原或关闭其中一个窗格
- **THEN** 父项以布局图标表示组，子项标明各自主机及位置。目标、环境提示与文件栏随活动窗格切换。待认证、待命令确认和后台任务完成状态归属来源窗格，折叠时在父项汇总，完成点在对应窗格获焦时清除

### Requirement: Compact toolbar and workspace entry states
工作区 SHALL 采用单行 40 pt 工具栏，承载新建、命令面板及适用的会话操作。会话树承担标签导航，工作区只保留一个顶部操作行。侧栏底部保留直接锁定入口和包含录像、审计、数据目录及偏好设置的菜单。

#### Scenario: Empty inventory and last session closed
- **WHEN** 用户解锁后尚无会话或关闭最后一个会话
- **THEN** 侧栏可见时显示「主机」。已有主机时空工作区提供「连接主机」与「本地终端」，空库时提供「添加主机」与「导入 OpenSSH 配置」。顶栏新建菜单始终能创建本地终端，空工作区隐藏会话专属操作和装饰性引导图文

#### Scenario: Toolbar prioritizes actionable state
- **WHEN** 用户在本地终端、已连接 SSH、临时连接、异常断开或重连中的会话间切换，或缩窄窗口
- **THEN** 工具栏按当前窗格提供适用的分屏、文件、转发、片段、另存主机、重连、取消重连或重启操作。活动转发数、录制暂停和待处理状态在发生时可见，低频操作可从菜单访问。最小窗口下控件可达，工具栏保持单行

### Requirement: Active pane identity and synchronized input scope
工作区 SHALL 从活动窗格确定当前主机和环境。会话树与工具栏选择器分担唯一的活动目标展示位，单独标记键盘焦点与同步输入范围。

#### Scenario: Active row leaves the viewport
- **WHEN** 会话树收起、切到主机、活动分支折叠，或活动项及其必要的上级身份滚出可视区
- **THEN** 顶栏选择器补齐不可见的活动主机名或本地序号、必要的重复会话编号、同名端点区分字段及分屏位置。若同机父项仍可见则只补窗格位置。活动身份在树中完整可见时，选择器收回重复文字。环境标签决定的 2 px 顶线及导航提示始终对应实际目标

#### Scenario: Broadcast while zoomed or partially disconnected
- **WHEN** 同组多个 SSH 窗格开启同步输入，用户放大其中一个、切换焦点或有成员断连
- **THEN** 顶栏持续显示「同步输入」及当前在线目标数，包含被放大视图遮住的目标，可展开核对成员。多行粘贴确认展示对应范围。每个接收窗格独立执行守卫和录制策略，其他会话组隔离。仅余一个窗格时自动退出同步

#### Scenario: Broadcast recipients change during paste confirmation
- **WHEN** 同步粘贴确认期间有接收窗格断开、重连或被替换，即使在线数量相同
- **THEN** 原确认失效，丢弃暂存粘贴内容，用户可在核对当前范围后重新发起粘贴

#### Scenario: Focus moves to a tool
- **WHEN** 文件列表、命令面板或搜索输入框取得键盘焦点
- **THEN** 当前会话仍可识别，焦点提示转到实际控件，操作工具的按键只交给该控件。返回终端后焦点明确落在目标窗格

### Requirement: Command palette selection and keyboard ownership
用户 SHALL 能从工具栏、原生菜单或 `Cmd+K`（Windows/Linux 为 `Ctrl+Shift+K`）打开命令面板，用中英文检索会话、窗格、主机和可用操作。菜单、窗口快捷键与按钮 SHALL 遵循同一焦点和可用性规则。

#### Scenario: Switch versus connect
- **WHEN** 搜索同时命中某台主机的已打开窗格及保存项
- **THEN** 默认选中「切换」结果，各窗格以位置或序号区分。方向键选择、回车执行一次，切换只聚焦目标。选择独立的「新建连接」结果才创建额外连接。目标失效后刷新结果，禁止将原选择转交给其他项

#### Scenario: Escape restores the initiator
- **WHEN** 用户从终端、主机搜索框或空闲文件列表打开面板并按 `Esc` 取消
- **THEN** 焦点返回仍有效的原控件。若来源已关闭，焦点落到可用的活动窗格或空工作区，锁库后只允许锁屏接收输入

#### Scenario: Modal and shortcut precedence
- **WHEN** 认证、指纹、命令守卫、粘贴、文件覆盖确认或文件编辑器正在占用输入
- **THEN** 命令面板和关闭后台窗格或整组的操作在菜单与快捷键上同时受阻。返回普通工作区后一次关闭按键只产生一次对应操作，终端控制键按原平台规则送达终端

## MODIFIED Requirements

### Requirement: Zero-WebView native desktop application shell
The desktop edition SHALL render the vault, session and host sidebar, terminal workspace, host editor, TOFU/MITM alerts, audit logs and recording replay with native controls and a platform-adaptive rendering backend. It SHALL launch no embedded WebView and expose no built-in HTTP/WebSocket service. Any local TCP listener opened by the app SHALL be a user-started SSH forwarding listener bound to loopback.

#### Scenario: Cold launch operates without WebView or local listening ports
- **WHEN** the user launches the SSH-Guard desktop application
- **THEN** the application opens a native window directly in-process using the platform-appropriate rendering backend (low-memory CPU rasterization with native OS blitting by default on Windows, and native GPU rendering on macOS), starts zero WebView child processes, and binds zero local TCP ports

#### Scenario: Windows rendering backend defaults to low-memory CPU mode with GPU opt-in
- **WHEN** the desktop application starts on Windows with `MYGO_GPU` unset
- **THEN** the application defaults to `MYGO_GPU=0` so Direct3D/DXGI GPU drivers are not loaded, honors an explicit `MYGO_GPU=1` override when users opt into GPU rendering, and reports the active rendering mode in the About dialog and keeps runtime metadata out of workspace controls

### Requirement: Local login-shell tabs in the native terminal workspace
While the vault is unlocked, the desktop workspace SHALL allow the user to open
multiple concurrent local login-shell tabs rendered by the native terminal engine
without selecting or creating an SSH host. Local tabs SHALL remain outside the
SSH connection, TOFU, command-guard, audit, and recording flows.

#### Scenario: Opening local terminals starts independent numbered shell tabs
- **WHEN** the user activates the local terminal creation action from the empty workspace, the new-session menu in the toolbar or the native Session menu
- **THEN** a new active tab opens with a stable sequential label (such as `本地终端 #1`, `本地终端 #2`), reflects shell title updates in that session’s details, runs the user's local login shell in an independent pseudo-terminal, and performs no SSH dial, TOFU check, command-guard setup, audit write, or `.cast` recording creation

#### Scenario: Local shell exit is reported with in-place restart without disturbing SSH tabs
- **WHEN** a local login shell exits or fails to start
- **THEN** the affected local tab reports the exit or startup status on its session row or active selector, offers in-place restart in the active toolbar and a close action, and leaves all other local and SSH session tabs connected and unchanged

#### Scenario: Closing a local terminal tab releases its shell resources
- **WHEN** the user closes a local terminal tab
- **THEN** the local shell process and its pseudo-terminal are terminated and
  released without producing an SSH disconnect audit entry

#### Scenario: Vault lock and application exit close local terminal tabs
- **WHEN** the vault locks automatically or manually, or the application exits
- **THEN** every local terminal tab and its shell process are closed together
  with the SSH sessions before the vault key is wiped

### Requirement: Native audit log viewer, recording browser, data directory reveal, and streaming replay
The desktop application SHALL provide native tabular views for audit logs and session recordings, a sidebar menu action to reveal the local data directory in the OS file manager, and a native read-only streaming player for encrypted recordings and legacy `.cast` files. Playback SHALL be available only while the vault is unlocked.

#### Scenario: Viewing audit logs and recordings renders native virtualized tables
- **WHEN** the user opens the audit logs or recordings view
- **THEN** the desktop app queries the local SQLite store and renders severity-coded audit logs (newest first) or recorded sessions with size and timestamp in native tables

#### Scenario: Native streaming playback honors recording dimensions, pause, and speed controls
- **WHEN** the unlocked user starts playback of an encrypted recording or a legacy `.cast` session
- **THEN** the desktop app opens a read-only non-blinking native terminal sized to the asciinema header's `width` and `height`, streams output events incrementally according to elapsed timestamps with throttled progress-label updates, and supports pause/resume, playback speed selection (`1x`, `2x`, `4x`), progress display, and clean resource disposal with OS memory reclamation on close

#### Scenario: Opening data directory launches native OS file manager
- **WHEN** the user chooses the data directory action from the sidebar footer menu
- **THEN** the desktop app ensures the configured data directory exists and reveals it in macOS Finder, Windows Explorer, or the Linux desktop file manager

#### Scenario: Lock or shutdown stops replay and rejects stale results
- **WHEN** the vault locks or the app shuts down while a replay is active or paused
- **THEN** the application cancels the replay, releases terminal and recording resources before vault teardown, and ignores late playback updates

### Requirement: Menu-driven terminal clear, font zoom, sidebar toggle, and About dialog
The desktop application SHALL support clearing the active terminal screen and scrollback, adjusting and persisting terminal font size across open and newly created tabs, toggling and persisting the visibility of the unified session and host sidebar, exposing workspace navigation actions in the menu bar without duplicating macOS application-menu items in the Help menu, and viewing application metadata in a native About dialog.

#### Scenario: Clearing screen or scrollback acts on the active terminal tab
- **WHEN** an unlocked user invokes "清屏" or "清除回滚历史" from the Terminal menu with an active terminal tab and no blocking modal open
- **THEN** the active terminal clears its screen or scrollback buffer without disconnecting the session or altering other open tabs

#### Scenario: Terminal font size zoom updates open tabs and persists for new tabs
- **WHEN** an unlocked user invokes zoom in, zoom out, or reset font size from the Terminal menu
- **THEN** the application updates the terminal font size within bounded limits (`10pt` to `28pt`, default `14pt`), applies the updated font size immediately to all open terminal tabs, persists the preference locally, and restores it on subsequent launches

#### Scenario: Toggling host sidebar reclaims workspace width and syncs menu checkmark
- **WHEN** an unlocked user toggles "显示侧边栏" from the View menu or uses `Cmd+B` (macOS) or `Ctrl+Shift+B` (Windows/Linux)
- **THEN** the sidebar hides or restores its last selected view immediately, the workspace reflows, the menu checkmark tracks actual visibility, and the explicitly chosen visibility persists across restarts

#### Scenario: Opening About dialog displays application metadata without unlocking vault
- **WHEN** the user activates "关于 SSH-Guard" from the application menu (macOS) or Help menu (Windows/Linux) in either locked or unlocked state
- **THEN** a native About dialog opens displaying the application version, active rendering backend, OS/architecture platform, configured data directory path, and update controls without duplicating About or Check-for-Updates items in the macOS Help menu

#### Scenario: Sidebar preferences survive upgrades and automatic collapse
- **WHEN** 用户加载旧版界面偏好，或窗口缩窄使文件栏临时挤占侧栏空间
- **THEN** 应用读取原有显隐偏好，缺省侧栏宽度为 212 pt。用户可拖动侧栏并在重启后恢复有效宽度。临时收起只改变实际可见性与菜单勾选，关闭文件栏或空间恢复后按用户最近一次手动选择显示

### Requirement: Structured host modal, scannable sidebar, and discoverable workflows
The desktop application SHALL organize the host editor into three sections (`连接与认证`, `路由与网络`, `分组与备注`), SHALL present single-line host rows under collapsible groups with a filter control beside search, and SHALL expose quick entries to SSH key management and OpenSSH config import.

#### Scenario: Host modal hides contradictory direct-connection flag when jumps exist
- **WHEN** the user configures one or more jump hosts in the `路由与网络` section of the host modal
- **THEN** the modal SHALL hide the direct-connection confirmation checkbox so saving cannot silently discard the jump chain

#### Scenario: Sidebar displays host metadata and filter reset
- **WHEN** hosts have assigned groups, tags, or jump/proxy routes and the user selects a group or tag filter
- **THEN** group headers identify membership, row details expose tags, endpoint, authentication, fingerprint status, recording policy and route, and one reset clears search, group, tag and bastion filters together

#### Scenario: Compact rows distinguish ambiguous hosts and expose actions
- **WHEN** 用户搜索名称、IP 或用户名，或浏览具有相同显示名的主机
- **THEN** 列表组合应用筛选并展开匹配组，同名项直接展示足以区分的用户、地址或端口。待配置项标明原因并禁用连接。行菜单提供编辑、删除与适用的分屏连接操作，双击可连接项新建会话

#### Scenario: Host browsing keeps the active connection
- **WHEN** 用户切到主机视图，单击主机、搜索、折叠分组，再切回会话视图
- **THEN** 浏览期间原窗格继续运行，主机行选中只影响列表。两个视图分别保留滚动位置和展开状态，主机查询及筛选保留至清除或锁库。空结果提供「重置筛选」

### Requirement: Bastion host role and sidebar bastion view
桌面应用 SHALL 允许将主机标记为「跳板机角色（`is_bastion`）」，并在侧边栏提供按跳板机筛选或展开查看其下属目标主机的视图，使用行尾图标标识跳板机，在可通过键盘或指针打开的主机详情中展示路由模式。

#### Scenario: Filtering or expanding a bastion host reveals its downstream targets
- **WHEN** 用户在侧边栏选择某台已标记为跳板机的主机进行筛选或展开
- **THEN** 侧边栏展示以该跳板机为前置跳点的所有已保存目标主机，并支持一键重置筛选条件

### Requirement: Ad-hoc quick-jump modal and one-click save as host
桌面应用 SHALL 在跳板机行菜单与工作区顶栏的新建菜单提供「通过此跳板机临时连接...」弹窗，允许用户输入临时 `user@内网IP[:port]` 并选择认证方式（共享密钥库、本机 Agent 或临时密码）直接开启终端标签，且不污染持久化主机列表，并支持在临时会话内一键「保存为主机」。

#### Scenario: User connects to an unsaved internal IP through a bastion
- **WHEN** 用户从跳板机打开临时连接弹窗，输入有效目标端点与认证信息并提交
- **THEN** 应用立即清零弹窗内的临时密码输入状态、通过该跳板机开启新终端标签、保留临时 TOFU 校验与命令守卫，且不自动向侧边栏主机列表写入记录

#### Scenario: User saves an ad-hoc quick-jump target as a persistent host
- **WHEN** 用户在临时跳板会话中点击「保存为主机」
- **THEN** 应用打开预填该目标端点与前置跳板机关联的主机编辑弹窗，待用户确认后持久化为正式主机条目

### Requirement: Native SSH certificate and hardware signing feedback
应用 SHALL 在共享密钥界面提供 OpenSSH 用户证书导入、查看和移除，并在密钥及连接界面显示证书有效期和到期状态。应用 SHALL 在触发硬件签名的连接标签里显示可取消的等待状态。

#### Scenario: Certificate editing preserves key pairing
- **WHEN** 用户为共享密钥导入证书或替换有证书附带的私钥
- **THEN** 应用检查证书与目标私钥的配对，拒绝不匹配的组合。连接前给出已过期或尚未生效的明确提示，有限有效期显示到期时间和剩余时长

#### Scenario: Hardware signing progress is scoped to its attempt
- **WHEN** OpenSSH Agent 开始请求硬件签名
- **THEN** 原会话在会话树显示等待状态，选中后工具栏提示用户触碰或操作硬件并允许取消，侧栏收起时仍可处理。成功、拒绝和取消均结束等待，旧尝试的回调无法覆盖其他标签或新尝试的状态

### Requirement: Independent SSH panes in a terminal tab
应用 SHALL 在 SSH 标签中支持水平和垂直分屏，单标签最多四个窗格。每个窗格 SHALL 有独立的 SSH 会话、焦点和生命周期，默认独立接收输入，并持有独立的有界回滚、守卫、录像及 SFTP 状态。

#### Scenario: Split into the same host or another host
- **WHEN** 用户将活动 SSH 窗格分屏并选择相同或不同主机
- **THEN** 原窗格继续运行，新窗格独立连接并遵循目标认证、信任和审计规则。符合现有复用条件时共享跳板传输中的已认证连接。达到四个窗格后，分屏入口禁用

#### Scenario: Window actions and prompts stay scoped to the pane
- **WHEN** 用户切换活动窗格，或一个窗格产生认证、主机信任或守卫请求
- **THEN** 普通输入、清屏、重连、端口转发及 SFTP 作用于各自绑定的窗格。只有用户显式开启的同步终端输入可到达同一标签内的其他在线窗格。提示标识原窗格及目标主机，重新选择活动窗格不会改写既有请求的目标

#### Scenario: Pane and workspace cleanup are isolated
- **WHEN** 用户关闭一个窗格、关闭标签、删除相关主机、锁库或退出
- **THEN** 应用结束对应范围的握手、会话、转发、SFTP 与录像，释放终端实例并丢弃迟到回调。关闭单窗格保留同标签的其他窗格，关闭最后一个窗格移除标签。四窗格长期运行及反复关闭通过内存和竞态回归

### Requirement: Focus and cleanup for terminal productivity tools
应用 SHALL 将主机检索、命令面板、终端搜索、Snippets、SFTP 文件列表、预览和编辑器纳入原生工作区的输入焦点和锁库清理流程。

#### Scenario: Lock or exit while a new interaction is open
- **WHEN** 用户在主机检索、命令面板、终端搜索、Snippets、SFTP 列表、预览、编辑器或相关异步操作存在时锁库或退出
- **THEN** 应用使回调失效，取消并收敛任务，清除查询、焦点恢复目标、会话树状态、命令和文件内容的可控缓冲，然后清零内存中的 KEK

### Requirement: Anti-bloat workspace chrome and consistent dialog presentation
The desktop application SHALL avoid repeating host or tab identity across adjacent chrome regions, move secondary technical caveats into progressive-disclosure tooltips, and apply consistent disabled button styling, modal headers, error banners, and byte-size formatting across dialogs.

#### Scenario: Adjacent chrome regions avoid redundant host and tab labels
- **WHEN** a single local terminal tab or SSH session tab is active
- **THEN** the visible session row or toolbar selector identifies the target once, adjacent controls omit duplicate host names, endpoints and sequence numbers, and session-only toolbar actions remain hidden when no active session exists

#### Scenario: Dialogs present consistent chrome and disabled states
- **WHEN** any management or operational dialog displays disabled buttons, validation errors, or byte counts
- **THEN** disabled buttons render dimmed with default cursor, errors use consistent styled feedback, and byte counts use human-readable units

#### Scenario: Restrained native surfaces in both interface languages
- **WHEN** 用户以中文或英文打开解锁、工作区、主机编辑、偏好设置、审计或录像界面
- **THEN** 各界面使用统一的深石墨灰背景、系统文字、分隔线、主操作、错误与禁用状态。工具图标提供本地化的可访问名称和悬停提示。主界面、标题栏和空状态仅展示操作和必要状态，快捷键与辅助说明按需展示，运行环境信息限于关于页或诊断日志

#### Scenario: Appearance follows chosen terminal settings
- **WHEN** 用户从已有偏好启动，切换浅色、高对比度等终端配色或运行全屏终端程序
- **THEN** 终端及其边缘遵循所选配色、字体、对比度和高亮规则，应用控件维持深色

### Requirement: Inactive split-pane dimming
In a workspace tab displaying two or more split terminal panes with zoom and synchronized input both off, the desktop application SHALL render a subtle dimming overlay over non-focused panes so the active keyboard target is immediately distinguishable without adding extra text labels or banners.

#### Scenario: Non-focused panes dim in multi-pane split layout
- **WHEN** a workspace tab displays two or more split panes with synchronized input off and focus moves from pane A to pane B
- **THEN** pane B renders at full brightness while pane A and any other sibling panes display a subtle dim overlay

#### Scenario: Single-pane tabs and zoomed panes stay undimmed
- **WHEN** a workspace tab contains only one pane or is currently zoomed to a single pane
- **THEN** no inactive-pane dimming overlay is rendered over the visible terminal

#### Scenario: Synchronized targets remain distinguishable
- **WHEN** 用户启用同步输入后在多个可见窗格间移动焦点
- **THEN** 在线接收窗格保持正常亮度并显示琥珀色边框，焦点和环境顶线仍各自可辨。关闭同步后恢复普通分屏的明暗关系
