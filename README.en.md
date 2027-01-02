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

### Single-host AI diagnosis

Connect to a saved Linux host and open **Terminal → AI Diagnosis** or select the sparkle icon on the left. Diagnosis requires a Chat Completions model with streaming tool calls. For a text-only model, switch to **Ask**.

1. Enter your goal and select **Review checks**. Under **Resources to inspect**, confirm the systemd service, Docker container or absolute paths. Clear unwanted checks, expand a check to see the operation and adjust **Limits** to reduce the time or number of checks.
2. Review the host, model, endpoint and redacted first request. By default, each follow-up waits for you to select **Send**. Optionally enable **Auto-send selected metrics** and choose which checks can share metrics before selecting **Approve and send**. Automatic requests reuse only the redacted goal, check IDs, statuses and approved numbers. Raw logs, configuration and terminal text require separate review.
3. Read-only checks use separate channels on the current connection. Collapsing the panel keeps the task running. Command Guard can pause a check for approval. You can pause the task, revoke automatic sending or stop the task.

- **Failed command**. When the shell reports a nonzero exit code via OSC 133, click the icon beside the command or choose **Diagnose failed command** in the command palette. Review the exit code, duration and output. If history is off or output boundaries are missing, select the text and use **Add Context → Terminal Selection**.
- **Resource pressure**. With **Resource Monitor** open, two consecutive CPU or memory readings at or above 90% show an icon beside that metric. Click it or choose **Diagnose high CPU usage** or **Diagnose high memory usage** in the command palette. The draft includes both readings and timestamps. Hints and drafts stay local until you approve the checks and request.
- **Disk space**. Set **Directory** to `/var` to check capacity and inodes on its mount. Totals use apparent file sizes across up to three levels and 512 entries on that filesystem. Expand the result to see gaps.
- **Intermittent Nginx 502s**. Set **Service** to `api-b.service` and select the access log and upstream configuration. For errors tagged `service=api-b upstream=127.0.0.1:8002` in the last ten minutes, a `# service=api-b` comment on the matching `server` line identifies the instance. The app checks log coverage, service start time and the main process listener. If it listens on `8102`, confirm the intended port.

Each diagnosis is limited to five minutes, eight checks and ten model requests. The log reader uses the last 32 KiB. Configuration files are limited to 32 KiB. Use **Add Context → Command Output** to select recent commands or choose a recent line count. Select **Follow up** to review evidence and authorize a new task.

### Single-host remediation

Select **Agent** in the 502 diagnosis above. **Expected port 8102** previews a change to the `api-b` upstream from `8002` to `8102`. Choose `8002` to check the application listener instead. In the SFTP editor, select text for **Agent revision** and review individual changes, or send a hand-edited draft via **Review in Agent**.

1. Choose an existing remote `0700` backup folder owned by the file owner, outside the service’s configuration search path. Confirm the proxy service and active Nginx main configuration. Select **Preview plan**, review the full diff and commands, then select the backup and save, `nginx -t`, reload and verification steps in order. Choose **Approve selected**. Failure stops the plan. Restart requires separate approval.
2. For **Verify traffic**, specify the access log, route (e.g. `/api/orders`), instance and port. By default, at least three real requests must reach the target in 60 seconds, all returning 2xx. Insufficient samples show **Unverified**. After manual changes, choose **Verify current state**.
3. For an **Unknown outcome**, reconnect and choose **History → Inspect**. An active service alone cannot confirm a reload. Review the reverse diff and approve rollback separately. The app backs up the current version before restoring. Remote `0600` backups remain until you separately approve **Delete backup**.

This release supports one UTF-8 text file up to 1 MiB and Nginx operations with a verified main configuration. Handle installations, upgrades, other deployments and general cleanup manually.

### Host memory and runbooks

Host memory is off by default. After enabling AI and verifying the host key, right-click a saved host, choose **Host memory** and select **Enable host memory**.

1. After the 502 task, choose **Memory and runbooks → Remember…** in the sidebar. Enter the project, review the symptom, hypothesis and verification result, choose what to keep and click **Save selected**. Select the project directory separately. In **Host memory → Tasks**, open a record with checks and choose **Save as runbook** to edit their order, conditions and stopping rules.
2. Reconnect to the same host and ask “Same issue again”. The app searches locally. Each time you reuse records, select the entries you need by project and date and review the redacted preview. The strictest model access policy across the original sources and the current connection applies.
3. With no task open, go to **Memory and runbooks → Host memory… → Runbooks** in the AI sidebar. Choose **Diagnose** or **Agent** and enter the current service, log path and configuration path. By default, select **Approve checks**, then review each request and click **Send**. Matching ports rule out the earlier mismatch. In **Agent** mode, if the ports still differ, click **Agent** again after the checks to confirm the intended port and approve the change separately.

In **Host memory**, open an entry and choose **Delete**, or use **Clear memory** for all entries. Uncheck **Enable host memory** to stop using the encrypted local records while keeping them available to view or delete. Deleting a host, changing its address, port or username, or removing or replacing its trusted host key clears its memory. Restoring an offline backup starts with empty host memory.

### Timed observation

The default is a sample every 30 seconds for 10 minutes, with a maximum window of 30 minutes. A service can report its version via systemd `StatusText=version=1.2.3`. For upstream port comparisons, tag the `server` line with `# service=api-b`. Access logs need identifiable timestamps, status codes, routes and services, e.g. `2027-01-02T10:00:00Z status=502 route=/api/orders upstream=127.0.0.1:8002 service=api-b`.

1. In **AI Diagnosis**, enter “Observe for 10 minutes after release. Watch error rate, service status and memory” and choose **Review checks**, or select **Observe** directly. In **History**, choose **Observe** next to a successful reload or restart to reuse the confirmed release time. You can also open a runbook under **Memory and runbooks → Host memory… → Runbooks** and choose **Observe**.
2. Select **Service and version** and **HTTP error rate**. Enter the service (e.g. `api-b`), access log, route (e.g. `/api/orders`) and optional port. To compare configuration, select **Nginx upstream port** and specify the config path. Choose **Wait for release** or **Start now**, then **Review plan** to check the interval, limits and alerts. Select **Approve observation**. If waiting, select **Mark release** when you deploy to separate the baseline from later samples.
3. A final HTTP log read and incident-only alerts are on by default. Choose **Hide** and return via **Observations** in the sidebar. Use **Stop observation** to end sampling and open **Summary and export**. **Close task** clears the task data. With no valid requests the error rate stays unverified.

For model analysis, choose **Interpret**, review the redacted preview and select **Send**. During a single-host observation, **Auto-interpret new incidents** lets you limit the fields and request count. Multi-host analysis requires approval for each request.

### Multi-host AI diagnostics

Enable AI, select saved hosts or results from a completed batch, and open **AI Diagnostics**. Compare disk and inode usage by mount point or group hosts by kernel release. Select a measurement to see the source line. Failed and truncated results are marked separately.

Enter a question, choose **Create Plan**, then review the aliases and redacted content before sending. The strictest policy across all targets and jump hosts applies. Review the commands and conditions, then authorize individual checks. The preview expires in one minute. Revised plans and retries require fresh approval.

Choose **Analyze Results** for proposed changes, verification and rollback steps. Open **Report** to review and export Markdown. Closing the task or locking the vault clears the task data.

Select hosts, open **AI Diagnostics → Compare over time** and approve the shared time window, service and log scope. If only C returns 502s, select C and a reference host (A or B) for the metric. Open the evidence to compare the first affected interval, request counts, service versions and upstream ports. Hosts with no requests stay unverified. Choose **Investigate** to review a new single-host scope and permissions.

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
