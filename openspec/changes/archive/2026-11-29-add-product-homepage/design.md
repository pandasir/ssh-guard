# Design

## Context

See [proposal.md](proposal.md) for motivation. See [specs/product-homepage/spec.md](specs/product-homepage/spec.md) for the behavioral contract.

SSH-Guard is a native macOS and Windows desktop app. Its existing visual system already defines the product character: midnight navy surfaces, royal-blue action color, green success signals, and red interception states. The icon uses a shield outline around a terminal prompt, and the desktop workspace pairs a host sidebar with a Ghostty terminal.

The website does not exist yet. The repository is Go-first and has no JavaScript package workspace. The homepage must therefore stay operationally simple, fast, and independent of the desktop build.

## Goals / Non-Goals

**Goals:**

- Make the correct desktop download the most obvious action on the page.
- Explain the security model as the second-screen story without turning the homepage into a security whitepaper.
- Use real product interface evidence and concrete behavior instead of generic cyber-security imagery.
- Establish a reusable visual language that can later extend to an English homepage, security detail page, or changelog.
- Keep the site static, dependency-light, privacy-respecting, and easy to deploy from GitHub.

**Non-Goals:**

- A documentation portal, blog, CMS, account area, pricing page, or customer dashboard.
- An English version in this change.
- Changes to the desktop application, download packaging, release signing, or update runtime.
- A live interactive SSH client, a fake terminal that executes commands, or any claimed capability not present in the shipped app.
- Third-party analytics, cookie consent, retargeting, embedded chat, or advertising.

## Decisions

### 1. Single-page static site with no framework

**Choice:** Build `website/index.html`, `website/styles.css`, and `website/main.js` as a no-build static site. Use ES modules for the small amount of browser behavior.

**Rationale:** The first homepage is one page with three small interactions: platform selection, latest-release lookup, and the command-guard demonstration. A framework would add tooling and dependency weight without improving the result. A static site is also consistent with the product's "no WebView, no unnecessary runtime" philosophy.

**Alternative considered:** Astro or Next.js for future content collections. Rejected for this change because there is no docs/blog scope yet, and the added Node toolchain would make a one-page marketing surface harder to maintain in a Go-first repository.

### 2. Download-first information architecture

**Choice:** Use this section order:

| Order | Section | Primary job |
| --- | --- | --- |
| 1 | Sticky navigation | Product identity, section links, persistent download action |
| 2 | Hero | Explain the product and route visitors to the right download |
| 3 | Three defenses | Explain the security model immediately below the hero |
| 4 | Product evidence | Show the native workspace and six concrete capabilities |
| 5 | Local-first statement | One visual pause that reinforces the architecture |
| 6 | Fit / non-fit | Set honest expectations before download |
| 7 | Download center | Platform choices, checksums, requirements, installation notes |
| 8 | FAQ | Resolve objections and Gatekeeper/data-location questions |
| 9 | Footer | GitHub, releases, changelog, README, license |

The hero is the only section allowed to combine marketing copy with a primary download action. Later download actions repeat the same destination but do not compete with the security narrative's reading flow.

Wireframe:

```text
+--------------------------------------------------------------------+
| icon SSH-Guard   产品  安全模型  功能  下载  FAQ     GitHub [下载] |
+--------------------------------------------------------------------+
|                                                                    |
|  v0.8.0  macOS 13+ Apple Silicon / Windows 10/11 x64 / MIT          |
|                                                                    |
|  把 SSH 的安全边界，              +------------------------------+  |
|  收回本机。                       | native app screenshot        |  |
|                                   | sidebar + tabs + terminal    |  |
|  凭据只存在本机，指纹变更立即      | real SSH-Guard workspace     |  |
|  阻断，高危命令在回车前被拦下。    +------------------------------+  |
|                                                                    |
|  [下载 macOS 版]  [查看源码]                                       |
|                                                                    |
|  数据只在本机  /  无账号  /  无遥测  /  无后台联网                 |
+--------------------------------------------------------------------+
|  三道防线，守在同一条会话上。                                       |
|  [解锁时]           [连接时]           [输入时]                    |
|  凭据只在本机       指纹变了就断开     回车前先拦下                 |
+--------------------------------------------------------------------+
|  原生的，能感觉到。                                                 |
|  +-------------------------------+  +-------------+  +----------+ |
|  | large workspace evidence      |  | vault       |  | guard    | |
|  +-------------------------------+  +-------------+  +----------+ |
|  +-------------+  +----------+  +---------------+  +------------+ |
|  | TOFU        |  | replay   |  | local shell   |  | low memory | |
|  +-------------+  +----------+  +---------------+  +------------+ |
+--------------------------------------------------------------------+
|  本地优先不是功能，是架构。                                         |
+--------------------------------------------------------------------+
|  适合谁 / 不适合谁                                                  |
+--------------------------------------------------------------------+
|  从本机开始，不经过云端。                                           |
|  [macOS 卡片]  [Windows 安装版]  [Windows 绿色版]  [全部版本]      |
+--------------------------------------------------------------------+
|  FAQ                                                               |
+--------------------------------------------------------------------+
|  footer                                                            |
+--------------------------------------------------------------------+
```

