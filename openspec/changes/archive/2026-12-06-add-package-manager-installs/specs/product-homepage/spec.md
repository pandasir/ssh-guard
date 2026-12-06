# Spec Delta

## ADDED Requirements

### Requirement: Platform-aware package manager installation commands on the homepage
The homepage SHALL display a compact package manager installation panel in the download section offering copyable CLI commands for supported macOS and Windows package managers, synchronized across all four locales (`zh`, `en`, `ja`, `ko`) and defaulting to the visitor's detected or manually selected platform.

#### Scenario: Visitor on macOS or Windows views package manager commands
- **WHEN** a visitor on macOS Apple Silicon or Windows x64 views the download section (or manually selects macOS or Windows in the platform selector)
- **THEN** the package manager panel activates the matching platform tab (`Homebrew` for macOS, `Winget` or `Scoop` for Windows) and displays the exact install command without requiring extra navigation

#### Scenario: Visitor copies an installation command
- **WHEN** the visitor activates the copy button for a package manager command
- **THEN** the exact command text is copied to the clipboard and the button displays localized confirmation feedback while remaining keyboard-accessible with visible focus states

#### Scenario: No-JavaScript fallback preserves readable install commands
- **WHEN** the homepage is opened with JavaScript disabled
- **THEN** the static Chinese HTML still renders the package manager installation commands in a readable form without empty containers or broken interactive states

#### Scenario: Only verified live package manager channels are advertised
- **WHEN** a package manager channel (such as Winget prior to its initial `microsoft/winget-pkgs` pull request merge) is not yet live
- **THEN** the homepage does not advertise that unverified install command as ready to run, and enabling it requires only toggling the channel's availability configuration once verified
