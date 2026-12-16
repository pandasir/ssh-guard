# desktop-native-ui Specification

## Purpose

Defines the zero-WebView native GPU-rendered desktop interface and local security lifecycle for SSH-Guard, delivering low-memory multi-tab SSH operations, vault protection, host management, audit inspection, and native session replay without requiring a browser runtime.

## Requirements

### Requirement: Zero-WebView native desktop application shell
The desktop edition SHALL render the vault, host sidebar, terminal workspace, host editor, TOFU/MITM alerts, audit logs and recording replay with native controls and a platform-adaptive rendering backend. It SHALL launch no embedded WebView and expose no built-in HTTP/WebSocket service. Any local TCP listener opened by the app SHALL be a user-started SSH forwarding listener bound to loopback.

#### Scenario: Cold launch operates without WebView or local listening ports
- **WHEN** the user launches the SSH-Guard desktop application
- **THEN** the application opens a native window directly in-process using the platform-appropriate rendering backend (low-memory CPU rasterization with native OS blitting by default on Windows, and native GPU rendering on macOS), starts zero WebView child processes, and binds zero local TCP ports

#### Scenario: Windows rendering backend defaults to low-memory CPU mode with GPU opt-in
- **WHEN** the desktop application starts on Windows with `MYGO_GPU` unset
- **THEN** the application defaults to `MYGO_GPU=0` so Direct3D/DXGI GPU drivers are not loaded, honors an explicit `MYGO_GPU=1` override when users opt into GPU rendering, and reflects the active rendering mode in the workspace status bar

### Requirement: Vault initialization, unlock, manual lock, and automatic idle/lifetime lock
The desktop application SHALL protect all stored credentials behind the master-password vault, clear plaintext input fields immediately after submission, and automatically lock the vault and terminate active SSH sessions upon inactivity timeout, maximum session lifetime, manual lock, or application exit.

#### Scenario: First-run vault initialization and subsequent unlock
- **WHEN** the database has no vault metadata on launch
- **THEN** the desktop app displays the vault setup screen requiring a master password of at least 8 characters with confirmation; when metadata already exists, it displays the unlock screen and verifies the master password via Argon2id before showing the main workspace

#### Scenario: Plaintext password fields are cleared after submission
- **WHEN** the user submits the vault setup/unlock form or saves host credentials
- **THEN** the desktop UI clears the bound password, private key, and passphrase input state immediately so plaintext secrets do not linger in UI state

#### Scenario: Automatic idle or max-lifetime lock tears down sessions and wipes KEK
- **WHEN** the desktop application experiences 30 minutes of continuous inactivity or reaches 8 hours since the last unlock
- **THEN** the application closes all active SSH sessions and terminal instances, wipes the in-memory KEK via vault lock, writes a lock audit record, and returns to the vault lock screen

#### Scenario: Window close or app exit cleans up sessions and wipes KEK
- **WHEN** the user closes the desktop application window or quits the application
- **THEN** all active SSH sessions and native terminal instances are closed cleanly, recordings are finalized, the vault KEK is zeroized, and the SQLite store is closed

### Requirement: Host inventory management with native private key import
The desktop application SHALL allow unlocked users to list, search, create, edit, and delete SSH host entries backed by the encrypted local SQLite store, including importing local SSH private key files through the native OS file picker.

#### Scenario: Creating or editing a host encrypts credentials and preserves existing secrets on blank edit
- **WHEN** a user submits a valid host form with password or private-key authentication
- **THEN** new credentials are envelope-encrypted and persisted; when editing an existing host with blank secret or passphrase fields, existing encrypted credentials are preserved

#### Scenario: Native private key picker validates size limit
- **WHEN** the user clicks to import a private key file from disk
- **THEN** a native OS file picker opens defaulting to `~/.ssh` (falling back to home directory) without blocking UI rendering, rejects files larger than 64 KB with a clear error message, and populates the multi-line private key input on valid selection

#### Scenario: Deleting a host closes its active sessions
- **WHEN** the user confirms deletion of a host that has active terminal tabs open
- **THEN** the desktop app closes all tabs belonging to that host before removing the host and its encrypted credentials from storage

### Requirement: Multi-tab native SSH terminal workspace with bounded scrollback
The desktop application SHALL support opening multiple concurrent SSH sessions (including multiple tabs or panes to the same host) in native terminal views with bounded per-session scrollback memory, non-blinking default cursors for idle framebuffer reclamation, on-demand native terminal engine loading, and explicit omission of the Web edition's left timestamp/line-number gutter.

#### Scenario: Opening a host creates a tab with immediate connection feedback and bounded memory
- **WHEN** the user connects to a host from the sidebar
- **THEN** a new terminal tab is created and activated immediately, displays connection status inside the terminal, configures a bounded per-terminal scrollback limit matching the configured tier (`256 KiB` default, or user-selected `1 MiB` / `2 MiB`) and non-blinking default cursor, buffers output through a bounded self-shrinking stream, and attaches to the live SSH session upon handshake completion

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

### Requirement: Local login-shell tabs in the native terminal workspace
While the vault is unlocked, the desktop workspace SHALL allow the user to open
multiple concurrent local login-shell tabs rendered by the native terminal engine
without selecting or creating an SSH host. Local tabs SHALL remain outside the
SSH connection, TOFU, command-guard, audit, and recording flows.

#### Scenario: Opening local terminals starts independent numbered shell tabs
- **WHEN** the user activates the local terminal creation action from the empty workspace or the session tab bar
- **THEN** a new active tab opens with a stable sequential label (such as `本地终端 #1`, `本地终端 #2`), reflects shell title updates in the workspace status bar, runs the user's local login shell in an independent pseudo-terminal, and performs no SSH dial, TOFU check, command-guard setup, audit write, or `.cast` recording creation

#### Scenario: Local shell exit is reported with in-place restart without disturbing SSH tabs
- **WHEN** a local login shell exits or fails to start
- **THEN** the affected local tab reports the exit or startup status in the workspace status bar, offers an in-place restart action alongside closing the tab, and leaves all other local and SSH session tabs connected and unchanged

#### Scenario: Closing a local terminal tab releases its shell resources
- **WHEN** the user closes a local terminal tab
- **THEN** the local shell process and its pseudo-terminal are terminated and
  released without producing an SSH disconnect audit entry

#### Scenario: Vault lock and application exit close local terminal tabs
- **WHEN** the vault locks automatically or manually, or the application exits
- **THEN** every local terminal tab and its shell process are closed together
  with the SSH sessions before the vault key is wiped