### 3. Visual language: "深夜运维台"

**Choice:** Reuse the desktop palette as CSS custom properties:

```css
--canvas: #070a0f;
--sidebar: #0d131d;
--panel: #111824;
--panel-hover: #151e2d;
--input: #090e16;
--border: #1c2637;
--border-strong: #28364b;
--text: #f1f5f9;
--text-secondary: #cbd5e1;
--text-muted: #7b8ba1;
--accent: #2f73f5;
--accent-light: #4d8ff8;
--success: #34d399;
--danger: #f87171;
```

Use the palette with these constraints:

- The page background is navy-black, not pure black.
- Blue glow appears only behind the hero product image and primary action.
- Green is reserved for live/verified states, never as a decorative wash.
- Red is reserved for command interception and MITM mismatch.
- Borders and spacing create hierarchy before shadows do.
- No purple gradient mesh, neon grid, binary rain, hooded figure, padlock stock image, or fake 3D laptop.

Typography:

- Display and body: `Geist`, `IBM Plex Sans`, `ui-sans-serif`, `-apple-system`, `"Segoe UI"`, `"Noto Sans SC"`, sans-serif.
- Labels, version numbers, terminal snippets: `JetBrains Mono`, `SFMono-Regular`, `"Cascadia Code"`, `ui-monospace`, monospace.
- Prefer locally available fonts or self-hosted subsets. Do not load Google Fonts or another third-party font service.
- Desktop hero: 64-76px, weight 650-700, line-height 1.05-1.1.
- Mobile hero: 40-46px, line-height 1.12.
- Body: 16-18px, line-height 1.65-1.75.
- Editorial copy should stay within a 640-700px measure.

Layout:

- Content max width: 1240px.
- Page gutter: 24px mobile, 40px tablet, 64px desktop.
- Hero split: 46% copy / 54% product image on desktop; single column on mobile.
- Section vertical rhythm: 80px mobile, 112px tablet, 128-144px desktop.
- Border radius: 10-14px for windows and cards; 7-8px for buttons.
- A 1px hairline can span the viewport to separate major sections.
- The app screenshot gets a native window frame: dark title bar, compact traffic-light dots on macOS, and no browser URL bar.

Motion:

- Entrance: 12px upward translation plus opacity, 220-320ms.
- Terminal demo: one short typing pass after the section enters the viewport.
- Red command-block banner: one 180ms reveal and a subtle pulse that stops after 1.2 seconds.
- All non-essential motion disabled under `prefers-reduced-motion: reduce`.

### 4. Hero copy and layout

**Choice:** Lock the hero to the following content.

Eyebrow row:

```text
v0.8.0  ·  macOS 13+ Apple Silicon / Windows 10/11 x64  ·  MIT
```

Headline:

```text
把 SSH 的安全边界，
收回本机。
```

Subheadline:

```text
SSH-Guard 是一款 100% 离线、零信任的 SSH 原生桌面客户端。
凭据只存在本机，主机指纹变更立即阻断，高危命令在按下回车前被拦下。
```

Primary action by detected platform:

```text
macOS Apple Silicon: 下载 macOS 版
Windows x64:         下载 Windows 版
Unknown/unsupported: 查看全部版本
```

Secondary action:

```text
查看源码
```

Trust strip:

```text
数据只在本机  /  无账号  /  无遥测  /  无后台联网
```

Platform caveat below the action row:

```text
当前支持 macOS 13+ (Apple Silicon) 与 Windows 10 (1809+) / 11 (x64)
```

For unsupported environments, replace the caveat with one of:

```text
当前版本暂不支持 Linux 桌面端，可前往 GitHub Releases 查看全部产物。
当前版本暂不支持 Intel Mac，可前往 GitHub Releases 查看全部产物。
请在 macOS 或 Windows 电脑上打开本页下载桌面端。
```

