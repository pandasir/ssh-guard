# Spec Delta

## ADDED Requirements

### Requirement: In-drawer read-only text preview
已连接 SSH 窗格的文件列表在空闲、单选并获得键盘焦点时 SHALL 支持通过空格或行菜单预览一个普通文本文件。预览 SHALL 在文件栏内部展示，终端可继续输入。

#### Scenario: Compare a remote log with a running command
- **WHEN** 用户按住 `Cmd` 或 `Ctrl` 点击终端中的 `/var/log/app/error.log:42`，定位成功后按空格
- **THEN** 文件区在点击路径时接管焦点，命中后列表选中目标，用户可直接按空格预览。期间用户主动移走焦点时，以最近的焦点选择为准。普通宽窗目录占右栏上方约三分之一，预览占下方约三分之二。点回终端可同时查看预览和操作原窗格。在列表或预览区再次按空格收起预览并恢复原选中行

#### Scenario: Preview in a compact window
- **WHEN** 在 960 × 640 窗口中预览文件并返回
- **THEN** 预览在右栏原位替换列表，返回后恢复目录、筛选、滚动位置和有效选中项。展开和收起预览均保持终端区宽度和高度稳定

#### Scenario: Explicit preview and edit actions
- **WHEN** 用户单击另一行、进入批量模式、在列表按回车或双击，或从预览选择「编辑」
- **THEN** 改选或进入批量模式时结束原预览。仅选中一行不读取正文。回车与双击沿用原有进入目录或打开合格文本编辑器的行为。「编辑」重新读取同一连接的原路径并展示实际读到的版本。保存继续检查文件变更，显式放弃未保存修改需要确认

#### Scenario: Keys belong to the focused control
- **WHEN** 用户正在终端、路径框、筛选框、命令面板、编辑器、批量选择或确认对话框操作
- **THEN** 空格和 `Esc` 由当前控件按其语义处理。预览入口不得截获终端输入或覆盖其他操作，安全确认优先

### Requirement: Bounded, pane-scoped preview lifetime
预览 SHALL 通过原窗格的已认证连接，按远程文本编辑的读取约束访问最多 1 MiB 的 UTF-8 普通文本。预览内容仅驻留内存，每次实际读取沿用下载审计与会话隔离规则。

#### Scenario: File is unsupported or changes during read
- **WHEN** 目标是符号链接、特殊文件、超限文件、非文本或读取期间失效，或来源是本地终端、未连接会话或交互式 PTY 跳板
- **THEN** 拒绝不适用的预览，清除残留内容，向用户提供适用的错误反馈或重试。可下载的普通文件保留下载入口。符号链接与特殊文件只提供适用的非传输操作

#### Scenario: Reading and dismissing a preview
- **WHEN** 用户预览文本并关闭预览，或读取以失败、取消结束
- **THEN** 每次已受理的远程读取产生一条对应的 `SFTP_DOWNLOAD` 结果。正文只读且不进入本地暂存、偏好、日志、审计详情或终端录像，释放预览时清除可控的明文缓冲

#### Scenario: Selection or session changes before a read returns
- **WHEN** 读取期间用户更换目标、切换活动窗格、关闭文件栏、断连、重连、锁库或退出
- **THEN** 取消原请求，清除原预览，丢弃并清理迟到的内容。即使新窗格连接同名主机同一路径，旧结果也不能恢复预览、取得焦点或写入新目标

#### Scenario: Loaded preview ends with its source
- **WHEN** 正文已经显示，用户改选文件、进入编辑、切换窗格、关闭文件栏或会话、断连、重连、锁库或退出
- **THEN** 立即卸载预览并清理原有明文缓冲。返回原窗格或结束编辑时，仅恢复仍有效的目录与选中项，重新预览须读取最新内容

### Requirement: Drawer focus return and transfer-aware dismissal
文件栏 SHALL 按焦点逐层处理 `Esc`，并在用户通过任意抽屉关闭入口请求中止单项或批量传输、传输预检时，先取得明确取消决定。

