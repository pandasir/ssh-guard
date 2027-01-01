# desktop-packaging Specification

## Purpose

Defines the zero-CGO Go 1.27+ build, signing, and multi-platform release packaging contract for the native desktop edition and offline Web edition across macOS and Windows.

## Requirements

### Requirement: Desktop-only Go 1.27+ zero-CGO build pipeline
The repository SHALL build the native desktop edition using a single root Go module targeting Go 1.27+ without requiring a C compiler toolchain (`CGO_ENABLED=0`) or any Web frontend or WebSocket server dependencies.

#### Scenario: Desktop build pins explicit framework version without Wails or Web toolchains
- **WHEN** running desktop build commands locally or in CI
- **THEN** builds use the pinned MyGo version via the Go toolchain (`go tool mygo build`) with zero dependency on the Wails CLI, `wails.json`, Web frontend toolchains, or a C compiler

#### Scenario: Root Go module excludes Web-only packages and WebSocket dependencies
- **WHEN** resolving module dependencies and running tests across `./...`
- **THEN** the module contains no Web edition entrypoint (`cmd/web`), no embedded Web static assets (`web/`), and no WebSocket server dependency (`github.com/gorilla/websocket`)

### Requirement: macOS 13+ desktop packaging for Apple Silicon and Intel
The macOS desktop build SHALL produce separate signed app bundles and disk images for Apple Silicon (`arm64`) and Intel (`amd64`) targeting macOS 13.0 or later.

#### Scenario: macOS bundle declares minimum version 13.0 and passes strict signature verification
- **WHEN** building and signing `SSH-Guard.app` for either Mac architecture
- **THEN** the app sets `LSMinimumSystemVersion` to `13.0` and passes `codesign --verify --deep --strict`. The executable and signed `libghostty-vt.dylib` both contain the required Mach-O architecture (`arm64` or `x86_64`). Each DMG contains the app and an `/Applications` drag-and-drop symlink

#### Scenario: macOS update matches the installed architecture
- **WHEN** a user checks for updates on a Mac
- **THEN** the Intel app selects `update-darwin-amd64.json` and the Apple Silicon app selects `update-darwin-arm64.json`, including on read-only installations

### Requirement: Windows NSIS single-file installer packaging
The Windows desktop build SHALL produce a single-file NSIS installer executable (`SSH-Guard-Windows-amd64-installer.exe`) containing the desktop executable and `ghostty-vt.dll`, without requiring WebView2 Runtime on target Windows 10 (1809+) or Windows 11 machines.

#### Scenario: Windows NSIS installer bundles runtime library and installs cleanly
- **WHEN** a user runs `SSH-Guard-Windows-amd64-installer.exe` on Windows 10 (1809+) or Windows 11 without WebView2 Runtime installed
- **THEN** the installer deploys both `ssh-guard.exe` and `ghostty-vt.dll` to the installation directory, creates shortcuts and uninstaller entries, and the installed app launches natively

### Requirement: Windows 100% offline single-file portable executable
The Windows release pipeline SHALL also produce a standalone, zero-install single-file portable executable (`SSH-Guard-Windows-amd64-portable.exe`) that operates 100% offline with no accompanying external DLL files required beside the executable, extracting and verifying its embedded native terminal library lazily with streaming hashing only when the terminal subsystem is first initialized.

#### Scenario: First offline launch extracts verified native library atomically
- **WHEN** a user copies only `SSH-Guard-Windows-amd64-portable.exe` to an offline Windows 10 (1809+) / 11 machine, launches it without `MYGO_GHOSTTY_VT` preset, and initializes the terminal subsystem for the first time (by opening an SSH session or starting a recording replay)
- **THEN** before loading the terminal subsystem (and without extracting prematurely on the vault lock screen), the executable verifies or atomically writes the embedded `ghostty-vt.dll` (temp file + rename) to `%LocalAppData%\SSH-Guard\natives\ghostty-vt-<sha256-prefix>.dll`, sets `MYGO_GHOSTTY_VT` to that path, and initializes the terminal cleanly

#### Scenario: Subsequent launches reuse cached library without rewriting
- **WHEN** `SSH-Guard-Windows-amd64-portable.exe` initializes the terminal subsystem again and the target cached DLL already exists with a matching file size and SHA-256 digest
- **THEN** the executable verifies the cached file's digest using streaming I/O without allocating a full-file heap buffer, skips extraction, and loads the cached DLL directly

#### Scenario: Explicit environment override takes precedence
- **WHEN** `MYGO_GHOSTTY_VT` is already set in the environment prior to launch
- **THEN** the portable executable respects the user-supplied path and does not overwrite it