### Requirement: Queued TOFU and MITM verification dialogs with in-tab reconnect
The desktop application SHALL present queued modal verification prompts for untrusted or mismatched host keys across concurrent connection attempts and allow trusting and reconnecting inside the originating tab. Prompts SHALL identify the affected jump or destination by host label and endpoint.

#### Scenario: Concurrent TOFU/MITM events are queued without overwriting active prompts
- **WHEN** two tabs concurrently encounter untrusted or mismatched host keys
- **THEN** the first verification modal is shown immediately with key type and fingerprint details (plus expected fingerprint and high-severity warning for MITM mismatch), and the second prompt is queued and displayed once the first modal is resolved or dismissed

#### Scenario: Confirming host key trust persists fingerprint and reconnects in place
- **WHEN** the user confirms trusting the presented host key in the modal
- **THEN** the desktop app persists the trusted host key for the verified endpoint only, writes a `TOFU_TRUST` audit log entry for that host, refreshes host trust status in the sidebar, and automatically reconnects inside the same terminal tab

#### Scenario: Stale fingerprint prompts are discarded
- **WHEN** the originating attempt is no longer current, the affected endpoint has changed, or the vault locks before approval
- **THEN** the prompt is dismissed and cannot write a trust record or start a connection

### Requirement: High-risk command interception feedback in desktop workspace
The desktop application SHALL surface high-risk command blocks prominently without losing terminal keyboard focus control or blocking terminal I/O threads.

#### Scenario: Blocked command displays both inline terminal warning and non-blocking toast
- **WHEN** the shared SSH session core blocks a high-risk command in an active desktop tab
- **THEN** the red warning banner renders inline in the terminal output stream and a thread-safe native toast notification alerts the user with the matched rule name

### Requirement: Native audit log viewer, recording browser, data directory reveal, and streaming replay
The desktop application SHALL provide native tabular views for audit logs and session recordings, a button to reveal the local data directory in the OS file manager, and a native read-only streaming player for encrypted recordings and legacy `.cast` files. Playback SHALL be available only while the vault is unlocked.

#### Scenario: Viewing audit logs and recordings renders native virtualized tables
- **WHEN** the user opens the audit logs or recordings view
- **THEN** the desktop app queries the local SQLite store and renders severity-coded audit logs (newest first) or recorded sessions with size and timestamp in native tables

#### Scenario: Native streaming playback honors recording dimensions, pause, and speed controls
- **WHEN** the unlocked user starts playback of an encrypted recording or a legacy `.cast` session
- **THEN** the desktop app opens a read-only non-blinking native terminal sized to the asciinema header's `width` and `height`, streams output events incrementally according to elapsed timestamps with throttled progress-label updates, and supports pause/resume, playback speed selection (`1x`, `2x`, `4x`), progress display, and clean resource disposal with OS memory reclamation on close

#### Scenario: Opening data directory launches native OS file manager
- **WHEN** the user clicks the data directory action in the sidebar
- **THEN** the desktop app ensures the configured data directory exists and reveals it in macOS Finder, Windows Explorer, or the Linux desktop file manager

#### Scenario: Lock or shutdown stops replay and rejects stale results
- **WHEN** the vault locks or the app shuts down while a replay is active or paused
- **THEN** the application cancels the replay, releases terminal and recording resources before vault teardown, and ignores late playback updates

### Requirement: Tight steady-state desktop memory budget with transient unlock headroom
The desktop application SHALL maintain a tight steady-state runtime memory limit and garbage collection target while temporarily permitting transient headroom during Argon2id vault key derivation and returning freed memory to the operating system afterward.

#### Scenario: Vault unlock reclaims transient key-derivation memory and restores tight steady-state limits
- **WHEN** the user initializes or unlocks the vault via Argon2id
- **THEN** the application temporarily grants sufficient memory headroom for the 64 MiB key-derivation buffer without GC thrashing, immediately restores the tighter steady-state memory limit upon completion, and releases unused pages back to the OS

#### Scenario: Vault lock and modal dismissal reclaim transient memory
- **WHEN** the user locks the vault, closes the replay player, or dismisses the audit log or recording table dialogs
- **THEN** transient UI collections are cleared, local SQLite cache memory is shrunk on vault lock, and freed heap memory is returned to the OS

### Requirement: Cross-platform native application menu bar with consistent dark chrome
The desktop application SHALL register a native OS application menu bar exposing common session, editing, terminal, view, security, and help actions with platform-appropriate structure and platform-aware keyboard shortcuts, and SHALL enforce dark native window and menu appearance across desktop platforms.

#### Scenario: Application launches with platform-appropriate native menu bar and dark chrome
- **WHEN** the user launches SSH-Guard Desktop on macOS, Windows, or Linux
- **THEN** the application installs a native OS menu bar tailored to the platform (including the macOS application and Window menus on macOS, and placing Quit under Session and About under Help on Windows/Linux), and sets application-level dark appearance so Windows title bars, menu bars, and popup menus match the dark workspace regardless of the OS light/dark setting

#### Scenario: Custom menu shortcuts avoid colliding with interactive terminal control keys
- **WHEN** the user works inside an active SSH or local terminal tab on Windows or Linux
- **THEN** standard terminal control sequences (such as `Ctrl+C`, `Ctrl+W`, `Ctrl+R`, `Ctrl+K`, and `Ctrl+B`) continue to reach the terminal session rather than being intercepted by custom application menu shortcuts, while custom menu actions use `Cmd`-based shortcuts on macOS and `Ctrl+Shift` / `Ctrl+Alt`-based shortcuts on Windows and Linux. `Ctrl+F` is reserved for finding text in an active terminal workspace when the application can open the find bar

### Requirement: Vault- and session-aware menu state synchronization
The desktop application SHALL keep native menu item enabled and checked states synchronized with vault lock status, active tab state, and workspace layout so privileged or inapplicable actions cannot be invoked out of context.

#### Scenario: Vault lock disables privileged workspace and session menu items
- **WHEN** the vault is locked (on cold launch, manual lock, or automatic idle/lifetime lock)
- **THEN** session creation, host creation, tab reconnect/close, terminal clear/zoom, sidebar toggle, audit log, recording list, data directory, and vault lock menu actions are disabled, while standard edit, fullscreen, About, Check for Updates, and Quit actions remain available

#### Scenario: Active tab state controls session and terminal menu availability
- **WHEN** the vault is unlocked and the user opens, switches, disconnects, or closes SSH or local terminal tabs
- **THEN** tab-scoped menu actions (close active tab, close all sessions, clear screen, clear scrollback) are enabled only when tabs exist, and reconnect/restart is enabled only when the active tab is disconnected or in an error state

