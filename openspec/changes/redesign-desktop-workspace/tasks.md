# Tasks

界面行为见 [桌面规格](specs/desktop-native-ui/spec.md) 与 [文件栏规格](specs/sftp-drawer-ux/spec.md)，布局和状态归属见 [设计](design.md)。下列源码与测试文件默认位于 `internal/desktopui/`。

## 1. 共享样式和偏好兼容

- [x] 1.1 在 `theme_tokens.go` 统一石墨灰色板、分隔线、按钮、16 pt 图标、选中与禁用态，接入 `i18n.go`。用 `TestI18nDefaultAndRuntimeSwitch` 和控件渲染断言检查中英文可访问名称、悬停提示与键位。
- [x] 1.2 更新窗口和默认终端背景，保留用户选择的终端主题与字体。运行 `TestTerminalThemePresets`、`TestTerminalPreferences`，在浅色、高对比度及全屏终端中检查边缘填充和文本可读性。
- [x] 1.3 在 `app.go` 的界面偏好中加入可缺省的侧栏宽度，沿用原显隐字段和原子保存逻辑。扩展 `TestUIPrefsPersistenceAndFallback`，覆盖旧文件、宽度缺失或越界、拖动后重启、其他偏好往返及锁库清理临时状态。
- [x] 1.4 将共享样式应用于解锁、主机编辑、设置、审计、录像和回放，保留各自必需的验证与风险提示。运行 `TestHostModalCredentialErrorPreservesSecrets`、`TestTerminalPrefsModal` 和 `TestRecordingsModalTableFitsAndAuditResetWorks`，检查双语控件、可读错误和表格操作完整性。

## 2. 会话树、主机导航与紧凑工具栏

- [x] 2.1 从 `workspace_tabs.go` 的现有布局树生成顶层会话和窗格位置，给重复会话分配稳定编号。扩展 `TestWorkspaceTabOwnsIndependentPaneLifecycles`，覆盖同机、同名不同端点、临时目标、混合四窗格、关闭首窗格和序号稳定性。
- [x] 2.2 在 `sidebar.go` 接入可拖动的 212 pt 侧栏与「会话 / 主机」分段控件，分别保存视图内的滚动和展开状态。用完整 `App.View` 验证切页仅改变导航，选中子项切换实际窗格，重选父项恢复最近的有效窗格。
- [x] 2.3 将主机卡片改为 34 pt 单行，接入分组、搜索旁筛选、行详情、跳板与右键菜单。扩展 `TestAntiBloatWorkspaceAndFilterReset`、`TestBastionQuickJumpParsingFocusIsolationAndLockCleanup` 和导入用例，检查组合筛选一键重置、待配置禁连、双击连接、编辑删除及临时另存。
- [x] 2.4 在 `workspace.go` 用 40 pt 单行工具栏取代旧状态行与横向标签，接通新建、会话选择、分屏、片段和文件入口。重写 `TestRedesignedUIAndVisualRender` 中旧文案断言，按空库、有主机、关闭最后会话三种状态验证可用操作及信息去重。
- [x] 2.5 迁移本地终端、签名等待、转发数量、录制暂停、重连与重启反馈。用 `TestLocalTabLabelsControlsAndHostIsolation`、`TestNonBlockingCloseAndReconnectWithFocusRestore` 及录像和端口转发用例验证操作绑定、取消、原位恢复及隐藏侧栏时的可达性。
- [x] 2.6 保留独立锁定入口，接通底部更多菜单的录像、审计、数据目录和偏好设置。更新 `README.md`、`README.en.md`、`README.ja.md`、`README.ko.md` 对数据目录入口的说明，依次按文档路径验证可打开目标目录并切回会话。

## 3. 活动目标、分屏与同步输入

