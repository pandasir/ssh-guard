<div align="center">

<img src="resources/icon.png" width="112" height="112" alt="SSH-Guard Logo" />

# SSH-Guard

**开源 SSH 桌面客户端：危险命令在回车前拦下，凭据只留本机**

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
  <a href="LICENSE">
    <img src="https://img.shields.io/github/license/pandasir/ssh-guard?style=flat-square&color=d29922" alt="MIT License" />
  </a>
</p>

<p>
  <a href="https://pandasir.github.io/ssh-guard/">官网</a> ·
  <a href="#核心功能">核心功能</a> ·
  <a href="#安装与使用">安装与使用</a> ·
  <a href="#源码构建">源码构建</a> ·
  <a href="#配置与数据目录">配置与数据目录</a>
</p>

</div>

---

**SSH-Guard** 是一款注重安全与本地隐私的跨平台 SSH 原生桌面客户端。所有主机配置、凭据与会话录像均在本地加密保存，不依赖云端服务，默认不监听网络端口。

![SSH-Guard 工作区](website/assets/workspace.png)

---

## 核心功能

- **本地加密保险库**：通过主密码解锁，支持超时自动锁定与手动锁库，提供离线加密备份与换机恢复。
- **主机与认证管理**：支持分组、标签与实时检索，可从 `~/.ssh/config` 导入配置；支持密码、私钥、共享密钥库、OpenSSH 用户证书、本机 SSH Agent 及 Keyboard-Interactive 认证。
- **多标签与分屏终端**：支持多标签页与最多 4 窗格横向/纵向分屏、终端回滚搜索、离线命令片段以及多标签本地终端。
- **连接与操作防护**：首次连接核对主机指纹、后续变更自动阻断；内置高危命令防误操作守卫（支持自定义规则与主机例外）及安全审计日志导出。
- **会话录像与回放**：支持本地加密录制 SSH 会话，可在应用内倍速回放（1x / 2x / 4x）或导出标准 `.cast` 文件。
- **跳板、代理与端口转发**：支持多跳连接、交互式堡垒机与网关命令、HTTP/SOCKS5 首跳代理，以及本地（`-L`）、远程（`-R`）、动态（`-D`）端口转发。
- **SFTP 远程文件**：终端旁侧文件抽屉，支持目录导航、拖拽上传、批量传输、在线编辑文本文件、新建/重命名/删除与权限修改。

---

## 安装与使用

### 下载安装包

前往 [GitHub Releases](https://github.com/pandasir/ssh-guard/releases) 下载对应平台安装包及 `SHA256SUMS.txt` 进行校验：

| 平台 | 文件名 | 说明 |
| :--- | :--- | :--- |
| **macOS 13+ (Apple Silicon)** | `SSH-Guard-macOS-arm64.dmg` | 原生桌面安装镜像 |
| **macOS 13+ (Intel)** | `SSH-Guard-macOS-amd64.dmg` | 原生桌面安装镜像 |
| **Windows 10/11 (x64)** | `SSH-Guard-Windows-amd64-installer.exe` | 安装向导版本 |
| **Windows 10/11 绿色版 (x64)** | `SSH-Guard-Windows-amd64-portable.exe` | 免安装单文件版本 |
| **Ubuntu 24.04 LTS (X11，amd64 / arm64)** | `ssh-guard_<版本>_<架构>.deb` | 通过 APT 安装，自动处理依赖 |
| **Linux (amd64 / arm64)** | `ssh-guard-<版本>-linux-<架构>.tar.gz` | 解压后执行 `./ssh-guard`，已验证 Ubuntu 24.04 LTS (X11) |

### 包管理器安装

- **macOS (Apple Silicon · Homebrew)**：
  ```bash
  brew install --cask pandasir/tap/ssh-guard
  ```
- **Windows (Scoop，绿色版)**：
  ```powershell
  scoop bucket add pandasir https://github.com/pandasir/scoop-bucket
  scoop install pandasir/ssh-guard
  ```
- **Ubuntu (DEB)**　发行版提供 `.deb` 时，用 `dpkg --print-architecture` 确认架构，下载并校验对应文件。在下载目录运行 `sudo apt install ./ssh-guard_1.7.2_amd64.deb`，将示例文件名替换为实际名称。

### 首次运行说明

- **macOS**：开源构建未经过 Apple 公证，首次打开可在系统设置「隐私与安全性」中允许运行；如仍受阻，可在仓库目录执行 `./scripts/fix-mac-gatekeeper.sh /Applications/SSH-Guard.app` 进行本地签名。
- **Linux 归档版**：运行前需安装 GTK 3 与 CJK 字体（以 Ubuntu 24.04 为例）：
  ```bash
  sudo apt install libgtk-3-0t64 fonts-noto-cjk
  ```

---

## 源码构建

需要 **Go 1.27+** 和 **Git**：

```bash
git clone https://github.com/pandasir/ssh-guard.git
cd ssh-guard

# 启动开发模式
make dev-desktop
```

常用构建与检查命令：

| 命令 | 说明 |
| :--- | :--- |
| `make test` | 运行单元测试 |
| `make vet` | 运行静态检查 |
| `make build-desktop-mac` | 按本机架构构建 macOS 应用与 `.dmg` |
| `make build-desktop-mac-intel` | 构建 Intel Mac 版（amd64） |
| `make build-desktop-mac-m4` | 构建 Apple Silicon 版（arm64） |
| `make build-desktop-win-nsis` | 构建 Windows 安装包与绿色版（交叉编译需先安装 `makensis`） |
| `make build-desktop-linux` | 构建 Linux amd64 / arm64 的 DEB 安装包与归档 |

---

## 配置与数据目录

### 默认数据目录

- **macOS**：`~/Library/Application Support/SSH-Guard`
- **Windows**：`%AppData%\SSH-Guard`
- **Linux**：`${XDG_CONFIG_HOME:-$HOME/.config}/SSH-Guard`

在侧边栏底部打开「更多」菜单，选择「数据目录」即可打开该目录。也可以通过以下环境变量自定义路径。

| 环境变量 | 说明 |
| :--- | :--- |
| `SSH_GUARD_DATA_DIR` | 自定义数据库与录像存储目录 |
| `MYGO_GPU` | Windows 下设为 `1` 可切换为 GPU 硬件渲染 |

---

## License

本项目基于 [MIT License](LICENSE) 开源，欢迎提交 Issue 与 Pull Request。