Hero image:

- Use one real screenshot of the unlocked workspace with a host list, two open SSH tabs, and a visible terminal.
- The screenshot should include the product's native dark window chrome and host sidebar.
- Do not show real hostnames, IPs, usernames, keys, or terminal output. Use seeded demo data that looks plausible but is obviously non-sensitive.
- Export at 2x, provide AVIF/WebP with PNG fallback, and set explicit width/height to prevent layout shift.
- Add a soft blue radial glow behind the window but keep the screenshot itself legible and unblurred.

### 5. Security narrative copy

**Choice:** Use one section heading and three sequential cards.

Section heading:

```text
三道防线，守在同一条会话上。
```

Section intro:

```text
多数 SSH 客户端把风险留到连接之后。SSH-Guard 从解锁、握手到命令输入，
把保护放在每一步之前。
```

Card 1:

```text
解锁时
凭据只在本机

主密码只在内存中经 Argon2id 派生 KEK，永不落盘。每条主机密码、私钥与口令
都使用独立 256-bit DEK + AES-256-GCM 信封加密；握手完成、手动锁定或超时后
立即清零。
```

Card 2:

```text
连接时
指纹变了，就断开

首次连接暂停握手，核对服务器 SHA-256 主机指纹。后续检测到指纹变更时立即
阻断会话，并写入 CRITICAL 级 MITM_ALERT 审计记录。
```

Card 3:

```text
输入时
按下回车前先拦下

终端输入层实时匹配高危命令。命中后发送 Ctrl+C，在终端内打印红色阻断横幅，
并记录 BLOCKED_CMD 审计日志。内置 8 类规则，可按主机独立启用。
```

Visual treatment:

- Present these as a horizontal three-step flow on desktop and a vertical timeline on mobile.
- Use a thin blue connector line between steps.
- Each card contains one tiny authentic UI fragment: unlock field, fingerprint mismatch dialog, or terminal red warning banner.
- The command guard card includes the static demo described in decision 7.

### 6. Product evidence copy

**Choice:** Use the section heading `原生的，能感觉到。` and this intro:

```text
不套 WebView，不监听本机端口，不把凭据交给云端。
界面、终端和会话都在一个原生进程里完成。
```

The large evidence card uses the real workspace screenshot with a caption:

```text
原生 Ghostty 终端 / 多标签 SSH / 进程内直连
```

Supporting cards:

| Title | Body copy |
| --- | --- |
| 每条凭据，独立信封 | 主机密码、私钥与口令分别使用独立 DEK 加密；主密码不落盘，锁定时 KEK 与会话一起清零。 |
| 灾难操作，先于回车 | 实时识别递归删根、格式化、块设备覆盖、Fork 炸弹等 8 类高危命令，命中即发送 Ctrl+C。 |
| TOFU 不是弹窗装饰 | 首次核对 SHA-256 指纹，后续变更立即阻断。并发连接会排队确认，不会互相覆盖。 |
| 录下来，也能流式看完 | 会话自动写入标准 asciinema v2 `.cast` 文件，内置播放器支持暂停与 1x / 2x / 4x 倍速。 |
| 同一个主机，多个会话 | 多标签同时连接 SSH；也可不创建主机，直接打开多个本地登录 Shell。 |
| 低内存不是口号 | 原生渲染、懒加载终端引擎与 256 KiB 单标签回滚上限，配合默认 28 MiB 稳态内存预算。 |

The six cards use an asymmetric bento:

- Row 1: large workspace evidence card spans 7 columns; vault card spans 5.
- Row 2: command guard and TOFU share 6/6 columns.
- Row 3: replay, local shell, and low memory use 4/4/4 columns.
- On mobile, the order is workspace, vault, command guard, TOFU, replay, local shell, low memory.

### 7. Static command-guard demonstration

**Choice:** Add a faithful, non-executing demo inside the command-guard card.

Behavior:

- Show a prompt line with a button labeled `执行示例`.
- On activation, type the example `rm -rf /` without executing any shell command.
- Display the inline banner:

```text
[SSH-GUARD] 已阻断高危命令：递归删除根目录
```

- Show the secondary status line:

```text
已发送 Ctrl+C  ·  已记录 BLOCKED_CMD
```

- Offer a `重置` action.
- The demo is honest about being a simulation and does not accept arbitrary user input.

**Alternative considered:** A free-form fake terminal. Rejected because it invites unsafe-looking input, creates accessibility problems, and implies the website can execute commands.

