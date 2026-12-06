# Design

## Context

See [proposal.md](./proposal.md) for motivation. SSH-Guard already publishes verified desktop artifacts and `SHA256SUMS.txt` on every `v*` tag push via `.github/workflows/build-release.yml`:
- macOS Apple Silicon (13.0+, ad-hoc signed): `SSH-Guard-macOS-arm64.dmg`
- Windows x64 NSIS installer (verified silent `/S` in `scripts/verify-windows-package.ps1`): `SSH-Guard-Windows-amd64-installer.exe`
- Windows x64 single-file offline portable: `SSH-Guard-Windows-amd64-portable.exe`

The product homepage (`website/`) is a zero-build static site deployed to GitHub Pages with four locales (`zh`, `en`, `ja`, `ko`), pure-function Node tests (`website/tests/*.test.mjs`), and a strict no-marketing-bloat aesthetic (`AGENTS.md`).

## Goals / Non-Goals

**Goals:**
- Generate deterministic, checksum-verified manifests for Homebrew Cask, Scoop, and Winget from a single source of truth (`version` + `SHA256SUMS.txt`).
- Automate post-release updates to `pandasir/homebrew-tap`, `pandasir/scoop-bucket`, and (once onboarded) `microsoft/winget-pkgs` without ever risking the primary GitHub Release job.
- Surface platform-aware, copyable package manager commands in `website/` `#download` with full keyboard accessibility, no-JS readability, and four-locale test coverage.

**Non-Goals:**
- Apple Developer notarization or submission to official `homebrew/homebrew-cask` (blocked on Apple Developer Program notarization).
- Mac App Store, Microsoft Store, Linux apt/rpm/AUR, or `curl | sh` / `irm | iex` installer scripts.
- Modifying the Go desktop binary, in-app Ed25519 updater, or release asset naming.

## Decisions

### 1. Deterministic Go manifest generator (`scripts/generate-package-manifests.go`)
- **Choice**: Implement a small, standard-library Go CLI (`scripts/generate-package-manifests.go` + `_test.go`) that parses `SHA256SUMS.txt`, validates 64-hex SHA-256 digests and semver version, and writes `Casks/ssh-guard.rb`, `bucket/ssh-guard.json`, and Winget multi-file manifests (`pandasir.SSH-Guard.yaml`, `.installer.yaml`, `.locale.en-US.yaml`).
- **Rationale**: The repo already uses Go scripts (`scripts/verify-release-assets.go`) run directly in CI via `go run`. Using Go gives unit-testable template rendering, strict JSON/YAML/Ruby escaping, and identical output locally (for bootstrapping repos and the first Winget PR) and in GitHub Actions.
- **Alternatives considered**: Inline `sed`/`jq` in `.github/workflows/build-release.yml` — rejected because it is fragile, harder to unit-test, and cannot easily be reused locally for initial Winget manifest generation.

### 2. Self-hosted Homebrew Tap (`pandasir/homebrew-tap`) for macOS
- **Choice**: Publish `Casks/ssh-guard.rb` to `pandasir/homebrew-tap` so users run `brew install --cask pandasir/tap/ssh-guard`.
- **Rationale**: Current macOS builds are ad-hoc signed (`-sign -`), which official `homebrew-cask` increasingly restricts. A self-hosted tap has zero review delay, supports single-command installation without a separate `brew tap`, and lets us include explicit `caveats` documenting `scripts/fix-mac-gatekeeper.sh` for first-launch Gatekeeper handling.
- **Manifest constraints**: `arch arm: "arm64"`, `depends_on macos: ">= :ventura"`, `app "SSH-Guard.app"`, `zap trash: ["~/Library/Application Support/SSH-Guard"]`.

### 3. Dual Windows channels: Winget (`pandasir.SSH-Guard`) + Scoop (`pandasir/scoop-bucket`)
- **Choice**:
  - **Winget** (`pandasir.SSH-Guard`) targets `SSH-Guard-Windows-amd64-installer.exe` (`InstallerType: nullsoft`, `InstallerSwitches.Silent: /S`), matching standard Win10/11 users with zero prerequisites.
  - **Scoop** (`pandasir/scoop-bucket`, `bucket/ssh-guard.json`) targets `SSH-Guard-Windows-amd64-portable.exe` (`architecture.64bit`, `bin: [["SSH-Guard-Windows-amd64-portable.exe", "ssh-guard"]]`, `shortcuts: [["SSH-Guard-Windows-amd64-portable.exe", "SSH-Guard"]]`), matching developer workflows with no UAC elevation and zero review delay.
