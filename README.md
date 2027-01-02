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

**SSH-Guard** 是一款跨平台 SSH 原生桌面客户端。主机配置保存在本机，凭据、命令片段和会话录像在本地加密存储。使用时无需云端服务，默认关闭端口转发。

![SSH-Guard 工作区](website/assets/workspace.png)

---

## 核心功能

- **本地保险库**　用主密码解锁，支持手动锁定、超时自动锁定和离线加密备份与恢复。
- **主机管理**　用多级分组、标签和搜索定位主机。可拖动主机或整个分组，也可多选后批量移动、添加或移除标签。
- **配置导入**　支持 `~/.ssh/config`。还可从 Xshell、FinalShell、SecureCRT、PuTTY、MobaXterm、Tabby 和 WindTerm 导入主机名、地址、端口、用户名和分组。第三方客户端的凭据需另行配置。
- **SSH 认证**　支持密码、私钥、共享密钥库、OpenSSH 用户证书、本机 SSH Agent 和键盘交互认证。
- **终端与工作区**　在标签页中打开本地或 SSH 终端，搜索回滚内容。SSH 标签页可分为最多 4 个窗格。远端安装 `tmux` 后，可创建、分离会话，恢复工作区时重新接入。
- **批量执行**　保存带 `{{service}}` 等参数的多行脚本，选择主机或分组，预览替换后的命令，逐台查看执行结果。
- **连接与操作防护**　首次连接时核对主机指纹，指纹变更时阻断连接。高危命令守卫支持自定义规则和主机例外，可导出安全审计日志。
- **录像与回放**　在应用内以 1×、2× 或 4× 速度回放 SSH 会话，或导出标准 `.cast` 文件。
- **跳板与隧道**　支持多跳连接、交互式堡垒机、网关命令和 HTTP/SOCKS5 首跳代理。本地（`-L`）、远程（`-R`）和动态（`-D`）转发可独立于终端在后台运行。每条隧道均可选择在解锁后启动，锁库时关闭。
- **SFTP 文件管理**　双栏可联动浏览同名目录，双向拖拽文件和目录，也可在两台服务器间复制。支持移动、重命名、递归删除、压缩解压和权限修改。编辑文本后保留原文件的读写执行权限。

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

- **macOS (Homebrew)**：
  ```bash
  brew install --cask pandasir/tap/ssh-guard
  ```
- **Windows (Scoop，绿色版)**：
  ```powershell
  scoop bucket add pandasir https://github.com/pandasir/scoop-bucket
  scoop install pandasir/ssh-guard
  ```
- **Ubuntu (DEB)**　发行版提供 `.deb` 时，用 `dpkg --print-architecture` 确认架构，下载并校验对应文件。在下载目录运行 `sudo apt install ./ssh-guard_2.0.1_amd64.deb`，将示例文件名替换为实际名称。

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

### 终端 AI 助手

AI 默认关闭。解锁后打开「终端 → AI 设置」，填写服务地址和服务要求的 API Key。点「获取模型」筛选并选择模型，或手动输入模型名称，再点「测试连接」和「保存」。

- **本机模型**　选择「仅本机」。例如在本机运行 Ollama 后，填写 `http://127.0.0.1:11434/v1` 和已安装的模型名。无认证时留空 API Key。
- **远程模型**　选择「允许」，填写兼容 OpenAI Chat Completions 的 HTTPS 基础地址，例如 `https://api.openai.com/v1`。主机、上级分组和跳板的限制中，最严格的一项生效。

按 `⌘I`（Windows/Linux 用 `Ctrl+Alt+I`）生成命令。选中终端文字后，通过右键菜单或命令面板解释命令、分析报错或检查影响。核对目标和脱敏内容后点击「发送」。在支持 OSC 133 的空闲 SSH 提示符上，可将建议填入草稿，手动回车后由命令守卫检查。其他终端可复制建议。

从「终端 → AI 对话」打开侧栏。每个窗格在内存中保留最近 8 轮问答，合计上限 256 KiB。勾选「引用本轮」或点击「添加上下文」，选择本次要附带的输出、工作目录、命令结果或历史记录。每次发送前都可核对脱敏预览。

- **补全与排障**　在「终端 → AI 补全命令」输入前缀，或从已识别的提示符带入前缀。远端已有输入时可复制后缀。连接失败或逐跳诊断结束后，可查看 AI 对失败阶段的解释。
- **配置与录像**　在 SFTP 编辑器选中文字后点击「AI 审阅」，逐块采纳差异并手动保存。在录像列表点击「摘要」，按秒选择时间段，审阅后可导出 Markdown。

模型配置、API Key 和访问限制仅在本机加密保存。恢复离线备份后需重新配置。

### 多主机 AI 排障

启用 AI 后，在「主机」中多选已保存的主机，或在批量执行结束后勾选要核对的结果，打开「AI 排障」。选择磁盘、inode 或内核版本查看本地比较，点击指标可定位到原始输出。失败或截断的输出会单独标明。

输入问题后选择「生成计划」，核对主机代号和脱敏内容，再点击「发送」。全部目标及跳板中最严格的访问限制适用于整次请求。核对计划中的主机、实际命令和条件，勾选允许执行的检查。授权预览有效期为一分钟，调整计划和重试失败项都需重新授权。

检查结束后，可通过「分析结果」获取变更、验证及回滚建议。打开「运维报告」核对记录并导出 Markdown。关闭任务或锁定保险库时会清除任务内容。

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