### Requirement: Menu-driven terminal clear, font zoom, sidebar toggle, and About dialog
The desktop application SHALL support clearing the active terminal screen and scrollback, adjusting and persisting terminal font size across open and newly created tabs, toggling and persisting host sidebar visibility, exposing workspace navigation actions in the menu bar without duplicating macOS application-menu items in the Help menu, and viewing application metadata in a native About dialog.

#### Scenario: Clearing screen or scrollback acts on the active terminal tab
- **WHEN** an unlocked user invokes "清屏" or "清除回滚历史" from the Terminal menu with an active terminal tab and no blocking modal open
- **THEN** the active terminal clears its screen or scrollback buffer without disconnecting the session or altering other open tabs

#### Scenario: Terminal font size zoom updates open tabs and persists for new tabs
- **WHEN** an unlocked user invokes zoom in, zoom out, or reset font size from the Terminal menu
- **THEN** the application updates the terminal font size within bounded limits (`10pt` to `28pt`, default `14pt`), applies the updated font size immediately to all open terminal tabs, persists the preference locally, and restores it on subsequent launches

#### Scenario: Toggling host sidebar reclaims workspace width and syncs menu checkmark
- **WHEN** an unlocked user toggles "显示主机侧边栏" from the View menu
- **THEN** the left host sidebar hides or reappears immediately so the terminal workspace expands to fill the available width, the menu item's checked state stays synchronized, and the visibility preference persists across restarts

#### Scenario: Opening About dialog displays application metadata without unlocking vault
- **WHEN** the user activates "关于 SSH-Guard" from the application menu (macOS) or Help menu (Windows/Linux) in either locked or unlocked state
- **THEN** a native About dialog opens displaying the application version, active rendering backend, OS/architecture platform, configured data directory path, and update controls without duplicating About or Check-for-Updates items in the macOS Help menu

### Requirement: Manual signed in-app update checking and installation
The desktop application SHALL allow users to manually check for newer releases from the native About dialog and native menu bar, verify downloaded updates cryptographically before replacing writable desktop installations, warn and cleanly shut down active sessions and the vault before relaunching, and degrade gracefully to browser-based downloads on Windows portable builds or non-writable installations. The application SHALL NOT perform automatic or periodic background update network requests.

#### Scenario: No background update network requests occur automatically
- **WHEN** the desktop application launches, unlocks the vault, or remains running idle
- **THEN** the application initiates zero outbound update-check network requests until the user explicitly triggers "检查更新"

#### Scenario: Triggering Check for Updates from the About dialog or menu bar works in locked and unlocked states
- **WHEN** the user activates "检查更新..." from the macOS application menu or the Windows/Linux Help menu (below "关于 SSH-Guard"), or clicks "检查更新" inside the About dialog in either locked or unlocked vault state
- **THEN** the About dialog opens (if not already open), displays an active checking indicator, and queries the latest release manifest for the current platform over HTTPS while honoring system proxy settings

#### Scenario: Up-to-date and failed checks provide clear inline feedback
- **WHEN** a manual update check finds no version newer than the running version
- **THEN** the About dialog displays an inline up-to-date status message and allows re-checking
- **WHEN** a manual update check fails due to network, proxy, or manifest errors
- **THEN** the About dialog displays a concise error summary and a retry action without disrupting open terminal tabs or vault state

#### Scenario: Writable desktop installation downloads, verifies, and applies update in place
- **WHEN** an update check finds a newer version on a writable macOS `.app` bundle or Windows NSIS installation and the user clicks "立即更新"
- **THEN** the application downloads the signed delta patch (falling back automatically to the signed full archive if delta application fails), renders inline download progress with a cancel action, verifies the update's Ed25519 signature and SHA-256 integrity before staging or replacing application files, and transitions to a restart-ready state displaying the new version

#### Scenario: Relaunching into an installed update warns about active sessions and wipes vault secrets
- **WHEN** an update has been verified and staged/installed while one or more SSH or local terminal tabs are open
- **THEN** the About dialog prominently warns that restarting will disconnect active sessions and lock the vault
- **WHEN** the user confirms "立即重启并更新"
- **THEN** the application executes its clean shutdown sequence (closing all SSH and local terminal sessions, finalizing recordings, wiping the in-memory vault KEK, and closing the SQLite database) before relaunching into the updated version

#### Scenario: Windows single-file portable and non-writable installations degrade to browser download
- **WHEN** an update check finds a newer version while running the Windows single-file portable executable or from a non-writable installation location (such as a read-only disk image or restricted directory)
- **THEN** the About dialog displays the newer version and release notes, explains why in-place replacement is unavailable, omits in-place install actions, and provides an action that opens the GitHub Releases page in the user's default browser

### Requirement: Modal focus isolation and ordered vault shutdown
The desktop application SHALL prevent the active terminal from stealing keyboard focus whenever any modal dialog, split-pane picker, or interactive prompt is open, SHALL close sibling non-security modals to avoid stacking, SHALL clear pending toasts on lock, and SHALL cancel and await in-flight vault, diagnostic, and proxy operations before zeroizing the master key.

#### Scenario: Terminal yields focus to newly added dialogs
- **WHEN** an active terminal tab is open and the user opens the vault dialog, label manager, OpenSSH import preview, SSH key manager, port-forwarding panel, interactive authentication prompt, quick-jump modal, jump-chain diagnostic modal, or split-pane host picker
- **THEN** the terminal SHALL NOT auto-focus and keyboard input SHALL remain in the active dialog

#### Scenario: Opening a sibling management modal closes previously open non-security modals
- **WHEN** the user opens a management dialog (such as host editor, snippets panel, audit viewer, recordings viewer, or vault dialog) while another non-security modal, find bar, or replay modal is open
- **THEN** the application closes the previously open sibling modal so dialogs do not overlap

#### Scenario: Lock or exit waits for active vault operation before zeroizing KEK
- **WHEN** a vault export, master-password rotation, jump-chain diagnostic, pooled jump connection, ProxyCommand session, or queued toast notification is active and the user locks the vault or exits the application
- **THEN** the application clears pending toasts so session details do not appear over the lock screen, cancels and waits for in-flight operations, drains pooled jump connections, terminates ProxyCommand child processes, and wipes temporary quick-jump credentials before locking and zeroizing the in-memory vault key

### Requirement: Safe credential editing, validation order, and async file-picker guards
The desktop application SHALL validate all form fields and credential inputs before clearing entered secret buffers in both the host editor and vault management dialogs, SHALL clear any previously stored private-key passphrase when replacing an inline private key with an unencrypted key, and SHALL discard asynchronous private-key picker results if the modal closed, switched hosts, or the vault locked.

