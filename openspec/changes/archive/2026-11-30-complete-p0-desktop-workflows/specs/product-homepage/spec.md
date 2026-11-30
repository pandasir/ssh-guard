# Spec Delta

## MODIFIED Requirements

### Requirement: Platform-aware release actions
The homepage SHALL detect the visitor's desktop platform where possible, offer release actions for macOS Apple Silicon, Windows x64, Linux amd64 and Linux arm64, and degrade gracefully when detection is unavailable or the platform is unsupported.

#### Scenario: Supported platform is detected
- **WHEN** the visitor uses macOS on Apple Silicon
- **THEN** the primary hero download resolves to the latest macOS ARM64 `.dmg` release asset and is labeled `下载 macOS 版`
- **WHEN** the visitor uses Windows x64
- **THEN** the primary hero download resolves to the latest Windows x64 installer release asset and is labeled `下载 Windows 版`
- **WHEN** the visitor uses a Linux desktop with known amd64 or arm64 architecture and the release provides the matching archive
- **THEN** the primary download action identifies the architecture and links to that archive

#### Scenario: Unsupported or unidentified platform
- **WHEN** the visitor uses an Intel Mac, a mobile device, a Linux architecture other than amd64 or arm64, or a browser that does not expose enough platform information
- **THEN** the homepage does not start an unsupported download, gives relevant platform guidance, and provides a visible path to the full GitHub Releases page. For a detected Linux desktop of unknown architecture it offers both architecture choices when the release assets are available

#### Scenario: Release metadata is unavailable
- **WHEN** latest-release metadata cannot be loaded or lacks the relevant Linux artifact
- **THEN** the homepage keeps its usable static download and Releases links, offers the Releases page for Linux when it cannot verify a matching archive, and shows no blocking error, modal, or empty download state

### Requirement: Honest compatibility and download guidance
The homepage SHALL state current platform support and system requirements plainly, including limitations, checksum access, and first-launch guidance.

#### Scenario: Visitor checks compatibility
- **WHEN** the visitor reads the download section
- **THEN** the page states macOS 13+ on Apple Silicon, Windows 10 (1809+) or Windows 11 on x64, and Linux amd64 and arm64 with the documented runtime baseline as supported, and identifies Intel Mac as unsupported in the current release

#### Scenario: Visitor needs installation help
- **WHEN** the visitor reviews installation guidance
- **THEN** the page provides access to the macOS Gatekeeper fix instructions, Windows installer and portable build differences, Linux architecture selection and first-launch guidance, SHA-256 checksum verification, and the data-directory location

## ADDED Requirements

### Requirement: Document on-demand SSH listening
The homepage SHALL describe the application as having no built-in web service or listeners by default, and SHALL identify explicitly started SSH forwarding as the feature that creates on-demand loopback listeners.

#### Scenario: Visitor reads the networking description
- **WHEN** the homepage describes the default networking posture or SSH forwarding
- **THEN** it states that the application opens no listening ports by default and explains that forwarding is started by the user within an SSH session
