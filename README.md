<div align="center">

<img src="resources/icon.png" width="112" height="112" alt="SSH-Guard Logo" />

# SSH-Guard

**基于 Go 构建的轻量级零信任 SSH 原生桌面客户端**

纯 Go 原生桌面端（MyGo + Ghostty · 100% 本地离线）

<p>
  <strong>简体中文</strong> ·
  <a href="README.en.md">English</a> ·
  <a href="README.ja.md">日本語</a> ·
  <a href="README.ko.md">한국어</a>
</p>

<p>
  <a href="https://github.com/pandasir/ssh-guard/releases">
    <img src="https://img.shields.io/github/v/release/pandasir/ssh-guard?style=flat-square&color=2f81f7&label=Release" alt="Release" />
  </a>
  <a href="https://github.com/pandasir/ssh-guard/actions/workflows/build-release.yml">
    <img src="https://img.shields.io/github/actions/workflow/status/pandasir/ssh-guard/build-release.yml?style=flat-square&label=Build" alt="Build Status" />
  </a>
  <img src="https://img.shields.io/badge/Go-1.27+-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go 1.27+" />
  <img src="https://img.shields.io/badge/Desktop-MyGo%20%2B%20Ghostty-3fb950?style=flat-square" alt="MyGo + Ghostty" />
  <img src="https://img.shields.io/badge/Mode-100%25%20Offline-6e7681?style=flat-square" alt="100% Offline" />
  <a href="LICENSE">
    <img src="https://img.shields.io/github/license/pandasir/ssh-guard?style=flat-square&color=d29922" alt="MIT License" />
  </a>
</p>

<p>
  <a href="https://pandasir.github.io/ssh-guard/">官网</a> ·
  <a href="#核心特性">核心特性</a> ·
  <a href="#零信任安全架构">安全架构</a> ·
  <a href="#快速开始">快速开始</a> ·
  <a href="#构建与打包">构建与打包</a> ·
  <a href="#环境变量与调优">调优与安全</a>
</p>

</div>

---

## 项目简介

**SSH-Guard** 是一款面向个人开发者与运维工程师的**零信任、全离线**原生 SSH 桌面客户端。它以**凭据最小暴露面**为核心原则：主密码永不落盘，主机密钥仅在 SSH 握手瞬间于内存中解密并立即清零，同时内置主机指纹防中间人（TOFU / MITM）校验、高危命令实时阻断与标准 `asciinema v2` 会话录像回放。