#### Scenario: Non-secret validation error preserves pasted secrets
- **WHEN** the user enters a password, private key, passphrase, or master password in the host editor or vault dialog and submission fails local validation or credential parsing
- **THEN** the dialog SHALL display the validation error without wiping the entered secret inputs until submission succeeds or the dialog closes

#### Scenario: Replacing inline private key with unencrypted key clears stale passphrase
- **WHEN** the user edits an existing inline-private-key host, supplies a new private key, and leaves the passphrase empty
- **THEN** the saved host SHALL clear any previously stored encrypted passphrase

#### Scenario: Stale private-key picker callback is ignored
- **WHEN** the vault locks or the host modal closes or switches target while the OS private-key file picker is open
- **THEN** returning a file from the picker SHALL NOT populate any host form state

### Requirement: OpenSSH Config wildcard matching for slash-containing host aliases
The OpenSSH Config importer SHALL match `*` and `?` patterns against full host aliases including `/` characters so top-level and wildcard `Host *` directives apply consistently.

#### Scenario: Slash-containing alias inherits wildcard routing directives
- **WHEN** an OpenSSH config defines `Host *` with `ProxyJump` or `ProxyCommand` and a concrete entry `Host prod/web`
- **THEN** previewing the import SHALL apply the `Host *` directives to `prod/web` and flag unsupported routing as pending

### Requirement: Structured host modal, scannable sidebar, and discoverable workflows
The desktop application SHALL organize the host editor into three sections (`连接与认证`, `路由与网络`, `分组与备注`), SHALL place host search above a compact single-row group/tag filter bar with card-level group, tag, and routing badges, and SHALL expose quick entries to SSH key management and OpenSSH config import.

#### Scenario: Host modal hides contradictory direct-connection flag when jumps exist
- **WHEN** the user configures one or more jump hosts in the `路由与网络` section of the host modal
- **THEN** the modal SHALL hide the direct-connection confirmation checkbox so saving cannot silently discard the jump chain

#### Scenario: Sidebar displays host metadata and filter reset
- **WHEN** hosts have assigned groups, tags, or jump/proxy routes and the user selects a group or tag filter
- **THEN** host cards SHALL display their group, tag chips, and routing badge, and the filter bar SHALL provide a one-click reset control

### Requirement: Port-forwarding visibility, copyable bind addresses, and dialog ergonomics
The workspace top bar SHALL indicate the count of active port forwards, the port-forwarding panel SHALL show an empty state, live status indicators, a copy-address action for running tunnels, and conditional remote-binding confirmation, and all management dialogs SHALL provide disabled button styling, empty states, staged guidance, accurate restore error messages, and Enter-to-submit keyboard handling.

#### Scenario: Active port forwards surface in top bar and support address copy
- **WHEN** one or more port-forwarding rules are running in the active SSH tab
- **THEN** the workspace top bar SHALL show the active forward count and each running rule SHALL offer a one-click copy action for its bound listen address

#### Scenario: Cancelling vault file picker keeps dialog open and restore errors name backup password
- **WHEN** the user cancels the OS file picker inside the vault export or restore dialog, or enters an incorrect backup password during restore
- **THEN** the dialog SHALL remain open on cancel and SHALL report that the backup password is incorrect rather than the current master password

### Requirement: Host groups and tags
桌面应用 SHALL 支持已解锁用户管理单层主机分组和多标签，按分组、标签或现有搜索过滤主机。每台主机 SHALL 可处于一个分组或未分组状态。

#### Scenario: Upgrade preserves existing inventory
- **WHEN** 用户首次打开现有版本的数据
- **THEN** 原主机保留名称、现有搜索行为、认证方式、加密凭据、命令守卫设置及同一端点的指纹，并出现在未分组列表

#### Scenario: Group and tag changes preserve hosts
- **WHEN** 用户重命名或删除分组或标签
- **THEN** 重命名后原关联保留。删除分组后其下主机移入未分组，删除标签后仅移除标签关联

### Requirement: Previewed OpenSSH configuration import
桌面应用 SHALL 支持从 `~/.ssh/config` 或用户选择的文件导入 `Host`、`HostName`、`User`、`Port`、`IdentityFile` 及可解析的 `ProxyJump`。导入 SHALL 先预览别名、端点、凭据选择和冲突，再原子写入已确认项。

#### Scenario: Import concrete aliases and optional credentials
- **WHEN** 配置包含具体别名、适用的通配符默认项、一个或多个身份文件及由保存项可解析的跳板
- **THEN** 应用列出具体别名及其有效设置。用户可显式选一个身份文件加密导入密钥库，或将该主机留为待配置认证。跳板引用仅指向已保存或本次一并确认的主机

#### Scenario: Conflicts or unsupported directives are visible
- **WHEN** 配置项与现有主机冲突，包含缺失身份文件、未解析的跳板，或使用未支持的指令或路径替换
- **THEN** 预览给出原因，默认跳过冲突且不覆盖现有条目或凭据。存在未解析跳板或其他影响连接路由的未支持设置时，仅能在用户显式补全路由后连接。解析、预览和写入均不运行命令、读取 Include 文件或联系网络

### Requirement: Reusable private key management
桌面应用 SHALL 允许已解锁用户创建、命名和替换保险库中的共享私钥及可选口令，并将同一密钥引用到多台主机。密钥库 SHALL 在存在主机引用时阻止删除，并显示受影响的引用。

#### Scenario: Replacing a shared key updates future connections
- **WHEN** 用户替换两台主机引用的共享密钥
- **THEN** 应用显示受影响的主机，确认成功后两台主机后续连接使用新密钥，已有连接不重启

### Requirement: Interactive SSH authentication controls
桌面应用 SHALL 支持为主机选择本机 Agent 及 Keyboard-Interactive 认证，并在连接过程中显示与当前标签、跳点和握手关联的认证提示。

#### Scenario: Interactive prompts ask for a password and OTP
- **WHEN** 服务端在一个或多个认证轮次发来带回显设置的提示
- **THEN** 界面按服务端回显标志显示输入，支持确认与取消，在提交或取消时清除输入。断连、锁库和切换连接代次时旧提示失效，其他标签不能提交旧提示

#### Scenario: Agent is unavailable
- **WHEN** 用户为主机选择了本机 Agent，但指定 Agent 无法连接或无可用身份
- **THEN** 界面显示对应平台的修复提示，不在未配置其他认证方式时自动尝试其他凭据

### Requirement: Native vault backup restore and rotation entry points
桌面应用 SHALL 为已解锁用户提供加密导出和修改主密码入口，并在未初始化的启动界面提供恢复入口。密码输入 SHALL 在提交、取消、锁库或关闭时清除。

