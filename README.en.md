<div align="center">

<img src="resources/icon.png" width="112" height="112" alt="SSH-Guard Logo" />

# SSH-Guard

**An open-source SSH desktop client that stops dangerous commands before Enter**

<p>
  <a href="README.md">简体中文</a> ·
  <strong>English</strong> ·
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
  <a href="https://pandasir.github.io/ssh-guard/">Website</a> ·
  <a href="#features">Features</a> ·
  <a href="#installation">Installation</a> ·
  <a href="#build-from-source">Build from Source</a> ·
  <a href="#configuration--data-directory">Configuration</a>
</p>

</div>

---

**SSH-Guard** is a native, cross-platform SSH desktop client. It stores host settings on your device and encrypts credentials, command snippets and session recordings locally. It works without cloud services and keeps port forwarding off by default.

![SSH-Guard Workspace](website/assets/workspace.png)

---

## Features

- **Local vault** — Unlock with a master password, lock manually or after inactivity, and back up or restore the vault offline using an encrypted file.
- **Host management** — Find hosts with nested groups, tags and search. Drag hosts or entire groups, or select multiple hosts to move them or change their tags together.
- **Import** — Import `~/.ssh/config`. You can also import host names, addresses, ports, usernames and groups from Xshell, FinalShell, SecureCRT, PuTTY, MobaXterm, Tabby and WindTerm. Configure credentials separately for these clients.
- **SSH authentication** — Use passwords, private keys, a shared key library, OpenSSH user certificates, your local SSH agent or keyboard-interactive authentication.
- **Terminal workspace** — Open local and SSH tabs, search scrollback and split each SSH tab into up to four panes. With `tmux` installed on the remote host, create or detach sessions and reattach when restoring a workspace.
- **Batch execution** — Save multiline scripts with parameters such as `{{service}}`. Select hosts or groups, preview the expanded commands and review each host’s results.
- **Connection and command protection** — Verify the host fingerprint on first use. SSH-Guard blocks connections if it changes. Customize command guard rules, set host exceptions and export audit logs.
- **Recording and playback** — Replay SSH sessions at 1×, 2× or 4× speed or export standard `.cast` files.
- **Jump hosts and tunnels** — Connect through multiple hops, interactive bastions, gateway commands or an HTTP/SOCKS5 first-hop proxy. Local (`-L`), remote (`-R`) and dynamic (`-D`) tunnels can run independently of terminal tabs. Choose which tunnels start on unlock. Locking the vault stops them.
- **SFTP file management** — Link matching folders in two panes, drag files and folders both ways or copy them between servers. Move, rename, delete recursively, create and extract archives, and change permissions. Text edits preserve read, write and execute permissions.

---

## Installation

### Download