应用基于纯 Go 语言、[`MyGo`](https://github.com/egoist/mygo) 原生桌面框架、Ghostty 终端引擎（`libghostty-vt`）与纯 Go SQLite 构建。会话在进程内建立 SSH 连接，应用默认不监听网络端口。用户可在已认证会话中按需启动回环转发。

![SSH-Guard 工作区：主机列表与多标签本地终端](website/assets/workspace.png)

<p align="center"><sub>工作区示例：管理 SSH 主机，并在多个标签中使用本地终端。截图使用演示数据。</sub></p>

---

## 核心特性

<table>
  <tr>
    <td width="50%" valign="top">
      <h3>🔐 零信任信封加密保险库</h3>
      <p>主密码仅在内存中经 <strong>Argon2id</strong>（<code>t=3</code> / <code>64 MiB</code> / <code>p=4</code>）派生 256-bit KEK，永不落盘。每条主机密码、私钥与私钥口令均采用独立随机 256-bit DEK + <strong>AES-256-GCM</strong> 信封加密存入 SQLite；握手完成、30 分钟空闲 / 8 小时最长会话超时自动锁定、手动锁定或退出时立即清零内存。</p>
    </td>
    <td width="50%" valign="top">
      <h3>⚡ 纯 Go 原生桌面 + Ghostty 终端</h3>
      <p>使用 <code>MyGo</code> + <code>libghostty-vt</code> 原生渲染界面与终端，默认不打开本地监听端口。支持多标签与最多 4 窗格分屏并发 SSH 会话、终端回滚搜索、离线命令片段、本地登录 Shell（同主机可开多个会话）、实时主机检索、原生私钥文件选择器、内联重连以及基于纯 Go SQLite 的跨平台构建。</p>
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <h3>🪶 极致低内存与空闲回收</h3>
      <p>macOS 默认启用 GPU 渲染；Windows 默认启用 CPU 软件渲染（<code>MYGO_GPU=0</code>）以降低驱动常驻内存，也可通过 <code>MYGO_GPU=1</code> 切回 GPU 渲染。配合默认静止光标、<code>libghostty-vt</code> 懒加载、每标签 256 KiB 滚动缓冲上限、<code>GOGC=25</code> 与稳态 <code>GOMEMLIMIT=28 MiB</code> 控制内存占用。</p>
    </td>
    <td width="50%" valign="top">
      <h3>🛡️ TOFU 绑定与防 MITM 阻断</h3>
      <p>首次连接目标主机时暂停握手并弹窗核对服务器 <strong>SHA-256</strong> 公钥指纹（支持多标签排队确认）。后续连接若检测到指纹变更，立即强制阻断会话并写入 <code>CRITICAL</code> 级 <code>MITM_ALERT</code> 安全审计记录。</p>
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <h3>🚧 高危命令防误操作守卫</h3>
      <p>在终端输入层跟踪常见行编辑操作并解析 Shell 命令语法（含引号、包装命令、多行粘贴与 heredoc），同时监听全屏切屏（如 vim/less）以避免编辑器内误拦。默认命中高危规则时阻断提交并记录审计。可在「安全」菜单配置内置规则、自定义正则和主机例外，选择硬阻断或单次确认放行；新策略在下次连接时生效，确认放行写入 <code>OVERRIDE_CMD</code> 审计。<br/><em>注：客户端输入层守卫定位为「防手滑」辅助保护，无法感知远端别名、脚本或历史补全，不构成服务端安全边界。</em></p>
    </td>
    <td width="50%" valign="top">
      <h3>🎬 标准录像与流式倍速回放</h3>
      <p>会话以加密的 <code>.cast.enc</code> 格式保存 asciinema v2 录像，仅采集 PTY 输出。解锁保险库后可流式回放新录像和旧版明文 <code>.cast</code>，支持 <strong>1x / 2x / 4x</strong> 倍速与暂停续播。录像列表提供明文导出，确认保存位置后可生成供其他 asciinema 播放器使用的 <code>.cast</code> 文件。</p>
      <p>录像保留策略默认关闭。可在录像列表设置保留天数和总容量上限，启用后旧版明文录像也会参与清理；正在录制、回放或导出的录像会等释放后处理。</p>
    </td>
  </tr>
</table>

<details>
<summary><strong>点击展开：内置高危命令防误操作规则（可按主机单独开关）</strong></summary>

| 规则类别 | 典型拦截模式示例 |
| :--- | :--- |
| **强制递归删除根目录或关键路径** | `rm -rf /`、`rm --recursive --force /`、`rm -rf ~/`、`$HOME`、`cd / && rm -rf *`、`/etc`、`/usr`、`/var/*` 等（支持 `sudo`/`env`/`bash -c` 等包装） |
| **批量删除 / 移动关键路径** | `find / -delete`、`mv /etc ...` 等对根目录或系统关键路径的破坏性操作 |
| **格式化或擦除磁盘设备** | `mkfs*`、`wipefs`、`blkdiscard`、`shred`、`mkswap`、`sgdisk -Z`、`parted mklabel` |
| **底层块设备覆盖** | `dd ... of=/dev/sd*`、`/dev/vd*`、`/dev/nvme*`、`/dev/mmcblk*` |
| **直接写入磁盘设备** | `> /dev/sda`、`tee /dev/nvme0n1` 等原始块设备写入 |
| **Fork 炸弹** | `:(){ :\|:& };:` 及同名递归管道炸弹 |
| **递归修改关键路径权限或属主** | `chmod -R 777 /`、`chown -R ... /etc` 等 |
| **关机或重启指令** | `shutdown`、`reboot`、`poweroff`、`halt`、`init 0/6`、`systemctl reboot/poweroff` |
| **清空防火墙规则** | `iptables -F` / `--flush`、`nft flush ruleset` |

</details>

---

## 零信任安全架构

```mermaid
flowchart TB
    subgraph Vault["零信任保险库 (internal/crypto)"]
        direction LR
        MP["主密码 Master Password"] -->|"Argon2id (t=3, 64 MiB, p=4)"| KEK["内存 KEK (永不落盘)"]
        KEK -.->|"AES-256-GCM 解包"| DEK["临时 256-bit DEK"]
    end

    SQLite[("SQLite WAL (0600) · Hosts / KnownHosts / Audit")] -->|"密文信封"| DEK

    subgraph DesktopUI["原生桌面交互层 (internal/desktopui)"]
        Desktop["MyGo 原生 UI + libghostty-vt (纯原生进程内直连)"]
    end

    subgraph SSHCore["SSH 会话核心 (internal/sshproxy)"]
        direction LR
        TOFU["TOFU / MITM 指纹校验"]
        Guard["CommandGuard 高危命令守卫"]
        Rec["CastRecorder (asciinema v2)"]
    end

    DEK -->|"握手瞬间解密，用完即刻 Zeroize"| SSHCore
    Desktop <-->|"进程内内存直连通道"| SSHCore
    SSHCore -->|"SSH PTY (xterm-256color)"| Target["远程 SSH 服务器"]
    Rec -->|"加密写入 PTY 输出"| Cast[("本地 .cast.enc 录像")]
```

> [!IMPORTANT]
> **密钥生命周期保障**：解密后的明文密码、私钥与口令仅存在于单次 SSH 握手调用栈内，无论握手成功或失败，均在返回前由 `Zeroize` 逐字节覆写清零；在空闲超过 **30 分钟**、单次解锁满 **8 小时**、手动点击锁定或退出程序时，立即销毁全部会话与内存 KEK，并执行 SQLite `PRAGMA shrink_memory` 与 `debug.FreeOSMemory()`。

---

## 快速开始

### 方式一：直接下载预编译版本（推荐）

前往 [**GitHub Releases**](https://github.com/pandasir/ssh-guard/releases) 下载对应平台产物，并核对 `SHA256SUMS.txt`：

| 平台与形态 | 发布文件名 | 说明 |
| :--- | :--- | :--- |
| **macOS 13+ (Apple Silicon)** | `SSH-Guard-macOS-arm64.dmg` | 原生桌面版安装镜像（内置签名 `libghostty-vt.dylib`） |
| **Windows 10/11 安装版 (x64)** | `SSH-Guard-Windows-amd64-installer.exe` | NSIS 安装向导，含快捷方式与卸载程序（内置 `ghostty-vt.dll`） |
| **Windows 10/11 绿色版 (x64)** | `SSH-Guard-Windows-amd64-portable.exe` | 100% 离线免安装单文件，首次连接按需校验并释放 `ghostty-vt.dll` |
| **Linux amd64 / arm64** | `ssh-guard-<版本>-linux-<amd64或arm64>.tar.gz` | Ubuntu 24.04 LTS X11，归档内含对应架构的 `libghostty-vt.so` |

#### 包管理器安装（macOS / Windows）

- **macOS (Homebrew Tap)**：

  ```bash
  brew install --cask pandasir/tap/ssh-guard
  ```

- **Windows (Scoop Bucket，对应绿色便携版)**：

  ```powershell
  scoop bucket add pandasir https://github.com/pandasir/scoop-bucket
  scoop install pandasir/ssh-guard
  ```

- **Windows (Winget，对应 NSIS 安装版，待 `microsoft/winget-pkgs` 首次收录后可用)**：

  ```powershell
  winget install pandasir.SSH-Guard
  ```

> 维护者发布配置：需提前创建公开仓库 `pandasir/homebrew-tap` 与 `pandasir/scoop-bucket`，并在本仓库 Secrets 中配置具备两仓库写入权限的 `PACKAGE_MANAGER_TOKEN`。如需本地生成或首次向 `microsoft/winget-pkgs` 提交清单，可运行：
> `go run ./scripts/generate-package-manifests -version v<版本> -checksums SHA256SUMS.txt -out-dir dist/package-manifests`。
> Winget 首次 PR 合并后，配置 `WINGET_TOKEN` Secret 并将仓库 Variable `WINGET_ENABLED` 设为 `true` 即可启用发版自动提 PR。

#### 安装与信任说明

1. **从官方 Release 下载**：在同一个 [GitHub Release](https://github.com/pandasir/ssh-guard/releases) 页面下载适合自己系统的安装包和 `SHA256SUMS.txt`。macOS 镜像打开后，将应用拖入「应用程序」文件夹；Windows 可选择安装版或免安装绿色版。
2. **校验下载文件**：在下载目录中执行对应命令，将输出的哈希值与 `SHA256SUMS.txt` 中同名文件的值逐字比较。Windows 示例以绿色版为例，安装版请替换文件名。

   ```bash
   # macOS
   shasum -a 256 SSH-Guard-macOS-arm64.dmg
   ```

   ```powershell
   # Windows PowerShell
   Get-FileHash .\SSH-Guard-Windows-amd64-portable.exe -Algorithm SHA256
   ```

   两者不一致时不要运行，请重新从官方 Release 下载。校验和用于检查文件是否与清单一致；如果文件和清单都被替换，校验和本身不能证明发布者身份。
3. **macOS 首次打开**：当前开源构建未经过 Apple 公证，Gatekeeper 可能阻止启动。确认下载来源和校验值后，可以在系统设置的「隐私与安全性」中查看提示并选择允许打开。如果仍无法打开，也可检查并运行仓库的 [`scripts/fix-mac-gatekeeper.sh`](scripts/fix-mac-gatekeeper.sh)：

   ```bash
   # 在已下载或克隆的仓库目录中执行
   ./scripts/fix-mac-gatekeeper.sh /Applications/SSH-Guard.app
   ```

   该脚本会移除应用的隔离属性、重新进行本地签名并校验签名完整性；默认使用临时（ad-hoc）签名，**不会让应用获得 Apple 公证，也不能验证发布者身份**。执行前可阅读脚本内容。

应用不包含使用遥测；检查更新需要用户手动触发，并通过 HTTPS 获取更新信息。SSH 会话会连接你指定的服务器。SSH 录像保存在本地，可能包含终端输出中的敏感信息，请妥善保管。

#### Linux 首次运行

在 Ubuntu 24.04 LTS 的 X11 会话中安装 GTK 3 和 CJK 字体。用 `uname -m` 选择归档，`x86_64` 对应 amd64，`aarch64` 对应 arm64。旧发行版若缺少对应归档，可在 [GitHub Releases](https://github.com/pandasir/ssh-guard/releases) 查看可用版本。

```bash
sudo apt install libgtk-3-0t64 fonts-noto-cjk
sha256sum --ignore-missing -c SHA256SUMS.txt
# 确认下载的归档显示 OK 后，从独立目录解压和启动
read -r -p '输入当前目录中的归档文件名：' archive
mkdir -p "$HOME/.local/opt/ssh-guard"
tar -xzf "$archive" -C "$HOME/.local/opt/ssh-guard"
"$HOME/.local/opt/ssh-guard/ssh-guard"
```

Linux 的数据默认保存在 `${XDG_CONFIG_HOME:-$HOME/.config}/SSH-Guard`，可通过 `SSH_GUARD_DATA_DIR` 指定其他目录。应用启动和解锁时无需外网，也不会下载终端运行库。应用默认不监听端口，回环监听由用户在 SSH 会话中手动启动转发时创建。安装目录只读时，可手动检查更新并前往 Releases 下载。

---

### 方式二：从源码运行

#### 环境要求

- **Go 1.27+ 和 Git**。开发和发布命令通过仓库封装加载锁定版本的 MyGo 及终端搜索补丁。
- 运行目标系统：
  - **macOS**：macOS 13.0+（Apple Silicon）
  - **Windows**：Windows 10 (1809+) / Windows 11（x64）
  - **Linux**：Ubuntu 24.04 LTS X11（amd64 / arm64）

#### 克隆并启动开发模式

```bash
git clone https://github.com/pandasir/ssh-guard.git
cd ssh-guard

# 启动 MyGo 原生桌面版开发模式
go run ./scripts/with-mygo-patch tool mygo dev
```

#### 分屏工作区与终端搜索

SSH 工作区支持最多 **4 个独立窗格**横向或纵向分屏，每个窗格独立管理 SSH 会话、会话录像与 SFTP 文件抽屉。可通过精简顶部工具栏按需弹出分屏目标选择器，或在侧边栏主机右键菜单选择「在右侧分屏打开」/「在下方分屏打开」，也支持快捷键直接分屏与切换窗格焦点。

SSH 终端支持回滚搜索、匹配高亮与上下跳转，可选区分大小写、忽略大小写或正则表达式模式。

#### 离线命令片段

用 Cmd/Ctrl+Shift+P 或「终端 → 命令片段」按标题、标签、主机或分组查找片段。「填入」在当前窗格显示命令草稿，Enter 提交，Esc 取消。「执行」在守卫许可后提交。两种方式都要求远端 shell 的 OSC 133 标记表明主提示符已就绪。

若面板提示缺少标记，在远端 Bash 或 Zsh 的启动配置中加载支持 OSC 133 A/B 的 shell 集成，然后重新连接。可参考 [Ghostty Bash 集成](https://github.com/ghostty-org/ghostty/blob/main/src/shell-integration/bash/ghostty.bash) 和 [Ghostty Zsh 集成](https://github.com/ghostty-org/ghostty/blob/main/src/shell-integration/zsh/ghostty-integration)。包含片段的加密备份需要 v1.3.0 或更新版本恢复。

#### 本地终端

解锁保险库后，可通过空白工作区 **「>_ 打开本地终端」** 或标签栏右侧 **「+ 终端」** 在同一个 Ghostty 标签面板中同时打开多个独立本机登录 Shell（自动按 `#1 / #2 / ...` 稳定编号，状态栏同步显示 Shell 标题，退出后支持原地「重启终端」）。本地终端不写 `.cast` 录像、不产生 SSH 审计、不参与 TOFU 与高危命令守卫；锁定保险库或退出应用时会自动关闭。

#### 组织和导入主机

通过侧栏搜索框右侧的 `⚙`（管理分组和标签）创建分组与标签，并在主机表单中分配。每台主机可加入一个分组并添加多个标签；侧栏采用**分组折叠 + 紧凑双行列表**展示（按分组折叠收纳，支持结合标签与搜索即时筛选并自动展开），状态圆点与右侧图标徽章直观呈现守卫、认证、跳板与活跃会话数。**双击主机行**或悬停点击 `▶` 即可快速连接，**右键菜单或点击 `⋯`** 可执行编辑、删除以及跳板机的「查看下属目标 / 临时直连」等操作。

解锁后选择「会话 → 导入 OpenSSH 配置」，打开 `~/.ssh/config` 或手动选择配置文件。预览会列出具体 `Host` 别名及其 `HostName`、`User`、`Port`、可选 `IdentityFile` 和可解析的 `ProxyJump`。确认时可选一个私钥文件加密导入，或稍后配置凭据。已有主机默认跳过。如果跳板未被选中、路由指令不受支持或其他路由配置无法解析，主机会标记为待配置，审核路由后才能连接。导入不会执行 `ProxyCommand` 或 `Match`，也不会读取 `Include` 文件。

#### 共享 SSH 密钥

解锁后在「安全 → SSH 密钥库」创建密钥，并在使用公私钥认证的主机表单中选择它。密钥库列出引用主机。确认替换后，这些主机在下一次握手时使用新密钥。可导入、粘贴或移除与共享私钥配对的 OpenSSH 用户证书；界面显示有效期与剩余时间，连接时逐跳检查证书类型、时间和私钥配对。证书签发、续期与服务端授权由原有 SSH 管理流程负责。移除全部主机引用后即可删除密钥。

主机也可以选择「本机 SSH Agent」。macOS 和 Linux 使用 `SSH_AUTH_SOCK` 指向的 socket，Windows 默认连接系统 OpenSSH Authentication Agent 的本机命名管道。使用现代 Pageant 时，将它通过 `--openssh-config` 导出的 `IdentityAgent` 本机管道路径填入主机表单。Agent 仅为已验证的 SSH 握手签名，私钥留在 Agent 内。安全密钥身份触发签名时，连接标签显示等待提示，可按照设备要求操作或取消；等待最多两分钟。[Pageant 官方说明](https://www.chiark.greenend.org.uk/~sgtatham/putty/wishlist/win-pageant-openssh-interop.html)

可在 macOS 或 Linux 上使用已加载 FIDO2 测试身份的 OpenSSH Agent 验证触碰和取消。运行 `SSH_GUARD_FIDO2_REAL=1 go test -v ./internal/sshproxy -run '^TestRealFIDO2AgentTouchAndCancellation$' -count=1`，第一次提示时操作密钥，第二次保持不触碰，由测试取消签名。验收时记录系统版本、OpenSSH Agent 版本、安全密钥型号和身份类型。

需要口令、OTP 或多轮询问时，可将主机认证方式设为 `Keyboard-Interactive`。如果服务端在公钥、Agent 或密码认证后继续询问，勾选「允许服务端请求交互认证」。升级会为既有密码主机保留交互入口，服务端发来提示时由用户输入，应答仅用于当前 SSH 握手。

#### 离线备份、换机和更换主密码

1. 在旧设备解锁后，选择「安全 → 导出加密备份」，为 `.sshguard` 文件设置独立密码并选择一个新文件名。导出和恢复都可以离线完成。请保留该文件及其备份密码。
2. 在新设备使用全新的数据目录启动 SSH-Guard，点击「从加密备份恢复」，选取文件、输入备份密码并设置新主密码。恢复成功后，用新主密码解锁。已经初始化的保险库不能在原目录导入备份。
3. 在新设备上重新配置依赖本机 SSH Agent 的主机。首次连接时，已保存的指纹继续按原主机地址和端口校验。

备份包含主机、分组、标签、路由、代理和转发配置、指纹信任、保险库内的凭据、共享密钥引用及其用户证书。带证书的备份使用新格式，旧版应用不能恢复；不带证书时继续使用 v1 格式。审计日志、录像、外部私钥路径、本机 Agent 管道、Agent 内部密钥及一次性认证应答不在备份范围内。远程转发规则在恢复后仍需手动启动。

在「安全 → 安全审计日志」可按主机、事件、日期和关键词筛选并逐页查看。导出 CSV 或 NDJSON 时会使用当前筛选条件，包含远端路径、操作结果和传输字节数，排除凭据和历史日志详情。若连接在远端操作发出后中断，结果可能显示为“结果未知”，请核对远端路径。

在「安全 → 更换主密码」重新输入当前密码，再确认新主密码。成功后应用关闭会话并锁库，新主密码在下次解锁生效。旧备份继续使用各自的备份密码。备份格式带版本，恢复需使用支持该格式的应用。需要降版时，使用与旧版匹配的原始数据目录副本。

#### 跳板、代理与端口转发

在主机表单中按连接顺序添加已保存的跳板，应用独立校验每个跳点和目标的 SSH 指纹。针对禁用 `AllowTcpForwarding` 的堡垒机环境，支持交互式 PTY 跳板（含 JumpServer 等模板、二次密文与 TOTP）以及 `ProxyCommand` 零信任网关接入（如 AWS SSM / Cloudflared / Teleport）；可将主机标记为跳板机角色，快速筛选下属目标或发起免建卡片的「临时直连」。「首跳代理」可使用无需认证的 HTTP CONNECT 或 SOCKS5，地址填入 `主机:端口`。SSH 心跳间隔填 `0` 时关闭。启用后，三个间隔内没有回复会结束该会话并指出超时端点。

连接成功后，在标签状态栏打开「端口转发」。保存规则后点击「启动」，界面会显示实际监听地址。`0` 端口让监听侧自动分配端口。

| 规则 | 监听位置 | TCP 目标由哪一侧访问 |
| --- | --- | --- |
| 本地 `-L` | 本机回环地址 | SSH 远端访问规则中的目标 |
| 远程 `-R` | 请求 SSH 远端绑定回环地址 | 本机访问规则中的目标 |
| 动态 `-D` | 本机回环地址 | SSH 远端访问 SOCKS5 CONNECT 指定的目标 |

本机回环监听可被同机其他进程访问。使用 `-R` 前，请确认远端 `sshd` 允许远程转发，且 `GatewayPorts` 为 `no`，或为 `clientspecified` 并遵守本次回环绑定。该设置由服务端执行。停止规则、断线、重连、关闭标签、锁库和退出都会清理对应监听和活动连接。保存的规则在重连后需要重新手动启动。

#### SFTP 远程文件

连接到启用了 SFTP 的 SSH 主机后，点击标签状态栏的「远程文件」即可在终端右侧展开**可拖拽调整宽度的 SFTP 文件抽屉**（双击分割线可复位，不压缩终端纵向行数）。

- **路径导航与检索**：支持可点击 POSIX 面包屑、点击路径栏空白处或编辑按钮直接输入路径回车跳转、快速返回上一级/初始目录（`~`）/刷新，以及目录内即时过滤、隐藏文件（`.*`）开关与名称/大小/修改时间排序（目录置顶）。
- **跟随终端目录**：在活动窗格的抽屉中开启「跟随终端目录」后，远端 shell 可用 OSC 7 `file://` URI 报告当前绝对路径。手动导航优先，开关默认关闭。交互式 PTY 跳板的文件通道属于跳板端点，目录跟随及编辑需要终端与 SFTP 连接同一端点。
- **浏览与远程管理**：虚拟滚动列表支持双击进入目录、`Enter`/`Backspace` 键盘导航、行悬停快捷操作与右键菜单，支持**新建文件夹**与**非覆盖重命名**、复制完整远程路径。
- **编辑远程文本**：双击不超过 1 MiB 的 UTF-8 普通文件可在抽屉中打开编辑器。核对目标后选择「保存并替换」。超限或二进制文件可下载，切换窗格、关闭编辑器或重连会结束当前编辑。
- **上传与下载**：支持点击「上传」或**直接从系统文件管理器拖入单个普通文件**上传，也可下载远程普通文件。目标不存在时直接开始上传；仅当覆盖已有文件时弹出统一风格的确认弹窗。传输期间底部展示可视化进度条、百分比、人类可读体积与一键取消。
- **批量传输**：进入「批量」后，可加入多个本地文件和目录，或勾选多个远程条目并选择下载目录。预览会列出要确认覆盖的目标。目录层级和空目录均保留。取消或断线时，已经发布的文件和已经创建的目录会保留，可在「批次结果」核对成功、跳过、失败、取消或结果未知的每一项。
- **删除与权限**：从普通文件的右键菜单选择删除，核对主机和完整路径后再次确认。普通文件和目录可输入三位八进制权限（如 `640` 或 `0640`），修改仅作用于当前条目。
- **安全与隐私边界**：上传新文件需要服务器提供 OpenSSH 的 `hardlink@openssh.com` v1，覆盖已有文件需要 `posix-rename@openssh.com` v1；新文件以私有权限（`0600`）暂存后原子发布，替换可能改变原文件的权限、所有者或 ACL。应用拒绝检查时发现的符号链接和特殊文件（SFTP v3 无法保证远程路径在检查之后保持不变）。若服务器未确认最终写入，界面会显示「结果未知」并给出目标路径。传输内容不写入 `.cast` 终端录像。

---

## 构建与打包

### macOS（Apple Silicon）一键构建

```bash
chmod +x scripts/*.sh

# 一键完成：竞态单元测试 → MyGo Vet → macOS .app / .dmg 构建与签名校验
./scripts/build-mac-m4.sh

# 启动原生桌面版
open dist/mygo/darwin-arm64/SSH-Guard.app
```

### macOS 交叉编译 Windows 桌面端（NSIS 安装包 + 离线绿色单文件）

```bash
# 如需在 macOS 上生成 NSIS 安装包，先安装 makensis
brew install makensis

# 同时产出 NSIS 标准安装包与 100% 离线单文件绿色版 portable.exe
make build-desktop-win-nsis
```

构建产物位于 `dist/mygo/windows-amd64/`：
- `ssh-guard-setup-*-amd64.exe`：带安装向导、开始菜单快捷方式与卸载程序的 NSIS 安装包（内置 `SSH-Guard.exe` 与 `ghostty-vt.dll`）
- `SSH-Guard-Windows-amd64-portable.exe`：100% 离线免安装绿色单文件桌面版

### Windows（PowerShell）本地构建

```powershell
# 一键完成测试、Windows NSIS 安装包与离线单文件绿色版编译
.\scripts\build-windows.ps1

# 启动离线绿色版
.\dist\mygo\windows-amd64\SSH-Guard-Windows-amd64-portable.exe
```

### Makefile 常用命令速查

| 命令 | 说明 |
| :--- | :--- |
| `make test` | 运行全量竞态单元测试 |
| `make vet` | 运行 MyGo 原生 UI 静态检查 |
| `make dev-desktop` | 启动 MyGo 原生桌面版热开发模式 |
| `make build-desktop-mac-m4` | 编译并严格校验 macOS ARM64 原生桌面端（`.app` + `.dmg`） |
| `make build-desktop-win-nsis` | 编译 Windows NSIS 安装包与离线单文件绿色版 |
| `make build-desktop-linux` | 编译 Linux amd64 和 arm64 原生归档，禁用 CGO |
| `make fix-mac-sign` | 清理本地构建 `.app` 的 macOS 隔离属性并重新签名校验 |
| `make clean` | 清理 `bin/`、`dist/`、`.mygo/` 等构建产物与缓存 |

### GitHub Actions 自动构建与发布

仓库内置 [`.github/workflows/build-release.yml`](.github/workflows/build-release.yml)。Go 1.27 并行构建 macOS arm64、Windows amd64、Linux amd64 和 Linux arm64。Linux 归档在相应架构的 Ubuntu 24.04 X11 环境完成启动验证。推送与 `mygo.json` 版本一致的 `v*` 标签后，流程校验四套更新归档及更新清单（应用内更新已禁用增量补丁 `deltas: 0`），生成 `SHA256SUMS.txt` 并创建 GitHub Release。

```bash
git tag v1.3.1
git push origin v1.3.1
```

在 GitHub **Actions → Build & Release → Run workflow** 可手动构建验签并下载 Artifacts。默认只验 macOS。取消 `macos_only` 可验四个平台。手动运行只上传 Actions Artifacts。

macOS 应用使用 ad hoc 签名。手动构建和标签构建均使用现有的 `MYGO_UPDATER_PRIVATE_KEY` 为应用内更新归档签名。

#### 应用内在线更新密钥配置与发布清单

SSH-Guard 的应用内更新默认**零后台静默联网**，仅在用户手动点击「关于 SSH-Guard -> 检查更新」或菜单栏「检查更新...」时走系统代理 / `HTTPS_PROXY` 检查 GitHub Releases，并强制通过编译进二进制的 Ed25519 公钥验签（Windows 单文件便携版仅检查提示并跳转 GitHub Releases 下载页）。

1. **一次性生成 Ed25519 签名密钥对（切勿将私钥提交至 Git）**：
   ```bash
   go tool mygo keygen
   ```
   - 将生成的公钥 `mygo-update.pub` 内容填入 `mygo.json` 的 `updates.publicKey` 字段。
   - 将生成的私钥 `mygo-update.key` 内容存入 GitHub 仓库 Secret：`MYGO_UPDATER_PRIVATE_KEY`（并做好离线密码管理器备份；私钥丢失将导致旧版无法在线升级）。
2. **每次发版前版本同步清单**：
   - 更新 `mygo.json` 中的 `"version"` 字段；
   - 更新 `internal/desktopui/about_modal.go` 中的 `appFallbackVersion`；
   - 在根目录 `CHANGELOG.md` 添加对应的 `## <version>` 章节（`go tool mygo build` 会自动提取写入 `update-<target>.json`）；
   - 推送对应 `v<version>` 标签触发发布。

---

## 环境变量与调优

### 环境变量一览

| 变量名 | 适用范围 | 默认行为与说明 |
| :--- | :--- | :--- |
| `SSH_GUARD_DATA_DIR` | 全平台 | 自定义数据库与录像目录（覆盖默认配置目录） |
| `MYGO_GPU` | Windows | 未设置时默认启用 `MYGO_GPU=0`（CPU 软件渲染，低内存）；设为 `1` 可切回 GPU 硬件渲染 |
| `MYGO_GHOSTTY_VT` | 全平台 / 绿色版 | 手动指定自定义 `libghostty-vt` / `ghostty-vt.dll` 动态库路径 |
| `GOGC` | 全平台 | 默认 `25`；显式设置后优先生效 |
| `GOMEMLIMIT` | 全平台 | 稳态默认 `28 MiB`（Argon2id 解锁瞬间临时抬升至 `96 MiB` 并立即归还 OS） |

> [!NOTE]
> **Windows 切回 GPU 渲染示例（PowerShell）**：在高分辨率屏幕上若偏好 GPU 硬件渲染，可通过环境变量显式开启：
> ```powershell
> $env:MYGO_GPU = "1"
> .\SSH-Guard.exe
> ```

### 数据存储路径

- **默认数据目录**：
  - macOS：`~/Library/Application Support/SSH-Guard`
  - Windows：`%AppData%\SSH-Guard`
  - 可在侧边栏底部点击 **「数据目录」** 一键定位。数据库与录像文件使用用户私有权限。v1.2.0 新录像使用保险库保护的 `.cast.enc` 格式，升级会保留旧版明文 `.cast` 并继续支持回放。要用其他 asciinema 播放器查看新录像，请先解锁，在录像列表选择「导出」并确认保存路径。导出的 `.cast` 可直接读取，文件创建时使用仅当前用户可访问的权限。
- **Windows 绿色版运行库缓存**：`SSH-Guard-Windows-amd64-portable.exe` 在首次建立 SSH 连接、打开本地终端或回放录像时，才会将内置 `ghostty-vt.dll` 经流式 SHA-256 校验并原子释放至 `%LocalAppData%\SSH-Guard\natives\ghostty-vt-<sha256前12位>.dll`，锁屏与主机管理界面零运行库开销。

---

## 项目结构

```text
ssh-guard/
├── main.go                          # MyGo 原生桌面端入口与低内存运行时配置
├── mygo.json                        # MyGo 跨平台应用元数据与打包配置（macOS 13+ / Windows NSIS）
├── Makefile                         # 测试、静态检查与桌面端构建快捷命令
├── resources/icon.png               # 跨平台应用图标
├── internal/
│   ├── crypto/                      # Argon2id KEK + AES-256-GCM 信封加密保险库与内存清零
│   ├── store/                       # 纯 Go SQLite (WAL) 持久化层（主机、指纹、审计、录像）
│   ├── sshproxy/                    # SSH 会话核心 (DialSession/LiveSession)、TOFU/MITM、命令守卫、流式 .cast 读写
│   └── desktopui/                   # MyGo 原生桌面 UI（解锁、多标签 Ghostty、TOFU 队列、审计/回放、便携 DLL 释放）
├── scripts/                         # macOS / Windows 一键构建与 Gatekeeper 签名修复脚本
└── .github/workflows/               # GitHub Actions 多平台桌面端自动构建与 Release 发布流水线
```

---

## License

本项目采用 [MIT License](LICENSE) 开源，欢迎提交 Issue 与 Pull Request。