- [x] 3.1 用活动窗格和树行可见性生成顶栏选择器、环境提示和必要的区分字段。扩展 `TestSplitPaneWorkspace` 与 `TestHostEnvSafeguard`，验证切换跨机焦点、折叠、滚出视口、切到主机页和侧栏隐藏时的目标唯一且可辨。
- [x] 3.2 接通子项与整组关闭、悬停及键盘分屏操作、放大还原和非活动压暗。运行 `TestPaneZoom`、`TestSplitInactivePaneDimming` 与 `TestClosePanePreservesSurvivingTabZeroState`，确认四窗格上限、单窗格关闭和后台会话隔离。
- [x] 3.3 将后台完成点和待认证、待守卫、待签名状态绑定到来源项。扩展 `TestBackgroundCommandNotify` 与 `TestGuardConfirmationFocusSwitchExpiryAndLock`，验证折叠汇总、切换后正确清除以及过期请求失效。
- [x] 3.4 统一同步输入目标、顶栏计数、窗格边框与多行粘贴确认，提交前复核接收者及连接代次。扩展 `TestSyncInputBroadcastAndGuard` 和 `TestMultilinePastePreview`，覆盖放大隐藏目标、同数量重连替换、逐窗格守卫、跨组隔离和只剩一窗格时退出同步。

## 4. 命令面板、快捷键和焦点

- [x] 4.1 调整 `command_palette.go` 的双语排序和目标标识，区分切换窗格与新建连接。扩展 `TestCommandPaletteSearchExecuteAndGuards`，验证同名首选、方向键选择、失效目标刷新及一次回车仅执行一次。
- [x] 4.2 为命令面板记录焦点来源并在取消时校验，执行时交给选中目标。通过主机搜索、终端、文件列表进入面板，测试 `Esc`、原控件消失、切窗格与锁库后的回焦结果。
- [x] 4.3 统一 `menu.go`、`workspace.go` 和按钮对安全弹窗、粘贴、覆盖确认、编辑器及当前焦点的判断。扩展 `TestAppMenuStateSync`、`TestDarwinArm64WorkspaceShortcutsAndTooltips` 和 `TestWorkspaceTabShortcutsAndClosePaneVsTab`，验证原生菜单与快捷键只触发一次，受阻时不关闭后台会话。
- [x] 4.4 调整 `terminalShouldAutoFocus` 与原有查找、命令片段入口，迁移依赖横向标签文字的定位。运行 `TestTerminalFindWorkspace`、`TestSnippetWorkspaceAppliesOnlyToItsPane` 和 `TestTerminalShouldAutoFocusYieldsToAllNewModals`，核对输入归属及终端控制键透传。

## 5. 文件栏布局、定位和预览

- [x] 5.1 统一计算两栏显隐和终端空间，加入 320 pt 默认文件宽度、双击复位、临时收栏、手动覆盖及文件专注。扩展 `TestSidebarToggle` 和 `TestSFTPPanelRendersWithTerminalTabs`，在 960、1171、1172、1280 pt 及自定义宽度下验证菜单勾选、首选宽度恢复和终端区域分配。
- [x] 5.2 在 `sftp_follow.go` 把点击路径与一次导航绑定，按可见排序定位、滚动并选中行。扩展 `TestTerminalOpenLinkSFTP`，覆盖绝对和相对路径、行列后缀、隐藏项、筛选、截断、失败重试及迟到回调不抢焦点。
- [x] 5.3 在 `sftp_panel.go` 为单选空闲列表增加空格和行菜单预览，宽窗上下分区，窄窗原位切换。扩展列表键盘测试，验证空格、回车、双击、逐层 `Esc`、终端继续输入、批量模式隔离及预览开合时终端尺寸稳定。
- [x] 5.4 复用 `OpenRemoteText` 实现受限只读加载和错误反馈。用现有 SFTP 测试夹具覆盖恰好 1 MiB、超限、无效 UTF-8、特殊文件、符号链接和 PTY 跳板，检查每次受理读取的下载审计及正文隔离。
- [x] 5.5 预览期间暂停目录跟随，「编辑」释放预览后按原连接和路径重读。扩展 `TestSFTPFollowActivePaneAndManualPriority`、`TestSFTPFollowQueuedResult`、`TestSFTPEditorWorkspaceSaveAndDismiss`，验证手动导航优先、远端变更冲突、重新加载和放弃修改确认。
- [x] 5.6 在改选、切窗格、断连、重连、关闭、锁库和退出路径清理预览及排队结果。用延迟读取和已加载内容分别测试切走再切回同名目标，扩展 `TestFourPaneSearchAndEditorMemory` 检查关闭后的缓冲释放与原内存预算。

## 6. 传输期间的关闭和取消