#### Scenario: Rotation reuses the lock lifecycle
- **WHEN** 已解锁用户确认主密码轮换
- **THEN** 应用说明成功后会关闭活跃会话。提交成功后执行已有锁库清理并显示可使用新主密码解锁的反馈

#### Scenario: An initialized vault is protected from replacement
- **WHEN** 已有保险库的用户打开解锁界面或已解锁工作区
- **THEN** 恢复入口不可用于替换现有保险库，导出和轮换仅在解锁后可用

### Requirement: Bastion host role and sidebar bastion view
桌面应用 SHALL 允许将主机标记为「跳板机角色（`is_bastion`）」，并在侧边栏提供按跳板机筛选或展开查看其下属目标主机的视图，同时在主机卡片上清晰展示跳板机标识与路由模式徽章。

#### Scenario: Filtering or expanding a bastion host reveals its downstream targets
- **WHEN** 用户在侧边栏选择某台已标记为跳板机的主机进行筛选或展开
- **THEN** 侧边栏展示以该跳板机为前置跳点的所有已保存目标主机，并支持一键重置筛选条件

### Requirement: Ad-hoc quick-jump modal and one-click save as host
桌面应用 SHALL 在跳板机卡片操作区与工作区顶栏提供「通过此跳板机临时连接...」弹窗，允许用户输入临时 `user@内网IP[:port]` 并选择认证方式（共享密钥库、本机 Agent 或临时密码）直接开启终端标签，且不污染持久化主机列表，并支持在临时会话内一键「保存为主机」。

#### Scenario: User connects to an unsaved internal IP through a bastion
- **WHEN** 用户从跳板机打开临时连接弹窗，输入有效目标端点与认证信息并提交
- **THEN** 应用立即清零弹窗内的临时密码输入状态、通过该跳板机开启新终端标签、保留临时 TOFU 校验与命令守卫，且不自动向侧边栏主机列表写入记录

#### Scenario: User saves an ad-hoc quick-jump target as a persistent host
- **WHEN** 用户在临时跳板会话中点击「保存为主机」
- **THEN** 应用打开预填该目标端点与前置跳板机关联的主机编辑弹窗，待用户确认后持久化为正式主机条目

### Requirement: Host modal routing mode, PTY template, ProxyCommand, and agent forwarding controls
桌面应用 SHALL 在主机编辑弹窗的「路由与网络」分区提供路由模式切换（`tcp_jump` / `pty_jump` / `proxy_command`）、`is_bastion` 跳板机角色开关与带安全风险提示的 `forward_agent` 开关，并按所选模式条件展示 `pty_jump` 内置模板与声明式 Expect/Send 步骤编辑区或 `proxy_command` 可执行程序与参数数组编辑区。

#### Scenario: Enabling forward_agent displays security risk warning
- **WHEN** 用户在主机编辑弹窗中勾选开启 `forward_agent`
- **THEN** 界面明确提示远程主机可借用本机 SSH Agent 签名的安全风险，且仅在用户显式保存后生效；未开启该开关的主机保持默认关闭

#### Scenario: Switching route mode shows matching configuration controls
- **WHEN** 用户在主机编辑弹窗中选择 `pty_jump` 或 `proxy_command` 模式
- **THEN** 界面分别展示对应模式的内置模板/步骤表单或显式可执行路径与参数数组表单，并在保存前校验必填字段而不清空已粘贴的凭据

### Requirement: Hop-by-hop jump chain diagnostic modal with PTY mode switch
桌面应用 SHALL 在跳板链路配置面板提供「测试跳板链路」入口，以原生弹窗逐跳展示 DNS、TCP、SSH 握手、TOFU 状态与 `direct-tcpip` 转发检测结果；当检测到跳板机禁用 TCP 转发时，弹窗 SHALL 提供一键切换至 `pty_jump` 模式的快捷操作。

#### Scenario: Diagnostic modal offers one-click switch to PTY jump on forwarding denial
- **WHEN** 链路诊断检测到某跳板机返回 `administratively prohibited`（禁用 TCP 转发）
- **THEN** 诊断弹窗高亮标注该跳点原因，并显示「切换至交互式 PTY 跳板模式」按钮；点击后自动将当前主机路由模式切换为 `pty_jump` 并保留已选跳板机

### Requirement: Recording retention and explicit plaintext export
应用 SHALL 允许已解锁用户按保留天数、总容量或两者配置本地录像保留策略。应用 SHALL 通过标明明文风险和目标路径的二次确认导出标准 `.cast`，并在完整校验后发布私有文件。

#### Scenario: Local retention deletes the oldest eligible recordings
- **WHEN** 用户启用保留策略且已完成的受管录像超过所设期限或容量
- **THEN** 应用先清理逾期录像，再按结束时间从旧到新清理至容量目标，涵盖受管的旧明文录像。录制中、回放中和导出中的文件暂缓清理，删除失败会显示可重试状态

#### Scenario: Upgraded installations retain existing recordings by default
- **WHEN** 用户升级已有录像的 v1.1.0 数据目录且尚未启用保留策略
- **THEN** 应用列出已有录像供回放，保留所有历史文件

#### Scenario: Plaintext export requires a fresh confirmation
- **WHEN** 用户选择已完成录像、保存路径并确认明文风险及任何覆盖操作
- **THEN** 应用以流式方式生成可供 asciinema 播放的文件，在类 Unix 上以 `0600` 创建暂存文件，在 Windows 上使用等效私有 ACL，并在验证完成后原子发布。取消、锁库、损坏或写入失败会清理本次暂存并保留原目标

### Requirement: Private audit search and redacted export
应用 SHALL 在已解锁的原生审计视图支持按主机、事件、时间与关键词组合筛选，通过分页查看完整匹配历史，并按同一筛选条件流式导出 CSV 或 NDJSON。

#### Scenario: Export covers matching history and omits sensitive fields
- **WHEN** 用户导出包含新旧记录的筛选结果
- **THEN** 导出涵盖所有匹配页，使用显式字段白名单。SFTP 结构化结果可含主机、事件、远端路径、字节数、时间和结果。凭据、任意旧日志详情及本地文件路径不会导出，CSV 中可能被表格软件执行的字段按文字输出

#### Scenario: Failed or invalidated export cleans up its temporary file
- **WHEN** 导出被取消、锁库、退出或写入失败
- **THEN** 应用结束未完成操作，移除其私有暂存文件并保留原目标。Unix 上导出文件权限为 `0600`，Windows 使用等效私有 ACL

