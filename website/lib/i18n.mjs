export const LOCALES = ["zh", "en", "ja", "ko"];

export const LOCALE_META = {
  zh: { htmlLang: "zh-CN", ogLocale: "zh_CN", label: "中文" },
  en: { htmlLang: "en", ogLocale: "en_US", label: "English" },
  ja: { htmlLang: "ja", ogLocale: "ja_JP", label: "日本語" },
  ko: { htmlLang: "ko", ogLocale: "ko_KR", label: "한국어" },
};

export const SITE_ORIGIN = "https://pandasir.github.io";
export const SITE_BASE_PATH = "/ssh-guard/";

const MESSAGES = {
  zh: {
    "meta.title": "SSH-Guard · SSH 桌面客户端",
    "meta.description": "适用于 macOS、Windows 和 Linux 的开源 SSH 客户端。支持本地加密保险库、命令守卫、双栏 SFTP 和可选的 AI 多主机排障。",
    "meta.ogTitle": "SSH-Guard · SSH 桌面客户端",
    "meta.ogDescription": "管理 SSH 会话和文件，拦截危险命令，按需启用 AI 辅助排障。",
    "a11y.skip": "跳到主要内容",
    "a11y.brandHome": "SSH-Guard 首页",
    "a11y.mainNav": "主导航",
    "a11y.menu": "导航菜单",
    "a11y.language": "切换语言",
    "a11y.expand": "放大工作区截图",
    "a11y.close": "关闭",
    "a11y.platform": "选择下载平台",
    "a11y.downloadLinks": "下载与校验链接",
    "a11y.cliInstall": "包管理器安装命令",
    "a11y.footerNav": "页脚导航",
    "nav.overview": "概览",
    "nav.security": "安全防护",
    "nav.ai": "AI 排障",
    "nav.features": "功能",
    "nav.download": "下载",
    "nav.faq": "常见问题",
    "hero.lede": "管理 SSH 会话和文件，拦截危险命令，按需启用 AI 辅助排障。",
    "hero.changelog": "更新日志",
    "hero.demo": "查看演示",
    "hero.workspace": "工作区预览",
    "hero.imageAlt":
      "SSH-Guard 三窗格终端，左侧显示命令输出，右上查看进程，右下跟踪访问日志",
    "security.title": "会话防护",
    "security.unlockTitle": "本地保险库",
    "security.unlockBody": "凭据在本机加密保存，主密码只在内存中处理。",
    "security.connectTitle": "主机指纹验证",
    "security.connectBody": "首次连接时核对主机指纹，后续指纹变更会自动阻止连接。",
    "security.inputTitle": "危险命令拦截",
    "security.inputBody": "命令守卫按主机检查命令，将拦截事件写入审计日志。可先填入参数并预览多行脚本，再批量执行，逐台查看结果。",
    "security.guardDemo": "命令拦截演示",
    "security.guardBanner": "已拦截对根目录的递归删除",
    "security.guardRun": "运行演示",
    "security.guardReset": "重置",
    "security.guardDisclaimer": "模拟演示，不会执行任何命令",
    "security.guardStatusBlocked": "已发送 Ctrl+C · 已记录 BLOCKED_CMD",
    "security.guardStatusRunning": "检查中…",
    "security.guardRunAgain": "重新演示",
    "ai.title": "AI 辅助排障",
    "ai.setup": "AI 默认关闭。在「终端 → AI 设置」中选择本机或远程模型，发送前可核对脱敏预览。",
    "ai.fleetTitle": "多主机排障",
    "ai.fleetBody": "比较磁盘、inode 和内核版本，逐项授权只读检查。发布时可限时观察多台主机，对照错误率、服务版本和上游端口，定位首次异常并导出 Markdown 报告。",
    "ai.fleetAlt": "多台主机的根分区使用率对比",
    "ai.fleetZoom": "放大多主机排障截图",
    "ai.chatTitle": "终端对话与命令补全",
    "ai.chatBody": "每个窗格都有独立的对话。选取终端输出追问报错，分析连接失败原因，或让 AI 生成、补全命令。填入 SSH 草稿后可继续编辑，按回车提交时由命令守卫检查。",
    "ai.chatAlt": "终端输出和右侧的 AI 对话",
    "ai.chatZoom": "放大终端对话截图",
    "ai.reviewTitle": "SFTP 配置审阅",
    "ai.reviewBody": "在 SFTP 编辑器中逐块审阅配置差异。可以手动保存，或交给 Agent，分别批准备份、保存和服务操作，再用实际请求验证修复效果。",
    "ai.reviewAlt": "SFTP 编辑器中可逐块采纳的配置差异",
    "ai.reviewZoom": "放大配置审阅截图",
    "ai.summaryTitle": "会话录像摘要",
    "ai.summaryBody": "选取一段录像，预览脱敏输出，按时间核对问题、操作和验证结果。可将摘要导出为 Markdown。缺少来源校验信息的旧录像仅支持本机模型。",
    "ai.summaryAlt": "录像摘要中标有时间的操作和验证结果",
    "ai.summaryZoom": "放大录像摘要截图",
    "features.title": "工作区功能",
    "features.localShellTitle": "分屏终端",
    "features.localShellBody":
      "在 SSH 会话与本地终端之间切换。每个 SSH 标签最多可分为四个窗格并同步输入。远端装有 tmux 时，可分离会话，恢复工作区时重新接入。",
    "features.sftpTitle": "SFTP 文件管理",
    "features.sftpBody":
      "在双栏视图中拖拽文件和目录，可在本机与服务器之间传输，也可在两台服务器之间复制。支持压缩、解压和断点续传。编辑远程文件时保留读写执行权限。",
    "features.replayTitle": "会话录制与回放",
    "features.replayBody":
      "可按主机设置是否录制会话，录像加密保存在本机。支持以 1 倍、2 倍或 4 倍速回放，也可导出为未加密的 <code>.cast</code> 文件。",
    "features.inventoryTitle": "主机管理",
    "features.inventoryBody":
      "导入前可预览 <code>~/.ssh/config</code> 或 Xshell、FinalShell 等七款客户端的主机配置。拖拽主机即可整理多级分组，还可批量修改标签、搜索 JumpServer 资产。",
    "features.monitorTitle": "资源监控",
    "features.monitorBody":
      "在终端旁查看 Linux 主机最近一分钟的 CPU 和网络曲线，核对内存、磁盘和进程用量。可随时暂停和恢复采样。",
    "features.routingTitle": "跳板与端口转发",
    "features.routingBody":
      "支持多级跳板和 HTTP、SOCKS5 代理。后台隧道仅监听回环地址，关闭终端后仍可用，断线后自动重连。可逐条设置解锁自启，锁库时全部关闭。",
    "features.credentialsTitle": "密钥与身份验证",
    "features.credentialsBody":
      "多台主机可以共用密钥库中的一把私钥，更换时只需更新一次。还支持 OpenSSH 用户证书、本机 SSH Agent 和多轮交互式认证。",
    "features.backupTitle": "备份与恢复",
    "features.backupBody": "用独立的备份密码将保险库导出为加密文件。更换主密码后，已有备份仍用原来的备份密码恢复。",
    "features.preferencesTitle": "终端偏好设置",
    "features.preferencesBody":
      "切换深浅外观，终端配色可跟随界面或单独设置。调整字体、行高、光标和历史输出的保留量，为主机或标签指定高亮规则。",
    "download.title": "下载与安装",
    "download.releaseLatest": "最新版",
    "download.auto": "自动识别",
    "download.windowsInstaller": "Windows 安装版",
    "download.windowsPortable": "Windows 绿色版",
    "download.retry": "重试",
    "download.recommend": "推荐",
    "download.macCardCopy": "在「关于本机」中查看芯片或处理器。Apple 芯片请选择 arm64，Intel 处理器请选择 amd64。",
    "download.downloadDmg": "下载 .dmg",
    "download.windowsInstallerCopy": "通过向导安装，包含开始菜单快捷方式和卸载程序。",
    "download.downloadInstaller": "下载安装包",
    "download.windowsPortableCopy": "下载后直接运行单个可执行文件，免安装。",
    "download.downloadPortable": "下载便携版",
    "download.cliTitle": "命令行安装",
    "download.cliCopy": "复制",
    "download.cliCopied": "已复制",
    "download.cliCopyFailed": "复制失败",
    "download.verifySums": "核对 SHA256SUMS.txt",
    "download.allReleases": "查看全部版本",
    "download.gatekeeperGuide": "macOS Gatekeeper 修复说明",
    "download.macFirstOpenLabel": "macOS 首次打开",
    "download.macFirstOpenBody":
      "若首次打开被 Gatekeeper 拦截，可使用仓库内脚本清除隔离属性并重新本地签名：",
    "download.windowsFirstOpenLabel": "Windows 安装方式",
    "download.dataPermissions":
      "保险库、审计记录与加密 <code>.cast.enc</code> 录像默认只对本机用户可读。",
    "download.releaseErrorRetry": "无法获取最新版本信息，重试不会影响现有下载链接",
    "download.releaseErrorMeta":
      "无法获取最新版本信息；下载仍会前往 GitHub Releases。",
    "download.downloadArchive": "下载归档",
    "download.downloadDeb": "下载 .deb",
    "download.viewRelease": "查看发行版",
    "download.linuxFirstOpenLabel": "Linux 首次打开",
    "download.linuxFirstOpenBody": "用 <code>uname -m</code> 选架构，<code>x86_64</code> 对应 amd64，<code>aarch64</code> 对应 arm64。使用 <code>.tar.gz</code> 时，在 Ubuntu 24.04 LTS 的 X11 会话安装 <code>libgtk-3-0t64</code> 和 <code>fonts-noto-cjk</code>。从同一发行版下载 <code>SHA256SUMS.txt</code>，运行 <code>sha256sum --ignore-missing -c SHA256SUMS.txt</code>。校验通过后将归档解压到独立目录，执行 <code>./ssh-guard</code>。",
    "download.linuxDebBody": "下载 <code>.deb</code> 后，在文件所在目录运行对应的 <code>apt</code> 安装命令。",
    "faq.title": "常见问题",
    "faq.q1": "SSH-Guard 会上传我的凭据吗？",
    "faq.a1": "SSH 凭据在本机加密保存，AI 助手不会从保险库提取登录凭据。应用无需注册账号，也不收集遥测数据。",
    "faq.aiQuestion": "哪些内容会发送给 AI？",
    "faq.aiAnswer": "你可以核对脱敏后的问题和所选上下文，再确认发送。单机排查和观察可另行授权，在本次任务的额度内自动发送选定的指标。多机解读需逐次确认，按所有主机和跳板中最严格的策略执行。",
    "faq.upgradeQuestion": "升级到 2.1 前需要备份什么？",
    "faq.upgradeAnswer": "请先退出应用并备份整个数据目录。首次启动会升级数据库，回退时需使用升级前的副本。离线保险库备份不包含主机记忆、历史任务和运维流程，恢复后需重新配置模型、API Key 和访问策略。",
    "faq.q2": "换电脑时如何迁移保险库？",
    "faq.a2": "在旧电脑的「安全」菜单中选择「导出加密备份」，设置备份密码。在新电脑上使用全新的数据目录，选择「从加密备份恢复」，输入备份密码并设置新主密码。",
    "faq.q3": "主机指纹变化时会怎样？",
    "faq.a3": "SSH-Guard 会阻止连接，并在审计日志中记录 <code>MITM_ALERT</code>。核对并确认信任新指纹后才能重新连接。",
    "faq.q4": "哪些命令会被拦截？",
    "faq.a4": "内置规则会拦截递归删除根目录、格式化磁盘、覆盖块设备等操作。可添加自定义规则或为特定主机设置例外。拦截范围取决于启用的规则，执行前仍需核对命令。",
    "faq.q5": "应用会在后台检查更新吗？",
    "faq.a5": "只有手动选择「检查更新」时，应用才会访问 GitHub Releases 并验证更新清单的签名。",
    "faq.q6": "数据保存在哪里？",
    "faq.a6":
      "在侧边栏选择「更多」→「数据目录」即可打开对应文件夹。<br />macOS <code>~/Library/Application Support/SSH-Guard</code><br />Windows <code>%AppData%\\SSH-Guard</code><br />Linux <code>${XDG_CONFIG_HOME:-$HOME/.config}/SSH-Guard</code>",
    "faq.q7": "为什么 macOS 首次打开时提示无法验证开发者？",
    "faq.a7":
      "当前版本未经过 Apple 公证。先用同一发行版的 <code>SHA256SUMS.txt</code> 核对下载文件，再到系统设置的「隐私与安全性」中允许运行。",
    "faq.q8": "有网页版吗？支持单点登录或团队同步吗？",
    "faq.a8": "目前仅提供桌面应用。主机配置保存在本机，暂不支持单点登录（SSO）或在团队成员间同步主机。",
    "footer.analytics": "网站使用无 Cookie 的 Cloudflare Web Analytics。",
    "noscript":
      "未启用 JavaScript。自动平台识别和版本信息更新不可用，但所有下载会前往 GitHub Releases 最新版本页面。",
    "platform.downloadLinuxAMD64": "下载 Linux amd64 版",
    "platform.downloadLinuxARM64": "下载 Linux arm64 版",
    "platform.linuxAMD64": "Linux amd64",
    "platform.linuxARM64": "Linux arm64",
    "platform.linuxUnsupported": "当前 Linux 归档仅支持 amd64 和 arm64。可前往 GitHub Releases 查看全部版本。",
    "platform.linuxBaseline": "Linux 运行环境为 Ubuntu 24.04 LTS 的 X11 会话。",
    "platform.linuxMissing": "尚未找到对应架构的归档。请到 GitHub Releases 查看可用版本。",
    "platform.downloadMac": "下载 macOS 版",
    "platform.downloadMacIntel": "下载 Intel Mac 版",
    "platform.downloadWindows": "下载 Windows 版",
    "platform.downloadAll": "查看全部版本",
    "platform.overrideMac": "手动选择：macOS Apple Silicon",
    "platform.overrideMacIntel": "手动选择：Intel Mac",
    "platform.overrideWindowsInstaller": "手动选择：Windows 安装版",
    "platform.overrideWindowsPortable": "手动选择：Windows 绿色版",
    "platform.supportedNote": "支持 macOS 13+ (Apple Silicon、Intel)、Windows 10 (1809+) / 11 (x64) 和 Ubuntu 24.04 LTS X11 (amd64、arm64)",
    "platform.linuxSummary": "已识别：Linux",
    "platform.linuxNote": "无法确定 Linux 架构。运行 uname -m 后在下载区选择对应归档，或前往 GitHub Releases。",
    "platform.macIntelSummary": "已识别：Intel Mac",
    "platform.macIntelMissing": "当前发行版缺少 Intel Mac 安装包。请到 GitHub Releases 查看可用版本。",
    "platform.macUnknownSummary": "macOS：无法确认芯片架构",
    "platform.macUnknownNote":
      "请在「关于本机」中查看芯片或处理器，选择 Apple Silicon 或 Intel 版。",
    "platform.windowsArmSummary": "已识别：Windows ARM64（暂不支持）",
    "platform.windowsX64Only":
      "当前版本仅支持 Windows x64，可前往 GitHub Releases 查看全部产物。",
    "platform.mobileSummary": "已识别：移动设备",
    "platform.mobileNote": "请在 macOS、Windows 或 Linux 电脑上打开本页下载桌面端。",
    "platform.unknownSummary": "无法自动识别当前平台",
    "platform.unknownNote":
      "请选择下方对应平台下载，或前往 GitHub Releases 查看全部产物。",
    "platform.macArmSummary": "已识别：macOS Apple Silicon",
    "platform.windowsX64Summary": "已识别：Windows x64",
  },
  en: {
    "meta.title": "SSH-Guard · SSH desktop client",
    "meta.description":
      "Open-source SSH client for macOS, Windows and Linux with dual-pane SFTP and optional AI diagnostics. Dangerous commands are blocked before they run.",
    "meta.ogTitle": "SSH-Guard · SSH desktop client",
    "meta.ogDescription":
      "Manage SSH sessions and files, block risky commands, and use AI to troubleshoot when you need it.",
    "a11y.skip": "Skip to main content",
    "a11y.brandHome": "SSH-Guard home",
    "a11y.mainNav": "Main navigation",
    "a11y.menu": "Navigation menu",
    "a11y.language": "Change language",
    "a11y.expand": "Enlarge workspace screenshot",
    "a11y.close": "Close",
    "a11y.platform": "Choose a download platform",
    "a11y.downloadLinks": "Download and verification links",
    "a11y.cliInstall": "Package manager install commands",
    "a11y.footerNav": "Footer navigation",
    "nav.overview": "Overview",
    "nav.security": "Security",
    "nav.ai": "AI diagnostics",
    "nav.features": "Features",
    "nav.download": "Download",
    "nav.faq": "FAQ",
    "hero.lede":
      "Manage SSH sessions and files, block risky commands, and use AI to troubleshoot when you need it.",
    "hero.changelog": "Changelog",
    "hero.demo": "View demo",
    "hero.workspace": "Workspace preview",
    "hero.imageAlt":
      "SSH-Guard with command output on the left, running processes at the top right, and access logs below",
    "security.title": "Session security",
    "security.unlockTitle": "Local vault",
    "security.unlockBody":
      "SSH-Guard encrypts credentials locally and handles the master password only in memory.",
    "security.connectTitle": "Host key verification",
    "security.connectBody":
      "After your first check, SSH-Guard blocks the connection if the host fingerprint changes.",
    "security.inputTitle": "Command guard",
    "security.inputBody":
      "SSH-Guard checks commands against each host’s rules and logs blocked commands. Fill in the parameters of a multi-line script, preview it, then run it on selected hosts and review each result.",
    "security.guardDemo": "Command guard demo",
    "security.guardBanner": "Blocked recursive deletion of the root directory",
    "security.guardRun": "Run demo",
    "security.guardReset": "Reset",
    "security.guardDisclaimer": "Simulated demo. No command is executed.",
    "security.guardStatusBlocked": "Sent Ctrl+C · Logged BLOCKED_CMD",
    "security.guardStatusRunning": "Checking…",
    "security.guardRunAgain": "Run again",
    "ai.title": "AI diagnostics",
    "ai.setup": "AI is off by default. Choose a local or remote model in Terminal → AI Settings. Review the redacted request before sending it.",
    "ai.fleetTitle": "Compare multiple hosts",
    "ai.fleetBody": "Compare disk usage, inodes and kernel versions. Approve individual read-only checks or observe a rollout across hosts. Compare error rates, service versions and upstream ports, inspect the first failure and export a Markdown report.",
    "ai.fleetAlt": "Root filesystem usage across multiple hosts",
    "ai.fleetZoom": "Enlarge the host comparison",
    "ai.chatTitle": "Chat and command completion",
    "ai.chatBody": "Each pane has its own chat. Ask about selected output, investigate a failed connection, or generate and complete commands. Edit a suggestion in the SSH draft. The command guard checks it when you press Enter.",
    "ai.chatAlt": "Terminal output alongside the AI chat sidebar",
    "ai.chatZoom": "Enlarge the terminal chat",
    "ai.reviewTitle": "SFTP configuration review",
    "ai.reviewBody": "Review configuration changes one block at a time in the SFTP editor. Save manually or hand the draft to Agent. Approve backup, save and service operations individually, then verify the fix with real requests.",
    "ai.reviewAlt": "Configuration changes with individual checkboxes in the SFTP editor",
    "ai.reviewZoom": "Enlarge the configuration review",
    "ai.summaryTitle": "Summarize recordings",
    "ai.summaryBody": "Select a time range and review the redacted output. Check each finding, action and result against the timestamps, then export the summary as Markdown. Older recordings without source verification require a local model.",
    "ai.summaryAlt": "Recording summary with timestamps for actions and verification results",
    "ai.summaryZoom": "Enlarge the recording summary",
    "features.title": "Workspace features",
    "features.localShellTitle": "Split terminals",
    "features.localShellBody":
      "Switch between SSH and local shells. Split an SSH tab into up to four panes and sync input across them. With tmux on the server, detach a session and reattach to it when you restore your workspace.",
    "features.sftpTitle": "SFTP file manager",
    "features.sftpBody":
      "Drag files and folders between two panes to transfer them to or from your computer, or copy between servers. Create and extract archives, resume transfers, and keep read, write, and execute permissions when editing files.",
    "features.replayTitle": "Recording and playback",
    "features.replayBody":
      "Choose which hosts to record. Recordings are encrypted locally and can be played at 1×, 2×, or 4× speed or exported as unencrypted <code>.cast</code> files.",
    "features.inventoryTitle": "Host management",
    "features.inventoryBody":
      "Preview and import hosts from <code>~/.ssh/config</code> or seven clients including Xshell and FinalShell. Drag hosts into nested groups, edit tags in bulk, and search JumpServer assets.",
    "features.monitorTitle": "Resource monitor",
    "features.monitorBody":
      "Track the last minute of CPU and network activity on a Linux host alongside your terminal. Check memory, disk, and process usage, or pause and resume sampling.",
    "features.routingTitle": "Jump hosts and forwarding",
    "features.routingBody":
      "Connect through jump hosts or HTTP and SOCKS5 proxies. Background tunnels bind to loopback, stay open when you close a tab, and reconnect after a network outage. Choose which tunnels start on unlock. Locking the vault stops them all.",
    "features.credentialsTitle": "Keys and authentication",
    "features.credentialsBody":
      "Several hosts can use the same private key from the key library, so you only need to rotate it once. You can also use OpenSSH user certificates, your local SSH agent, or keyboard-interactive authentication.",
    "features.backupTitle": "Backup and restore",
    "features.backupBody":
      "Export an encrypted copy of the vault with a separate backup password. Older backups still use their original backup password after you change the master password.",
    "features.preferencesTitle": "Terminal preferences",
    "features.preferencesBody":
      "Choose a light or dark interface. Match the terminal colors to it or pick a separate scheme. Adjust fonts, line height, cursor style, and scrollback, and set highlighting rules by host or tag.",
    "download.title": "Download and install",
    "download.releaseLatest": "Latest",
    "download.auto": "Auto-detect",
    "download.windowsInstaller": "Windows installer",
    "download.windowsPortable": "Windows portable",
    "download.retry": "Retry",
    "download.recommend": "Recommended",
    "download.macCardCopy": "Check About This Mac. Choose arm64 for Apple silicon or amd64 for an Intel processor.",
    "download.downloadDmg": "Download .dmg",
    "download.windowsInstallerCopy":
      "The setup wizard adds a Start menu shortcut and an uninstaller.",
    "download.downloadInstaller": "Download installer",
    "download.windowsPortableCopy":
      "Run the downloaded executable directly, without installing it.",
    "download.downloadPortable": "Download portable",
    "download.cliTitle": "Install via package manager",
    "download.cliCopy": "Copy",
    "download.cliCopied": "Copied",
    "download.cliCopyFailed": "Copy failed",
    "download.verifySums": "Verify SHA256SUMS.txt",
    "download.allReleases": "All releases",
    "download.gatekeeperGuide": "macOS Gatekeeper fix guide",
    "download.macFirstOpenLabel": "First launch on macOS",
    "download.macFirstOpenBody":
      "If Gatekeeper blocks the first launch, use the repository script to clear the quarantine attribute and re-sign locally:",
    "download.windowsFirstOpenLabel": "Windows installation options",
    "download.dataPermissions":
      "Vaults, audit records, and encrypted <code>.cast.enc</code> recordings are readable only by the local user by default.",
    "download.releaseErrorRetry":
      "Could not load the latest version. Retrying will not affect existing download links.",
    "download.releaseErrorMeta":
      "Could not load the latest version; downloads will still open GitHub Releases.",
    "download.downloadArchive": "Download archive",
    "download.downloadDeb": "Download .deb",
    "download.viewRelease": "View release",
    "download.linuxFirstOpenLabel": "First launch on Linux",
    "download.linuxFirstOpenBody": "Use <code>uname -m</code> to choose amd64 for <code>x86_64</code> or arm64 for <code>aarch64</code>. For <code>.tar.gz</code>, install <code>libgtk-3-0t64</code> and <code>fonts-noto-cjk</code> on Ubuntu 24.04 LTS with X11. Download <code>SHA256SUMS.txt</code> from the same release and run <code>sha256sum --ignore-missing -c SHA256SUMS.txt</code>. After verification, extract the archive to a separate directory and run <code>./ssh-guard</code> there.",
    "download.linuxDebBody": "For a <code>.deb</code> package, run the matching <code>apt</code> command in the download directory.",
    "faq.title": "Frequently asked questions",
    "faq.q1": "Does SSH-Guard upload my credentials?",
    "faq.a1":
      "SSH-Guard encrypts SSH credentials on your device and excludes vault credentials from AI requests. The app requires no account and collects no telemetry.",
    "faq.aiQuestion": "What does the AI model receive?",
    "faq.aiAnswer": "Review the redacted question and selected context before sending. For a single host, you can separately authorize automatic sharing of selected metrics within the task’s limits. Each multi-host request needs confirmation and follows the strictest policy across all hosts and jumps.",
    "faq.upgradeQuestion": "What should I back up before upgrading to 2.1?",
    "faq.upgradeAnswer": "Quit the app and back up the entire data directory. The first launch upgrades the database. Use the original copy to downgrade. Offline vault backups exclude host memory, task history and runbooks. After restoring one, configure the model, API key and access policies again.",
    "faq.q2": "How do I move my vault to a new computer?",
    "faq.a2":
      "On the old computer, choose Security → Export Encrypted Backup and set a backup password. On the new computer, start with an empty data directory, choose Security → Restore from Backup, enter the backup password, and set a new master password.",
    "faq.q3": "What happens if a host fingerprint changes?",
    "faq.a3":
      "SSH-Guard blocks the connection and records <code>MITM_ALERT</code> in the audit log. You can reconnect once you verify and trust the new fingerprint.",
    "faq.q4": "Which commands does SSH-Guard block?",
    "faq.a4":
      "Built-in rules cover actions such as recursively deleting the root directory, formatting disks, and overwriting block devices. You can add rules and host exceptions. Review commands before running them, as only enabled rules apply.",
    "faq.q5": "Does the app check for updates in the background?",
    "faq.a5":
      "The app contacts GitHub Releases and verifies the signed update manifest only when you select Check for Updates.",
    "faq.q6": "Where is data stored?",
    "faq.a6":
      "Choose More → Data Directory in the sidebar to open the folder.<br />macOS <code>~/Library/Application Support/SSH-Guard</code><br />Windows <code>%AppData%\\SSH-Guard</code><br />Linux <code>${XDG_CONFIG_HOME:-$HOME/.config}/SSH-Guard</code>",
    "faq.q7": "Why does macOS warn about an unidentified developer?",
    "faq.a7":
      "The current release lacks Apple notarization. Verify the download against <code>SHA256SUMS.txt</code> from the same release, then allow the app to open in System Settings → Privacy &amp; Security.",
    "faq.q8": "Is there a web version, single sign-on, or team sync?",
    "faq.a8":
      "SSH-Guard is available as a desktop app only. Host settings stay on each computer. Single sign-on (SSO) and team sync are currently unavailable.",
    "footer.analytics": "This site uses cookie-free Cloudflare Web Analytics.",
    "noscript":
      "JavaScript is disabled. Automatic platform detection and version updates are unavailable, but every download still opens the latest GitHub Releases page.",
    "platform.downloadLinuxAMD64": "Download for Linux amd64",
    "platform.downloadLinuxARM64": "Download for Linux arm64",
    "platform.linuxAMD64": "Linux amd64",
    "platform.linuxARM64": "Linux arm64",
    "platform.linuxUnsupported": "Linux archives are available for amd64 and arm64. See GitHub Releases for the full list.",
    "platform.linuxBaseline": "Linux runtime baseline: Ubuntu 24.04 LTS with an X11 session.",
    "platform.linuxMissing": "No matching archive was found. See GitHub Releases for available versions.",
    "platform.downloadMac": "Download for macOS",
    "platform.downloadMacIntel": "Download for Intel Mac",
    "platform.downloadWindows": "Download for Windows",
    "platform.downloadAll": "View all releases",
    "platform.overrideMac": "Manual selection: macOS Apple Silicon",
    "platform.overrideMacIntel": "Manual selection: Intel Mac",
    "platform.overrideWindowsInstaller": "Manual selection: Windows installer",
    "platform.overrideWindowsPortable": "Manual selection: Windows portable",
    "platform.supportedNote": "macOS 13+ (Apple Silicon and Intel), Windows 10 (1809+) / 11 (x64), and Ubuntu 24.04 LTS X11 (amd64 and arm64)",
    "platform.linuxSummary": "Detected: Linux",
    "platform.linuxNote": "Linux architecture is unknown. Run uname -m and choose the matching archive below, or visit GitHub Releases.",
    "platform.macIntelSummary": "Detected: Intel Mac",
    "platform.macIntelMissing": "This release has no Intel Mac installer. Check GitHub Releases for available versions.",
    "platform.macUnknownSummary": "macOS: chip architecture unknown",
    "platform.macUnknownNote":
      "Check the chip or processor in About This Mac and select Apple Silicon or Intel.",
    "platform.windowsArmSummary": "Detected: Windows ARM64 (not supported yet)",
    "platform.windowsX64Only":
      "This release supports Windows x64 only. Visit GitHub Releases to see all artifacts.",
    "platform.mobileSummary": "Detected: mobile device",
    "platform.mobileNote":
      "Open this page on a macOS, Windows, or Linux computer to download the desktop app.",
    "platform.unknownSummary": "Could not detect your platform",
    "platform.unknownNote":
      "Choose a platform below, or visit GitHub Releases to see all artifacts.",
    "platform.macArmSummary": "Detected: macOS Apple Silicon",
    "platform.windowsX64Summary": "Detected: Windows x64",
  },
  ja: {
    "meta.title": "SSH-Guard · SSH デスクトップクライアント",
    "meta.description":
      "macOS、Windows、Linux 向けのオープンソース SSH クライアント。端末内の暗号化保管庫、コマンドガード、2 ペインの SFTP に加え、必要に応じて AI で複数のホストを診断できます。",
    "meta.ogTitle": "SSH-Guard · SSH デスクトップクライアント",
    "meta.ogDescription": "SSH セッションとファイルを管理し、危険なコマンドをブロック。必要に応じて AI で障害の原因を調べられます。",
    "a11y.skip": "メインコンテンツへ移動",
    "a11y.brandHome": "SSH-Guard ホーム",
    "a11y.mainNav": "メインナビゲーション",
    "a11y.menu": "ナビゲーションメニュー",
    "a11y.language": "言語を切り替える",
    "a11y.expand": "ワークスペースの画像を拡大",
    "a11y.close": "閉じる",
    "a11y.platform": "ダウンロードする OS を選択",
    "a11y.downloadLinks": "ダウンロードと検証のリンク",
    "a11y.cliInstall": "パッケージマネージャーのインストールコマンド",
    "a11y.footerNav": "フッターナビゲーション",
    "nav.overview": "概要",
    "nav.security": "セキュリティ",
    "nav.ai": "AI 診断",
    "nav.features": "機能",
    "nav.download": "ダウンロード",
    "nav.faq": "よくある質問",
    "hero.lede": "SSH セッションとファイルを管理し、危険なコマンドをブロック。必要に応じて AI で障害の原因を調べられます。",
    "hero.changelog": "変更履歴",
    "hero.demo": "デモを見る",
    "hero.workspace": "ワークスペースのプレビュー",
    "hero.imageAlt":
      "SSH-Guard の 3 分割ターミナル。左にコマンド出力、右上にプロセス一覧、右下にアクセスログを表示",
    "security.title": "セッションの保護",
    "security.unlockTitle": "ローカル保管庫",
    "security.unlockBody": "認証情報は端末内で暗号化して保存し、マスターパスワードはメモリ上でのみ扱います。",
    "security.connectTitle": "ホスト鍵の照合",
    "security.connectBody": "初回接続時にホスト鍵の指紋を確認し、次回以降に指紋が変わると接続をブロックします。",
    "security.inputTitle": "危険なコマンドのブロック",
    "security.inputBody": "ブロック規則に一致したコマンドは実行を止め、監査ログに記録します。複数行のスクリプトに引数を指定し、内容を確認してから一括実行できます。規則の判定と実行結果はホストごとに確認できます。",
    "security.guardDemo": "コマンドのブロック例",
    "security.guardBanner": "ルートディレクトリの再帰削除をブロックしました",
    "security.guardRun": "デモを実行",
    "security.guardReset": "リセット",
    "security.guardDisclaimer": "シミュレーションです。コマンドは実行されません。",
    "security.guardStatusBlocked": "Ctrl+C を送信 · BLOCKED_CMD を記録",
    "security.guardStatusRunning": "確認中…",
    "security.guardRunAgain": "もう一度実行",
    "ai.title": "AI による障害診断",
    "ai.setup": "初期設定では AI はオフです。「Terminal → AI Settings」でローカルまたはリモートのモデルを選び、送信前に機密情報をマスクした内容を確認できます。",
    "ai.fleetTitle": "複数ホストの診断",
    "ai.fleetBody": "ディスク、inode、カーネルのバージョンを比較し、読み取り専用のチェックを個別に許可できます。リリース時は複数ホストを一定時間監視し、エラー率、サービスのバージョン、上流ポートを比較して最初の異常を特定し、Markdown でレポートを出力できます。",
    "ai.fleetAlt": "複数のホストのルートファイルシステム使用率を比較した画面",
    "ai.fleetZoom": "ホストの比較画面を拡大",
    "ai.chatTitle": "対話とコマンド補完",
    "ai.chatBody": "ペインごとにチャットを開き、選んだ出力について質問したり、接続失敗の原因を調べたりできます。AI が生成・補完したコマンドは SSH の下書きで編集でき、Enter キーで送信する際にコマンドガードが確認します。",
    "ai.chatAlt": "ターミナルの出力と右側の AI チャット",
    "ai.chatZoom": "ターミナルのチャット画面を拡大",
    "ai.reviewTitle": "SFTP での設定レビュー",
    "ai.reviewBody": "SFTP エディターで設定の差分を個別に確認できます。手動で保存するか、下書きを Agent に渡し、バックアップ、保存、サービス操作を個別に承認して、実際のリクエストで修正結果を検証できます。",
    "ai.reviewAlt": "SFTP エディターで個別に採用できる設定の差分",
    "ai.reviewZoom": "設定のレビュー画面を拡大",
    "ai.summaryTitle": "セッション録画の要約",
    "ai.summaryBody": "録画の区間を指定し、機密情報をマスクした出力を確認します。問題、操作、検証結果を時刻と照らし合わせ、要約を Markdown で書き出せます。記録元を確認できない旧形式の録画にはローカルモデルのみ使用できます。",
    "ai.summaryAlt": "操作と検証結果の時刻を示す録画の要約",
    "ai.summaryZoom": "録画の要約画面を拡大",
    "features.title": "ワークスペースの機能",
    "features.localShellTitle": "ターミナルの分割",
    "features.localShellBody":
      "SSH とローカルシェルをタブで切り替え、SSH タブを最大 4 分割して入力を同期できます。サーバーに tmux があれば、セッションを切り離し、ワークスペースの復元時に元の作業に戻れます。",
    "features.sftpTitle": "SFTP ファイル管理",
    "features.sftpBody":
      "2 つのペイン間でファイルやフォルダをドラッグし、手元の端末とサーバー間で転送したり、サーバー間でコピーしたりできます。圧縮・展開や転送の再開に対応し、編集時は読み取り・書き込み・実行権限を保持します。",
    "features.replayTitle": "セッションの録画と再生",
    "features.replayBody":
      "ホストごとに録画の有無を設定でき、録画は端末内で暗号化して保存されます。等速、2 倍速、4 倍速で再生したり、暗号化されていない <code>.cast</code> ファイルとして書き出したりできます。",
    "features.inventoryTitle": "ホスト管理",
    "features.inventoryBody":
      "<code>~/.ssh/config</code> や Xshell、FinalShell など 7 種類のクライアントからホストを確認して取り込めます。ドラッグで階層ごとにホストを整理し、タグの一括編集や JumpServer 資産の検索もできます。",
    "features.monitorTitle": "リソースモニター",
    "features.monitorBody":
      "ターミナルの横で Linux ホストの直近 1 分間の CPU 使用率と通信量をグラフで確認できます。メモリ、ディスク、プロセスの使用状況も確認でき、計測は一時停止・再開できます。",
    "features.routingTitle": "踏み台とポート転送",
    "features.routingBody":
      "多段の踏み台や HTTP、SOCKS5 プロキシを利用できます。バックグラウンドトンネルはループバック専用で、タブを閉じても動作し、切断時は再接続します。保管庫のロック解除時に起動するトンネルを選べます。ロックするとすべて停止します。",
    "features.credentialsTitle": "鍵と認証",
    "features.credentialsBody":
      "複数のホストで鍵ライブラリの秘密鍵を共有し、一度の操作で更新できます。OpenSSH ユーザー証明書、ローカルの SSH エージェント、キーボード対話型認証も利用できます。",
    "features.backupTitle": "バックアップと復元",
    "features.backupBody":
      "保管庫を専用のバックアップパスワードで暗号化して書き出せます。マスターパスワードを変更した後も、以前のバックアップは作成時のバックアップパスワードで復元できます。",
    "features.preferencesTitle": "ターミナル設定",
    "features.preferencesBody":
      "ライトとダークを切り替え、ターミナルの配色は画面に合わせるか個別に選べます。フォント、行間、カーソル、出力履歴の保存量を調整し、ホストやタグごとにハイライト規則を設定できます。",
    "download.title": "ダウンロード",
    "download.releaseLatest": "最新版",
    "download.auto": "自動検出",
    "download.windowsInstaller": "Windows インストーラー",
    "download.windowsPortable": "Windows ポータブル版",
    "download.retry": "再試行",
    "download.recommend": "推奨",
    "download.macCardCopy": "「この Mac について」でチップまたはプロセッサを確認し、Apple シリコンなら arm64、Intel なら amd64 を選んでください。",
    "download.downloadDmg": ".dmg 版",
    "download.windowsInstallerCopy": "ウィザードでインストールすると、スタートメニューにショートカットが追加され、アンインストーラーも使えます。",
    "download.downloadInstaller": "インストーラー",
    "download.windowsPortableCopy": "ダウンロードしたファイルをインストールせずに直接実行できます。",
    "download.downloadPortable": "ポータブル版",
    "download.cliTitle": "パッケージマネージャーでインストール",
    "download.cliCopy": "コピー",
    "download.cliCopied": "コピー済み",
    "download.cliCopyFailed": "コピー失敗",
    "download.verifySums": "SHA256SUMS.txt を確認",
    "download.allReleases": "リリース一覧",
    "download.gatekeeperGuide": "macOS Gatekeeper 修復ガイド",
    "download.macFirstOpenLabel": "macOS で初めて開く場合",
    "download.macFirstOpenBody":
      "初回起動が Gatekeeper にブロックされた場合は、リポジトリ内のスクリプトで隔離属性を解除し、ローカルで再署名できます：",
    "download.windowsFirstOpenLabel": "Windows のインストール方法",
    "download.dataPermissions":
      "保険庫、監査記録、暗号化 <code>.cast.enc</code> 録画は既定でローカルユーザーのみ読み取り可能です。",
    "download.releaseErrorRetry":
      "最新バージョン情報を取得できませんでした。再試行しても既存のダウンロードリンクには影響しません。",
    "download.releaseErrorMeta":
      "最新バージョン情報を取得できませんでした。ダウンロードは引き続き GitHub Releases に移動します。",
    "download.downloadArchive": "アーカイブ",
    "download.downloadDeb": ".deb",
    "download.viewRelease": "リリースを確認",
    "download.linuxFirstOpenLabel": "Linux での初回起動",
    "download.linuxFirstOpenBody": "<code>uname -m</code> が <code>x86_64</code> なら amd64、<code>aarch64</code> なら arm64 を選びます。<code>.tar.gz</code> を使う場合は Ubuntu 24.04 LTS の X11 セッションで <code>libgtk-3-0t64</code> と <code>fonts-noto-cjk</code> をインストールしてください。同じリリースの <code>SHA256SUMS.txt</code> を取得し、<code>sha256sum --ignore-missing -c SHA256SUMS.txt</code> で検証します。検証後、アーカイブを専用ディレクトリに展開して <code>./ssh-guard</code> を実行します。",
    "download.linuxDebBody": "<code>.deb</code> の場合は、ダウンロード先のディレクトリで該当する <code>apt</code> コマンドを実行します。",
    "faq.title": "よくある質問",
    "faq.q1": "SSH-Guard は認証情報をアップロードしますか？",
    "faq.a1": "SSH の認証情報は端末内で暗号化して保存され、保管庫の認証情報は AI への送信対象から除外されます。アカウント登録は不要で、アプリはテレメトリを収集しません。",
    "faq.aiQuestion": "AI には何が送信されますか？",
    "faq.aiAnswer": "機密情報をマスクした質問と選択した資料を確認してから送信します。単一ホストの診断や監視では、選んだ指標の自動送信をタスクの上限内で別途許可できます。複数ホストの分析は毎回確認が必要で、踏み台を含む全ホストのうち最も厳しい制限が適用されます。",
    "faq.upgradeQuestion": "2.1 への更新前に何をバックアップすればよいですか？",
    "faq.upgradeAnswer": "アプリを終了し、データディレクトリ全体をバックアップしてください。初回起動時にデータベースが更新されるため、旧版に戻すには更新前のコピーが必要です。オフラインの保管庫バックアップにはホストの記憶、タスク履歴、運用手順は含まれません。復元後はモデル、API キー、アクセス制限を再設定してください。",
    "faq.q2": "別のパソコンに保管庫を移すには？",
    "faq.a2":
      "元のパソコンで「Security」→「Export Encrypted Backup」を選び、バックアップパスワードを設定します。新しいパソコンで空のデータディレクトリを使って起動し、「Security」→「Restore from Backup」を選び、バックアップパスワードと新しいマスターパスワードを入力します。",
    "faq.q3": "ホスト鍵の指紋が変わるとどうなりますか？",
    "faq.a3": "接続をブロックし、監査ログに <code>MITM_ALERT</code> を記録します。新しい指紋を照合して信頼する操作を行うと、再接続できます。",
    "faq.q4": "どのようなコマンドがブロックされますか？",
    "faq.a4":
      "ルートディレクトリの再帰削除、ディスクのフォーマット、ブロックデバイスの上書きなどが対象です。独自の規則やホスト別の例外を追加できます。有効な規則に一致する操作だけが対象なので、実行前にコマンドを確認してください。",
    "faq.q5": "アプリはバックグラウンドで更新を確認しますか？",
    "faq.a5": "「Check for Updates」を選んだときだけ GitHub Releases にアクセスし、更新情報の署名を検証します。",
    "faq.q6": "データはどこに保存されますか？",
    "faq.a6":
      "サイドバーの「More」→「Data Directory」で保存先を開けます。<br />macOS <code>~/Library/Application Support/SSH-Guard</code><br />Windows <code>%AppData%\\SSH-Guard</code><br />Linux <code>${XDG_CONFIG_HOME:-$HOME/.config}/SSH-Guard</code>",
    "faq.q7": "初回起動時に macOS で開発元を確認できないと表示されるのはなぜですか？",
    "faq.a7":
      "現行版は Apple の公証を受けていません。同じリリースの <code>SHA256SUMS.txt</code> でダウンロードしたファイルを検証し、システム設定の「プライバシーとセキュリティ」で起動を許可してください。",
    "faq.q8": "Web 版やシングルサインオン、チームでの同期に対応していますか？",
    "faq.a8": "現在はデスクトップ版のみです。ホスト設定は端末ごとに保存され、シングルサインオン（SSO）やチーム内での同期には未対応です。",
    "footer.analytics":
      "このサイトは Cookie を使用しない Cloudflare Web Analytics を利用しています。",
    "noscript":
      "JavaScript が無効です。自動プラットフォーム検出とバージョン情報の更新は利用できませんが、すべてのダウンロードは GitHub Releases の最新ページに移動します。",
    "platform.downloadLinuxAMD64": "Linux amd64 版をダウンロード",
    "platform.downloadLinuxARM64": "Linux arm64 版をダウンロード",
    "platform.linuxAMD64": "Linux amd64",
    "platform.linuxARM64": "Linux arm64",
    "platform.linuxUnsupported": "Linux アーカイブは amd64 と arm64 に対応しています。全バージョンは GitHub Releases で確認できます。",
    "platform.linuxBaseline": "Linux の動作環境は Ubuntu 24.04 LTS の X11 セッションです。",
    "platform.linuxMissing": "対応するアーカイブが見つかりません。GitHub Releases で利用できるバージョンを確認してください。",
    "platform.downloadMac": "macOS 版をダウンロード",
    "platform.downloadMacIntel": "Intel Mac 版をダウンロード",
    "platform.downloadWindows": "Windows 版をダウンロード",
    "platform.downloadAll": "リリース一覧",
    "platform.overrideMac": "手動選択：macOS Apple Silicon",
    "platform.overrideMacIntel": "手動選択：Intel Mac",
    "platform.overrideWindowsInstaller": "手動選択：Windows インストーラー",
    "platform.overrideWindowsPortable": "手動選択：Windows ポータブル版",
    "platform.supportedNote": "macOS 13+（Apple Silicon、Intel）、Windows 10（1809+）/ 11（x64）、Ubuntu 24.04 LTS X11（amd64、arm64）に対応",
    "platform.linuxSummary": "検出：Linux",
    "platform.linuxNote": "Linux のアーキテクチャを確認できません。uname -m を実行し、対応するアーカイブを選ぶか、GitHub Releases を開いてください。",
    "platform.macIntelSummary": "検出：Intel Mac",
    "platform.macIntelMissing": "このリリースには Intel Mac 用のインストーラがありません。GitHub Releases で利用可能なバージョンを確認してください。",
    "platform.macUnknownSummary": "macOS：チップアーキテクチャを確認できません",
    "platform.macUnknownNote":
      "「この Mac について」でチップまたはプロセッサを確認し、Apple Silicon 版か Intel 版を選んでください。",
    "platform.windowsArmSummary": "検出：Windows ARM64（未対応）",
    "platform.windowsX64Only":
      "現在のバージョンは Windows x64 のみ対応しています。GitHub Releases ですべての成果物を確認できます。",
    "platform.mobileSummary": "検出：モバイルデバイス",
    "platform.mobileNote":
      "デスクトップ版をダウンロードするには、macOS、Windows、または Linux のコンピューターでこのページを開いてください。",
    "platform.unknownSummary": "現在のプラットフォームを自動検出できません",
    "platform.unknownNote":
      "下の対応プラットフォームを選択するか、GitHub Releases ですべての成果物を確認してください。",
    "platform.macArmSummary": "検出：macOS Apple Silicon",
    "platform.windowsX64Summary": "検出：Windows x64",
  },
  ko: {
    "meta.title": "SSH-Guard · SSH 데스크톱 클라이언트",
    "meta.description":
      "macOS, Windows, Linux용 오픈 소스 SSH 클라이언트입니다. 로컬 암호화 보관소, 명령 보호, 듀얼 패널 SFTP를 제공하며, 필요할 때 AI로 여러 호스트를 진단할 수 있습니다.",
    "meta.ogTitle": "SSH-Guard · SSH 데스크톱 클라이언트",
    "meta.ogDescription": "SSH 세션과 파일을 관리하고 위험한 명령을 차단합니다. 필요할 때는 AI로 문제의 원인을 살펴보세요.",
    "a11y.skip": "본문으로 건너뛰기",
    "a11y.brandHome": "SSH-Guard 홈",
    "a11y.mainNav": "기본 탐색",
    "a11y.menu": "탐색 메뉴",
    "a11y.language": "언어 변경",
    "a11y.expand": "작업 공간 스크린샷 확대",
    "a11y.close": "닫기",
    "a11y.platform": "다운로드할 플랫폼 선택",
    "a11y.downloadLinks": "다운로드 및 검증 링크",
    "a11y.cliInstall": "패키지 관리자 설치 명령",
    "a11y.footerNav": "바닥글 탐색",
    "nav.overview": "개요",
    "nav.security": "보안",
    "nav.ai": "AI 진단",
    "nav.features": "기능",
    "nav.download": "다운로드",
    "nav.faq": "자주 묻는 질문",
    "hero.lede": "SSH 세션과 파일을 관리하고 위험한 명령을 차단합니다. 필요할 때는 AI로 문제의 원인을 살펴보세요.",
    "hero.changelog": "변경 내역",
    "hero.demo": "데모 보기",
    "hero.workspace": "작업 공간 미리보기",
    "hero.imageAlt":
      "SSH-Guard의 3분할 터미널. 왼쪽에 명령 출력, 오른쪽 위에 프로세스 목록, 오른쪽 아래에 액세스 로그가 표시됩니다.",
    "security.title": "세션 보호",
    "security.unlockTitle": "로컬 보관소",
    "security.unlockBody": "인증 정보는 기기에 암호화해 저장하고 마스터 비밀번호는 메모리에서만 처리합니다.",
    "security.connectTitle": "호스트 키 지문 확인",
    "security.connectBody": "처음 연결할 때 호스트 키 지문을 확인하고 이후 지문이 바뀌면 연결을 차단합니다.",
    "security.inputTitle": "위험한 명령 차단",
    "security.inputBody": "차단 규칙에 해당하는 명령은 실행을 막고 감사 로그에 기록합니다. 여러 줄의 스크립트에 매개변수를 입력하고 내용을 미리 본 뒤 선택한 호스트에서 일괄 실행하세요. 규칙 검사와 실행 결과는 호스트별로 확인할 수 있습니다.",
    "security.guardDemo": "명령 차단 데모",
    "security.guardBanner": "루트 디렉터리 재귀 삭제를 차단했습니다",
    "security.guardRun": "데모 실행",
    "security.guardReset": "초기화",
    "security.guardDisclaimer": "시뮬레이션입니다. 어떤 명령도 실행되지 않습니다.",
    "security.guardStatusBlocked": "Ctrl+C 전송 · BLOCKED_CMD 기록됨",
    "security.guardStatusRunning": "확인 중…",
    "security.guardRunAgain": "다시 실행",
    "ai.title": "AI 문제 진단",
    "ai.setup": "AI는 기본적으로 꺼져 있습니다. Terminal → AI Settings에서 로컬 또는 원격 모델을 선택하고, 보내기 전에 민감한 정보가 가려진 내용을 확인하세요.",
    "ai.fleetTitle": "여러 호스트 비교",
    "ai.fleetBody": "디스크와 inode 사용량, 커널 버전을 비교하고 읽기 전용 점검을 개별 승인합니다. 배포 중 여러 호스트를 일정 시간 관찰하며 오류율, 서비스 버전, 업스트림 포트를 비교하고 최초 이상 시점을 확인한 뒤 Markdown 보고서를 내보낼 수 있습니다.",
    "ai.fleetAlt": "여러 호스트의 루트 파일 시스템 사용률 비교",
    "ai.fleetZoom": "호스트 비교 화면 확대",
    "ai.chatTitle": "터미널 대화와 명령 완성",
    "ai.chatBody": "각 창에서 별도로 대화하며 선택한 출력에 대해 질문하거나 연결 실패 원인을 분석하세요. AI가 생성하거나 완성한 명령은 SSH 초안에서 수정할 수 있습니다. Enter를 눌러 전송할 때 명령 보호 규칙이 적용됩니다.",
    "ai.chatAlt": "터미널 출력과 오른쪽 AI 대화 패널",
    "ai.chatZoom": "터미널 대화 화면 확대",
    "ai.reviewTitle": "SFTP 설정 파일 검토",
    "ai.reviewBody": "SFTP 편집기에서 설정 변경 사항을 블록별로 검토합니다. 직접 저장하거나 초안을 Agent에 넘겨 백업, 저장, 서비스 작업을 개별 승인하고 실제 요청으로 수정 결과를 검증할 수 있습니다.",
    "ai.reviewAlt": "SFTP 편집기에서 개별 적용할 수 있는 설정 변경 내역",
    "ai.reviewZoom": "설정 검토 화면 확대",
    "ai.summaryTitle": "세션 녹화 요약",
    "ai.summaryBody": "녹화 구간을 선택하고 민감한 정보가 가려진 출력을 확인하세요. 문제와 조치, 검증 결과를 시간별로 살펴보고 요약을 Markdown으로 내보낼 수 있습니다. 출처를 확인할 수 없는 이전 녹화에는 로컬 모델만 사용할 수 있습니다.",
    "ai.summaryAlt": "조치와 검증 결과에 시각이 표시된 녹화 요약",
    "ai.summaryZoom": "녹화 요약 화면 확대",
    "features.title": "작업 공간 기능",
    "features.localShellTitle": "터미널 분할",
    "features.localShellBody":
      "SSH 세션과 로컬 터미널을 탭으로 전환하고 SSH 탭을 최대 네 개의 창으로 나눠 입력을 동기화하세요. 서버에 tmux가 설치되어 있으면 세션을 분리했다가 작업 공간을 복원할 때 다시 연결할 수 있습니다.",
    "features.sftpTitle": "SFTP 파일 관리",
    "features.sftpBody":
      "두 패널 사이에서 파일과 폴더를 드래그해 내 컴퓨터와 서버 간에 전송하거나 두 서버 간에 복사하세요. 압축과 압축 해제, 중단된 전송 재개를 지원합니다. 원격 파일을 편집할 때 읽기·쓰기·실행 권한을 유지합니다.",
    "features.replayTitle": "세션 녹화 및 재생",
    "features.replayBody":
      "호스트별로 녹화 여부를 설정할 수 있으며 녹화 파일은 기기에 암호화해 저장합니다. 1배속, 2배속, 4배속으로 재생하거나 암호화되지 않은 <code>.cast</code> 파일로 내보낼 수 있습니다.",
    "features.inventoryTitle": "호스트 관리",
    "features.inventoryBody":
      "<code>~/.ssh/config</code> 또는 Xshell, FinalShell 등 7개 클라이언트에서 호스트를 미리 보고 가져오세요. 호스트를 하위 그룹으로 드래그해 정리하고 태그를 일괄 편집하거나 JumpServer 자산을 검색할 수 있습니다.",
    "features.monitorTitle": "리소스 모니터",
    "features.monitorBody":
      "터미널 옆에서 Linux 호스트의 최근 1분간 CPU 사용률과 네트워크 트래픽을 그래프로 확인하세요. 메모리, 디스크, 프로세스 사용량을 살펴보고 측정을 일시 중지하거나 재개할 수 있습니다.",
    "features.routingTitle": "점프 호스트 및 포트 포워딩",
    "features.routingBody":
      "다단계 점프 호스트와 HTTP, SOCKS5 프록시를 지원합니다. 백그라운드 터널은 루프백 주소에서만 수신하며 탭을 닫아도 유지되고 연결이 끊기면 자동으로 재연결됩니다. 보관소 잠금 해제 시 시작할 터널을 선택하세요. 보관소를 잠그면 모든 터널이 중지됩니다.",
    "features.credentialsTitle": "키 및 인증",
    "features.credentialsBody":
      "여러 호스트가 키 보관함의 같은 개인 키를 사용하면 한 곳에서 키를 교체할 수 있습니다. OpenSSH 사용자 인증서, 로컬 SSH 에이전트, 키보드 대화형 인증도 지원합니다.",
    "features.backupTitle": "백업 및 복원",
    "features.backupBody":
      "보관소를 별도의 백업 비밀번호로 암호화해 파일로 내보낼 수 있습니다. 마스터 비밀번호를 변경한 뒤에도 기존 백업은 백업 당시의 비밀번호로 복원합니다.",
    "features.preferencesTitle": "터미널 설정",
    "features.preferencesBody":
      "밝은 모드와 어두운 모드를 전환하고 터미널 색상을 화면에 맞추거나 별도로 설정할 수 있습니다. 글꼴, 줄 높이, 커서 모양, 출력 기록 보관량을 조절하고 호스트나 태그별로 강조 규칙을 지정합니다.",
    "download.title": "다운로드 및 설치",
    "download.releaseLatest": "최신 버전",
    "download.auto": "자동 감지",
    "download.windowsInstaller": "Windows 설치 프로그램",
    "download.windowsPortable": "Windows 포터블",
    "download.retry": "재시도",
    "download.recommend": "추천",
    "download.macCardCopy": "‘이 Mac에 관하여’에서 칩 또는 프로세서를 확인하세요. Apple Silicon은 arm64, Intel은 amd64를 선택하세요.",
    "download.downloadDmg": ".dmg 다운로드",
    "download.windowsInstallerCopy": "설치 마법사를 실행하면 시작 메뉴 바로 가기와 제거 프로그램이 추가됩니다.",
    "download.downloadInstaller": "설치 프로그램 다운로드",
    "download.windowsPortableCopy": "설치 과정 없이 다운로드한 실행 파일을 바로 열 수 있습니다.",
    "download.downloadPortable": "포터블 다운로드",
    "download.cliTitle": "패키지 관리자로 설치",
    "download.cliCopy": "복사",
    "download.cliCopied": "복사됨",
    "download.cliCopyFailed": "복사 실패",
    "download.verifySums": "SHA256SUMS.txt 확인",
    "download.allReleases": "모든 릴리스 보기",
    "download.gatekeeperGuide": "macOS Gatekeeper 해결 안내",
    "download.macFirstOpenLabel": "macOS 첫 실행",
    "download.macFirstOpenBody":
      "첫 실행이 Gatekeeper에 의해 차단되면 저장소의 스크립트로 격리 속성을 제거하고 로컬에서 다시 서명할 수 있습니다:",
    "download.windowsFirstOpenLabel": "Windows 설치 방식",
    "download.dataPermissions":
      "보관소, 감사 기록, 암호화된 <code>.cast.enc</code> 녹화는 기본적으로 로컬 사용자만 읽을 수 있습니다.",
    "download.releaseErrorRetry":
      "최신 버전 정보를 가져오지 못했습니다. 다시 시도해도 기존 다운로드 링크에는 영향이 없습니다.",
    "download.releaseErrorMeta":
      "최신 버전 정보를 가져오지 못했습니다. 다운로드는 계속 GitHub Releases로 이동합니다.",
    "download.downloadArchive": "압축 파일 다운로드",
    "download.downloadDeb": ".deb 다운로드",
    "download.viewRelease": "릴리스 보기",
    "download.linuxFirstOpenLabel": "Linux에서 처음 실행",
    "download.linuxFirstOpenBody": "<code>uname -m</code>이 <code>x86_64</code>이면 amd64, <code>aarch64</code>이면 arm64를 선택하세요. <code>.tar.gz</code>를 사용하는 경우 Ubuntu 24.04 LTS의 X11 세션에 <code>libgtk-3-0t64</code>와 <code>fonts-noto-cjk</code>를 설치하세요. 같은 릴리스에서 <code>SHA256SUMS.txt</code>를 받아 <code>sha256sum --ignore-missing -c SHA256SUMS.txt</code>로 확인하세요. 검증 후 전용 디렉터리에 압축을 풀고 <code>./ssh-guard</code>를 실행하세요.",
    "download.linuxDebBody": "<code>.deb</code> 파일을 받은 폴더에서 해당 <code>apt</code> 설치 명령을 실행하세요.",
    "faq.title": "자주 묻는 질문",
    "faq.q1": "SSH-Guard가 인증 정보를 업로드하나요?",
    "faq.a1":
      "SSH 인증 정보는 기기에 암호화해 저장하며 보관소의 인증 정보는 AI 요청에서 제외됩니다. 앱은 계정 가입이 필요 없고 원격 분석 데이터를 수집하지 않습니다.",
    "faq.aiQuestion": "AI에 어떤 정보를 보내나요?",
    "faq.aiAnswer": "민감한 정보를 가린 질문과 선택한 자료를 확인한 뒤 전송합니다. 단일 호스트 진단과 모니터링에서는 작업 한도 내에서 선택한 지표의 자동 전송을 별도로 허용할 수 있습니다. 여러 호스트를 분석할 때는 매번 전송을 확인하며 점프 호스트를 포함한 모든 호스트의 정책 중 가장 엄격한 제한이 적용됩니다.",
    "faq.upgradeQuestion": "2.1으로 업데이트하기 전에 무엇을 백업해야 하나요?",
    "faq.upgradeAnswer": "앱을 종료하고 데이터 디렉터리 전체를 백업하세요. 처음 실행할 때 데이터베이스가 업데이트되므로 이전 버전으로 돌아가려면 업데이트 전의 사본이 필요합니다. 오프라인 보관소 백업에는 호스트 메모리, 작업 기록, 운영 절차가 포함되지 않습니다. 복원한 뒤에는 모델, API 키, 접근 정책을 다시 설정하세요.",
    "faq.q2": "새 컴퓨터로 보관소를 옮기려면 어떻게 하나요?",
    "faq.a2":
      "기존 컴퓨터에서 Security → Export Encrypted Backup을 선택하고 백업 비밀번호를 설정합니다. 새 컴퓨터에서 빈 데이터 디렉터리로 앱을 시작한 다음 Security → Restore from Backup을 선택하고 백업 비밀번호를 입력한 뒤 새 마스터 비밀번호를 설정합니다.",
    "faq.q3": "호스트 키 지문이 바뀌면 어떻게 되나요?",
    "faq.a3":
      "연결을 차단하고 감사 로그에 <code>MITM_ALERT</code>를 기록합니다. 새 지문을 확인한 뒤 신뢰하도록 설정하면 다시 연결할 수 있습니다.",
    "faq.q4": "어떤 명령을 차단하나요?",
    "faq.a4":
      "기본 규칙은 루트 디렉터리 재귀 삭제, 디스크 포맷, 블록 장치 덮어쓰기 등을 차단합니다. 규칙을 추가하거나 호스트별 예외를 지정할 수 있습니다. 활성화된 규칙만 적용되므로 실행 전에 명령을 확인하세요.",
    "faq.q5": "앱이 백그라운드에서 업데이트를 확인하나요?",
    "faq.a5": "Check for Updates를 직접 선택할 때만 GitHub Releases에 접속해 업데이트 목록의 서명을 확인합니다.",
    "faq.q6": "데이터는 어디에 저장되나요?",
    "faq.a6":
      "사이드바에서 More → Data Directory를 선택하면 저장 폴더가 열립니다.<br />macOS <code>~/Library/Application Support/SSH-Guard</code><br />Windows <code>%AppData%\\SSH-Guard</code><br />Linux <code>${XDG_CONFIG_HOME:-$HOME/.config}/SSH-Guard</code>",
    "faq.q7": "macOS에서 처음 실행할 때 개발자를 확인할 수 없다고 표시되는 이유는 무엇인가요?",
    "faq.a7":
      "현재 버전은 Apple 공증을 받지 않았습니다. 같은 릴리스의 <code>SHA256SUMS.txt</code>로 다운로드한 파일을 검증한 다음 시스템 설정의 개인정보 보호 및 보안에서 실행을 허용하세요.",
    "faq.q8": "웹 버전, SSO, 팀 동기화를 지원하나요?",
    "faq.a8": "현재 데스크톱 앱만 제공합니다. 호스트 설정은 각 컴퓨터에 저장되며 통합 로그인(SSO)과 팀 동기화는 아직 지원하지 않습니다.",
    "footer.analytics":
      "이 사이트는 쿠키를 사용하지 않는 Cloudflare Web Analytics를 사용합니다.",
    "noscript":
      "JavaScript가 꺼져 있습니다. 자동 플랫폼 감지와 버전 정보 업데이트는 사용할 수 없지만, 모든 다운로드는 GitHub Releases 최신 페이지로 이동합니다.",
    "platform.downloadLinuxAMD64": "Linux amd64 다운로드",
    "platform.downloadLinuxARM64": "Linux arm64 다운로드",
    "platform.linuxAMD64": "Linux amd64",
    "platform.linuxARM64": "Linux arm64",
    "platform.linuxUnsupported": "Linux 압축 파일은 amd64와 arm64용으로 제공됩니다. 전체 버전은 GitHub Releases에서 확인하세요.",
    "platform.linuxBaseline": "Linux 실행 환경은 Ubuntu 24.04 LTS의 X11 세션입니다.",
    "platform.linuxMissing": "맞는 압축 파일을 찾을 수 없습니다. GitHub Releases에서 사용 가능한 버전을 확인하세요.",
    "platform.downloadMac": "macOS용 다운로드",
    "platform.downloadMacIntel": "Intel Mac용 다운로드",
    "platform.downloadWindows": "Windows용 다운로드",
    "platform.downloadAll": "모든 릴리스 보기",
    "platform.overrideMac": "수동 선택: macOS Apple Silicon",
    "platform.overrideMacIntel": "수동 선택: Intel Mac",
    "platform.overrideWindowsInstaller": "수동 선택: Windows 설치 프로그램",
    "platform.overrideWindowsPortable": "수동 선택: Windows 포터블",
    "platform.supportedNote": "macOS 13+ (Apple Silicon 및 Intel), Windows 10 (1809+) / 11 (x64), Ubuntu 24.04 LTS X11 (amd64 및 arm64) 지원",
    "platform.linuxSummary": "감지됨: Linux",
    "platform.linuxNote": "Linux 아키텍처를 확인할 수 없습니다. uname -m을 실행한 뒤 맞는 압축 파일을 선택하거나 GitHub Releases를 확인하세요.",
    "platform.macIntelSummary": "감지됨: Intel Mac",
    "platform.macIntelMissing": "이 릴리스에는 Intel Mac용 설치 파일이 없습니다. GitHub Releases에서 사용 가능한 버전을 확인하세요.",
    "platform.macUnknownSummary": "macOS: 칩 아키텍처를 확인할 수 없음",
    "platform.macUnknownNote":
      "‘이 Mac에 관하여’에서 칩 또는 프로세서를 확인하고 Apple Silicon 또는 Intel 버전을 선택하세요.",
    "platform.windowsArmSummary": "감지됨: Windows ARM64 (아직 지원되지 않음)",
    "platform.windowsX64Only":
      "현재 버전은 Windows x64만 지원합니다. GitHub Releases에서 모든 산출물을 확인하세요.",
    "platform.mobileSummary": "감지됨: 모바일 기기",
    "platform.mobileNote":
      "데스크톱 앱을 다운로드하려면 macOS, Windows 또는 Linux 컴퓨터에서 이 페이지를 여세요.",
    "platform.unknownSummary": "현재 플랫폼을 자동으로 감지할 수 없습니다",
    "platform.unknownNote":
      "아래에서 해당 플랫폼을 선택하거나 GitHub Releases에서 모든 산출물을 확인하세요.",
    "platform.macArmSummary": "감지됨: macOS Apple Silicon",
    "platform.windowsX64Summary": "감지됨: Windows x64",
  },
};