### 8. Download center, release lookup, and platform detection

**Choice:** Render three download cards and a full-release fallback.

Section heading:

```text
从本机开始，不经过云端。
```

Section intro:

```text
下载后创建一个只属于这台电脑的保险库。SSH-Guard 不会上传你的凭据、
主机信息、审计记录或会话录像。
```

Cards:

| Card | Requirements | Action | Supporting copy |
| --- | --- | --- | --- |
| macOS | macOS 13+ · Apple Silicon | 下载 `.dmg` | 原生 `.app` 安装镜像，内置签名 `libghostty-vt.dylib` |
| Windows 安装版 | Windows 10 (1809+) / 11 · x64 | 下载安装包 | NSIS 向导，含开始菜单快捷方式与卸载程序 |
| Windows 绿色版 | Windows 10 (1809+) / 11 · x64 | 下载便携版 | 100% 离线单文件，首次连接时校验并释放终端运行库 |

Below the cards:

```text
核对 SHA256SUMS.txt  ·  查看全部版本  ·  macOS Gatekeeper 修复说明
```

Platform detection:

1. Prefer `navigator.userAgentData.getHighEntropyValues(["architecture", "platform"])` when available.
2. Fall back to `navigator.platform` and `navigator.userAgent`.
3. Detect macOS ARM (`arm` / `aarch64` evidence or Apple Silicon-era browser signals), Windows x64, Intel Mac, Linux, and mobile.
4. If architecture is uncertain on macOS, show both macOS and Windows choices rather than guessing an Intel download.
5. Never auto-download. Detection changes labels and preferred ordering only.
6. Persist no detection result in cookies. Optional `sessionStorage` is allowed only for remembering a manually chosen platform tab.

Release lookup:

- Fetch `https://api.github.com/repos/pandasir/ssh-guard/releases/latest` once, without credentials.
- Prefer exact assets `SSH-Guard-macOS-arm64.dmg`, `SSH-Guard-Windows-amd64-installer.exe`, and `SSH-Guard-Windows-amd64-portable.exe`; fall back to suffix matching.
- Update version labels only after a valid response.
- On rate limit, network failure, CORS failure, or malformed data, keep static release-page links and a static fallback version visible.
- Do not retry aggressively in a loop; one manual `重试` is enough.

macOS note:

```text
若首次打开被 Gatekeeper 拦截，可使用仓库内脚本清除隔离属性并重新本地签名：
./scripts/fix-mac-gatekeeper.sh /Applications/SSH-Guard.app
```

### 9. Fit / non-fit copy

**Choice:** Put an honest expectation-setting section before download.

Heading:

```text
它适合把服务器当工作台的人。
```

Two columns:

```text
适合你，如果你：
- 经常通过 SSH 进入生产或预发环境
- 在意凭据只留在这台电脑
- 想要原生终端与低内存常驻
- 接受开源工具，并愿意核对发布产物
```

```text
暂时不适合你，如果你：
- 需要团队共享主机、SSO 或云端同步
- 需要 Linux 桌面端或 Intel Mac 版本
- 需要浏览器内或 Web 版 SSH 客户端
```

Do not imply roadmap commitments in this section.

### 10. FAQ copy

**Choice:** Answer seven concrete questions.

Questions and answers:

1. **SSH-Guard 会把我的凭据上传吗？**
   不会。保险库、主机指纹、审计记录与会话录像都保存在本机数据目录。应用没有账号系统，也没有遥测。

2. **为什么应用和官网都不需要登录？**
   SSH-Guard 是本地优先工具。没有云端保险库，就没有可被集中窃取的账号与主机清单。

3. **主机指纹变化时会怎样？**
   会话会被立即阻断，不会继续握手；同时写入 `CRITICAL` 级 `MITM_ALERT` 审计记录。只有当你在核对后明确重新信任新指纹，连接才会恢复。

4. **高危命令守卫会不会替代人工判断？**
   不会。它拦截的是明确的灾难级模式，例如递归删除根目录、格式化磁盘、覆盖块设备。它降低误操作风险，但不能代替权限控制、变更流程或备份。

5. **更新会在后台联网吗？**
   不会。只有你手动点击「检查更新」时才会访问 GitHub Releases，并通过内置 Ed25519 公钥验签。

6. **数据保存在哪里？**
   macOS 默认在 `~/Library/Application Support/SSH-Guard`；Windows 默认在 `%AppData%\SSH-Guard`。可在应用侧边栏点击「数据目录」直接定位。

