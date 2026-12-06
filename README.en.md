<div align="center">

<img src="resources/icon.png" width="112" height="112" alt="SSH-Guard Logo" />

# SSH-Guard

**Lightweight zero-trust native SSH desktop client built with Go**

Pure Go native desktop (MyGo + Ghostty · 100% local, offline)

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
  <img src="https://img.shields.io/badge/Go-1.27+-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go 1.27+" />
  <img src="https://img.shields.io/badge/Desktop-MyGo%20%2B%20Ghostty-3fb950?style=flat-square" alt="MyGo + Ghostty" />
  <img src="https://img.shields.io/badge/Mode-100%25%20Offline-6e7681?style=flat-square" alt="100% Offline" />
  <a href="LICENSE">
    <img src="https://img.shields.io/github/license/pandasir/ssh-guard?style=flat-square&color=d29922" alt="MIT License" />
  </a>
</p>

<p>
  <a href="https://pandasir.github.io/ssh-guard/">Website</a> ·
  <a href="#core-features">Core features</a> ·
  <a href="#zero-trust-security-architecture">Security architecture</a> ·
  <a href="#quick-start">Quick start</a> ·
  <a href="#build--packaging">Build & packaging</a> ·
  <a href="#environment-variables--tuning">Tuning & security</a>
</p>

</div>

---

## Overview

**SSH-Guard** is a **zero-trust, fully offline** native SSH desktop client built for individual developers and operations engineers. Its core principle is **minimal credential exposure**: the master password is never written to disk, host secrets are decrypted in memory only for the duration of the SSH handshake and are zeroed immediately afterwards. The app also includes host-fingerprint TOFU / MITM verification, real-time blocking of dangerous commands, and standard `asciinema v2` session recording and playback.