### Requirement: Native command guard policy and per-tab confirmation
应用 SHALL 提供内置动作配置、自定义正则规则新增编辑删除、按主机白名单配置及原生单次确认。保存时 SHALL 校验正则及大小限制，并为当前窗格的待确认命令让渡终端焦点。

#### Scenario: Guard configuration is validated and takes effect on reconnect
- **WHEN** 用户保存规则或主机白名单
- **THEN** 应用拒绝无效或超限规则并保留原配置，成功保存的策略用于该主机下次连接。现有连接继续使用建立时的策略

#### Scenario: Pending confirmation belongs to the originating tab
- **WHEN** 命令触发确认，用户查看提示、切换标签或活动窗格
- **THEN** 提示在原标签和窗格以不可执行的文本展示解析后的完整命令和命中规则。其他标签或窗格可继续交互，切回后仅可操作仍有效的请求。Snippets 尚未提交的操作与确认按其窗格切换规则失效，取消或超时在合适时归还原窗格焦点

### Requirement: Native SSH certificate and hardware signing feedback
应用 SHALL 在共享密钥界面提供 OpenSSH 用户证书导入、查看和移除，并在密钥及连接界面显示证书有效期和到期状态。应用 SHALL 在触发硬件签名的连接标签里显示可取消的等待状态。

#### Scenario: Certificate editing preserves key pairing
- **WHEN** 用户为共享密钥导入证书或替换有证书附带的私钥
- **THEN** 应用检查证书与目标私钥的配对，拒绝不匹配的组合。连接前给出已过期或尚未生效的明确提示，有限有效期显示到期时间和剩余时长

#### Scenario: Hardware signing progress is scoped to its attempt
- **WHEN** OpenSSH Agent 开始请求硬件签名
- **THEN** 原标签状态栏提示用户按密钥要求触碰或操作硬件并允许取消。成功、拒绝和取消均结束等待，旧尝试的回调无法覆盖其他标签或新尝试的状态

### Requirement: Find in the active terminal pane
应用 SHALL 在已解锁的终端工作区右上角提供紧凑浮动原生搜索条，范围为活动窗格的当前屏幕及可用回滚历史，支持忽略大小写、区分大小写和正则。搜索 SHALL 使用已有的有界回滚数据，无完整历史副本，并使用紧凑图标/符号控件避免遮挡分屏输入区。

#### Scenario: Search, navigate and return focus
- **WHEN** 用户在 SSH 或本地终端使用 macOS 的 `Cmd+F`、Windows/Linux 的 `Ctrl+F` 或终端菜单打开搜索
- **THEN** 浮动搜索条在右上角打开并将焦点留在输入框（已打开时再次按快捷键重新聚焦）；命中被高亮并显示当前项与总数，支持 `Enter`/`Cmd+G` 下一处与 `Shift+Enter`/`Cmd+Shift+G` 上一处；无结果时禁用上下跳转，正则无效时以危险色提示；`Esc` 清除搜索并在没有阻塞弹窗时归还终端焦点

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
应用 SHALL 提供快捷键和原生入口来管理、检索和应用离线 Snippets，支持标题、标签、命令单行预览及可选主机或分组关联，支持键盘方向键选择与确认，并在执行按钮与填入按钮之间提供清晰的视觉区分。

#### Scenario: Insert or execute a snippet in the selected SSH pane
- **WHEN** 用户在已连接的 SSH 窗格通过面板浏览片段并选择填入或执行
- **THEN** 列表项展示命令预览以防盲执行，填入与执行在视觉上可区分；用户可使用上下方向键与回车快速应用；目标窗格由该会话的命令守卫处理，填入模式等待手动提交，执行模式在守卫许可后提交；取消、切窗格、断连、重连或锁库使尚未提交的操作与确认失效

#### Scenario: Snippet inputs remain isolated
- **WHEN** 用户打开或关闭 Snippets 面板、编辑命令或等待单次确认
- **THEN** 终端对面板及提示让渡焦点，编辑表单显示明确字段标签并支持回车保存及 `Esc` 返回列表；在本地终端或未连接状态时给出明确不可用提示；片段明文和待确认数据在相应流程结束或锁库时清除

### Requirement: Focus and cleanup for terminal productivity tools
应用 SHALL 将搜索、Snippets 和 SFTP 编辑器纳入原生工作区的输入焦点和锁库清理流程。

#### Scenario: Lock or exit while a new interaction is open
- **WHEN** 用户在搜索、Snippets、SFTP 编辑器或相关异步操作存在时锁库或退出
- **THEN** 应用使回调失效，取消并收敛任务，清除查询、命令和文件内容的可控缓冲，然后清零内存中的 KEK

### Requirement: Platform-aware macOS workspace shortcuts and tab navigation
The desktop application SHALL detect macOS regardless of architecture suffix (e.g., `darwin` or `darwin/arm64`) when binding workspace shortcuts and tooltips, and SHALL provide keyboard shortcuts for switching tabs and distinguishing closing the focused pane from closing an entire split workspace tab.

#### Scenario: macOS shortcuts bind to Command on Apple Silicon and Intel
- **WHEN** the application runs on macOS with a platform identifier such as `darwin/arm64`
- **THEN** terminal find (`Cmd+F`), snippets (`Cmd+Shift+P`), horizontal/vertical split (`Cmd+D` / `Cmd+Shift+D`), and pane cycling (`Cmd+Alt+Left/Right`) register with Command modifiers and display macOS symbols in tooltips

#### Scenario: Tab switching and pane-scoped close shortcuts
- **WHEN** multiple terminal tabs or split panes are open and the user invokes tab-switching shortcuts (`Cmd+1..9` or `Cmd+Shift+[`/`]`) or closes with `Cmd+W` vs `Cmd+Shift+W`
- **THEN** tab switching focuses the requested workspace tab, `Cmd+W` closes only the focused pane (closing the tab if it is the last pane), and `Cmd+Shift+W` closes the entire workspace tab

### Requirement: Non-blocking reconnect and session teardown with focus restoration
The desktop application SHALL keep the UI thread responsive when reconnecting or closing a stalled SSH session, and SHALL restore keyboard focus to the terminal pane after reconnecting an SSH tab or restarting a local terminal.

#### Scenario: Closing or reconnecting a hung SSH dial does not freeze the UI
- **WHEN** an SSH connection attempt is stalled in network dialing or SFTP teardown and the user clicks reconnect or closes the tab
- **THEN** the UI updates immediately without synchronously blocking on dial or SFTP cleanup completion, and background cleanup releases the old resources safely