#### Scenario: Return one layer at a time
- **WHEN** 用户在文件栏连续按 `Esc`，文件区没有进行中的传输
- **THEN** 每次只处理当前最上层的对话框或输入控件、预览、空闲列表之一。退出预览回到列表，从空闲列表收起抽屉并聚焦原窗格。终端本身获焦时 `Esc` 传给终端

#### Scenario: Keep a transfer running
- **WHEN** 单项预检或单项、批量传输进行中，文件列表获焦且无上层弹窗时用户按 `Esc`，或在传输中切到其他窗格
- **THEN** 按 `Esc` 只将焦点交还终端，进度和取消操作仍可见。切换窗格后传输继续绑定原会话和路径，切回时显示对应进度或结果

#### Scenario: Escape belongs to the active dialog
- **WHEN** 用户在关闭确认、覆盖确认或批量预检弹窗中按 `Esc`
- **THEN** 弹窗独占这次按键。关闭确认默认继续原操作，覆盖确认默认放弃覆盖，批量预检中的退出请求先提示是否取消任务，按键不会穿透到终端

#### Scenario: Close from any drawer entry point
- **WHEN** 单项或批量传输或其预检仍在进行，用户通过文件栏关闭按钮、工具栏、菜单或命令面板请求收起抽屉
- **THEN** 丢弃关闭请求或选择继续时保留操作和进度。明确选择取消并关闭后只对该任务发起一次取消，待结果明确后关闭。若取消失败、结果未知或存在需要用户核对的项目，保留结果和原目标供检查。已结束的旧任务确认不能取消新任务

#### Scenario: Session teardown takes precedence
- **WHEN** 关闭确认期间原 SSH 会话终止、保险库锁定或应用退出
- **THEN** 确认失效，按原会话的有界取消与清理规则结束操作。会话清理无需等待界面答复

## MODIFIED Requirements

### Requirement: Resizable right-side SFTP drawer layout
When SFTP is open in a connected SSH pane, the application SHALL display that pane's remote file drawer to the right of the terminal workspace with a draggable divider so the SSH workspace retains full vertical height, and SHALL keep SFTP actions hidden in local tabs. The default drawer width SHALL be 320 pt.

#### Scenario: Open SFTP drawer beside terminal
- **WHEN** the user opens SFTP from a connected SSH workspace
- **THEN** the drawer appears beside the terminal workspace and uses the active pane's connection and directory. Switching panes shows the newly active pane's own drawer state. Dragging the divider adjusts the relative widths of the terminal workspace and the drawer

#### Scenario: Reset drawer width
- **WHEN** the user double-clicks the drawer's split handle
- **THEN** the drawer returns to 320 pt and releases any file-focus layout override

#### Scenario: Local tab hides SFTP drawer
- **WHEN** the user switches to a local terminal tab
- **THEN** the SFTP drawer and its toggle are hidden and the local terminal occupies the full workspace width

#### Scenario: Default and narrow workspace sizing
- **WHEN** 用户按默认宽度在 1280 × 820 窗口中打开文件，再缩至 960 × 640
- **THEN** 在 1280 pt 下为导航、终端和文件分别分配约 212、748 和 320 pt。若显示侧栏会让终端区小于 640 pt，临时收起侧栏。960 pt 下终端与文件默认约占 640 和 320 pt，宽度按分隔线与内边距扣除前计算

#### Scenario: Restore user choices
- **WHEN** 用户在自动收起期间手动切换侧栏，关闭文件、切至本地终端或重新放宽窗口
- **THEN** 最近一次手动显隐优先。没有手动覆盖时恢复原侧栏偏好。窗口缩放和临时布局不得写入长期隐藏偏好或关闭任何会话

#### Scenario: Compare terminal and files side by side
- **WHEN** 用户在宽度至少 1280 pt 时从文件栏菜单进入「文件专注」，然后还原
- **THEN** 专注时暂收侧栏，终端和文件各占一半。还原时恢复进入前的文件宽度和适用的侧栏选择。缩到无法等分保留 640 pt 终端时退出等分并按普通窄窗规则布局