- [x] 6.1 统一单项和批量任务的用户关闭入口，在预检与传输中提供继续或取消并关闭。扩展 `sftp_panel_test.go` 与 `sftp_batch_panel_test.go`，逐一测试抽屉、工具栏、菜单、命令面板及批量预检弹窗关闭，验证 `Esc` 只作用于当前层。
- [x] 6.2 绑定关闭确认与具体操作，处理等待确认时预检返回、传输已完成、重复取消、覆盖冲突及结果未知。用延迟回调测试验证只取消原任务一次、继续后恢复原流程、需要核对时保留结果与路径。
- [x] 6.3 让后台传输继续使用原面板，连接结束时走既有有界清理。扩展 `TestSFTPVaultLockSharesCleanupDeadline` 和批量传输测试，验证切换窗格后进度可恢复，锁库或关会话时关闭确认自动失效。

## 7. 跨平台整体验收

- [x] 7.1 在默认与最小窗口使用中英文完整走查解锁、连接、四窗格、命令面板、点击日志路径、预览编辑、返回终端、锁定流程。在 macOS、Windows、Linux 核对原生菜单、快捷键与焦点，记录平台、尺寸及验收结果。
- [x] 7.2 执行 `make test` 与 `make vet`，确认仓库补丁下终端搜索、全量竞态测试和静态检查通过。执行 `openspec validate redesign-desktop-workspace --strict` 并核对两份增量规格的场景覆盖。

## 验收记录

在 1280 × 820 和 960 × 640 两种窗口下分别使用简体中文和英文，每个平台共四种组合。`TestWorkspaceRoundTrip` 用临时保险库、本地 SSH 测试服务和内存 SFTP 走查解锁、双击连接、四窗格、命令面板切换、点击日志路径、空格预览、进入编辑器、返回终端和锁定。独立窗口测试通过系统菜单收起侧栏，用快捷键恢复侧栏、打开命令面板，并检查输入焦点的取得和释放。

| 构建与运行环境 | 完整流程 | 窗口菜单、快捷键与焦点 |
| --- | --- | --- |
| macOS arm64 本机 | 4/4 通过 | 4/4 通过 |
| Linux arm64，Debian 12 容器，GTK 与 Xvfb | 4/4 通过 | 4/4 通过 |
| Windows amd64，Debian 13 容器，QEMU、Wine 10 与 Xvfb | 4/4 通过 | 4/4 通过 |

- macOS 原生窗口复测确认 `⌘K` 打开命令面板，`⌘⇧K` 清屏。`D` 和 `W` 的两组快捷键分别区分分屏方向和关闭范围。仓库补丁的 `TestSSHGuardShiftedMenuKeys` 通过。
- 三个平台的同名跳板选择、待配置主机、分组筛选与命令面板定向测试通过。
- Wine 早期截图出现文字缺失。额外运行的 `TestI18nDefaultAndRuntimeSwitch`、`TestTerminalPreferences` 和 `TestUIPrefsPersistenceAndFallback` 在 Wine 中回读了默认值，在 macOS 和 Linux 上通过。Windows 原生字体显示和 NTFS 私有权限下的偏好持久化仍需实机复核。

### 仓库检查与规格核对

- macOS 上执行 `GOFLAGS=-count=1 make test` 通过，包含带补丁的终端搜索及 `go test -v -race ./...`。全量竞态测试有 315 项顶层用例通过，2 项跳过。`TestAgentForwardingDefaultOffAndTOFUOnly` 因系统临时目录超出 Unix 套接字路径长度限制而跳过，单独指定 `TMPDIR=/private/tmp` 重跑通过。`TestRealFIDO2AgentTouchAndCancellation` 需要实体安全密钥交互，按默认设置跳过。
- `make vet`、`git diff --check` 和 `openspec validate redesign-desktop-workspace --strict` 通过。
- 对照实现、交互测试和窗口走查核对了两份增量规格。`desktop-native-ui` 的 16 项需求、47 个场景涵盖窗口、会话树、焦点、主机、分屏、同步输入、录像与偏好。`sftp-drawer-ux` 的 7 项需求、28 个场景涵盖路径定位、布局、预览、编辑、目录跟随、传输确认和会话清理。