#### Scenario: Terminal regains focus after reconnect or local restart
- **WHEN** the user clicks the top-bar reconnect or restart button on a disconnected tab
- **THEN** keyboard focus returns automatically to that tab's terminal view once active

#### Scenario: Closing a tab or pane preserves surviving background tabs' state
- **WHEN** multiple tabs are open (including a surviving Tab 0 with an active snippet draft, open remote text editor, or SFTP directory follow) and the user closes another active tab or pane
- **THEN** focus transitions to the next surviving tab without falsely treating Tab 0 as the departing active tab, leaving Tab 0's snippet, editor, and SFTP follow state intact

#### Scenario: Vault lock and shutdown teardown avoid UI-thread lock inversion
- **WHEN** the user locks the vault or exits the application while background session or SFTP goroutines are in flight and may invoke UI callbacks
- **THEN** teardown invalidates pending UI callbacks and waits for background cleanup without deadlocking the UI thread against those callbacks

#### Scenario: SFTP preflight and follow worker contexts always cancel on exit
- **WHEN** an SFTP transfer preflight or SFTP directory-follow worker finishes after the window has closed or before its UI dispatch callback executes
- **THEN** the worker cancels its context unconditionally so no timer or context resource leaks

### Requirement: Destructive action confirmations and operational modal ergonomics
The desktop application SHALL confirm destructive session and rule actions, support safe keyboard submission in authentication and connection dialogs, and provide actionable verification and countdown details in security prompts.

#### Scenario: Destructive rule removal and close-all-sessions require confirmation
- **WHEN** the user clicks remove on a saved port-forwarding rule or invokes "关闭所有会话" while active sessions exist
- **THEN** the application requires explicit confirmation before deleting the rule or terminating all active sessions

#### Scenario: Multi-question interactive authentication submits only on the final field
- **WHEN** a server sends a keyboard-interactive challenge containing multiple questions (such as password and OTP) and the user presses Enter in an earlier input
- **THEN** the dialog does not submit empty values for the remaining questions and submits only on the final input or explicit confirm button

#### Scenario: Command-guard confirmation shows countdown and boxed command preview
- **WHEN** a command triggers a confirmation prompt with an expiration deadline
- **THEN** the modal displays a live remaining-seconds countdown and renders the command inside a bordered monospace preview container

#### Scenario: TOFU and MITM modal supports fingerprint copy, key-type hint, and queue visibility
- **WHEN** a TOFU or MITM host-key verification prompt is displayed
- **THEN** the user can copy the fingerprint in one click, the suggested `ssh-keygen` verification command matches the presented key algorithm, MITM mismatches use danger border/background styling, and any additional queued prompts are indicated by count

### Requirement: Recordings table layout fit, audit inspection, and replay controls
The desktop application SHALL size the recordings table and header controls to fit cleanly inside the recordings modal without clipping, make long audit details inspectable, and allow replaying a finished recording without reopening the modal.

#### Scenario: Recordings table columns and header buttons fit inside modal width
- **WHEN** the user opens the recordings modal
- **THEN** all columns including the rightmost action buttons remain fully visible without horizontal clipping, and header actions are right-aligned cleanly

#### Scenario: Audit viewer supports full-detail inspection and keyboard filtering
- **WHEN** the user filters audit logs using any filter input or hovers a truncated detail cell
- **THEN** pressing Enter in any filter input executes the search, a one-click reset action clears filters, and truncated detail text is readable via tooltip

#### Scenario: Replay modal supports Space toggle and one-click restart
- **WHEN** a recording replay is playing, paused, or finished
- **THEN** pressing Space toggles pause/resume while active, and once playback finishes a restart action lets the user replay from the beginning without closing the modal

### Requirement: Anti-bloat workspace chrome and consistent dialog presentation
The desktop application SHALL avoid repeating host or tab identity across adjacent chrome regions, move secondary technical caveats into progressive-disclosure tooltips, and apply consistent disabled button styling, modal headers, error banners, and byte-size formatting across dialogs.

#### Scenario: Adjacent chrome regions avoid redundant host and tab labels
- **WHEN** a single local terminal tab or SSH session tab is active
- **THEN** the tab strip and status bar do not duplicate the same host name or `#1` suffix across adjacent lines, and session-only toolbar actions remain hidden when no active session exists

#### Scenario: Dialogs present consistent chrome and disabled states
- **WHEN** any management or operational dialog displays disabled buttons, validation errors, or byte counts
- **THEN** disabled buttons render dimmed with default cursor, errors use consistent styled feedback, and byte counts use human-readable units

### Requirement: Terminal interaction and appearance preferences
The desktop application SHALL provide a native Terminal Preferences modal to configure and persist Copy-on-Select, right-click action, terminal ANSI color scheme (keeping window and menu chrome dark), monospace font family, line height (`1.0` to `1.5`), WCAG minimum contrast (`1.0`, `3.0`, `4.5`, or `7.0`), macOS font thickening, OpenType ligatures (`calt`/`liga`), cursor shape, and bounded scrollback tier (`256 KiB`, `1 MiB`, or `2 MiB`).

#### Scenario: Updating live terminal preferences applies to open and new tabs
- **WHEN** an unlocked user changes Copy-on-Select, ANSI color scheme, font family, line height, minimum contrast, font thickening, or ligatures in Terminal Preferences and saves
- **THEN** the updated preferences persist locally, apply immediately to open terminal tabs, and are restored for new tabs on subsequent launches while keeping application chrome dark

#### Scenario: Changing scrollback tier or cursor shape discloses scope and applies cleanly
- **WHEN** an unlocked user selects a larger bounded scrollback tier (`1 MiB` or `2 MiB`) or changes cursor shape or right-click action
- **THEN** the dialog displays memory-impact guidance via tooltip for larger scrollback tiers, persists the selection, and applies the updated configuration to newly created terminal panes without disrupting active sessions

### Requirement: Multiline paste preview confirmation
When the user pastes clipboard text containing one or more line breaks into a terminal pane, the desktop application SHALL intercept the paste before sending it to the PTY and display a compact confirmation modal showing the total line count and the first three lines.

#### Scenario: Confirming or cancelling a multiline paste preserves safety and focus
- **WHEN** the user triggers paste with multi-line clipboard content in an active SSH or local terminal pane
- **THEN** the application displays the preview modal without immediately writing to the PTY; confirming sends the text through the pane's normal input path (including Command Guard for SSH panes), and cancelling, switching panes, or locking the vault discards the pending paste buffer and restores terminal focus when still active

#### Scenario: Single-line paste bypasses the preview modal
- **WHEN** the user pastes single-line text containing no newline characters
- **THEN** the application sends the text directly without opening the multiline preview modal