Download the installer for your platform and verify it against `SHA256SUMS.txt` on [GitHub Releases](https://github.com/pandasir/ssh-guard/releases):

| Platform | File | Notes |
| :--- | :--- | :--- |
| **macOS 13+ (Apple Silicon)** | `SSH-Guard-macOS-arm64.dmg` | Native desktop disk image |
| **macOS 13+ (Intel)** | `SSH-Guard-macOS-amd64.dmg` | Native desktop disk image |
| **Windows 10/11 (x64)** | `SSH-Guard-Windows-amd64-installer.exe` | Installer edition |
| **Windows 10/11 Portable (x64)** | `SSH-Guard-Windows-amd64-portable.exe` | Single-file portable edition |
| **Ubuntu 24.04 LTS (X11, amd64 / arm64)** | `ssh-guard_<version>_<arch>.deb` | APT installs the required dependencies |
| **Linux (amd64 / arm64)** | `ssh-guard-<version>-linux-<arch>.tar.gz` | For Ubuntu 24.04 LTS (X11) |

### Package Managers

- **macOS (Homebrew)**:
  ```bash
  brew install --cask pandasir/tap/ssh-guard
  ```
- **Windows (Scoop, Portable)**:
  ```powershell
  scoop bucket add pandasir https://github.com/pandasir/scoop-bucket
  scoop install pandasir/ssh-guard
  ```
- **Ubuntu (DEB)** When a release includes a `.deb`, check `dpkg --print-architecture` and verify the matching download. In its directory, run `sudo apt install ./ssh-guard_2.0.1_amd64.deb` using the downloaded filename.

### First Run Notes

- **macOS**: Open-source builds are not Apple-notarized. You can allow the app in **System Settings → Privacy & Security**, or run `./scripts/fix-mac-gatekeeper.sh /Applications/SSH-Guard.app` from the repo to apply a local signature.
- **Linux archive**: Install GTK 3 and CJK fonts before running (e.g., on Ubuntu 24.04):
  ```bash
  sudo apt install libgtk-3-0t64 fonts-noto-cjk
  ```

---

## Build from Source

Requires **Go 1.27+** and **Git**:

```bash
git clone https://github.com/pandasir/ssh-guard.git
cd ssh-guard

# Start development mode
make dev-desktop
```

Common commands:

| Command | Description |
| :--- | :--- |
| `make test` | Run unit tests |
| `make vet` | Run static checks |
| `make build-desktop-mac` | Build the macOS app and `.dmg` for the current Mac |
| `make build-desktop-mac-intel` | Build for Intel Macs (amd64) |
| `make build-desktop-mac-m4` | Build for Apple silicon (arm64) |
| `make build-desktop-win-nsis` | Build Windows installer and portable exe (requires `makensis` for cross-compilation) |
| `make build-desktop-linux` | Build Linux amd64 / arm64 DEB packages and archives |

---

## Configuration & Data Directory

### Terminal AI assistant

AI starts off. Unlock the vault and open **Terminal → AI Settings**. Enter the base URL and an API key if required. Select **Fetch Models** to filter and choose a model, or enter its name manually. Select **Test Connection**, then **Save**.

- **Local only** connects directly to a loopback service. For Ollama, use `http://127.0.0.1:11434/v1` and an installed model name. Leave the key empty if authentication is disabled.
- **Allow** accepts an HTTPS base URL for an OpenAI Chat Completions compatible service, such as `https://api.openai.com/v1`. The strictest host, ancestor group or jump host policy applies.

Press `⌘I` (`Ctrl+Alt+I` on Windows/Linux) to generate a command. Select terminal text and use the context menu or command palette to explain a command, diagnose an error or review its impact. Review the destination and redacted message before sending. At an idle SSH prompt with OSC 133 integration, insert a suggestion into a draft and press Enter to submit it through Command Guard. Other terminals support copying the suggestion.

Open **Terminal → AI Chat**. Each pane keeps up to eight completed turns in memory, limited to 256 KiB in total. Use **Include Turn** and **Add Context** to select prior turns, terminal output, the working directory, command results or history for this request. Review the redacted preview before sending.

- **Completion and diagnostics**. Choose **Terminal → Complete Command with AI** to enter a prefix or use a recognized prompt. If the remote shell already contains input, copy the suggested suffix. Request an explanation after a connection fails or a route test finishes.
- **Files and recordings**. Select text in the SFTP editor and choose **AI Review**. Accept individual changes, then save explicitly. Choose **Summary** in the recordings list to review an interval in seconds and export a Markdown report.

The configuration, key and policies are encrypted locally. Configure them again after restoring an offline backup.

### Multi-host AI diagnostics

Enable AI, select saved hosts or results from a completed batch, and open **AI Diagnostics**. Compare disk and inode usage by mount point or group hosts by kernel release. Select a measurement to see the source line. Failed and truncated results are marked separately.

Enter a question, choose **Create Plan**, then review the aliases and redacted content before sending. The strictest policy across all targets and jump hosts applies. Review the commands and conditions, then authorize individual checks. The preview expires in one minute. Revised plans and retries require fresh approval.

Choose **Analyze Results** for proposed changes, verification and rollback steps. Open **Report** to review and export Markdown. Closing the task or locking the vault clears the task data.

### Default Data Directory

- **macOS**: `~/Library/Application Support/SSH-Guard`
- **Windows**: `%AppData%\SSH-Guard`
- **Linux**: `${XDG_CONFIG_HOME:-$HOME/.config}/SSH-Guard`

To open this folder, choose **More** → **Data Directory** at the bottom of the sidebar. You can also customize the path using the following environment variables.

| Variable | Description |
| :--- | :--- |
| `SSH_GUARD_DATA_DIR` | Custom directory for database and recordings |
| `MYGO_GPU` | Set to `1` on Windows to enable GPU hardware rendering |

---

## License

Licensed under the [MIT License](LICENSE). Issues and Pull Requests are welcome.