### Requirement: Release workflow publishes complete checksummed artifacts
The GitHub Actions release workflow SHALL run unit tests and publish macOS DMGs for both architectures, Windows NSIS installer, Windows single-file portable executable, Linux archives for amd64 and arm64, signed in-app update archives, available delta patches, platform update manifests, and `SHA256SUMS.txt` on version tag pushes.

#### Scenario: Tag release produces verified artifact set
- **WHEN** a version tag triggers the release workflow
- **THEN** all desktop build jobs execute on Go 1.27 and generate `SSH-Guard-macOS-arm64.dmg`, `SSH-Guard-macOS-amd64.dmg`, `SSH-Guard-Windows-amd64-installer.exe`, and `SSH-Guard-Windows-amd64-portable.exe`. Each of `darwin-arm64`, `darwin-amd64`, `windows-amd64`, `linux-amd64` and `linux-arm64` has a signed update archive, applicable delta patches and its own manifest. The workflow builds no Web binaries and computes `SHA256SUMS.txt` covering every published asset except the checksum file itself

### Requirement: Ed25519-signed update feed configuration and portable build isolation
The desktop build configuration SHALL embed the Ed25519 update verification public key and GitHub Releases feed reference, source release notes from a root `CHANGELOG.md`, sign update artifacts only via out-of-repo signing credentials, and isolate the Windows single-file portable build from overwriting Windows NSIS update manifests.

#### Scenario: Build metadata embeds public key and extracts release notes from CHANGELOG.md
- **WHEN** building release desktop artifacts with the repository configuration and signing key supplied via `MYGO_UPDATER_PRIVATE_KEY`
- **THEN** the built macOS `.app` and Windows executables embed the configured Ed25519 public key and `pandasir/ssh-guard` GitHub Releases feed, the private signing key is never committed to the repository, and generated `update-*.json` manifests include the matching version section from `CHANGELOG.md`

#### Scenario: Windows portable build does not overwrite or collide with NSIS update manifests
- **WHEN** the Windows release pipeline builds both the NSIS installer and the single-file portable executable (`-tags=mygo_nowebview,portable`)
- **THEN** only the Windows NSIS build generates and signs `ssh-guard-*-windows-amd64.tar.gz`, Windows `.delta` patches, and `update-windows-amd64.json`, while the portable build runs without signing-key emission so it neither collides with the NSIS manifest nor triggers directory-based self-replacement

### Requirement: Native Linux desktop archive for amd64 and arm64
Release builds SHALL provide an architecture-specific native Linux `.tar.gz` that includes the desktop executable and its matching `libghostty-vt.so`. The documented Linux runtime baseline SHALL include Ubuntu 24.04 LTS with an X11 session on both architectures.

#### Scenario: Packaged desktop starts on either Linux architecture
- **WHEN** a user verifies and extracts the archive for their architecture on the documented Linux baseline with its system runtime libraries installed
- **THEN** the application starts without a browser engine or runtime library download, opens the vault and local terminal, and supports SSH and SFTP with explicitly configured test servers

#### Scenario: A Linux archive or native runtime check fails
- **WHEN** a Linux build produces a missing or mismatched library, or a native smoke test on either architecture fails
- **THEN** the release job blocks publication of the tag's product artifacts

### Requirement: Linux release update verification
Linux release builds SHALL use the existing manual signed update flow for writable installations and SHALL provide a Releases download fallback for read-only installations.

#### Scenario: Linux update selects the running architecture
- **WHEN** a user requests an update check on a released Linux build
- **THEN** the app uses the manifest for that architecture and verifies signature and integrity before staging an update on writable installations. On read-only installations, it shows the release link without trying to write installation files

### Requirement: Package manager manifest generation from verified release checksums
The repository SHALL provide a deterministic manifest generator that derives macOS Homebrew Cask (`Casks/ssh-guard.rb`), Windows Scoop (`bucket/ssh-guard.json`), and Windows Winget (`pandasir.SSH-Guard`) package metadata from a release version and its verified `SHA256SUMS.txt`.

#### Scenario: Generate macOS Homebrew Cask from release checksums
- **WHEN** the release checksums cover both macOS DMGs
- **THEN** `Casks/ssh-guard.rb` selects `arm64` for Apple Silicon and `amd64` for Intel, pairing each download URL with its own SHA-256 digest. It declares `depends_on macos: :ventura`, `app "SSH-Guard.app"`, a `zap` entry for `~/Library/Application Support/SSH-Guard`, and Gatekeeper first-launch caveats for ad-hoc signed builds
- **WHEN** regenerating a Cask for an older release with only the Apple Silicon DMG
- **THEN** the Cask requires `arm64` and uses that DMG's URL and checksum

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