### Requirement: Single-pane zoom in split terminal tabs
The desktop application SHALL allow temporarily zooming the focused pane to fill the workspace area in a split SSH tab via keyboard shortcut (`Cmd+Shift+Enter` on macOS, `Ctrl+Shift+Enter` on Windows/Linux) or menu action without disconnecting sibling panes.

#### Scenario: Toggling zoom expands and restores split layout without interrupting sessions
- **WHEN** the user invokes single-pane zoom in a workspace tab containing two or more split panes
- **THEN** the focused pane expands to occupy the full terminal workspace area while sibling panes remain connected in the background, and invoking zoom again restores the previous split layout and pane focus

#### Scenario: Closing the zoomed pane restores remaining sibling panes
- **WHEN** the user closes a currently zoomed pane in a split tab
- **THEN** zoom mode clears automatically and the remaining sibling panes render in their split layout

### Requirement: Host-tag visual safeguard indicators
The desktop application SHALL display a subtle color-coded top accent strip (`2px`) on the terminal pane and a matching tint on the tab indicator when the connected host carries recognized environment tags (`prod`/`production` in danger red; `staging`/`stage`/`pre` in warning amber), without adding marketing copy or redundant text badges.

#### Scenario: Connecting to a production-tagged host renders subtle danger visual cue
- **WHEN** the user opens or focuses an SSH pane for a host tagged `prod` or `production`
- **THEN** the terminal pane displays a subtle `2px` danger-red top accent strip and matching tab cue without duplicating the host name or adding text banners

#### Scenario: Hosts without environment tags keep default neutral chrome
- **WHEN** the user opens an SSH pane for a host with no `prod` or `staging` tag, or opens a local terminal tab
- **THEN** no environment warning strip is rendered

### Requirement: Confirmed external URL opening from terminal
When the user activates a hyperlink (OSC 8) or plain-text URL in a terminal pane via `Cmd+Click` (macOS) or `Ctrl+Click` (Windows/Linux), the desktop application SHALL display a confirmation modal showing the target URL before launching the operating system browser.

#### Scenario: Confirming a clicked terminal URL launches the OS browser
- **WHEN** the user `Cmd/Ctrl+Click`s an `http://` or `https://` link in an active terminal pane and confirms in the modal
- **THEN** the application opens the URL via the OS handler and returns focus to the terminal; cancelling or locking the vault closes the modal without opening the URL

### Requirement: Background long-running command completion indicators
The desktop application SHALL surface a subtle completion indicator on inactive tabs when a command running longer than 10 seconds finishes (via OSC 133 exit status), or when a terminal emits a bell or OSC 9/777 notification while the tab is inactive, and SHALL support an optional native desktop notification toggle in Terminal Preferences.

#### Scenario: Inactive tab shows completion dot and clears on focus
- **WHEN** an inactive SSH tab finishes a command running longer than 10 seconds with exit code `0` or non-zero
- **THEN** the tab displays a subtle success (green) or failure (red) indicator dot and optionally emits a native notification if enabled; switching focus to that tab clears the indicator dot

### Requirement: Terminal syntax highlighting preferences and custom rule management UI
The desktop application SHALL expose default highlight scheme selection, alt-screen highlighting toggle, tag-level scheme bindings, and custom highlight rule management (create, edit, toggle, reorder, delete, and JSON import/export) from Terminal Preferences without adding permanent badges or promotional copy to the main workspace chrome.

#### Scenario: Changing default highlight scheme in Terminal Preferences updates open panes
- **WHEN** an unlocked user changes the default syntax highlight scheme or alt-screen toggle in Terminal Preferences and saves
- **THEN** the settings persist locally and apply immediately to open panes that inherit the global default

#### Scenario: Managing custom rules and tag bindings closes cleanly on vault lock
- **WHEN** the user opens the custom highlight rules modal from Terminal Preferences and the vault is locked manually or by idle timeout
- **THEN** the modal closes immediately and unsaved rule input is discarded

### Requirement: Host-level highlight scheme selector and quick session toggle
The desktop application SHALL provide a highlight scheme selector (inherit or explicit scheme) inside the Host Editor modal and a quick toggle and scheme switcher for the focused terminal pane via the native application menu and keyboard shortcut (`Cmd+Shift+H` on macOS, `Ctrl+Shift+H` on Windows/Linux).

#### Scenario: Configuring a host highlight scheme in Host Editor persists for future sessions
- **WHEN** an unlocked user selects an explicit highlight scheme for a host in the Host Editor modal and saves
- **THEN** the host's highlight scheme is persisted and applied when connecting to that host

#### Scenario: Pressing the highlight toggle shortcut switches the focused pane immediately
- **WHEN** the user presses `Cmd+Shift+H` (macOS) or `Ctrl+Shift+H` (Windows/Linux) while a terminal pane is focused
- **THEN** the focused pane immediately toggles between `off` and its resolved highlight scheme without disrupting keyboard focus or session I/O

### Requirement: Seamless TUI padding extension and pixel-aware PTY resize
Native SSH and local terminal panes SHALL extend edge cell backgrounds across terminal padding when full-screen TUI applications paint their own background, and SSH panes SHALL forward pixel dimensions derived from cell geometry alongside column and row counts on terminal resize.

#### Scenario: Full-screen TUI background extends cleanly to terminal edges
- **WHEN** a user runs a full-screen TUI application (such as `vim`, `tmux`, or `htop`) that paints a non-default row background
- **THEN** the terminal extends edge cell backgrounds across the surrounding padding instead of showing a mismatched default-background border

#### Scenario: Resizing an SSH terminal pane forwards pixel geometry
- **WHEN** an SSH terminal pane is resized or changes font metrics
- **THEN** the SSH session receives a `window-change` request containing both the updated character dimensions (`cols`, `rows`) and corresponding pixel dimensions (`width_px`, `height_px`)

### Requirement: Inactive split-pane dimming
In a workspace tab displaying two or more split terminal panes (not in single-pane zoom mode), the desktop application SHALL render a subtle dimming overlay over non-focused panes so the active keyboard target is immediately distinguishable without adding extra text labels or banners.

#### Scenario: Non-focused panes dim in multi-pane split layout
- **WHEN** a workspace tab displays two or more split panes and focus moves from pane A to pane B
- **THEN** pane B renders at full brightness while pane A and any other sibling panes display a subtle dim overlay

#### Scenario: Single-pane tabs and zoomed panes stay undimmed
- **WHEN** a workspace tab contains only one pane or is currently zoomed to a single pane
- **THEN** no inactive-pane dimming overlay is rendered over the visible terminal
