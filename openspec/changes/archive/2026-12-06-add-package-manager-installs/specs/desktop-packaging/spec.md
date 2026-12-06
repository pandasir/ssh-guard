# Spec Delta

## ADDED Requirements

### Requirement: Package manager manifest generation from verified release checksums
The repository SHALL provide a deterministic manifest generator that derives macOS Homebrew Cask (`Casks/ssh-guard.rb`), Windows Scoop (`bucket/ssh-guard.json`), and Windows Winget (`pandasir.SSH-Guard`) package metadata from a release version and its verified `SHA256SUMS.txt`.

#### Scenario: Generate macOS Homebrew Cask from release checksums
- **WHEN** the manifest generator runs for a release version `X.Y.Z` with a `SHA256SUMS.txt` containing `SSH-Guard-macOS-arm64.dmg`
- **THEN** it produces `Casks/ssh-guard.rb` referencing `https://github.com/pandasir/ssh-guard/releases/download/vX.Y.Z/SSH-Guard-macOS-arm64.dmg` with the exact SHA-256 digest, `arch arm: "arm64"`, `depends_on macos: ">= :ventura"`, `app "SSH-Guard.app"`, a `zap` entry for `~/Library/Application Support/SSH-Guard`, and Gatekeeper first-launch caveats for ad-hoc signed builds

#### Scenario: Generate Windows Scoop manifest from release checksums
- **WHEN** the manifest generator runs for a release version `X.Y.Z` with a `SHA256SUMS.txt` containing `SSH-Guard-Windows-amd64-portable.exe`
- **THEN** it produces `bucket/ssh-guard.json` targeting 64-bit Windows with the exact release URL and SHA-256 digest of `SSH-Guard-Windows-amd64-portable.exe`, exposing `SSH-Guard.exe` as both binary and Start Menu shortcut

#### Scenario: Generate Windows Winget manifest from release checksums
- **WHEN** the manifest generator runs for a release version `X.Y.Z` with a `SHA256SUMS.txt` containing `SSH-Guard-Windows-amd64-installer.exe`
- **THEN** it produces valid Winget manifest files for package identifier `pandasir.SSH-Guard` targeting `x64` Windows with `InstallerType: nullsoft`, silent switch `/S`, and the exact SHA-256 digest of `SSH-Guard-Windows-amd64-installer.exe`

#### Scenario: Missing or invalid release checksum blocks generation
- **WHEN** the manifest generator is invoked without a matching asset entry or with a malformed SHA-256 digest in `SHA256SUMS.txt`
- **THEN** it exits non-zero and writes no partial manifest files

### Requirement: Non-blocking post-release package manager publishing
The GitHub Actions release workflow SHALL publish updated Homebrew Tap (`pandasir/homebrew-tap`), Scoop Bucket (`pandasir/scoop-bucket`), and Winget (`microsoft/winget-pkgs`) updates in post-release jobs after the GitHub Release and `SHA256SUMS.txt` are published, without blocking or rolling back the primary GitHub Release if a package manager sync fails or lacks credentials.

#### Scenario: Tag release syncs self-hosted Homebrew Tap and Scoop Bucket
- **WHEN** a version tag push completes the primary `release` job and cross-repository publishing credentials are configured
- **THEN** the workflow updates `Casks/ssh-guard.rb` in `pandasir/homebrew-tap` and `bucket/ssh-guard.json` in `pandasir/scoop-bucket` with the new version and verified SHA-256 checksums

#### Scenario: Tag release submits automated Winget update PR when enabled
- **WHEN** a version tag push completes the primary `release` job and Winget automated publishing is enabled with valid credentials
- **THEN** the workflow submits an automated version-update pull request for `pandasir.SSH-Guard` to `microsoft/winget-pkgs` referencing `SSH-Guard-Windows-amd64-installer.exe`

#### Scenario: Missing credentials or external package-manager failure does not break primary release
- **WHEN** cross-repository publishing credentials are absent or an external package manager repository is unreachable during a tag release
- **THEN** the primary GitHub Release assets and `SHA256SUMS.txt` remain published and unaffected, and the skipped or failed package manager job reports a clear diagnostic status
