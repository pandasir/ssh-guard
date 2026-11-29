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
The homepage SHALL detect the visitor's desktop platform where possible, offer macOS Apple Silicon and Windows x64 release actions, and degrade gracefully when detection is unavailable or the platform is unsupported.

#### Scenario: Supported platform is detected
- **WHEN** the visitor uses macOS on Apple Silicon
- **THEN** the primary hero download resolves to the latest macOS ARM64 `.dmg` release asset and is labeled `下载 macOS 版`
- **WHEN** the visitor uses Windows x64
- **THEN** the primary hero download resolves to the latest Windows x64 installer release asset and is labeled `下载 Windows 版`

#### Scenario: Unsupported or unidentified platform
- **WHEN** the visitor uses Linux, an Intel Mac, a mobile device, or a browser that does not expose enough platform information
- **THEN** the homepage does not start an unsupported download, shows a concise platform limitation message, and provides a visible path to the full GitHub Releases page

#### Scenario: Release metadata is unavailable
- **WHEN** latest-release metadata cannot be loaded
- **THEN** the homepage keeps its static download and Releases links usable and shows no blocking error, modal, or empty download state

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
- **THEN** the page states macOS 13+ on Apple Silicon and Windows 10 (1809+) or Windows 11 on x64 as supported, and identifies Linux and Intel Mac as unsupported in the current release

#### Scenario: Visitor needs installation help
- **WHEN** the visitor reviews installation guidance
- **THEN** the page provides access to the macOS Gatekeeper fix instructions, Windows installer and portable build differences, SHA-256 checksum verification, and the data-directory location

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
