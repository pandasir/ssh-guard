# Tasks

## 1. Static site foundation

- [x] 1.1 Create `website/` with `index.html`, `styles.css`, `main.js`, `assets/`, and `tests/`; verify `python3 -m http.server 8080 --directory website` serves the page at `http://127.0.0.1:8080/`.
- [x] 1.2 Add the midnight-navy design tokens, type scale, content width, spacing scale, border, focus, and responsive breakpoint variables in `styles.css`; verify computed styles match the values in `design.md`.
- [x] 1.3 Add semantic page scaffolding for header, main, security, evidence, fit, download, FAQ, and footer sections with the anchor IDs from `design.md`; verify every navigation link resolves to a visible section.
- [x] 1.4 Capture a seeded, non-sensitive SSH-Guard workspace screenshot and export responsive AVIF/WebP with PNG fallback; verify no real hostnames, IPs, usernames, keys, or terminal contents appear in the assets.
- [x] 1.5 Write `website/README.md` with local preview, asset refresh, release-asset naming, and screenshot capture steps; verify the documented preview command starts the page from a clean shell.

## 2. Download-first navigation and hero

- [x] 2.1 Implement the sticky navigation with the SSH-Guard icon, section links, GitHub link, and persistent download action; verify all links work and the download action remains visible at 375px width.
- [x] 2.2 Implement the desktop hero split with the exact eyebrow, headline, subheadline, action row, trust strip, and platform caveat from `design.md`; verify the first viewport at 1440x900 contains the headline and primary download action.
- [x] 2.3 Implement the responsive hero layout and product screenshot frame; verify at 375px, 768px, 1120px, and 1440px widths that there is no horizontal scrolling and the screenshot remains legible.
- [x] 2.4 Add a reduced-motion-safe hero image reveal and a non-blocking image loading strategy; verify the text renders before the image and the page has no visible layout shift when the image arrives.

## 3. Security narrative and guard demonstration

- [x] 3.1 Implement the `三道防线，守在同一条会话上。` section with the exact three cards and copy from `design.md`; verify the section follows the hero in DOM order and renders in vault, host-verification, command-interception order.
- [x] 3.2 Implement the security flow connector and three authentic UI fragments for unlock, fingerprint mismatch, and terminal warning; verify the cards stack into a readable vertical timeline below 820px.
- [x] 3.3 Implement the static command-guard demonstration with `执行示例` and `重置`; verify it types `rm -rf /`, shows the blocked-command banner and `BLOCKED_CMD` outcome, accepts no free-form input, and executes no shell command.
- [x] 3.4 Add `aria-live` status behavior and reduced-motion handling to the guard demonstration; verify the result is announced once and typing animation is skipped when reduced motion is enabled.

## 4. Product evidence and fit guidance

- [x] 4.1 Implement the `原生的，能感觉到。` section with the large workspace evidence card and six capability cards; verify all copy matches `design.md` and no unshipped capability is claimed.
- [x] 4.2 Implement the asymmetric bento layout and mobile card order; verify the desktop grid uses the 7/5, 6/6, and 4/4/4 spans and the mobile order is workspace, vault, guard, TOFU, replay, local shell, low memory.
- [x] 4.3 Implement the `它适合把服务器当工作台的人。` fit/non-fit section with the exact two-column copy; verify no roadmap promise is introduced.
- [x] 4.4 Optimize all local icons and screenshots and verify each image has explicit dimensions, appropriate alt text, and a total homepage image payload target under 1.5 MB for the initial viewport.

## 5. Platform detection and release integration

- [x] 5.1 Extract platform detection into a pure module and handle `navigator.userAgentData`, `navigator.platform`, `navigator.userAgent`, macOS ARM, Intel Mac, Windows x64, Linux, and mobile cases; verify the module with `node --test website/tests/*.test.mjs`.
- [x] 5.2 Implement primary and card download labels that change with the detected platform without auto-downloading; verify manual override still exposes every platform choice.
- [x] 5.3 Implement one non-blocking latest-release lookup with exact asset-name matching, suffix fallback, version label update, and a manual retry action; verify mocked success, missing asset, rate-limit, malformed JSON, and network-failure cases.
- [x] 5.4 Verify the no-JavaScript and failed-fetch paths keep static Releases, checksum, macOS, and Windows links usable without an error modal or empty download state.

## 6. Download center and FAQ

- [x] 6.1 Implement the `从本机开始，不经过云端。` download center with macOS, Windows installer, and Windows portable cards using the exact requirements and copy from `design.md`; verify all three cards expose the correct release-page fallback.
- [x] 6.2 Add SHA-256 checksum access, all-releases access, macOS Gatekeeper instructions, and the visible unsupported-platform messages; verify each link opens the intended GitHub or documentation destination.
- [x] 6.3 Implement all seven FAQ items with the exact answers from `design.md`; verify answers remain readable, factual, and consistent with the compatibility and data-directory claims elsewhere on the page.

## 7. Accessibility, privacy, and cross-browser checks

- [x] 7.1 Add the skip link, semantic landmarks, heading order, 44px touch targets, visible focus rings, and non-color-only status cues; verify the full page can be navigated with Tab, Shift+Tab, Enter, and Escape where applicable.
- [x] 7.2 Add `prefers-reduced-motion` handling for all entrance, glow, and typing effects; verify no non-essential animation runs in a reduced-motion browser session.
- [x] 7.3 Audit network requests and markup for third-party analytics, cookies, tracking pixels, external font services, and autoplay media; verify the page makes only same-origin asset requests and the public GitHub release request.
- [x] 7.4 Run responsive and accessibility checks at 375px, 768px, 1120px, and 1440px in Chromium and WebKit; verify no horizontal scroll, clipped headings, unreadable contrast, or inaccessible controls.

## 8. Deployment and project links

- [x] 8.1 Add `.github/workflows/deploy-homepage.yml` for `website/**` changes and `workflow_dispatch`; verify the YAML parses with `ruby -ryaml -e 'YAML.load_file(".github/workflows/deploy-homepage.yml")'`.
- [x] 8.2 Add the homepage preview, deploy, custom-domain, and release-checklist notes to `website/README.md`; verify every command and URL referenced in the document exists or is explicitly marked as a future custom domain.
- [x] 8.3 Add the deployed homepage link to the README project introduction once the GitHub Pages URL exists; verify the link is not a placeholder and the README preview step still renders.

## 9. Final integration check

- [x] 9.1 Run a full local preview and verify the page follows the order hero, three defenses, product evidence, fit guidance, download center, FAQ, footer, with the correct download destination in each CTA.
- [x] 9.2 Verify the download-first acceptance scenarios from `specs/product-homepage/spec.md` and record any deferred custom-domain follow-up in the final implementation summary.

## Workflow follow-up

- Review the rendered homepage and deployment result, then archive the change when the project's review requirements are satisfied.