### Requirement: Toggleable follow-terminal-directory mode
SFTP 抽屉 SHALL 在路径栏内以紧凑图标开关提供按窗格控制的 OSC 7 目录跟随（配 Hover Tooltip），默认关闭且不占用独立整行高度。跟随只作用于已打开的活动 SSH 窗格抽屉，定位、读取和展示预览期间 SHALL 暂停跟随。

#### Scenario: Follow a directory from the active pane
- **WHEN** 用户通过路径栏开关开启跟随，活动窗格在抽屉可导航时报告有效目录
- **THEN** 抽屉通过原连接列出该目录，显示实际路径，不改变其他窗格的目录或自动打开抽屉

#### Scenario: Manual navigation and in-flight actions take precedence
- **WHEN** 用户关闭跟随、切换窗格、进行手动导航、定位文件或正在预览、编辑、确认或传输
- **THEN** 抽屉忽略或延后旧提示，不打断手头操作，也不把已选目标换成提示目录。无法列出的路径保留当前目录，并给出非阻塞反馈

#### Scenario: Preview holds its directory
- **WHEN** 跟随已开启，预览期间终端切换目录或先前的异步目录查询完成
- **THEN** 文件列表、选中项和预览仍对应原目录。预览结束且抽屉空闲后，仅处理仍有效的最新目录提示，手动导航优先

### Requirement: SFTP initial load error recovery and uncluttered drawer chrome
The SFTP drawer SHALL distinguish a failed initial directory load from an in-progress load by displaying an error empty state with an inline retry action, and SHALL keep drawer headers, footers, and transfer docks free of redundant host titles or static instructional taglines.

#### Scenario: Failed initial directory load shows retryable error state
- **WHEN** opening the SFTP drawer fails to list the initial remote directory before any valid path is loaded
- **THEN** the drawer body displays an error empty state with a "重试" button instead of remaining stuck on "正在加载远程目录…"

#### Scenario: Drawer chrome omits redundant host title and static taglines
- **WHEN** the SFTP drawer is open or actively transferring a file
- **THEN** the drawer header does not repeat the active host name already identified by the session tree or toolbar selector, the footer omits static drag-hint copy, and the transfer dock omits static security-tagline copy

### Requirement: Navigate SFTP drawer from clicked terminal file paths
When the user `Cmd+Click`s (macOS) or `Ctrl+Click`s (Windows/Linux) a remote file path printed in a connected SSH terminal pane (excluding `pty_jump` sessions where SFTP is unavailable), the application SHALL open that pane's SFTP drawer if closed and navigate to the target directory (for a file, its parent with the visible matching row selected), reusing the pane's authenticated SSH connection and path safety rules.

#### Scenario: Clicking an absolute remote path opens and navigates the pane SFTP drawer
- **WHEN** the user `Cmd/Ctrl+Click`s a valid absolute path such as `/var/log/nginx/error.log:42` in a connected SSH pane
- **THEN** the application strips any `:line:col` suffix, opens the pane's SFTP drawer if not already open, navigates to the target directory or its parent for a regular file, scrolls the visible matching file into view, selects it for keyboard actions and leaves other panes’ drawers unchanged

#### Scenario: Clicking a path in an ineligible session fails safely
- **WHEN** the user `Cmd/Ctrl+Click`s a file path in a disconnected SSH pane, a `pty_jump` pane, or a local terminal tab, or the remote path cannot be listed
- **THEN** the application does not disrupt the active terminal or alter other panes' SFTP state, and surfaces non-blocking feedback when a connected SFTP lookup fails

#### Scenario: Path resolution respects the visible directory
- **WHEN** 文件名被过滤条件、隐藏文件设置或目录条目上限挡住，或最新目录中已找不到目标
- **THEN** 保留当前筛选和隐藏设置，说明未定位原因并提供适用的清除筛选、显示隐藏文件或刷新入口。保持无选中状态，避免错选相邻文件或自动读取正文

#### Scenario: File navigation yields to newer user actions
- **WHEN** 用户点击路径后在目录返回前点回终端、切换窗格、更换目录、断开或重新连接
- **THEN** 焦点以最近一次操作为准。仅原连接和当前有效导航可更新其列表。切换窗格后丢弃迟到的定位操作，已经开始的传输、预检、编辑或确认保持原有目标
