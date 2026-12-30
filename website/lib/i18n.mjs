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
    "meta.title": "SSH-Guard · 危险命令在回车前拦下",
    "meta.description":
      "开源 SSH 桌面客户端。危险命令在按下回车前拦下，主机指纹变更即断开，凭据与会话录像只在本机加密保存。支持 macOS、Windows、Linux。",
    "meta.ogTitle": "SSH-Guard · 危险命令在回车前拦下",
    "meta.ogDescription":
      "开源 SSH 桌面客户端。危险命令在按下回车前拦下，主机指纹变更即断开，凭据与会话录像只在本机加密保存。",
    "a11y.skip": "跳到主要内容",
    "a11y.brandHome": "SSH-Guard 首页",
    "a11y.mainNav": "主导航",
    "a11y.language": "切换语言",
    "a11y.trust": "产品信任信息",
    "a11y.localFirst": "本地优先架构声明",
    "a11y.downloadLinks": "下载与校验链接",
    "a11y.footerNav": "页脚导航",
    "nav.security": "安全模型",
    "nav.features": "产品能力",
    "nav.fit": "适用人群",
    "nav.download": "下载",
    "nav.faq": "FAQ",
    "nav.securityShort": "安全",
    "nav.featuresShort": "功能",
    "nav.fitShort": "人群",
    "nav.downloadShort": "下载",
    "nav.faqShort": "FAQ",
    "nav.downloadButton": "下载",
    "hero.platform": "macOS 13+ Apple Silicon / Windows 10/11 x64 / Linux amd64、arm64",
    "hero.title": "危险命令，<br /><span>在回车之前拦下。</span>",
    "hero.lede":
      "SSH-Guard 是一个开源 SSH 桌面客户端。输入 rm -rf 这类命令时，它在按下回车前先拦一次；主机指纹变了就断开；凭据和会话录像只在本机加密保存。",
    "hero.downloadMac": "下载 macOS 版",
    "hero.viewSource": "查看源码",
    "hero.platformNote": "支持 macOS 13+ (Apple Silicon)、Windows 10 (1809+) / 11 (x64) 和 Ubuntu 24.04 LTS X11 (amd64、arm64)",
    "hero.trustLocal": "数据只在本机",
    "hero.trustNoAccount": "无账号",
    "hero.trustNoTelemetry": "无遥测",
    "hero.trustNoBackground": "无后台联网",
    "hero.windowTitle": "SSH-Guard",
    "hero.imageAlt":
      "SSH-Guard 工作区，左侧是会话树，中间是四个终端窗格，右侧是 SFTP 文件列表和日志预览",
    "hero.captionWorkspace": "原生工作区",
    "hero.captionNative": "Ghostty 终端 / 多标签分屏 / 进程内直连",
    "security.title": "三道防线，守在同一条会话上。",
    "security.intro":
      "多数 SSH 客户端把风险留到连接之后。SSH-Guard 从解锁、握手到命令输入，把保护放在每一步之前。",
    "security.unlockEyebrow": "解锁时",
    "security.unlockTitle": "凭据只在本机",
    "security.unlockBody":
      "主密码只在内存中经 Argon2id 派生 KEK，永不落盘。每条主机密码、私钥与口令都使用独立 256-bit DEK + AES-256-GCM 信封加密；握手完成、手动锁定或超时后立即清零。",
    "security.fingerprintChanged": "主机指纹已变更",
    "security.auditRecorded": "已写入 MITM_ALERT · CRITICAL",
    "security.connectEyebrow": "连接时",
    "security.connectTitle": "指纹变了，就断开",
    "security.connectBody":
      "首次连接暂停握手，核对服务器 SHA-256 主机指纹。后续检测到指纹变更时立即阻断会话，并写入 <code>CRITICAL</code> 级 <code>MITM_ALERT</code> 审计记录。",
    "security.inputEyebrow": "输入时",
    "security.inputTitle": "按下回车前先拦下",
    "security.inputBody":
      "终端输入层实时匹配高危命令。命中后阻断提交，在终端内打印红色横幅，并记录 <code>BLOCKED_CMD</code> 审计日志。内置 10 类规则，支持自定义正则、主机例外与带审计的单次确认放行。",
    "security.guardDemo": "command guard · demo",
    "security.guardBanner": "[SSH-GUARD] 已阻断高危命令：递归删除根目录",
    "security.guardRun": "执行示例",
    "security.guardReset": "重置",
    "security.guardDisclaimer": "模拟演示，不会执行任何命令",
    "security.guardStatusBlocked": "已发送 Ctrl+C · 已记录 BLOCKED_CMD",
    "security.guardStatusRunning": "匹配中…",
    "security.guardRunAgain": "再次演示",
    "features.title": "原生的，能感觉到。",
    "features.intro": "应用默认不监听端口，也没有内置 Web 服务。只有你在 SSH 会话中手动启动转发时，才会创建按需的回环监听。",
    "features.workspaceAlt": "SSH-Guard 的四个分屏终端与右侧的 error.log 预览并排显示",
    "features.workspaceFooter": "原生 Ghostty 终端 / 多标签与分屏 / 进程内直连",
    "features.vaultTitle": "每条凭据，独立信封",
    "features.vaultBody":
      "主机密码、私钥与口令分别使用独立 DEK 加密；主密码不落盘，锁定时 KEK 与会话一起清零。",
    "features.guardTitle": "灾难操作，先于回车",
    "features.guardBody":
      "实时识别递归删根、格式化、块设备覆盖、Fork 炸弹等 10 类高危命令，支持自定义正则、主机例外与带审计的单次放行。",
    "features.tofuTitle": "TOFU 不是弹窗装饰",
    "features.tofuBody":
      "首次核对 SHA-256 指纹，后续变更立即阻断。并发连接会排队确认，不会互相覆盖。",
    "features.replayTitle": "录下来，也能流式看完",
    "features.replayBody":
      "会话以分帧加密的 <code>.cast.enc</code> 格式保存 asciinema v2 录像，内置播放器支持 1x / 2x / 4x 倍速、明文导出与保留策略。",
    "features.localShellTitle": "分屏、检索与片段，顺手就位",
    "features.localShellBody":
      "支持最多 4 窗格横纵分屏与多标签本地 Shell；终端回滚搜索支持正则，加密离线片段可凭 OSC 133 填入或执行，并可用分屏缩放、多行粘贴预览与后台完成提醒串起整条工作流。",
    "features.memoryTitle": "低内存不是口号",
    "features.memoryBody":
      "原生渲染、懒加载终端引擎与可调的单窗格回滚档位（默认 256 KiB），配合默认 28 MiB 稳态内存预算。",
    "features.sftpTitle": "右侧抽屉，随手传文件",
    "features.sftpBody":
      "复用当前 SSH 通道在右侧展开可调宽 SFTP 抽屉，支持批量传输、键盘导航、远程文本编辑（≤1 MiB 原子替换）、OSC 7 目录跟随与逐项审计。",
    "features.inventoryTitle": "把散落的服务器，收进一处",
    "features.inventoryBody":
      "侧栏采用分组折叠与紧凑双行列表，支持标签与搜索筛选、双击直连及右键/悬停快捷菜单。可直接导入 <code>~/.ssh/config</code>：先预览 <code>Host</code>、<code>HostName</code>、<code>User</code>、<code>Port</code> 与 <code>ProxyJump</code>，确认后再写入。",
    "features.routingTitle": "跳板与转发，逐条可控",
    "features.routingBody":
      "多跳跳板逐段校验指纹，支持交互式 PTY 堡垒机（含 TOTP）、ProxyCommand 网关与 HTTP/SOCKS5 代理；会话内手动启停 -L / -R / -D 转发，只绑回环，锁库即清理。",
    "features.credentialsTitle": "密钥、Agent 与多轮认证",
    "features.credentialsBody":
      "加密密钥库支持多主机引用、集中轮换与 OpenSSH 用户证书；也支持本机 SSH Agent（含 FIDO2 硬件密钥等待提示与取消）及 Keyboard-Interactive 多轮认证。",
    "features.backupTitle": "换机，不换安全边界",
    "features.backupBody":
      "离线加密备份带独立备份密码，可恢复到全新数据目录；更换主密码时以事务重包 DEK，会话关闭、旧备份继续用自己的密码解开。",
    "features.preferencesTitle": "终端外观，按你的习惯",
    "features.preferencesBody":
      "原生终端偏好设置支持无损语法高亮（4 套内置方案、自定义正则及按主机/标签切换），并持久化 Copy-on-Select、右键行为、6 套 ANSI 配色、等宽字体、行高、光标形态与 256 KiB / 1 MiB / 2 MiB 回滚档位。",
    "features.linuxTitle": "Linux 也有原生桌面",
    "features.linuxBody":
      "amd64 与 arm64 原生归档，内置对应架构的终端运行库，在 Ubuntu 24.04 LTS X11 上完成双架构启动验证。与 macOS、Windows 同一套零信任边界。",
    "statement.html": "本地优先不是功能，<span>是架构。</span>",
    "statement.main": "本地优先不是功能，",
    "statement.accent": "是架构。",
    "fit.title": "它适合把服务器当工作台的人。",
    "fit.intro": "先把边界说清楚，再决定是否下载。",
    "fit.yesLabel": "适合你，如果你：",
    "fit.yes1": "经常通过 SSH 进入生产或预发环境",
    "fit.yes2": "在意凭据只留在这台电脑",
    "fit.yes3": "想要原生终端与低内存常驻",
    "fit.yes4": "接受开源工具，并愿意核对发布产物",
    "fit.noLabel": "暂时不适合你，如果你：",
    "fit.no1": "需要团队共享主机、SSO 或云端同步",
    "fit.no2": "需要 Intel Mac 或其他处理器架构的版本",
    "fit.no3": "需要浏览器内或 Web 版 SSH 客户端",
    "download.title": "从本机开始，不经过云端。",
    "download.intro":
      "下载后创建一个只属于这台电脑的保险库。SSH-Guard 不会上传你的凭据、主机信息、审计记录或会话录像。",
    "download.releaseLatest": "最新版",
    "download.platformSummary": "正在识别当前平台…",
    "download.selectLabel": "手动选择",
    "download.auto": "自动识别",
    "download.windowsInstaller": "Windows 安装版",
    "download.windowsPortable": "Windows 绿色版",
    "download.retry": "重试",
    "download.recommend": "推荐",
    "download.macCardCopy":
      "原生 <code>.app</code> 安装镜像，内置签名 <code>libghostty-vt.dylib</code>",
    "download.downloadDmg": "下载 .dmg",
    "download.windowsInstallerCopy": "NSIS 向导，含开始菜单快捷方式与卸载程序",
    "download.downloadInstaller": "下载安装包",
    "download.windowsPortableCopy":
      "100% 离线单文件，首次连接时校验并释放终端运行库",
    "download.downloadPortable": "下载便携版",
    "a11y.cliInstall": "包管理器安装命令",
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
    "download.dataLocationLabel": "数据保存位置",
    "download.dataLocationBody":
      "macOS：<code>~/Library/Application Support/SSH-Guard</code><br />Windows：<code>%AppData%\\SSH-Guard</code><br />Linux：<code>${XDG_CONFIG_HOME:-$HOME/.config}/SSH-Guard</code>",
    "download.dataPermissions":
      "保险库、审计记录与加密 <code>.cast.enc</code> 录像默认只对本机用户可读。",
    "download.releaseErrorRetry": "无法获取最新版本信息，重试不会影响现有下载链接",
    "download.releaseErrorMeta":
      "无法获取最新版本信息；下载仍会前往 GitHub Releases。",
    "faq.title": "下载前，你可能想知道。",
    "faq.intro": "没有账号系统，也没有“联系我们销售”。下面是具体行为。",
    "faq.q1": "SSH-Guard 会把我的凭据上传吗？",
    "faq.a1":
      "不会。保险库、主机指纹、审计记录与会话录像都保存在本机数据目录。应用没有账号系统，也没有遥测。",
    "faq.q2": "为什么应用和官网都不需要登录？",
    "faq.a2":
      "SSH-Guard 是本地优先工具。没有云端保险库，就没有可被集中窃取的账号与主机清单。",
    "faq.q3": "主机指纹变化时会怎样？",
    "faq.a3":
      "会话会被立即阻断，不会继续握手；同时写入 <code>CRITICAL</code> 级 <code>MITM_ALERT</code> 审计记录。只有当你在核对后明确重新信任新指纹，连接才会恢复。",
    "faq.q4": "高危命令守卫会不会替代人工判断？",
    "faq.a4":
      "不会。它拦截的是明确的灾难级模式，例如递归删除根目录、格式化磁盘、覆盖块设备。它降低误操作风险，但不能代替权限控制、变更流程或备份。",
    "faq.q5": "更新会在后台联网吗？",
    "faq.a5":
      "不会。只有你手动点击「检查更新」时才会访问 GitHub Releases，并通过内置 Ed25519 公钥验签。",
    "faq.q6": "数据保存在哪里？",
    "faq.a6":
      "macOS 默认在 <code>~/Library/Application Support/SSH-Guard</code>；Windows 默认在 <code>%AppData%\\SSH-Guard</code>；Linux 默认在 <code>${XDG_CONFIG_HOME:-$HOME/.config}/SSH-Guard</code>。可在应用侧边栏点击「数据目录」直接定位。",
    "faq.q7": "为什么 macOS 首次打开会提示无法验证开发者？",
    "faq.a7":
      "当前开源构建未经过 Apple 公证。可先核对 <code>SHA256SUMS.txt</code>，再使用仓库内 <code>scripts/fix-mac-gatekeeper.sh</code> 清除隔离属性并重新本地签名。",
    "footer.tagline": "本地优先的 SSH 原生桌面客户端。",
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
    "download.downloadArchive": "下载归档",
    "download.viewRelease": "查看发行版",
    "download.linuxCardCopy": "原生 .tar.gz，包含应用和对应架构的终端运行库。",
    "download.linuxFirstOpenLabel": "Linux 首次打开",
    "download.linuxFirstOpenBody": "用 <code>uname -m</code> 选架构，<code>x86_64</code> 对应 amd64，<code>aarch64</code> 对应 arm64。在 Ubuntu 24.04 LTS 的 X11 会话安装 <code>libgtk-3-0t64</code> 和 <code>fonts-noto-cjk</code>。从同一发行版下载 <code>SHA256SUMS.txt</code>，运行 <code>sha256sum --ignore-missing -c SHA256SUMS.txt</code>。校验通过后解压到独立目录，执行 <code>./ssh-guard</code>。",
    "platform.downloadMac": "下载 macOS 版",
    "platform.downloadWindows": "下载 Windows 版",
    "platform.downloadAll": "查看全部版本",
    "platform.overrideMac": "手动选择：macOS Apple Silicon",
    "platform.overrideWindowsInstaller": "手动选择：Windows 安装版",
    "platform.overrideWindowsPortable": "手动选择：Windows 绿色版",
    "platform.supportedNote": "支持 macOS 13+ (Apple Silicon)、Windows 10 (1809+) / 11 (x64) 和 Ubuntu 24.04 LTS X11 (amd64、arm64)",
    "platform.linuxSummary": "已识别：Linux",
    "platform.linuxNote": "无法确定 Linux 架构。运行 uname -m 后在下载区选择对应归档，或前往 GitHub Releases。",
    "platform.macIntelSummary": "已识别：Intel Mac（暂不支持）",
    "platform.macIntelNote": "当前版本暂不支持 Intel Mac，可前往 GitHub Releases 查看全部产物。",
    "platform.macUnknownSummary": "macOS：无法确认芯片架构",
    "platform.macUnknownNote":
      "无法确认 Mac 芯片架构，请选择 Apple Silicon 版本；Intel Mac 暂不支持。",
    "platform.windowsArmSummary": "已识别：Windows ARM64（暂不支持）",
    "platform.windowsArmNote":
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
    "meta.title": "SSH-Guard · Stops dangerous commands before Enter",
    "meta.description":
      "Open-source SSH desktop client. Dangerous commands stop before Enter, fingerprint changes disconnect, and credentials stay encrypted on your machine. macOS, Windows and Linux.",
    "meta.ogTitle": "SSH-Guard · Stops dangerous commands before Enter",
    "meta.ogDescription":
      "Open-source SSH desktop client. Dangerous commands stop before Enter, fingerprint changes disconnect, credentials stay encrypted on your machine.",
    "a11y.skip": "Skip to main content",
    "a11y.brandHome": "SSH-Guard home",
    "a11y.mainNav": "Main navigation",
    "a11y.language": "Change language",
    "a11y.trust": "Product trust and privacy",
    "a11y.localFirst": "Local-first architecture statement",
    "a11y.downloadLinks": "Download and verification links",
    "a11y.footerNav": "Footer navigation",
    "nav.security": "Security",
    "nav.features": "Features",
    "nav.fit": "Who it's for",
    "nav.download": "Download",
    "nav.faq": "FAQ",
    "nav.securityShort": "Security",
    "nav.featuresShort": "Features",
    "nav.fitShort": "Users",
    "nav.downloadShort": "Download",
    "nav.faqShort": "FAQ",
    "nav.downloadButton": "Download",
    "hero.platform": "macOS 13+ Apple Silicon / Windows 10/11 x64 / Linux amd64, arm64",
    "hero.title": "Dangerous commands,<br /><span>stopped before Enter.</span>",
    "hero.lede":
      "SSH-Guard is an open-source SSH desktop client. It interrupts commands like rm -rf before you press Enter, disconnects when a host fingerprint changes, and keeps credentials and session recordings encrypted on your machine.",
    "hero.downloadMac": "Download for macOS",
    "hero.viewSource": "View source",
    "hero.platformNote": "macOS 13+ (Apple Silicon), Windows 10 (1809+) / 11 (x64), and Ubuntu 24.04 LTS X11 (amd64 and arm64)",
    "hero.trustLocal": "Data stays on your machine",
    "hero.trustNoAccount": "No account",
    "hero.trustNoTelemetry": "No telemetry",
    "hero.trustNoBackground": "No background network access",
    "hero.windowTitle": "SSH-Guard",
    "hero.imageAlt":
      "SSH-Guard workspace with a session tree on the left, four terminal panes in the center, and an SFTP file list and log preview on the right",
    "hero.captionWorkspace": "Native workspace",
    "hero.captionNative": "Ghostty terminal / Tabs & split panes / In-process connections",
    "security.title": "Three lines of defense, on every session.",
    "security.intro":
      "Most SSH clients leave risk until after the connection. SSH-Guard places protection before every step: unlock, handshake, and command input.",
    "security.unlockEyebrow": "At unlock",
    "security.unlockTitle": "Credentials stay on your machine",
    "security.unlockBody":
      "Your master password derives a KEK in memory with Argon2id and is never written to disk. Every host password, private key, and passphrase uses its own 256-bit DEK and AES-256-GCM envelope encryption, then is zeroed after the handshake, manual lock, or timeout.",
    "security.fingerprintChanged": "Host fingerprint changed",
    "security.auditRecorded": "Recorded MITM_ALERT · CRITICAL",
    "security.connectEyebrow": "On connect",
    "security.connectTitle": "If the fingerprint changes, disconnect",
    "security.connectBody":
      "The first connection pauses the handshake to verify the server's SHA-256 host fingerprint. Any later change blocks the session immediately and writes a <code>CRITICAL</code> <code>MITM_ALERT</code> audit record.",
    "security.inputEyebrow": "On input",
    "security.inputTitle": "Stop it before Enter",
    "security.inputBody":
      "The terminal input layer matches dangerous commands in real time. On a match it blocks submission, prints a red banner in the terminal, and records a <code>BLOCKED_CMD</code> audit entry. Ten built-in rule categories ship with custom regex, host exceptions, and audited single-use overrides.",
    "security.guardDemo": "command guard · demo",
    "security.guardBanner":
      "[SSH-GUARD] Blocked dangerous command: recursive root delete",
    "security.guardRun": "Run demo",
    "security.guardReset": "Reset",
    "security.guardDisclaimer": "Simulated demo. No command is executed.",
    "security.guardStatusBlocked": "Sent Ctrl+C · Logged BLOCKED_CMD",
    "security.guardStatusRunning": "Matching…",
    "security.guardRunAgain": "Run again",
    "features.title": "Native you can feel.",
    "features.intro": "The app has no built-in web server and opens no listening ports by default. Start forwarding inside an SSH session to open an on-demand loopback listener.",
    "features.workspaceAlt":
      "Four terminal panes in SSH-Guard alongside a preview of error.log",
    "features.workspaceFooter":
      "Native Ghostty terminal / Multi-tab & split panes / In-process connections",
    "features.vaultTitle": "Every credential, its own envelope",
    "features.vaultBody":
      "Host passwords, private keys, and passphrases each use a separate DEK. The master password never touches disk; locking clears the KEK and sessions together.",
    "features.guardTitle": "Disaster, stopped before Enter",
    "features.guardBody":
      "Detects ten categories of dangerous commands in real time, including recursive root deletes, formatting, block-device overwrites, and fork bombs, with custom regex, host exceptions, and audited single-use overrides.",
    "features.tofuTitle": "TOFU is not a decorative dialog",
    "features.tofuBody":
      "Verify the SHA-256 fingerprint on first use; block any later change immediately. Concurrent connections queue for confirmation instead of overwriting each other.",
    "features.replayTitle": "Record it. Stream it back.",
    "features.replayBody":
      "Sessions are saved as frame-encrypted <code>.cast.enc</code> asciinema v2 recordings. The built-in player supports 1x / 2x / 4x playback, confirmed plaintext export, and retention policies.",
    "features.localShellTitle": "Split panes, search, and snippets within reach",
    "features.localShellBody":
      "Split workspaces into up to 4 panes alongside multi-tab local shells, with regex scrollback search, encrypted offline snippets via OSC 133, pane zoom, multi-line paste preview, and background completion alerts.",
    "features.memoryTitle": "Low memory is not a slogan",
    "features.memoryBody":
      "Native rendering, a lazy-loaded terminal engine, and adjustable per-pane scrollback (256 KiB by default) within a 28 MiB steady-state memory budget.",
    "features.sftpTitle": "Right-side SFTP drawer, always at hand",
    "features.sftpBody":
      "Reuse the active SSH session in a resizable side drawer with batch transfers, keyboard navigation, remote text editing (<=1 MiB atomic replace), OSC 7 directory follow, and per-operation audit logs.",
    "features.inventoryTitle": "Every server, in one place",
    "features.inventoryBody":
      "Collapsible groups and a compact two-line host list with tag and search filtering, double-click connect, and hover/context menus. Import <code>~/.ssh/config</code> after previewing <code>Host</code>, <code>HostName</code>, <code>User</code>, <code>Port</code>, and <code>ProxyJump</code>.",
    "features.routingTitle": "Jumps and forwards, one at a time",
    "features.routingBody":
      "Each hop in a jump chain is fingerprinted separately, with interactive PTY bastions (including TOTP), ProxyCommand gateways, and HTTP/SOCKS5 proxies. Start -L / -R / -D forwards inside a session; they bind loopback only and are torn down on lock.",
    "features.credentialsTitle": "Keys, agents, and multi-round auth",
    "features.credentialsBody":
      "Shared encrypted keys support central rotation and OpenSSH user certificates, or sign via your local SSH agent (with FIDO2 touch prompts and cancellation). Use Keyboard-Interactive for passphrases, OTP, or multi-round prompts.",
    "features.backupTitle": "New machine, same boundary",
    "features.backupBody":
      "Encrypted offline backups carry their own backup password and restore into a fresh data directory. Changing the master password rewraps the DEK in a transaction; sessions close and old backups keep their own password.",
    "features.preferencesTitle": "A terminal that fits your habits",
    "features.preferencesBody":
      "Native terminal preferences include lossless syntax highlighting (four built-in schemes, custom regex rules, and per-host/tag switching) alongside Copy-on-Select, right-click behavior, six ANSI color schemes, monospace font family, line height, cursor style, and 256 KiB / 1 MiB / 2 MiB scrollback.",
    "features.linuxTitle": "A native desktop on Linux too",
    "features.linuxBody":
      "Native amd64 and arm64 archives bundle the matching terminal library and are smoke-tested on Ubuntu 24.04 LTS X11. Same zero-trust boundary as macOS and Windows.",
    "statement.html":
      "Local-first is not a feature. <span>It's the architecture.</span>",
    "statement.main": "Local-first is not a feature.",
    "statement.accent": "It's the architecture.",
    "fit.title": "Built for people who use servers as a workbench.",
    "fit.intro": "We'll draw the boundary first. Then you can decide whether to download.",
    "fit.yesLabel": "A good fit if you:",
    "fit.yes1": "Regularly SSH into production or staging",
    "fit.yes2": "Want credentials to stay on this computer",
    "fit.yes3": "Want a native terminal with a small memory footprint",
    "fit.yes4": "Use open-source tools and verify release artifacts",
    "fit.noLabel": "Not a good fit yet if you:",
    "fit.no1": "Need shared team hosts, SSO, or cloud sync",
    "fit.no2": "Need an Intel Mac build or another unsupported architecture",
    "fit.no3": "Need an in-browser or web SSH client",
    "download.title": "Start on your machine. Never through the cloud.",
    "download.intro":
      "Create a vault that belongs only to this computer. SSH-Guard never uploads your credentials, host details, audit records, or session recordings.",
    "download.releaseLatest": "Latest",
    "download.platformSummary": "Detecting your platform…",
    "download.selectLabel": "Select manually",
    "download.auto": "Auto-detect",
    "download.windowsInstaller": "Windows installer",
    "download.windowsPortable": "Windows portable",
    "download.retry": "Retry",
    "download.recommend": "Recommended",
    "download.macCardCopy":
      "Native <code>.app</code> disk image with a signed <code>libghostty-vt.dylib</code>",
    "download.downloadDmg": "Download .dmg",
    "download.windowsInstallerCopy": "NSIS wizard with Start menu shortcut and uninstaller",
    "download.downloadInstaller": "Download installer",
    "download.windowsPortableCopy":
      "100% offline single file. Verifies and extracts the terminal runtime on first connect.",
    "download.downloadPortable": "Download portable",
    "a11y.cliInstall": "Package manager install commands",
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
    "download.dataLocationLabel": "Where data is stored",
    "download.dataLocationBody":
      "macOS: <code>~/Library/Application Support/SSH-Guard</code><br />Windows: <code>%AppData%\\SSH-Guard</code><br />Linux: <code>${XDG_CONFIG_HOME:-$HOME/.config}/SSH-Guard</code>",
    "download.dataPermissions":
      "Vaults, audit records, and encrypted <code>.cast.enc</code> recordings are readable only by the local user by default.",
    "download.releaseErrorRetry":
      "Could not load the latest version. Retrying will not affect existing download links.",
    "download.releaseErrorMeta":
      "Could not load the latest version; downloads will still open GitHub Releases.",
    "faq.title": "What you may want to know before downloading.",
    "faq.intro":
      "No account system, and no contact sales. Here is exactly how it behaves.",
    "faq.q1": "Does SSH-Guard upload my credentials?",
    "faq.a1":
      "No. Vaults, host fingerprints, audit records, and session recordings all stay in the local data directory. The app has no account system and no telemetry.",
    "faq.q2": "Why does neither the app nor this site require a login?",
    "faq.a2":
      "SSH-Guard is a local-first tool. With no cloud vault, there is no central account or host inventory to steal.",
    "faq.q3": "What happens when a host fingerprint changes?",
    "faq.a3":
      "The session is blocked immediately and the handshake does not continue. A <code>CRITICAL</code> <code>MITM_ALERT</code> audit record is written at the same time. The connection resumes only after you verify and explicitly trust the new fingerprint.",
    "faq.q4": "Does the dangerous-command guard replace human judgment?",
    "faq.a4":
      "No. It catches clear disaster patterns such as recursive root deletes, disk formatting, and block-device overwrites. It reduces the risk of mistakes, but it does not replace access control, change management, or backups.",
    "faq.q5": "Does updating connect in the background?",
    "faq.a5":
      "No. GitHub Releases is contacted only when you click Check for Updates, and the response is verified with the built-in Ed25519 public key.",
    "faq.q6": "Where is data stored?",
    "faq.a6":
      "On macOS it defaults to <code>~/Library/Application Support/SSH-Guard</code>; on Windows, <code>%AppData%\\SSH-Guard</code>. Click Data Directory in the app sidebar to open it directly. Linux stores it in <code>${XDG_CONFIG_HOME:-$HOME/.config}/SSH-Guard</code>.",
    "faq.q7": "Why does macOS warn about an unidentified developer on first launch?",
    "faq.a7":
      "The current open-source build is not notarized by Apple. Verify <code>SHA256SUMS.txt</code>, then use <code>scripts/fix-mac-gatekeeper.sh</code> from the repository to clear the quarantine attribute and re-sign locally.",
    "footer.tagline": "A local-first native SSH desktop client.",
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
    "download.downloadArchive": "Download archive",
    "download.viewRelease": "View release",
    "download.linuxCardCopy": "Native .tar.gz with the app and matching terminal library.",
    "download.linuxFirstOpenLabel": "First launch on Linux",
    "download.linuxFirstOpenBody": "Use <code>uname -m</code> to choose amd64 for <code>x86_64</code> or arm64 for <code>aarch64</code>. Install <code>libgtk-3-0t64</code> and <code>fonts-noto-cjk</code> on Ubuntu 24.04 LTS with X11. Download <code>SHA256SUMS.txt</code> from the same release and run <code>sha256sum --ignore-missing -c SHA256SUMS.txt</code>. After verification, extract to a separate directory and run <code>./ssh-guard</code> there.",
    "platform.downloadMac": "Download for macOS",
    "platform.downloadWindows": "Download for Windows",
    "platform.downloadAll": "View all releases",
    "platform.overrideMac": "Manual selection: macOS Apple Silicon",
    "platform.overrideWindowsInstaller": "Manual selection: Windows installer",
    "platform.overrideWindowsPortable": "Manual selection: Windows portable",
    "platform.supportedNote": "macOS 13+ (Apple Silicon), Windows 10 (1809+) / 11 (x64), and Ubuntu 24.04 LTS X11 (amd64 and arm64)",
    "platform.linuxSummary": "Detected: Linux",
    "platform.linuxNote": "Linux architecture is unknown. Run uname -m and choose the matching archive below, or visit GitHub Releases.",
    "platform.macIntelSummary": "Detected: Intel Mac (not supported yet)",
    "platform.macIntelNote":
      "This release does not support Intel Mac. Visit GitHub Releases to see all artifacts.",
    "platform.macUnknownSummary": "macOS: chip architecture unknown",
    "platform.macUnknownNote":
      "Could not determine this Mac's chip architecture. Choose Apple Silicon; Intel Mac is not supported yet.",
    "platform.windowsArmSummary": "Detected: Windows ARM64 (not supported yet)",
    "platform.windowsArmNote":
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
    "meta.title": "SSH-Guard · 危険なコマンドを Enter の前で止める",
    "meta.description":
      "オープンソースの SSH デスクトップクライアント。危険なコマンドは Enter を押す前に止まり、ホスト指紋が変われば切断し、認証情報とセッション録画は端末内で暗号化して保存されます。macOS、Windows、Linux に対応。",
    "meta.ogTitle": "SSH-Guard · 危険なコマンドを Enter の前で止める",
    "meta.ogDescription":
      "オープンソースの SSH デスクトップクライアント。危険なコマンドは Enter の前に止まり、指紋が変われば切断し、認証情報は端末内で暗号化して保存されます。",
    "a11y.skip": "メインコンテンツへ移動",
    "a11y.brandHome": "SSH-Guard ホーム",
    "a11y.mainNav": "メインナビゲーション",
    "a11y.language": "言語を切り替える",
    "a11y.trust": "製品の信頼性とプライバシー",
    "a11y.localFirst": "ローカルファースト設計の説明",
    "a11y.downloadLinks": "ダウンロードと検証のリンク",
    "a11y.footerNav": "フッターナビゲーション",
    "nav.security": "セキュリティ",
    "nav.features": "機能",
    "nav.fit": "対象ユーザー",
    "nav.download": "ダウンロード",
    "nav.faq": "FAQ",
    "nav.securityShort": "安全",
    "nav.featuresShort": "機能",
    "nav.fitShort": "対象",
    "nav.downloadShort": "DL",
    "nav.faqShort": "FAQ",
    "nav.downloadButton": "ダウンロード",
    "hero.platform": "macOS 13+ Apple Silicon / Windows 10/11 x64 / Linux amd64、arm64",
    "hero.title": "危険なコマンドを、<br /><span>Enter の前に止める。</span>",
    "hero.lede":
      "SSH-Guard はオープンソースの SSH デスクトップクライアントです。rm -rf のようなコマンドは Enter を押す前に一度止め、ホスト指紋が変われば切断し、認証情報とセッション録画は端末内で暗号化して保存します。",
    "hero.downloadMac": "macOS 版をダウンロード",
    "hero.viewSource": "ソースを見る",
    "hero.platformNote": "macOS 13+（Apple Silicon）、Windows 10（1809+）/ 11（x64）、Ubuntu 24.04 LTS X11（amd64、arm64）に対応",
    "hero.trustLocal": "データは端末内だけ",
    "hero.trustNoAccount": "アカウント不要",
    "hero.trustNoTelemetry": "テレメトリーなし",
    "hero.trustNoBackground": "バックグラウンド通信なし",
    "hero.windowTitle": "SSH-Guard",
    "hero.imageAlt":
      "SSH-Guard のワークスペース。左にセッションツリー、中央に4分割したターミナル、右に SFTP のファイル一覧とログのプレビュー",
    "hero.captionWorkspace": "ネイティブワークスペース",
    "hero.captionNative": "Ghostty ターミナル / タブ＆画面分割 / プロセス内接続",
    "security.title": "3 つの防御を、同じセッションに。",
    "security.intro":
      "多くの SSH クライアントは、接続後にリスクを残します。SSH-Guard はロック解除、ハンドシェイク、コマンド入力の各段階で、保護を一歩手前に置きます。",
    "security.unlockEyebrow": "ロック解除時",
    "security.unlockTitle": "認証情報は端末内だけ",
    "security.unlockBody":
      "マスターパスワードはメモリ内で Argon2id により KEK を導出し、ディスクには書き込みません。各ホストのパスワード、秘密鍵、パスフレーズは独立した 256-bit DEK と AES-256-GCM の封筒暗号化を使用し、ハンドシェイク完了、手動ロック、タイムアウト後に直ちにゼロ化されます。",
    "security.fingerprintChanged": "ホスト指紋が変更されました",
    "security.auditRecorded": "MITM_ALERT · CRITICAL を記録",
    "security.connectEyebrow": "接続時",
    "security.connectTitle": "指紋が変われば、切断",
    "security.connectBody":
      "初回接続ではハンドシェイクを一時停止し、サーバーの SHA-256 ホスト指紋を確認します。その後変更を検出すると即座にセッションを遮断し、<code>CRITICAL</code> レベルの <code>MITM_ALERT</code> 監査記録を書き込みます。",
    "security.inputEyebrow": "入力時",
    "security.inputTitle": "Enter の前に止める",
    "security.inputBody":
      "ターミナル入力層が危険なコマンドをリアルタイムで照合します。一致すると送信を遮断して赤いバナーを表示し、<code>BLOCKED_CMD</code> 監査ログを記録します。10 種類の内蔵ルールに加え、カスタム正規表現、ホスト例外、監査付き単回許可に対応します。",
    "security.guardDemo": "command guard · demo",
    "security.guardBanner": "[SSH-GUARD] 危険なコマンドを遮断しました：ルートの再帰削除",
    "security.guardRun": "デモを実行",
    "security.guardReset": "リセット",
    "security.guardDisclaimer": "シミュレーションです。コマンドは実行されません。",
    "security.guardStatusBlocked": "Ctrl+C を送信 · BLOCKED_CMD を記録",
    "security.guardStatusRunning": "照合中…",
    "security.guardRunAgain": "もう一度実行",
    "features.title": "ネイティブだから、体感できる。",
    "features.intro": "アプリは Web サーバーを内蔵せず、デフォルトでポートを待ち受けません。SSH セッションで転送を手動で開始すると、ループバックで待ち受けます。",
    "features.workspaceAlt":
      "SSH-Guard の4分割したターミナルと右側の error.log のプレビュー",
    "features.workspaceFooter":
      "ネイティブ Ghostty ターミナル / タブ＆画面分割 / プロセス内接続",
    "features.vaultTitle": "認証情報ごとに、独立した封筒",
    "features.vaultBody":
      "ホストのパスワード、秘密鍵、パスフレーズはそれぞれ独立した DEK で暗号化。マスターパスワードはディスクに残らず、ロック時に KEK とセッションをまとめてゼロ化します。",
    "features.guardTitle": "惨事を、Enter の前に",
    "features.guardBody":
      "ルートの再帰削除、フォーマット、ブロックデバイスの上書き、Fork 爆弾など 10 種類の危険なコマンドをリアルタイムで検出し、カスタム正規表現、ホスト例外、監査付き単回許可に対応します。",
    "features.tofuTitle": "TOFU は飾りのダイアログではない",
    "features.tofuBody":
      "初回に SHA-256 指紋を確認し、その後の変更は即座に遮断。同時接続は互いを上書きせず、確認待ちのキューに入ります。",
    "features.replayTitle": "記録して、ストリーミング再生。",
    "features.replayBody":
      "セッションはフレーム暗号化された <code>.cast.enc</code> 形式の asciinema v2 録画として保存されます。1x / 2x / 4x 再生、平文エクスポート、保持ポリシーに対応します。",
    "features.localShellTitle": "分割・検索・スニペットを、すぐ手元に",
    "features.localShellBody":
      "最大 4 ペインの縦横分割と複数タブのローカルシェルに対応。正規表現対応のスクロールバック検索、OSC 133 による暗号化オフラインスニペット、ペインズーム、複数行貼り付けプレビュー、バックグラウンド完了通知を備えます。",
    "features.memoryTitle": "低メモリはスローガンではない",
    "features.memoryBody":
      "ネイティブ描画、遅延読み込みのターミナルエンジン、調整可能なペインごとのスクロールバック（既定 256 KiB）と、既定 28 MiB の定常メモリ予算。",
    "features.sftpTitle": "右側 SFTP ドロワーでそのまま転送",
    "features.sftpBody":
      "既存の SSH 接続を再利用する幅調整可能なドロワーで、一括転送、キーボード操作、リモートテキスト編集（1 MiB 以下の原子的置換）、OSC 7 ディレクトリ追従、操作ごとの監査に対応します。",
    "features.inventoryTitle": "散らばったサーバーを 1 か所に",
    "features.inventoryBody":
      "折りたたみ可能なグループとコンパクトな 2 行ホスト一覧で整理し、タグや検索による絞り込み、ダブルクリック接続、ホバー／右クリックメニューに対応。<code>~/.ssh/config</code> は <code>Host</code>、<code>HostName</code>、<code>User</code>、<code>Port</code>、<code>ProxyJump</code> をプレビューしてから取り込めます。",
    "features.routingTitle": "踏み台と転送を、1 つずつ制御",
    "features.routingBody":
      "多段の踏み台は各ホップで指紋を検証し、対話型 PTY 踏み台（TOTP 対応）、ProxyCommand ゲートウェイ、HTTP/SOCKS5 プロキシを利用できます。-L / -R / -D 転送はセッション内で手動起動し、ループバックのみにバインド、ロック時に破棄されます。",
    "features.credentialsTitle": "鍵、エージェント、多段認証",
    "features.credentialsBody":
      "暗号化キーストアは複数ホスト参照、一括ローテーション、OpenSSH ユーザー証明書に対応。ローカル SSH エージェント（FIDO2 待機表示・キャンセル対応）や Keyboard-Interactive 多段認証も利用できます。",
    "features.backupTitle": "マシンを替えても、境界はそのまま",
    "features.backupBody":
      "オフライン暗号化バックアップは専用のバックアップパスワードを持ち、新しいデータディレクトリへ復元できます。マスターパスワード変更時は DEK をトランザクションで再ラップし、旧バックアップはそれぞれのパスワードで開けます。",
    "features.preferencesTitle": "端末の見た目を、自分の習慣に",
    "features.preferencesBody":
      "ネイティブの端末設定では、非破壊シンタックスハイライト（4 種類の内蔵スキーム、カスタム正規表現、ホスト／タグ別の切替）に加え、選択時コピー、右クリック動作、6 種類の ANSI 配色、等幅フォント、行高、カーソル形状、スクロールバック（256 KiB / 1 MiB / 2 MiB）を保存できます。",
    "features.linuxTitle": "Linux にもネイティブデスクトップ",
    "features.linuxBody":
      "amd64 と arm64 のネイティブアーカイブに対応アーキテクチャのターミナルライブラリを同梱し、Ubuntu 24.04 LTS X11 で両アーキテクチャの起動検証を実施。macOS / Windows と同じゼロトラスト境界です。",
    "statement.html":
      "ローカルファーストは機能ではなく、<span>アーキテクチャです。</span>",
    "statement.main": "ローカルファーストは機能ではなく、",
    "statement.accent": "アーキテクチャです。",
    "fit.title": "サーバーを作業台にする人のために。",
    "fit.intro": "境界を先に明確にしてから、ダウンロードを判断してください。",
    "fit.yesLabel": "次の方に向いています：",
    "fit.yes1": "本番やステージング環境に日常的に SSH 接続する",
    "fit.yes2": "認証情報をこのコンピューターだけに残したい",
    "fit.yes3": "ネイティブターミナルと低メモリ常駐を求める",
    "fit.yes4": "オープンソースツールを受け入れ、リリース成果物を検証できる",
    "fit.noLabel": "現時点では次の方に向いていません：",
    "fit.no1": "チーム共有ホスト、SSO、クラウド同期が必要",
    "fit.no2": "Intel Mac 版や、他の未対応アーキテクチャのビルドが必要",
    "fit.no3": "ブラウザ内または Web 版の SSH クライアントが必要",
    "download.title": "手元から始め、クラウドを通らない。",
    "download.intro":
      "このコンピューターだけの保険庫を作成します。SSH-Guard は認証情報、ホスト情報、監査記録、セッション録画をアップロードしません。",
    "download.releaseLatest": "最新版",
    "download.platformSummary": "現在のプラットフォームを検出中…",
    "download.selectLabel": "手動で選択",
    "download.auto": "自動検出",
    "download.windowsInstaller": "Windows インストーラー",
    "download.windowsPortable": "Windows ポータブル版",
    "download.retry": "再試行",
    "download.recommend": "推奨",
    "download.macCardCopy":
      "ネイティブ <code>.app</code> インストールイメージ。署名済み <code>libghostty-vt.dylib</code> を内蔵",
    "download.downloadDmg": ".dmg をダウンロード",
    "download.windowsInstallerCopy":
      "NSIS ウィザード。スタートメニューのショートカットとアンインストーラーを含む",
    "download.downloadInstaller": "インストーラーをダウンロード",
    "download.windowsPortableCopy":
      "100% オフラインの単一ファイル。初回接続時にターミナルランタイムを検証して展開",
    "download.downloadPortable": "ポータブル版をダウンロード",
    "a11y.cliInstall": "パッケージマネージャーのインストールコマンド",
    "download.cliTitle": "パッケージマネージャーでインストール",
    "download.cliCopy": "コピー",
    "download.cliCopied": "コピー済み",
    "download.cliCopyFailed": "コピー失敗",
    "download.verifySums": "SHA256SUMS.txt を確認",
    "download.allReleases": "すべてのリリースを見る",
    "download.gatekeeperGuide": "macOS Gatekeeper 修復ガイド",
    "download.macFirstOpenLabel": "macOS で初めて開く場合",
    "download.macFirstOpenBody":
      "初回起動が Gatekeeper にブロックされた場合は、リポジトリ内のスクリプトで隔離属性を解除し、ローカルで再署名できます：",
    "download.dataLocationLabel": "データの保存場所",
    "download.dataLocationBody":
      "macOS：<code>~/Library/Application Support/SSH-Guard</code><br />Windows：<code>%AppData%\\SSH-Guard</code><br />Linux：<code>${XDG_CONFIG_HOME:-$HOME/.config}/SSH-Guard</code>",
    "download.dataPermissions":
      "保険庫、監査記録、暗号化 <code>.cast.enc</code> 録画は既定でローカルユーザーのみ読み取り可能です。",
    "download.releaseErrorRetry":
      "最新バージョン情報を取得できませんでした。再試行しても既存のダウンロードリンクには影響しません。",
    "download.releaseErrorMeta":
      "最新バージョン情報を取得できませんでした。ダウンロードは引き続き GitHub Releases に移動します。",
    "faq.title": "ダウンロード前に知っておきたいこと。",
    "faq.intro":
      "アカウント制度も、「営業に問い合わせ」もありません。実際の動作を以下に示します。",
    "faq.q1": "SSH-Guard は認証情報をアップロードしますか？",
    "faq.a1":
      "いいえ。保険庫、ホスト指紋、監査記録、セッション録画はすべてローカルのデータディレクトリに保存されます。アプリにアカウント制度もテレメトリーもありません。",
    "faq.q2": "アプリもこのサイトもログイン不要なのはなぜですか？",
    "faq.a2":
      "SSH-Guard はローカルファーストのツールです。クラウドの保険庫がなければ、一括で盗めるアカウントやホスト一覧も存在しません。",
    "faq.q3": "ホスト指紋が変わるとどうなりますか？",
    "faq.a3":
      "セッションは即座に遮断され、ハンドシェイクは続行されません。同時に <code>CRITICAL</code> レベルの <code>MITM_ALERT</code> 監査記録が書き込まれます。新しい指紋を確認して明示的に再信頼した場合にのみ、接続が再開します。",
    "faq.q4": "危険コマンドガードは人の判断を置き換えますか？",
    "faq.a4":
      "いいえ。ルートの再帰削除、ディスクのフォーマット、ブロックデバイスの上書きなど、明確な惨事パターンを遮断します。操作ミスのリスクを下げますが、アクセス制御、変更管理、バックアップの代わりにはなりません。",
    "faq.q5": "更新時にバックグラウンドで通信しますか？",
    "faq.a5":
      "いいえ。「アップデートを確認」を手動でクリックしたときだけ GitHub Releases にアクセスし、内蔵の Ed25519 公開鍵で署名を検証します。",
    "faq.q6": "データはどこに保存されますか？",
    "faq.a6":
      "macOS は既定で <code>~/Library/Application Support/SSH-Guard</code>、Windows は <code>%AppData%\\SSH-Guard</code> です。アプリのサイドバーで「データディレクトリ」をクリックすると直接開けます。 Linux では <code>${XDG_CONFIG_HOME:-$HOME/.config}/SSH-Guard</code> に保存されます。",
    "faq.q7": "macOS の初回起動で開発元を確認できないと表示されるのはなぜですか？",
    "faq.a7":
      "現在のオープンソースビルドは Apple の公証を受けていません。<code>SHA256SUMS.txt</code> を確認したうえで、リポジトリ内の <code>scripts/fix-mac-gatekeeper.sh</code> を使い、隔離属性を解除してローカルで再署名してください。",
    "footer.tagline": "ローカルファーストのネイティブ SSH デスクトップクライアント。",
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
    "download.downloadArchive": "アーカイブをダウンロード",
    "download.viewRelease": "リリースを確認",
    "download.linuxCardCopy": "アプリと対応するターミナルライブラリを含むネイティブ .tar.gz です。",
    "download.linuxFirstOpenLabel": "Linux での初回起動",
    "download.linuxFirstOpenBody": "<code>uname -m</code> が <code>x86_64</code> なら amd64、<code>aarch64</code> なら arm64 を選びます。Ubuntu 24.04 LTS の X11 セッションで <code>libgtk-3-0t64</code> と <code>fonts-noto-cjk</code> をインストールしてください。同じリリースの <code>SHA256SUMS.txt</code> を取得し、<code>sha256sum --ignore-missing -c SHA256SUMS.txt</code> で検証します。検証後、専用ディレクトリに展開して <code>./ssh-guard</code> を実行します。",
    "platform.downloadMac": "macOS 版をダウンロード",
    "platform.downloadWindows": "Windows 版をダウンロード",
    "platform.downloadAll": "すべてのリリースを見る",
    "platform.overrideMac": "手動選択：macOS Apple Silicon",
    "platform.overrideWindowsInstaller": "手動選択：Windows インストーラー",
    "platform.overrideWindowsPortable": "手動選択：Windows ポータブル版",
    "platform.supportedNote": "macOS 13+（Apple Silicon）、Windows 10（1809+）/ 11（x64）、Ubuntu 24.04 LTS X11（amd64、arm64）に対応",
    "platform.linuxSummary": "検出：Linux",
    "platform.linuxNote": "Linux のアーキテクチャを確認できません。uname -m を実行し、対応するアーカイブを選ぶか、GitHub Releases を開いてください。",
    "platform.macIntelSummary": "検出：Intel Mac（未対応）",
    "platform.macIntelNote":
      "現在のバージョンは Intel Mac に対応していません。GitHub Releases ですべての成果物を確認できます。",
    "platform.macUnknownSummary": "macOS：チップアーキテクチャを確認できません",
    "platform.macUnknownNote":
      "Mac のチップアーキテクチャを確認できません。Apple Silicon 版を選択してください。Intel Mac は未対応です。",
    "platform.windowsArmSummary": "検出：Windows ARM64（未対応）",
    "platform.windowsArmNote":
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
    "meta.title": "SSH-Guard · 위험한 명령을 Enter 전에 막습니다",
    "meta.description":
      "오픈소스 SSH 데스크톱 클라이언트. 위험한 명령은 Enter 전에 막히고, 호스트 지문이 바뀌면 연결이 끊기며, 자격 증명과 세션 녹화는 기기 안에서 암호화해 저장합니다. macOS, Windows, Linux 지원.",
    "meta.ogTitle": "SSH-Guard · 위험한 명령을 Enter 전에 막습니다",
    "meta.ogDescription":
      "오픈소스 SSH 데스크톱 클라이언트. 위험한 명령은 Enter 전에 막히고, 지문이 바뀌면 연결이 끊기며, 자격 증명은 기기 안에서 암호화해 저장합니다.",
    "a11y.skip": "본문으로 건너뛰기",
    "a11y.brandHome": "SSH-Guard 홈",
    "a11y.mainNav": "기본 탐색",
    "a11y.language": "언어 변경",
    "a11y.trust": "제품 신뢰 및 개인정보 보호",
    "a11y.localFirst": "로컬 우선 아키텍처 설명",
    "a11y.downloadLinks": "다운로드 및 검증 링크",
    "a11y.footerNav": "바닥글 탐색",
    "nav.security": "보안 모델",
    "nav.features": "기능",
    "nav.fit": "대상 사용자",
    "nav.download": "다운로드",
    "nav.faq": "FAQ",
    "nav.securityShort": "보안",
    "nav.featuresShort": "기능",
    "nav.fitShort": "대상",
    "nav.downloadShort": "다운로드",
    "nav.faqShort": "FAQ",
    "nav.downloadButton": "다운로드",
    "hero.platform": "macOS 13+ Apple Silicon / Windows 10/11 x64 / Linux amd64, arm64",
    "hero.title": "위험한 명령을,<br /><span>Enter 전에 막습니다.</span>",
    "hero.lede":
      "SSH-Guard는 오픈소스 SSH 데스크톱 클라이언트입니다. rm -rf 같은 명령은 Enter를 누르기 전에 한 번 막고, 호스트 지문이 바뀌면 연결을 끊으며, 자격 증명과 세션 녹화는 기기 안에서 암호화해 저장합니다.",
    "hero.downloadMac": "macOS용 다운로드",
    "hero.viewSource": "소스 보기",
    "hero.platformNote": "macOS 13+ (Apple Silicon), Windows 10 (1809+) / 11 (x64), Ubuntu 24.04 LTS X11 (amd64 및 arm64) 지원",
    "hero.trustLocal": "데이터는 기기에만",
    "hero.trustNoAccount": "계정 없음",
    "hero.trustNoTelemetry": "텔레메트리 없음",
    "hero.trustNoBackground": "백그라운드 네트워크 없음",
    "hero.windowTitle": "SSH-Guard",
    "hero.imageAlt":
      "SSH-Guard 작업 공간. 왼쪽에는 세션 트리, 가운데에는 터미널 창 4개, 오른쪽에는 SFTP 파일 목록과 로그 미리보기가 표시됩니다.",
    "hero.captionWorkspace": "네이티브 작업 공간",
    "hero.captionNative": "Ghostty 터미널 / 탭·화면 분할 / 프로세스 내 연결",
    "security.title": "세 가지 방어선, 하나의 세션.",
    "security.intro":
      "대부분의 SSH 클라이언트는 연결 이후에 위험을 남깁니다. SSH-Guard는 잠금 해제, 핸드셰이크, 명령 입력의 모든 단계에서 보호를 한 걸음 앞에 둡니다.",
    "security.unlockEyebrow": "잠금 해제 시",
    "security.unlockTitle": "자격 증명은 기기에만",
    "security.unlockBody":
      "마스터 비밀번호는 메모리에서 Argon2id로 KEK를 파생하며 디스크에 기록되지 않습니다. 각 호스트 비밀번호, 개인 키, 패스프레이즈는 독립적인 256-bit DEK와 AES-256-GCM 봉투 암호화를 사용하고, 핸드셰이크 완료, 수동 잠금 또는 시간 초과 후 즉시 0으로 지워집니다.",
    "security.fingerprintChanged": "호스트 지문이 변경되었습니다",
    "security.auditRecorded": "MITM_ALERT · CRITICAL 기록됨",
    "security.connectEyebrow": "연결 시",
    "security.connectTitle": "지문이 바뀌면 연결을 끊습니다",
    "security.connectBody":
      "첫 연결에서는 핸드셰이크를 잠시 멈추고 서버의 SHA-256 호스트 지문을 확인합니다. 이후 변경이 감지되면 세션을 즉시 차단하고 <code>CRITICAL</code> 등급 <code>MITM_ALERT</code> 감사 기록을 남깁니다.",
    "security.inputEyebrow": "입력 시",
    "security.inputTitle": "Enter 전에 막습니다",
    "security.inputBody":
      "터미널 입력 계층이 위험한 명령을 실시간으로 대조합니다. 일치하면 제출을 차단하고 빨간 배너를 출력하며 <code>BLOCKED_CMD</code> 감사 로그를 기록합니다. 10개 내장 규칙과 사용자 지정 정규식, 호스트 예외, 감사 기반 1회 허용을 지원합니다.",
    "security.guardDemo": "command guard · demo",
    "security.guardBanner": "[SSH-GUARD] 위험한 명령을 차단했습니다: 루트 재귀 삭제",
    "security.guardRun": "데모 실행",
    "security.guardReset": "초기화",
    "security.guardDisclaimer": "시뮬레이션입니다. 어떤 명령도 실행되지 않습니다.",
    "security.guardStatusBlocked": "Ctrl+C 전송 · BLOCKED_CMD 기록됨",
    "security.guardStatusRunning": "대조 중…",
    "security.guardRunAgain": "다시 실행",
    "features.title": "네이티브라서, 체감됩니다.",
    "features.intro": "앱에 웹 서버가 내장되어 있지 않으며 기본적으로 수신 포트를 열지 않습니다. SSH 세션에서 포워딩을 직접 시작하면 루프백에서 수신합니다.",
    "features.workspaceAlt":
      "SSH-Guard에서 4분할 터미널과 오른쪽의 error.log 미리보기를 나란히 표시한 화면",
    "features.workspaceFooter":
      "네이티브 Ghostty 터미널 / 멀티 탭·화면 분할 / 프로세스 내 연결",
    "features.vaultTitle": "자격 증명마다 독립된 봉투",
    "features.vaultBody":
      "호스트 비밀번호, 개인 키, 패스프레이즈는 각각 별도의 DEK로 암호화됩니다. 마스터 비밀번호는 디스크에 남지 않으며, 잠글 때 KEK와 세션이 함께 지워집니다.",
    "features.guardTitle": "재앙을 Enter 전에",
    "features.guardBody":
      "루트 재귀 삭제, 포맷, 블록 장치 덮어쓰기, Fork 폭탄 등 10개 범주의 위험한 명령을 실시간으로 감지하며 사용자 지정 정규식, 호스트 예외, 감사 기반 1회 허용을 지원합니다.",
    "features.tofuTitle": "TOFU는 장식용 대화 상자가 아닙니다",
    "features.tofuBody":
      "처음 사용할 때 SHA-256 지문을 확인하고 이후 변경은 즉시 차단합니다. 동시 연결은 서로 덮어쓰지 않고 확인 대기열에 들어갑니다.",
    "features.replayTitle": "기록하고, 스트리밍으로 다시 봅니다.",
    "features.replayBody":
      "세션은 프레임 암호화된 <code>.cast.enc</code> 형식의 asciinema v2 녹화로 저장됩니다. 내장 플레이어는 1x / 2x / 4x 재생, 평문 내보내기, 보존 정책을 지원합니다.",
    "features.localShellTitle": "분할, 검색, 스니펫을 바로 손에",
    "features.localShellBody":
      "최대 4개 패널의 가로·세로 분할과 멀티 탭 로컬 셸을 지원합니다. 정규식 스크롤백 검색, OSC 133 기반 암호화 오프라인 스니펫, 패널 확대, 여러 줄 붙여넣기 미리보기, 백그라운드 완료 알림을 갖췄습니다.",
    "features.memoryTitle": "낮은 메모리는 구호가 아닙니다",
    "features.memoryBody":
      "네이티브 렌더링, 지연 로드 터미널 엔진, 조정 가능한 패널별 스크롤백(기본 256 KiB), 기본 28 MiB 정상 상태 메모리 예산.",
    "features.sftpTitle": "오른쪽 SFTP 드로어로 바로 전송",
    "features.sftpBody":
      "활성 SSH 세션을 재사용하는 너비 조절형 드로어에서 일괄 전송, 키보드 탐색, 원격 텍스트 편집(1 MiB 이하 원자적 교체), OSC 7 디렉터리 추적 및 항목별 감사를 지원합니다.",
    "features.inventoryTitle": "흩어진 서버를 한곳에",
    "features.inventoryBody":
      "접을 수 있는 그룹과 컴팩트한 2줄 호스트 목록으로 정리하며 태그·검색 필터링, 더블클릭 연결, 호버/우클릭 메뉴를 지원합니다. <code>~/.ssh/config</code>는 <code>Host</code>, <code>HostName</code>, <code>User</code>, <code>Port</code>, <code>ProxyJump</code>를 미리 보고 가져올 수 있습니다.",
    "features.routingTitle": "점프와 포워딩을 하나씩 제어",
    "features.routingBody":
      "다단 점프는 각 홉의 지문을 따로 검증하며, 대화형 PTY 배스천(TOTP 포함), ProxyCommand 게이트웨이, HTTP/SOCKS5 프록시를 지원합니다. -L / -R / -D 포워딩은 세션에서 직접 시작하며 루프백에만 바인딩되고 잠금 시 정리됩니다.",
    "features.credentialsTitle": "키, 에이전트, 다단계 인증",
    "features.credentialsBody":
      "암호화 키 저장소는 다중 호스트 참조, 일괄 교체, OpenSSH 사용자 인증서를 지원합니다. 로컬 SSH 에이전트(FIDO2 대기 안내·취소 포함)와 Keyboard-Interactive 다단계 인증도 지원합니다.",
    "features.backupTitle": "기기를 바꿔도 경계는 그대로",
    "features.backupBody":
      "오프라인 암호화 백업은 자체 백업 비밀번호를 가지며 새 데이터 디렉터리로 복원할 수 있습니다. 마스터 비밀번호를 바꾸면 DEK를 트랜잭션으로 다시 감싸고, 세션은 닫히며 기존 백업은 각자의 비밀번호로 열립니다.",
    "features.preferencesTitle": "내 습관에 맞는 터미널",
    "features.preferencesBody":
      "네이티브 터미널 환경설정에서 무손실 구문 강조(내장 스키마 4종, 사용자 지정 정규식, 호스트/태그별 전환)와 선택 시 복사, 오른쪽 클릭 동작, 6가지 ANSI 색상 구성, 고정폭 글꼴, 줄 높이, 커서 모양, 스크롤백(256 KiB / 1 MiB / 2 MiB)을 저장합니다.",
    "features.linuxTitle": "Linux에도 네이티브 데스크톱",
    "features.linuxBody":
      "amd64와 arm64 네이티브 아카이브에 해당 아키텍처의 터미널 라이브러리를 포함하고, Ubuntu 24.04 LTS X11에서 두 아키텍처 기동 검증을 마쳤습니다. macOS, Windows와 같은 제로 트러스트 경계입니다.",
    "statement.html":
      "로컬 우선은 기능이 아니라 <span>아키텍처입니다.</span>",
    "statement.main": "로컬 우선은 기능이 아니라",
    "statement.accent": "아키텍처입니다.",
    "fit.title": "서버를 작업대로 쓰는 사람을 위한 도구.",
    "fit.intro": "경계를 먼저 분명히 한 뒤 다운로드 여부를 결정하세요.",
    "fit.yesLabel": "다음에 해당하면 잘 맞습니다:",
    "fit.yes1": "프로덕션 또는 스테이징 환경에 자주 SSH로 접속합니다",
    "fit.yes2": "자격 증명이 이 컴퓨터에만 남기를 원합니다",
    "fit.yes3": "네이티브 터미널과 낮은 상주 메모리를 원합니다",
    "fit.yes4": "오픈 소스 도구를 받아들이고 릴리스 산출물을 검증할 수 있습니다",
    "fit.noLabel": "현재로서는 다음에 해당하면 맞지 않습니다:",
    "fit.no1": "팀 공유 호스트, SSO 또는 클라우드 동기화가 필요합니다",
    "fit.no2": "Intel Mac 또는 지원 범위 밖의 아키텍처용 빌드가 필요합니다",
    "fit.no3": "브라우저 내 또는 웹 SSH 클라이언트가 필요합니다",
    "download.title": "내 기기에서 시작하고, 클라우드를 거치지 않습니다.",
    "download.intro":
      "이 컴퓨터에만 속한 보관소를 만드세요. SSH-Guard는 자격 증명, 호스트 정보, 감사 기록, 세션 녹화를 업로드하지 않습니다.",
    "download.releaseLatest": "최신 버전",
    "download.platformSummary": "현재 플랫폼을 감지하는 중…",
    "download.selectLabel": "직접 선택",
    "download.auto": "자동 감지",
    "download.windowsInstaller": "Windows 설치 프로그램",
    "download.windowsPortable": "Windows 포터블",
    "download.retry": "재시도",
    "download.recommend": "추천",
    "download.macCardCopy":
      "네이티브 <code>.app</code> 설치 이미지, 서명된 <code>libghostty-vt.dylib</code> 포함",
    "download.downloadDmg": ".dmg 다운로드",
    "download.windowsInstallerCopy":
      "NSIS 마법사, 시작 메뉴 바로 가기 및 제거 프로그램 포함",
    "download.downloadInstaller": "설치 프로그램 다운로드",
    "download.windowsPortableCopy":
      "100% 오프라인 단일 파일. 첫 연결 시 터미널 런타임을 검증하고 추출합니다.",
    "download.downloadPortable": "포터블 다운로드",
    "a11y.cliInstall": "패키지 관리자 설치 명령",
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
    "download.dataLocationLabel": "데이터 저장 위치",
    "download.dataLocationBody":
      "macOS: <code>~/Library/Application Support/SSH-Guard</code><br />Windows: <code>%AppData%\\SSH-Guard</code><br />Linux: <code>${XDG_CONFIG_HOME:-$HOME/.config}/SSH-Guard</code>",
    "download.dataPermissions":
      "보관소, 감사 기록, 암호화된 <code>.cast.enc</code> 녹화는 기본적으로 로컬 사용자만 읽을 수 있습니다.",
    "download.releaseErrorRetry":
      "최신 버전 정보를 가져오지 못했습니다. 다시 시도해도 기존 다운로드 링크에는 영향이 없습니다.",
    "download.releaseErrorMeta":
      "최신 버전 정보를 가져오지 못했습니다. 다운로드는 계속 GitHub Releases로 이동합니다.",
    "faq.title": "다운로드 전에 알아두면 좋은 것들.",
    "faq.intro":
      "계정 시스템도, 영업팀 문의도 없습니다. 실제 동작은 다음과 같습니다.",
    "faq.q1": "SSH-Guard가 제 자격 증명을 업로드하나요?",
    "faq.a1":
      "아니요. 보관소, 호스트 지문, 감사 기록, 세션 녹화는 모두 로컬 데이터 디렉터리에 저장됩니다. 앱에는 계정 시스템도 텔레메트리도 없습니다.",
    "faq.q2": "앱과 웹사이트 모두 로그인이 필요 없는 이유는 무엇인가요?",
    "faq.a2":
      "SSH-Guard는 로컬 우선 도구입니다. 클라우드 보관소가 없으므로 한꺼번에 탈취할 계정이나 호스트 목록도 없습니다.",
    "faq.q3": "호스트 지문이 바뀌면 어떻게 되나요?",
    "faq.a3":
      "세션이 즉시 차단되고 핸드셰이크가 계속되지 않습니다. 동시에 <code>CRITICAL</code> 등급 <code>MITM_ALERT</code> 감사 기록이 남습니다. 새 지문을 확인한 뒤 명시적으로 다시 신뢰해야 연결이 재개됩니다.",
    "faq.q4": "위험 명령 가드가 사람의 판단을 대신하나요?",
    "faq.a4":
      "아니요. 루트 재귀 삭제, 디스크 포맷, 블록 장치 덮어쓰기처럼 명백한 재앙 패턴을 차단합니다. 실수 위험을 줄이지만 접근 제어, 변경 관리, 백업을 대신하지는 않습니다.",
    "faq.q5": "업데이트가 백그라운드에서 네트워크에 연결되나요?",
    "faq.a5":
      "아니요. 업데이트 확인을 직접 클릭할 때만 GitHub Releases에 접속하며, 내장 Ed25519 공개 키로 서명을 검증합니다.",
    "faq.q6": "데이터는 어디에 저장되나요?",
    "faq.a6":
      "macOS는 기본적으로 <code>~/Library/Application Support/SSH-Guard</code>, Windows는 <code>%AppData%\\SSH-Guard</code>에 저장됩니다. 앱 사이드바에서 데이터 디렉터리를 클릭하면 바로 열 수 있습니다. Linux 저장 위치는 <code>${XDG_CONFIG_HOME:-$HOME/.config}/SSH-Guard</code>입니다.",
    "faq.q7": "macOS 첫 실행에서 개발자를 확인할 수 없다고 표시되는 이유는 무엇인가요?",
    "faq.a7":
      "현재 오픈 소스 빌드는 Apple 공증을 받지 않았습니다. <code>SHA256SUMS.txt</code>를 확인한 뒤 저장소의 <code>scripts/fix-mac-gatekeeper.sh</code>로 격리 속성을 제거하고 로컬에서 다시 서명하세요.",
    "footer.tagline": "로컬 우선 네이티브 SSH 데스크톱 클라이언트.",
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
    "download.downloadArchive": "압축 파일 다운로드",
    "download.viewRelease": "릴리스 보기",
    "download.linuxCardCopy": "앱과 해당 아키텍처의 터미널 라이브러리를 포함한 네이티브 .tar.gz입니다.",
    "download.linuxFirstOpenLabel": "Linux에서 처음 실행",
    "download.linuxFirstOpenBody": "<code>uname -m</code>이 <code>x86_64</code>이면 amd64, <code>aarch64</code>이면 arm64를 선택하세요. Ubuntu 24.04 LTS의 X11 세션에 <code>libgtk-3-0t64</code>와 <code>fonts-noto-cjk</code>를 설치하세요. 같은 릴리스에서 <code>SHA256SUMS.txt</code>를 받아 <code>sha256sum --ignore-missing -c SHA256SUMS.txt</code>로 확인하세요. 검증 후 전용 디렉터리에 압축을 풀고 <code>./ssh-guard</code>를 실행하세요.",
    "platform.downloadMac": "macOS용 다운로드",
    "platform.downloadWindows": "Windows용 다운로드",
    "platform.downloadAll": "모든 릴리스 보기",
    "platform.overrideMac": "수동 선택: macOS Apple Silicon",
    "platform.overrideWindowsInstaller": "수동 선택: Windows 설치 프로그램",
    "platform.overrideWindowsPortable": "수동 선택: Windows 포터블",
    "platform.supportedNote": "macOS 13+ (Apple Silicon), Windows 10 (1809+) / 11 (x64), Ubuntu 24.04 LTS X11 (amd64 및 arm64) 지원",
    "platform.linuxSummary": "감지됨: Linux",
    "platform.linuxNote": "Linux 아키텍처를 확인할 수 없습니다. uname -m을 실행한 뒤 맞는 압축 파일을 선택하거나 GitHub Releases를 확인하세요.",
    "platform.macIntelSummary": "감지됨: Intel Mac (아직 지원되지 않음)",
    "platform.macIntelNote":
      "현재 버전은 Intel Mac을 지원하지 않습니다. GitHub Releases에서 모든 산출물을 확인하세요.",
    "platform.macUnknownSummary": "macOS: 칩 아키텍처를 확인할 수 없음",
    "platform.macUnknownNote":
      "Mac 칩 아키텍처를 확인할 수 없습니다. Apple Silicon 버전을 선택하세요. Intel Mac은 지원되지 않습니다.",
    "platform.windowsArmSummary": "감지됨: Windows ARM64 (아직 지원되지 않음)",
    "platform.windowsArmNote":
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