export function normalizeLocale(value) {
  const tag = String(value || "")
    .trim()
    .toLowerCase()
    .replace(/_/g, "-");
  if (!tag) return "";
  if (tag === "zh" || tag.startsWith("zh-")) return "zh";
  if (tag === "en" || tag.startsWith("en-")) return "en";
  if (tag === "ja" || tag.startsWith("ja-")) return "ja";
  if (tag === "ko" || tag.startsWith("ko-")) return "ko";
  return "";
}

export function localeFromPath(pathname) {
  const match = /(?:^|\/)(en|ja|ko)\/?$/.exec(String(pathname || ""));
  return match ? match[1].toLowerCase() : "";
}

export function initialLocaleForPath(pathname) {
  return localeFromPath(pathname) || "zh";
}

export function localePath(locale, basePath = SITE_BASE_PATH) {
  const base = String(basePath || "/");
  const normalizedBase = base.endsWith("/") ? base : `${base}/`;
  const normalized = normalizeLocale(locale) || "zh";
  return normalized === "zh" ? normalizedBase : `${normalizedBase}${normalized}/`;
}

export function localeUrl(locale, basePath = SITE_BASE_PATH) {
  return `${SITE_ORIGIN}${localePath(locale, basePath)}`;
}

export function t(locale, key) {
  const normalized = normalizeLocale(locale) || "zh";
  return MESSAGES[normalized]?.[key] ?? MESSAGES.zh[key] ?? key;
}

export function messageKeys() {
  return Object.keys(MESSAGES.zh);
}

export function messagesFor(locale) {
  return MESSAGES[normalizeLocale(locale) || "zh"];
}

