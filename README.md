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

应用基于纯 Go 语言、[`MyGo`](https://github.com/egoist/mygo) 原生桌面框架、Ghostty 终端引擎（`libghostty-vt`）与纯 Go SQLite 构建，会话在进程内直接连通目标服务器，不监听本机网络端口，兼顾原生渲染体验与低内存常驻。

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
      <p>使用 <code>MyGo</code> + <code>libghostty-vt</code> 原生渲染界面与终端，进程内直连不暴露本地端口。支持多标签并发 SSH 会话、本地登录 Shell（同主机可开多个会话）、实时主机检索、原生私钥文件选择器、内联重连以及基于纯 Go SQLite 的跨平台构建。</p>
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
      <p>在终端输入层跟踪常见行编辑操作并解析 Shell 命令语法（含引号、包装命令、多行粘贴与 heredoc），同时监听全屏切屏（如 vim/less）以避免编辑器内误拦。命中灾难级操作时拦截提交并发送 <code>Ctrl+C</code>、打印红色横幅、写入 <code>BLOCKED_CMD</code> 审计日志并弹出告警。<br/><em>注：客户端输入层守卫定位为「防手滑」辅助保护，无法感知远端别名、脚本或历史补全，不构成服务端安全边界。</em></p>
    </td>
    <td width="50%" valign="top">
      <h3>🎬 标准录像与流式倍速回放</h3>
      <p>会话自动录制为标准 <code>asciinema v2 (.cast)</code> 文件，仅采集 PTY 输出以天然规避无回显密码落盘。内置 Ghostty 原生流式播放器，支持 <strong>1x / 2x / 4x</strong> 倍速切换与暂停续播，无需一次性加载整份录像至内存。</p>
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
    Rec -->|"仅写 PTY 输出 (0600)"| Cast[("本地 .cast 录像")]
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

---

### 方式二：从源码运行

#### 环境要求

- **Go 1.27+**（`mygo` CLI 已通过 `go.mod` 的 `tool` 指令锁定，直接通过 `go tool mygo` 调用）
- 运行目标系统：
  - **macOS**：macOS 13.0+（Apple Silicon）
  - **Windows**：Windows 10 (1809+) / Windows 11（x64）

#### 克隆并启动开发模式

```bash
git clone https://github.com/pandasir/ssh-guard.git
cd ssh-guard

# 启动 MyGo 原生桌面版开发模式
go tool mygo dev
```

#### 本地终端

解锁保险库后，可通过空白工作区 **「>_ 打开本地终端」** 或标签栏右侧 **「+ 终端」** 在同一个 Ghostty 标签面板中同时打开多个独立本机登录 Shell（自动按 `#1 / #2 / ...` 稳定编号，状态栏同步显示 Shell 标题，退出后支持原地「重启终端」）。本地终端不写 `.cast` 录像、不产生 SSH 审计、不参与 TOFU 与高危命令守卫；锁定保险库或退出应用时会自动关闭。

#### SFTP 远程文件

在 macOS（Apple Silicon）或 Windows（x64）连接到启用了 SFTP 的 SSH 主机后，点击标签状态栏的「远程文件」即可在终端右侧展开**可拖拽调整宽度的 SFTP 文件抽屉**（双击分割线可复位，不压缩终端纵向行数）：

- **路径导航与检索**：支持可点击 POSIX 面包屑、点击路径栏空白处或编辑按钮直接输入路径回车跳转、快速返回上一级/初始目录（`~`）/刷新，以及目录内即时过滤、隐藏文件（`.*`）开关与名称/大小/修改时间排序（目录置顶）。
- **浏览与远程管理**：虚拟滚动列表支持双击进入目录、`Enter`/`Backspace` 键盘导航、行悬停快捷操作与右键菜单，支持**新建文件夹**与**非覆盖重命名**、复制完整远程路径。
- **上传与下载**：支持点击「上传」或**直接从系统文件管理器拖入单个普通文件**上传，也可下载远程普通文件。目标不存在时直接开始上传；仅当覆盖已有文件时弹出统一风格的确认弹窗。传输期间底部展示可视化进度条、百分比、人类可读体积与一键取消。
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
| `make test` | 运行全量竞态单元测试（`go test -v -race ./...`） |
| `make vet` | 运行 MyGo 原生 UI 静态检查（`go tool mygo vet .`） |
| `make dev-desktop` | 启动 MyGo 原生桌面版热开发模式 |
| `make build-desktop-mac-m4` | 编译并严格校验 macOS ARM64 原生桌面端（`.app` + `.dmg`） |
| `make build-desktop-win-nsis` | 编译 Windows NSIS 安装包与离线单文件绿色版 |
| `make fix-mac-sign` | 清理本地构建 `.app` 的 macOS 隔离属性并重新签名校验 |
| `make clean` | 清理 `bin/`、`dist/`、`.mygo/` 等构建产物与缓存 |

### GitHub Actions 自动构建与发布

仓库内置 [`.github/workflows/build-release.yml`](.github/workflows/build-release.yml)。推送 `v*` 标签后将自动在 Go 1.27 环境下并行构建 macOS 与 Windows 桌面端产物、生成签名在线更新归档/增量补丁/清单（`ssh-guard-*-<target>.tar.gz`、`*.delta`、`update-<target>.json`）、汇总 `SHA256SUMS.txt` 并创建 GitHub Release：

```bash
git tag v0.7.0
git push origin v0.7.0
```

也可在 GitHub **Actions** 页面通过 `workflow_dispatch` 手动触发构建并下载 Artifacts。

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
  - 可在侧边栏底部点击 **「数据目录」** 一键定位；数据库与 `.cast` 文件均默认设置 `0600` 仅属主可读权限。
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
