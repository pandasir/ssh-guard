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

**SSH-Guard** is a cross-platform native SSH desktop client focused on security and local privacy. All host configs, credentials, and session recordings are encrypted locally with no cloud dependency and no listening network ports by default.

![SSH-Guard Workspace](website/assets/workspace.png)

---

## Features

- **Local Encrypted Vault**: Unlocked with a master password, featuring idle/session auto-lock, manual lock, and offline encrypted backup & restore.
- **Host & Auth Management**: Organize hosts with groups, tags, and instant search; import from `~/.ssh/config`; supports password, private key, shared key vault, OpenSSH user certificates, native SSH Agent, and Keyboard-Interactive auth.
- **Multi-Tab & Split Terminal**: Multi-tab workspace with up to 4 horizontal/vertical split panes, scrollback search, offline command snippets, and multi-tab local shells.
- **Connection & Command Protection**: First-connection host fingerprint verification and change blocking; built-in dangerous command guard (with custom rules and per-host exceptions) and exportable security audit logs.
- **Session Recording & Playback**: Encrypt SSH session recordings locally with in-app playback (`1x` / `2x` / `4x`) and standard `.cast` export.
- **Jump Hosts, Proxies & Port Forwarding**: Multi-hop connections, interactive bastion/gateway command support, HTTP/SOCKS5 first-hop proxies, and local (`-L`), remote (`-R`), and dynamic (`-D`) port forwarding.
- **SFTP Remote Files**: Side drawer for directory navigation, drag-and-drop upload, batch transfers, inline text editing, create/rename/delete, and permission changes.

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

- **macOS (Apple Silicon · Homebrew)**:
  ```bash
  brew install --cask pandasir/tap/ssh-guard
  ```
- **Windows (Scoop, Portable)**:
  ```powershell
  scoop bucket add pandasir https://github.com/pandasir/scoop-bucket
  scoop install pandasir/ssh-guard
  ```
- **Ubuntu (DEB)** When a release includes a `.deb`, check `dpkg --print-architecture` and verify the matching download. In its directory, run `sudo apt install ./ssh-guard_1.7.2_amd64.deb` using the downloaded filename.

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
