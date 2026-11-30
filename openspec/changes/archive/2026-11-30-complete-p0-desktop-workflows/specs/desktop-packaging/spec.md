# Spec Delta

## MODIFIED Requirements

### Requirement: Release workflow publishes complete checksummed artifacts
The GitHub Actions release workflow SHALL run unit tests and publish macOS DMG, Windows NSIS installer, Windows single-file portable executable, Linux archives for amd64 and arm64, signed in-app update archives, available delta patches, platform update manifests, and `SHA256SUMS.txt` on version tag pushes.

#### Scenario: Tag release produces verified artifact set
- **WHEN** a version tag triggers the release workflow
- **THEN** all desktop build jobs execute on Go 1.27 and generate `SSH-Guard-macOS-arm64.dmg`, `SSH-Guard-Windows-amd64-installer.exe`, and `SSH-Guard-Windows-amd64-portable.exe`, signed platform archives for `darwin-arm64`, `windows-amd64`, `linux-amd64` and `linux-arm64`, applicable delta patches from prior signed releases and an update manifest for each of the four platform targets. The workflow builds no Web binaries and computes `SHA256SUMS.txt` covering every published asset except the checksum file itself

## ADDED Requirements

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
