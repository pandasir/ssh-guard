# Proposal

## Why

SSH-Guard currently distributes desktop binaries exclusively as direct GitHub Releases downloads, which requires macOS and Windows users to manually download installers, verify checksums, and re-download for CLI-driven workflows. Adding official package manager channels for macOS (Homebrew Tap) and Windows (Winget and Scoop) with automated release syncing and website copy-to-clipboard commands lowers installation friction while keeping SHA-256 verification and zero-trust transparency intact.

## What Changes

- **macOS Homebrew Tap (`pandasir/homebrew-tap`)**: Add a deterministic generator and non-blocking release publishing job for `Casks/ssh-guard.rb` targeting `SSH-Guard-macOS-arm64.dmg` (Apple Silicon, macOS 13+), exposing `brew install --cask pandasir/tap/ssh-guard` with Gatekeeper first-launch caveats.
- **Windows Scoop Bucket (`pandasir/scoop-bucket`)**: Add a deterministic generator and non-blocking release publishing job for `bucket/ssh-guard.json` targeting the single-file offline portable build (`SSH-Guard-Windows-amd64-portable.exe`), exposing `scoop bucket add pandasir https://github.com/pandasir/scoop-bucket` and `scoop install pandasir/ssh-guard`.
- **Windows Winget (`pandasir.SSH-Guard`)**: Add Winget manifest generation support for the initial `microsoft/winget-pkgs` submission (targeting the silent NSIS installer `SSH-Guard-Windows-amd64-installer.exe`) and a gated, non-blocking `winget-releaser` step in `.github/workflows/build-release.yml` to open automated update PRs on subsequent tag releases once the initial manifest is merged.
- **Homepage Package Manager Install Panel**: Add a compact, platform-aware CLI installation panel in `website/index.html` (`#download` section) with OS/manager selector tabs, one-click copy with visual feedback, keyboard accessibility, no-JavaScript fallback, and synchronized `zh`/`en`/`ja`/`ko` translations in `website/lib/i18n.mjs` plus unit tests. Only verified live channels are shown by default (Winget can be toggled live once its initial `microsoft/winget-pkgs` PR is merged).
- **Documentation Sync**: Document the new macOS and Windows package manager install commands and external repository/secret setup in `README*.md` and `website/README.md`.

## Capabilities

### New Capabilities

<!-- No new top-level capability is introduced; this change extends existing packaging and homepage capabilities. -->

### Modified Capabilities

- `desktop-packaging`: Add reproducible package manager manifest generation (Homebrew Cask, Scoop manifest, Winget manifest) derived from `SHA256SUMS.txt` and non-blocking post-release publishing jobs in the release workflow.
- `product-homepage`: Add a platform-aware, four-locale package manager installation command panel in the download section with one-click copy and honest channel availability gating.

## Impact

- **Release Workflow & Scripts**: `.github/workflows/build-release.yml`, new manifest generation/publishing scripts under `scripts/` with Go/unit tests.
- **Website**: `website/index.html`, `website/styles.css`, `website/main.js`, `website/lib/i18n.mjs`, `website/lib/platform.mjs`, `website/tests/*.test.mjs`, `website/README.md`.
- **External Repositories & Secrets**: Requires creating public repositories `pandasir/homebrew-tap` and `pandasir/scoop-bucket`, configuring a fine-grained GitHub PAT secret in `pandasir/ssh-guard` for cross-repo pushes, and submitting an initial manifest PR to `microsoft/winget-pkgs` for `pandasir.SSH-Guard`.
- **No Desktop App Runtime Changes**: Zero changes to the Go desktop binary, vault encryption, SSH/SFTP core, or in-app Ed25519 updater.