7. **为什么 macOS 首次打开会提示无法验证开发者？**
   当前开源构建未经过 Apple 公证。可先核对 `SHA256SUMS.txt`，再使用仓库内 `scripts/fix-mac-gatekeeper.sh` 清除隔离属性并重新本地签名。

### 11. Responsive and accessibility behavior

**Choice:** Build mobile-first CSS with these breakpoints:

```text
>= 1120px: full hero split, three-column security flow, asymmetric bento
820-1119px: narrower split, two-column security flow, stacked bento groups
560-819px: single column, screenshot below copy, two-column download cards
< 560px: single column, sticky bottom-free navigation, full-width actions
```

Implementation details:

- Provide a skip link to `#main`.
- Use semantic landmarks: `header`, `nav`, `main`, `section`, `footer`.
- Keep one visible `h1`; all later sections use `h2` and `h3`.
- All buttons and links must have at least a 44px touch target.
- Focus ring uses `outline: 2px solid var(--accent-light)` with `outline-offset: 3px`.
- Never use color alone for success, warning, or danger; pair with text and icon.
- SVG icons are inline or local and marked `aria-hidden` unless they have a label.
- The command-guard demo uses `aria-live="polite"` for its result.
- The native screenshot has descriptive alt text; decorative glow layers use empty alt or CSS backgrounds.
- The mobile navigation must not hide the only download action. If it collapses, keep a compact download icon/button visible.
- Disable smooth scrolling and typing animation when reduced motion is requested.

### 12. Deployment and maintenance

**Choice:** Deploy `website/` to GitHub Pages with a dedicated workflow on pushes that touch the site.

Initial deployment:

1. Add `.github/workflows/deploy-homepage.yml`.
2. Trigger on `push` to `main` for `website/**` and manual `workflow_dispatch`.
3. Upload `website/` as the Pages artifact; no build step.
4. Enable Pages with GitHub Actions as the source.
5. Point the README's project link and GitHub repository homepage to the deployed URL when available.

Local preview:

```bash
python3 -m http.server 8080 --directory website
```

Maintenance:

- Add `website/README.md` with preview, deploy, release-asset naming, and screenshot refresh instructions.
- Keep a single `data-version` fallback in `index.html`; update it when the release page should show a new fallback version.
- When release assets are renamed, update both the exact matching list and the documentation.
- Re-capture screenshots whenever the desktop workspace changes materially.

## Risks / Trade-offs

- **Risk:** The product screenshot becomes stale after a UI change.
  → **Mitigation:** Treat screenshots as release assets in `website/assets/`, document the refresh steps, and recapture during any desktop UI redesign.

- **Risk:** GitHub Releases API is unavailable or rate-limited.
  → **Mitigation:** Keep all links usable without JavaScript, use static fallback labels, fetch only once, and link to the Releases page as the permanent escape hatch.

- **Risk:** Browser platform detection misidentifies an Intel Mac as Apple Silicon.
  → **Mitigation:** Never auto-download; when architecture is uncertain, show the full download chooser and a visible manual platform switch.

- **Risk:** A dense dark page becomes tiring to scan.
  → **Mitigation:** Vary surface elevation, use generous vertical spacing, limit glow to two focal areas, and keep body copy within a readable measure.

- **Risk:** Marketing claims drift from the actual app.
  → **Mitigation:** Phrase claims as observable behavior, reference shipped details from the README/specs, and add a copy-check item to the homepage release checklist.

- **Risk:** Real screenshots could leak hostnames, usernames, or terminal contents.
  → **Mitigation:** Use a dedicated demo data directory with seeded non-sensitive fixtures and review every screenshot before commit.

- **Risk:** Large screenshot or font assets delay the hero.
  → **Mitigation:** Use responsive AVIF/WebP images with explicit dimensions, preload only the hero image, self-host subset fonts or use system fonts, and keep JavaScript small.

## Migration Plan

1. Add the static website and assets without changing app behavior.
2. Add the Pages deployment workflow and local preview documentation.
3. Verify desktop, tablet, mobile, keyboard, reduced-motion, and no-JavaScript download fallbacks.
4. Enable GitHub Pages and confirm release links, checksums, and Gatekeeper instructions.
5. Link the deployed homepage from the GitHub repository and README.

Rollback is removal of the website workflow and `website/` directory; there are no database, packaging, or runtime migrations.

## Open Questions

- The final custom domain is not selected. Deployment can use the default GitHub Pages URL until a domain is chosen.