Built with pure Go, the [`MyGo`](https://github.com/egoist/mygo) native desktop framework, the Ghostty terminal engine (`libghostty-vt`), and pure-Go SQLite, SSH-Guard connects directly to target servers inside its own process without listening on any local network port. This combines native rendering with low resident memory.

![SSH-Guard workspace with a host list and multiple local terminal tabs](website/assets/workspace.png)

<p align="center"><sub>Example workspace: manage SSH hosts and use local terminals in multiple tabs. The screenshot uses demo data.</sub></p>

## Core features

<table>
  <tr>
    <td width="50%" valign="top">
      <h3>🔐 Zero-trust, envelope-encrypted vault</h3>
      <p>The master password derives a 256-bit KEK in memory with <strong>Argon2id</strong> (<code>t=3</code> / <code>64 MiB</code> / <code>p=4</code>) and is never persisted. Every host password, private key, and private-key passphrase is stored in SQLite with its own random 256-bit DEK and <strong>AES-256-GCM</strong> envelope encryption. Memory is zeroed immediately after the handshake, on automatic lock after 30 minutes idle or an 8-hour maximum session, on manual lock, or on exit.</p>
    </td>
    <td width="50%" valign="top">
      <h3>⚡ Pure-Go native desktop + Ghostty terminal</h3>
      <p>Native UI and terminal rendering with <code>MyGo</code> + <code>libghostty-vt</code>; in-process connections expose no local port. Multiple concurrent SSH session tabs, local login shells (several per host), live host search, a native private-key file picker, inline reconnect, and cross-platform builds backed by pure-Go SQLite.</p>
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <h3>🪶 Minimal memory and idle reclamation</h3>
      <p>GPU rendering is enabled by default on macOS; Windows defaults to CPU software rendering (<code>MYGO_GPU=0</code>) to reduce driver memory, and <code>MYGO_GPU=1</code> switches back to GPU rendering. A static cursor by default, lazy-loaded <code>libghostty-vt</code>, a 256 KiB scrollback cap per tab, <code>GOGC=25</code>, and a steady-state <code>GOMEMLIMIT=28 MiB</code> keep memory usage in check.</p>
    </td>
    <td width="50%" valign="top">
      <h3>🛡️ TOFU pinning and MITM blocking</h3>
      <p>On the first connection to a host, the handshake pauses and a dialog asks you to verify the server's <strong>SHA-256</strong> public-key fingerprint (concurrent tabs queue for confirmation). If a later connection detects a fingerprint change, the session is blocked immediately and a <code>CRITICAL</code> <code>MITM_ALERT</code> security audit record is written.</p>
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <h3>🚧 Dangerous-command guard</h3>
      <p>Tracks common line-editing operations at the terminal input layer and parses shell command syntax (including quotes, wrapper commands, multi-line pastes, and heredocs), while watching full-screen switches (such as vim/less) to avoid false blocks inside editors. On a catastrophic match, it blocks submission, sends <code>Ctrl+C</code>, prints a red banner, writes a <code>BLOCKED_CMD</code> audit log, and raises an alert.<br/><em>Note: the input-layer guard is a mistake-prevention aid. It cannot see remote aliases, scripts, or history completion, and is not a server-side security boundary.</em></p>
    </td>
    <td width="50%" valign="top">
      <h3>🎬 Standard recording and streaming playback</h3>
      <p>SSH sessions save PTY output as encrypted <code>.cast.enc</code> recordings. The built-in player streams new recordings and legacy plaintext <code>.cast</code> files after you unlock the vault. Playback supports <strong>1x / 2x / 4x</strong>, pause, and resume. Select a recording and confirm the destination to export a standard plaintext <code>.cast</code> for other asciinema players.</p>
    </td>
  </tr>
</table>

<details>
<summary><strong>Click to expand: built-in dangerous-command rules (can be enabled per host)</strong></summary>

| Rule category | Typical blocked patterns |
| :--- | :--- |
| **Recursive deletion of root or critical paths** | `rm -rf /`, `rm --recursive --force /`, `rm -rf ~/`, `$HOME`, `cd / && rm -rf *`, `/etc`, `/usr`, `/var/*`, etc. (supports wrappers such as `sudo`, `env`, and `bash -c`) |
| **Bulk deletion / moving of critical paths** | Destructive operations on root or system-critical paths such as `find / -delete` and `mv /etc ...` |
| **Formatting or wiping disk devices** | `mkfs*`, `wipefs`, `blkdiscard`, `shred`, `mkswap`, `sgdisk -Z`, `parted mklabel` |
| **Low-level block-device overwrite** | `dd ... of=/dev/sd*`, `/dev/vd*`, `/dev/nvme*`, `/dev/mmcblk*` |
| **Direct writes to disk devices** | Raw block-device writes such as `> /dev/sda` and `tee /dev/nvme0n1` |
| **Fork bombs** | `:(){ :\|:& };:` and equivalent recursive pipe bombs |
| **Recursive permission or ownership changes on critical paths** | `chmod -R 777 /`, `chown -R ... /etc`, etc. |
| **Shutdown or reboot commands** | `shutdown`, `reboot`, `poweroff`, `halt`, `init 0/6`, `systemctl reboot/poweroff` |
| **Firewall rule flushing** | `iptables -F` / `--flush`, `nft flush ruleset` |

</details>

## Zero-trust security architecture

```mermaid
flowchart TB
    subgraph Vault["Zero-trust vault (internal/crypto)"]
        direction LR
        MP["Master password"] -->|"Argon2id (t=3, 64 MiB, p=4)"| KEK["In-memory KEK (never written to disk)"]
        KEK -.->|"AES-256-GCM unwrap"| DEK["Temporary 256-bit DEK"]
    end

    SQLite[("SQLite WAL (0600) · Hosts / KnownHosts / Audit")] -->|"Encrypted envelope"| DEK

    subgraph DesktopUI["Native desktop layer (internal/desktopui)"]
        Desktop["MyGo native UI + libghostty-vt (in-process native connection)"]
    end

    subgraph SSHCore["SSH session core (internal/sshproxy)"]
        direction LR
        TOFU["TOFU / MITM fingerprint verification"]
        Guard["CommandGuard dangerous-command guard"]
        Rec["CastRecorder (asciinema v2)"]
    end

    DEK -->|"Decrypt at handshake, zeroize immediately"| SSHCore
    Desktop <-->|"In-process memory channel"| SSHCore
    SSHCore -->|"SSH PTY (xterm-256color)"| Target["Remote SSH server"]
    Rec -->|"Encrypts PTY output"| Cast[("Local .cast.enc recording")]
```

> [!IMPORTANT]
> **Key lifecycle guarantees**: Decrypted passwords, private keys, and passphrases exist only on the call stack of a single SSH handshake. Whether the handshake succeeds or fails, `Zeroize` overwrites them byte by byte before returning. After more than **30 minutes** idle, **8 hours** since unlock, a manual lock, or program exit, all sessions and the in-memory KEK are destroyed immediately, followed by SQLite `PRAGMA shrink_memory` and `debug.FreeOSMemory()`.

## Quick start

### Option 1: Download a prebuilt release (recommended)

Go to [**GitHub Releases**](https://github.com/pandasir/ssh-guard/releases), download the artifact for your platform, and verify `SHA256SUMS.txt`:

| Platform and package | Release file | Notes |
| :--- | :--- | :--- |
| **macOS 13+ (Apple Silicon)** | `SSH-Guard-macOS-arm64.dmg` | Native desktop disk image (includes the signed `libghostty-vt.dylib`) |
| **Windows 10/11 installer (x64)** | `SSH-Guard-Windows-amd64-installer.exe` | NSIS setup wizard with Start menu shortcuts and an uninstaller (includes `ghostty-vt.dll`) |
| **Windows 10/11 portable (x64)** | `SSH-Guard-Windows-amd64-portable.exe` | 100% offline single executable; verifies and extracts `ghostty-vt.dll` on first connection |

#### Package managers (macOS / Windows)

- **macOS (Homebrew Tap)**:

  ```bash
  brew install --cask pandasir/tap/ssh-guard
  ```

- **Windows (Scoop Bucket — portable single-file build)**:

  ```powershell
  scoop bucket add pandasir https://github.com/pandasir/scoop-bucket
  scoop install pandasir/ssh-guard
  ```

- **Windows (Winget — NSIS installer, available once accepted into `microsoft/winget-pkgs`)**:

  ```powershell
  winget install pandasir.SSH-Guard
  ```

> Maintainer setup: create public repositories `pandasir/homebrew-tap` and `pandasir/scoop-bucket`, and set a cross-repo `PACKAGE_MANAGER_TOKEN` secret in this repository. To generate manifests locally (including the initial `microsoft/winget-pkgs` submission), run `go run ./scripts/generate-package-manifests -version v<version> -checksums SHA256SUMS.txt -out-dir dist/package-manifests`. After the initial Winget PR is merged, configure `WINGET_TOKEN` and repository variable `WINGET_ENABLED=true`.

#### Installation and trust

Linux archives are available for amd64 and arm64 on Ubuntu 24.04 LTS with X11. Run `uname -m` and choose amd64 for `x86_64` or arm64 for `aarch64`. Install `libgtk-3-0t64` and `fonts-noto-cjk`, verify the archive against the release's `SHA256SUMS.txt`, then extract it into a separate directory and run `./ssh-guard`. The archive includes the matching terminal library. Data is stored in `${XDG_CONFIG_HOME:-$HOME/.config}/SSH-Guard` by default. SSH forwarding opens loopback listeners only after you manually start a rule within a session.

1. **Download from the official Release**: Download the package for your platform and `SHA256SUMS.txt` from the same [GitHub Release](https://github.com/pandasir/ssh-guard/releases). On macOS, open the disk image and drag the app to Applications. On Windows, choose the installer or portable version.
2. **Verify the download**: Run the appropriate command in your download directory and compare the output hash character by character with the entry for the same filename in `SHA256SUMS.txt`. The Windows example uses the portable version; replace the filename for the installer.

   ```bash
   # macOS
   shasum -a 256 SSH-Guard-macOS-arm64.dmg
   ```

   ```powershell
   # Windows PowerShell
   Get-FileHash .\SSH-Guard-Windows-amd64-portable.exe -Algorithm SHA256
   ```

   If the hashes differ, do not run the file; download it again from the official Release. A checksum verifies that the file matches the list; it does not establish the publisher's identity if both the file and list are replaced.
3. **First launch on macOS**: The current open-source build is not notarized by Apple, so Gatekeeper may block it. After checking the download source and checksum, review the notice under System Settings → Privacy & Security and choose to open it. If it still cannot be opened, you can inspect and run [`scripts/fix-mac-gatekeeper.sh`](scripts/fix-mac-gatekeeper.sh) from the downloaded or cloned repository:

   ```bash
   ./scripts/fix-mac-gatekeeper.sh /Applications/SSH-Guard.app
   ```

   The script removes the app's quarantine attributes, signs it locally again, and checks signature integrity. It uses an ad-hoc signature by default; **it does not obtain Apple notarization or verify the publisher's identity**. Read the script before running it.

The app has no usage telemetry. Update checks are initiated manually and retrieve update information over HTTPS; SSH sessions connect to the servers you specify. SSH recordings are stored locally and may contain sensitive terminal output, so keep them secure.

### Option 2: Run from source

#### Requirements

- **Go 1.27+** (the `mygo` CLI is pinned by the `tool` directive in `go.mod`; invoke it with `go tool mygo`)
- Supported host systems:
  - **macOS**: macOS 13.0+ (Apple Silicon)
  - **Windows**: Windows 10 (1809+) / Windows 11 (x64)

#### Clone and start development mode

```bash
git clone https://github.com/pandasir/ssh-guard.git
cd ssh-guard

# Start MyGo native desktop development mode
go run ./scripts/with-mygo-patch tool mygo dev
```

#### Local terminals

After unlocking the vault, use **">_ Open local terminal"** in an empty workspace or **"+ Terminal"** on the right side of the tab bar to open multiple independent local login shells in the same Ghostty tab panel (numbered stably as `#1 / #2 / ...`, with the shell title shown in the status bar and "Restart terminal" available in place after exit). Local terminals do not write `.cast` recordings, produce SSH audit entries, or participate in TOFU and the dangerous-command guard. They close automatically when you lock the vault or quit the app.

#### Remote files over SFTP

On macOS (Apple Silicon) or Windows (x64), connect to an SSH host with SFTP enabled and choose **远程文件** (Remote files) in the tab's status bar. Browse the remote directory, upload one local file into it, or download a selected regular file to a location you choose.

- Uploading a new file requires OpenSSH's `hardlink@openssh.com` v1. Replacing a file requires `posix-rename@openssh.com` v1. The app reports an error if the server or filesystem rejects safe publication.
- Replacing a file requires confirmation. The new file uses private permissions, which may change ownership, permissions, or ACLs. The app rejects links and special files it observes. SFTP v3 cannot guarantee that a remote path stays unchanged after validation.
- A cancellation or disconnect may leave a temporary file. If the server does not acknowledge the final write, reconnect and check the destination shown in the message. File contents are excluded from terminal recordings.


## Build & packaging

### macOS (Apple Silicon) one-command build

```bash
chmod +x scripts/*.sh

# One command: race-enabled unit tests → MyGo Vet → macOS .app / .dmg build and signature verification
./scripts/build-mac-m4.sh

# Launch the native desktop app
open dist/mygo/darwin-arm64/SSH-Guard.app
```

### Cross-compile the Windows desktop app from macOS (NSIS installer + offline portable single file)

```bash
# To build an NSIS installer on macOS, install makensis first
brew install makensis

# Produce both the standard NSIS installer and the 100% offline portable.exe
make build-desktop-win-nsis
```

Build artifacts are written to `dist/mygo/windows-amd64/`:
- `ssh-guard-setup-*-amd64.exe`: NSIS installer with a setup wizard, Start menu shortcuts, and an uninstaller (bundles `SSH-Guard.exe` and `ghostty-vt.dll`)
- `SSH-Guard-Windows-amd64-portable.exe`: 100% offline portable single-file desktop app

### Windows (PowerShell) local build

```powershell
# One command: tests, Windows NSIS installer, and offline portable single-file build
.\scripts\build-windows.ps1

# Launch the offline portable build
.\dist\mygo\windows-amd64\SSH-Guard-Windows-amd64-portable.exe
```

### Makefile quick reference

| Command | Description |
| :--- | :--- |
| `make test` | Run the full race-enabled unit test suite |
| `make vet` | Run static analysis for the MyGo native UI |
| `make dev-desktop` | Start MyGo native desktop hot-reload development mode |
| `make build-desktop-mac-m4` | Build and strictly verify the macOS ARM64 native desktop app (`.app` + `.dmg`) |
| `make build-desktop-win-nsis` | Build the Windows NSIS installer and offline portable single-file build |
| `make fix-mac-sign` | Clear macOS quarantine attributes on a local `.app` build and re-sign it |
| `make clean` | Remove build outputs and caches such as `bin/`, `dist/`, and `.mygo/` |

### GitHub Actions automated build and release

The repository includes [`.github/workflows/build-release.yml`](.github/workflows/build-release.yml). Pushing a `v*` tag automatically builds the macOS and Windows desktop artifacts in parallel on Go 1.27, generates signed online-update archives / delta patches / manifests (`ssh-guard-*-<target>.tar.gz`, `*.delta`, `update-<target>.json`), aggregates `SHA256SUMS.txt`, and creates a GitHub Release:

```bash
git tag v0.7.0
git push origin v0.7.0
```

You can also trigger the build manually through `workflow_dispatch` on the GitHub **Actions** page and download the artifacts.

#### In-app update signing keys and release checklist

SSH-Guard's in-app updater performs **no silent background network access** by default. It contacts GitHub Releases through the system proxy / `HTTPS_PROXY` only when you manually click "About SSH-Guard -> Check for Updates" or "Check for Updates..." in the menu bar, and it always verifies signatures with an Ed25519 public key compiled into the binary (the Windows portable build only checks for updates and opens the GitHub Releases download page).

1. **Generate the Ed25519 signing key pair once (never commit the private key to Git)**:
   ```bash
   go tool mygo keygen
   ```
   - Put the contents of the generated public key `mygo-update.pub` into the `updates.publicKey` field of `mygo.json`.
   - Store the contents of the generated private key `mygo-update.key` in the GitHub repository secret `MYGO_UPDATER_PRIVATE_KEY` (and keep an offline password-manager backup; if the private key is lost, older versions can no longer update online).
2. **Version sync checklist before every release**:
   - Update the `"version"` field in `mygo.json`;
   - Update `appFallbackVersion` in `internal/desktopui/about_modal.go`;
   - Add a matching `## <version>` section to `CHANGELOG.md` in the repository root (`go tool mygo build` extracts it into `update-<target>.json`);
   - Push the corresponding `v<version>` tag to trigger the release.

## Environment variables & tuning

### Environment variable reference

| Variable | Scope | Default behavior and notes |
| :--- | :--- | :--- |
| `SSH_GUARD_DATA_DIR` | All platforms | Override the database and recording directory (replaces the default config directory) |
| `MYGO_GPU` | Windows | Unset by default, which enables `MYGO_GPU=0` (CPU software rendering, low memory); set to `1` to switch back to GPU hardware rendering |
| `MYGO_GHOSTTY_VT` | All platforms / portable | Manually specify the path to a custom `libghostty-vt` / `ghostty-vt.dll` dynamic library |
| `GOGC` | All platforms | Defaults to `25`; an explicit value takes precedence |
| `GOMEMLIMIT` | All platforms | Steady-state default is `28 MiB` (temporarily raised to `96 MiB` while Argon2id unlocks the vault, then returned to the OS immediately) |

> [!NOTE]
> **Windows GPU rendering example (PowerShell)**: If you prefer GPU hardware rendering on a high-resolution display, enable it explicitly with an environment variable:
> ```powershell
> $env:MYGO_GPU = "1"
> .\SSH-Guard.exe
> ```

### Data storage paths

- **Default data directory**:
  - macOS: `~/Library/Application Support/SSH-Guard`
  - Windows: `%AppData%\SSH-Guard`
  - Click **"Data Directory"** at the bottom of the sidebar to open it. New recordings use `.cast.enc`. Upgrading keeps legacy plaintext `.cast` files available for playback. Plaintext exports are created with access restricted to the current user.
- **Windows portable runtime cache**: `SSH-Guard-Windows-amd64-portable.exe` extracts its bundled `ghostty-vt.dll` only on the first SSH connection, local terminal launch, or recording playback. The DLL is verified with streaming SHA-256 and atomically written to `%LocalAppData%\SSH-Guard\natives\ghostty-vt-<first 12 chars of sha256>.dll`, so the lock screen and host management screens carry zero runtime-library overhead.

## Project structure

```text
ssh-guard/
├── main.go                          # MyGo native desktop entry point and low-memory runtime configuration
├── mygo.json                        # MyGo cross-platform app metadata and packaging config (macOS 13+ / Windows NSIS)
├── Makefile                         # Shortcuts for tests, static analysis, and desktop builds
├── resources/icon.png               # Cross-platform app icon
├── internal/
│   ├── crypto/                      # Argon2id KEK + AES-256-GCM envelope vault and memory zeroization
│   ├── store/                       # Pure-Go SQLite (WAL) persistence (hosts, fingerprints, audit, recordings)
│   ├── sshproxy/                    # SSH session core (DialSession/LiveSession), TOFU/MITM, command guard, streaming .cast I/O
│   └── desktopui/                   # MyGo native desktop UI (unlock, multi-tab Ghostty, TOFU queue, audit/replay, portable DLL extraction)
├── scripts/                         # One-command macOS / Windows builds and Gatekeeper signature repair scripts
└── .github/workflows/               # GitHub Actions multi-platform desktop build and release pipeline
```

## License

This project is open source under the [MIT License](LICENSE). Issues and pull requests are welcome.