- **Rationale**: Both Windows artifacts already exist and are smoke-tested on every release; pairing each with its idiomatic package manager maximizes coverage with minimal maintenance.
- **Alternatives considered**:
  - Winget only — leaves Windows users with no package manager until the initial `microsoft/winget-pkgs` PR is merged, and ignores the portable single-file build.
  - Scoop only — requires installing Scoop first, which misses mainstream Windows users.

### 4. Non-blocking post-release workflow isolation
- **Choice**: Add two independent jobs after `release` in `.github/workflows/build-release.yml`:
  1. `publish-self-hosted-taps`: downloads the `release-assets` artifact (or fetches `SHA256SUMS.txt` from the release), runs `scripts/generate-package-manifests.go`, and commits/pushes updates to `pandasir/homebrew-tap` and `pandasir/scoop-bucket` when `secrets.PACKAGE_MANAGER_TOKEN` is set. Uses `continue-on-error: true` or runs after `release` so the primary GitHub Release is already finalized.
  2. `publish-winget`: gated on `vars.WINGET_ENABLED == 'true'` and `secrets.WINGET_TOKEN`, runs `vedantmgoyal9/winget-releaser` targeting `pandasir.SSH-Guard` and `SSH-Guard-Windows-amd64-installer.exe`.
- **Rationale**: Keeping external repo pushes strictly downstream of `release` guarantees a PAT expiration or GitHub API hiccup never blocks or corrupts a tag release.

### 5. Homepage CLI install panel architecture & availability gating
- **Choice**:
  - Add a pure helper module (or extend `website/lib/platform.mjs`) defining the package manager channel registry (`homebrew`, `scoop`, `winget`) with an explicit `live` flag per channel (`winget` starts `live: false` until the initial `microsoft/winget-pkgs` PR merges, then flips to `true`).
  - Render a compact, restrained `.cli-install` panel inside `#download` (between `.download-grid` and `.download-links`) with accessible `role="tablist"` tabs for live channels, a monospace `<pre><code>` command box, and a Copy button using `navigator.clipboard.writeText` with graceful fallback and localized "Copied" feedback.
  - Default active tab follows detected/overridden platform (`macos` -> Homebrew; `windows-*` -> Winget if live else Scoop; others -> Homebrew as first tab).
  - Keep static Chinese fallback HTML in `website/index.html` showing all live commands so the no-JS experience remains complete, and add all UI labels to all 4 locales in `website/lib/i18n.mjs`.

## Risks / Trade-offs

- **External repository bootstrap required** → Document exact one-time setup steps (`pandasir/homebrew-tap`, `pandasir/scoop-bucket`, fine-grained PAT secret `PACKAGE_MANAGER_TOKEN`, and initial `microsoft/winget-pkgs` PR) in `tasks.md` and `website/README.md`, and make the generator runnable locally so bootstrapping takes one command.
- **Winget first-PR latency (1–3 days)** → Gate Winget behind a clean `live` toggle in the homepage config and `vars.WINGET_ENABLED` in GitHub Actions so Homebrew + Scoop ship immediately without exposing a broken `winget install` command.
- **macOS Gatekeeper warning on ad-hoc signed Cask** → Include clear `caveats` in `Casks/ssh-guard.rb` pointing to `xattr -dr com.apple.quarantine /Applications/SSH-Guard.app` and `scripts/fix-mac-gatekeeper.sh`, consistent with existing homepage FAQ and install notes.
- **In-app updater vs. package manager updates** → Both Homebrew Cask (`brew upgrade --cask`) and Scoop/Winget work cleanly alongside the existing manual-only in-app updater; no background auto-update conflict exists because SSH-Guard never updates in the background.

## Migration Plan

1. **Code & Tests (this repo)**: Implement `scripts/generate-package-manifests.go` + tests, add post-release jobs to `.github/workflows/build-release.yml`, and implement the `#download` CLI install panel + 4-locale i18n + Node tests in `website/`.
2. **Phase 1 Rollout (immediate)**: Create `pandasir/homebrew-tap` and `pandasir/scoop-bucket`, generate & push initial manifests for the current latest release (`v1.3.5`), configure `PACKAGE_MANAGER_TOKEN`, and deploy `website/` with Homebrew + Scoop live.
3. **Phase 2 Rollout (Winget)**: Submit the generated `pandasir.SSH-Guard` manifests to `microsoft/winget-pkgs`; once merged, set `WINGET_ENABLED=true` + `WINGET_TOKEN` and flip `winget` to `live: true` in `website/`.
4. **Rollback**: Package manager jobs are downstream of `release` and can be disabled independently without affecting desktop builds or direct GitHub Releases downloads.
