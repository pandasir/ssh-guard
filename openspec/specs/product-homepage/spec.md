# product-homepage Specification

## Purpose

Provides a public, Chinese-first product homepage that turns download intent into the correct desktop build while clearly explaining SSH-Guard's local-first security model and evidence-backed product capabilities.

## Requirements

### Requirement: Download-first hero
The homepage SHALL open with a download-first hero that states the product proposition, shows the supported platforms, presents verification facts, and exposes a primary download action without requiring the visitor to scroll.

#### Scenario: Visitor lands on the homepage
- **WHEN** a visitor opens the homepage on a supported desktop platform
- **THEN** the first viewport shows the SSH-Guard wordmark, the headline `把 SSH 的安全边界，收回本机。`, a concise product summary, a primary download button for the detected platform, a secondary GitHub source link, and the facts `无账号`, `无遥测`, and `100% 离线`

#### Scenario: Hero uses product evidence instead of abstract artwork
- **WHEN** the hero visual is rendered
- **THEN** it shows a real SSH-Guard desktop workspace with its native sidebar and terminal, not a generic shield, lock, hacker, or cloud illustration

### Requirement: Platform-aware release actions
The homepage SHALL detect the visitor's desktop platform where possible, offer release actions for Apple Silicon and Intel Macs, Windows x64, Linux amd64 and Linux arm64, and degrade gracefully when detection is unavailable or the platform is unsupported.

#### Scenario: Supported platform is detected
- **WHEN** the visitor uses macOS on Apple Silicon
- **THEN** the primary hero download resolves to the latest macOS ARM64 `.dmg` release asset and is labeled `下载 macOS 版`
- **WHEN** the browser reports an Intel Mac or the visitor selects Intel manually and the release includes its DMG
- **THEN** the primary action is labeled `下载 Intel Mac 版` and links to the current release's `SSH-Guard-macOS-amd64.dmg`
- **WHEN** the visitor uses Windows x64
- **THEN** the primary hero download resolves to the latest Windows x64 installer release asset and is labeled `下载 Windows 版`
- **WHEN** the visitor uses a Linux desktop with known amd64 or arm64 architecture and the release provides the matching archive
- **THEN** the primary download action identifies the architecture and links to that archive

#### Scenario: Unsupported or unidentified platform
- **WHEN** the browser reports only `MacIntel` without an architecture hint
- **THEN** the page offers manual choices for Apple Silicon and Intel and directs the visitor to About This Mac to identify their chip
- **WHEN** the visitor uses a mobile device, a Linux architecture other than amd64 or arm64, or a browser that does not expose enough platform information
- **THEN** the homepage does not start an unsupported download, gives relevant platform guidance, and provides a visible path to the full GitHub Releases page. For a detected Linux desktop of unknown architecture it offers both architecture choices when the release assets are available

#### Scenario: Release metadata is unavailable
- **WHEN** the GitHub API is unavailable or rate-limited
- **THEN** the page checks the same-origin release snapshot from deployment using the same asset and URL validation rules
- **WHEN** both metadata sources fail or the resolved release lacks the relevant Intel Mac or Linux artifact
- **THEN** the homepage offers the Releases page for the missing download, keeps its usable static links and avoids recommending packages for other architectures

### Requirement: Security model as the second-screen narrative
The homepage SHALL explain the product's security model immediately after the hero as one connected session flow covering vault unlock, host verification, and command interception.

#### Scenario: Visitor scrolls past the hero
- **WHEN** the visitor reaches the first content section below the hero
- **THEN** the section is titled `三道防线，守在同一条会话上。` and presents, in order, the in-memory vault, TOFU/MITM fingerprint verification, and high-risk command interception

#### Scenario: Security claims remain concrete
- **WHEN** the security narrative describes a protection
- **THEN** it names the observable behavior, such as `主密码不落盘`, `指纹变更立即阻断`, or `命中规则时发送 Ctrl+C`, instead of relying on unverifiable slogans such as `企业级安全` or `全方位防护`

### Requirement: Product capability evidence
The homepage SHALL present the main product capabilities with real interface evidence, screenshots, or a faithful interactive demonstration, and SHALL keep each claim traceable to shipped SSH-Guard behavior.

#### Scenario: Visitor evaluates capabilities
- **WHEN** the visitor reaches the product capability section
- **THEN** the page shows, at minimum, the encrypted vault, high-risk command guard, TOFU/MITM verification, session recording and replay, multi-tab SSH, and native low-memory desktop experience

#### Scenario: Command guard is demonstrated
- **WHEN** the visitor views the command-guard evidence
- **THEN** the page shows a concrete blocked command, the immediate `Ctrl+C` interception behavior, the inline red warning banner, and the recorded `BLOCKED_CMD` audit outcome

### Requirement: Honest compatibility and download guidance
The homepage SHALL state current platform support and system requirements plainly, including limitations, checksum access, and first-launch guidance.

#### Scenario: Visitor checks compatibility
- **WHEN** the visitor reads the download section
- **THEN** the page states macOS 13+ on Apple Silicon and Intel, Windows 10 (1809+) or Windows 11 on x64, and Linux amd64 and arm64 with the documented runtime baseline as supported

#### Scenario: Visitor needs installation help
- **WHEN** the visitor reviews installation guidance
- **THEN** the page provides access to the macOS Gatekeeper fix instructions, Windows installer and portable build differences, Linux architecture selection and first-launch guidance, SHA-256 checksum verification, and the data-directory location

### Requirement: Privacy-preserving static presentation
The homepage SHALL be served as a static site without accounts, cookies, third-party analytics, advertising scripts, or background tracking.

#### Scenario: Visitor loads the homepage
- **WHEN** the page is opened
- **THEN** no cookie banner, analytics beacon, account prompt, embedded video autoplay, or third-party tracking script is loaded

#### Scenario: Release lookup is privacy-bounded
- **WHEN** the page requests latest-release metadata
- **THEN** the request is limited to public GitHub release information, sends no SSH-Guard credential or user data, and remains non-blocking for the rest of the page

### Requirement: Responsive and accessible browsing
The homepage SHALL remain usable on desktop, tablet, and mobile, support keyboard navigation, expose visible focus states, respect reduced-motion preferences, and maintain readable contrast.

#### Scenario: Visitor uses a narrow screen
- **WHEN** the viewport is 375 CSS pixels wide
- **THEN** the hero, navigation, security flow, feature grid, download choices, and FAQ reflow into a single readable column without horizontal page scrolling

#### Scenario: Visitor navigates by keyboard or reduced motion
- **WHEN** the visitor uses the Tab key or has requested reduced motion
- **THEN** all interactive elements receive visible focus, skipped links and dialogs follow accessible order, and non-essential entrance, glow, or terminal-typing animation is disabled

#### Scenario: Visitor reads Chinese copy
- **WHEN** the page renders Chinese text
- **THEN** body copy uses a Chinese-capable font stack, headings wrap without clipping, and line lengths remain readable on wide screens

### Requirement: Balanced three-card installation notes grid and synchronized Chinese copy
The product homepage SHALL render the three installation note cards (macOS, Linux, and local data location) in a balanced three-column layout on wide desktop viewports without an orphaned half-row, and SHALL keep static Chinese HTML fallback copy aligned with the `zh` i18n catalog.

#### Scenario: Wide desktop viewport renders three installation note cards in one row
- **WHEN** a visitor views the download guidance section on a desktop viewport
- **THEN** the three installation note cards SHALL align across three balanced columns without leaving an empty trailing grid cell

#### Scenario: Static HTML and Chinese i18n catalog stay consistent
- **WHEN** the homepage loads in Chinese before or after client-side i18n hydration
- **THEN** `hero.platform` and `faq.a6` SHALL display identical punctuation and sentence order

### Requirement: Document on-demand SSH listening
The homepage SHALL describe the application as having no built-in web service or listeners by default, and SHALL identify explicitly started SSH forwarding as the feature that creates on-demand loopback listeners.

#### Scenario: Visitor reads the networking description
- **WHEN** the homepage describes the default networking posture or SSH forwarding
- **THEN** it states that the application opens no listening ports by default and explains that forwarding is started by the user within an SSH session

### Requirement: Platform-aware package manager installation commands on the homepage
The homepage SHALL display a compact package manager installation panel in the download section offering copyable CLI commands for supported macOS and Windows package managers, synchronized across all four locales (`zh`, `en`, `ja`, `ko`) and defaulting to the visitor's detected or manually selected platform.

#### Scenario: Visitor on macOS or Windows views package manager commands
- **WHEN** a visitor views the download section with Apple Silicon, Intel Mac or Windows x64 detected or selected manually and the package manager supports that architecture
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
