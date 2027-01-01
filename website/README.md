# SSH-Guard Homepage

The public product homepage for SSH-Guard, available in Chinese, English, Japanese, and Korean. Each language is prerendered into its own URL so search engines index four real documents instead of one client-side swap.

## Files

- `index.html`: page structure and the Chinese copy that is also the prerender template.
- `styles.css`: design tokens, responsive layout, and reduced-motion rules.
- `boot.js`: sets `lang`/`data-locale` from the URL before paint. `main.js` adds `.js` after binding the interactive controls.
- `main.js`: locale-aware navigation, platform selection, latest-release lookup, section navigation, and the static command-guard demo.
- `lib/platform.mjs`: pure platform-detection and primary-action helpers.
- `lib/release.mjs`: pure GitHub release normalization and asset matching.
- `lib/i18n.mjs`: locale normalization, URL mapping, and all four copy catalogs.
- `lib/prerender.mjs`: turns the template into one HTML document per locale, plus the sitemap.
- `scripts/build-locales.mjs`: writes `dist/` — the directory that gets deployed.
- `tests/`: Node built-in tests for the pure modules, prerendering, and translation-key coverage.
- `assets/`: app icon, desktop previews, local background images and the [Linux icon from Simple Icons](https://cdn.jsdelivr.net/npm/simple-icons@v14/icons/linux.svg). The background combines two Unsplash photographs. [West peak](https://images.unsplash.com/photo-1454496522488-7a8e488e8606) · [East peak](https://images.unsplash.com/photo-1512273222628-4daea6e55abb)
- `favicon.ico`: root favicon fallback for browsers that request it directly.

The page intentionally has no cookies, external font service, account system, or build framework. Website traffic is measured with Cloudflare Web Analytics, which is cookie-free and reports only aggregate page views and visits. The app itself has no telemetry. If the analytics script fails to load, the page is unaffected.

## Local preview

```bash
node website/scripts/build-locales.mjs
python3 -m http.server 8080 --directory website/dist
```

Open `http://127.0.0.1:8080/`. If port 8080 is occupied, use another port and keep the `--directory website/dist` flag. Serve `dist/`, not `website/`: the locale pages are generated there.

Open a specific language directly:

```text
http://127.0.0.1:8080/
http://127.0.0.1:8080/en/
http://127.0.0.1:8080/ja/
http://127.0.0.1:8080/ko/
```

Run the pure-function and prerender tests with:

```bash
node --test website/tests/*.test.mjs
```

## Localization behavior

The page supports `zh`, `en`, `ja`, and `ko`, and the URL is the single source of truth:

| Locale | URL |
| --- | --- |
| Chinese | `/ssh-guard/` |
| English | `/ssh-guard/en/` |
| Japanese | `/ssh-guard/ja/` |
| Korean | `/ssh-guard/ko/` |

`lib/i18n.mjs` owns the mapping through `localeFromPath`, `localePath`, and `localeUrl`; `SITE_ORIGIN` and `SITE_BASE_PATH` there are the only place the public address is written down. Changing the selector is a real navigation to the matching URL, so every language has a stable, shareable address. Legacy `?lang=en` links are redirected to `/en/` on load. Nothing is stored in `localStorage` any more.

Each page is prerendered: `scripts/build-locales.mjs` applies the same `data-i18n` / `data-i18n-html` / `data-i18n-aria-label` / `data-i18n-alt` substitution that `main.js` performs in the browser, and adds the per-locale `<html lang>`, title, description, Open Graph tags, canonical URL, and `hreflang` alternates. Relative asset URLs get a `../` prefix for the locale pages, which sit one directory deeper.

Keep the Chinese fallback in `index.html` so the page remains complete without JavaScript. When adding or editing copy, update all four catalogs in `lib/i18n.mjs`; the test suite fails if a locale is missing a key, if `index.html` references an unknown key, or if a prerendered page leaks a catalog key as visible text.

The translation catalogs are served with the site. Language selection makes no extra network request and sets no cookie.

## Download behavior

The static HTML defaults every download action to:

```text
https://github.com/pandasir/ssh-guard/releases/latest
```

On load, `main.js` requests current release metadata from the public GitHub API.

```text
https://api.github.com/repos/pandasir/ssh-guard/releases/latest
```

If that lookup fails, times out, returns a rate limit, or yields invalid metadata, the site requests `latest-release.json` from its own deployment. Both requests have independent eight-second timeouts. A valid live response takes precedence, including when a particular asset is missing. Both sources use the same release normalization and download URL checks.

The site matches these release assets.

| Platform | Asset |
| --- | --- |
| macOS Apple Silicon | `SSH-Guard-macOS-arm64.dmg` |
| macOS Intel | `SSH-Guard-macOS-amd64.dmg` |
| Windows installer | `SSH-Guard-Windows-amd64-installer.exe` |
| Windows portable | `SSH-Guard-Windows-amd64-portable.exe` |
| Linux amd64 | `ssh-guard-<version>-linux-amd64.tar.gz` |
| Linux arm64 | `ssh-guard-<version>-linux-arm64.tar.gz` |
| Ubuntu amd64 | `ssh-guard_<deb-version>_amd64.deb` |
| Ubuntu arm64 | `ssh-guard_<deb-version>_arm64.deb` |

If both sources fail, the page keeps the latest-release links usable and offers a manual retry starting with the live API. A missing asset links to GitHub Releases.

Mac visitors can select Apple Silicon or Intel manually when the browser reports only `MacIntel`. The Homebrew cask supports both architectures. For detected or manually selected Intel Macs, the site recommends Homebrew only when the release includes a matching Intel DMG.

Linux selections keep the archive as the primary download. An additional `.deb` link appears on each architecture's row only when the asset name and GitHub download path match the current release. MyGo converts the first `-` and each `+` in the version to `~` and subsequent hyphens to dots. Older releases continue to offer their archives. Visitors can select the architecture manually when the browser omits it.

## Package manager install commands

The `#download` section includes a platform-aware CLI install panel configured in `lib/installers.mjs`:

- **macOS (Homebrew Tap)**: `brew install --cask pandasir/tap/ssh-guard` (backed by `pandasir/homebrew-tap`)
- **Windows (Scoop Bucket)**: `scoop bucket add pandasir https://github.com/pandasir/scoop-bucket` and `scoop install pandasir/ssh-guard` (backed by `pandasir/scoop-bucket`)
- **Windows (Winget)**: `winget install pandasir.SSH-Guard` (gated behind `live: false` in `lib/installers.mjs` until the initial `microsoft/winget-pkgs` PR is merged)
- **Ubuntu**: `sudo apt install ./ssh-guard_<deb-version>_<arch>.deb` for the downloaded file, only when the release has the corresponding package.

The panel matches the selected download, including the distinction between Windows installer (WinGet) and portable (Scoop). If no channel matches, visitors can choose a command explicitly. This choice survives asynchronous platform and release lookups until the visitor changes the platform.

The Homebrew and Scoop repositories check the latest stable release every six hours and compare the GitHub asset digest with `SHA256SUMS.txt`. To retry, run **Sync SSH-Guard** in the affected repository. Setting `PACKAGE_MANAGER_TOKEN` with Contents write access to those two repositories also enables immediate sync from the release workflow. [Homebrew Tap](https://github.com/pandasir/homebrew-tap/actions/workflows/sync-ssh-guard.yml) · [Scoop Bucket](https://github.com/pandasir/scoop-bucket/actions/workflows/sync-ssh-guard.yml)

Full manual builds check the latest published installers. Tag builds check the release they published. Both save the `ssh-guard-package-manifests` artifact, run `winget validate` and compare the WinGet download against the published installer SHA-256. Select `packages_only` to repeat those checks. The Windows build separately tests silent NSIS installation and app startup. After the initial WinGet submission is merged and the package is available, enable the website channel and configure `WINGET_TOKEN` and `WINGET_ENABLED=true` for update PRs. [Initial WinGet submission](https://github.com/microsoft/winget-pkgs/pull/524077)

Generate manifests locally with `go run ./scripts/generate-package-manifests -version v<version> -checksums SHA256SUMS.txt -out-dir dist/package-manifests`.

## Refreshing the screenshots

Use only seeded, non-sensitive demo data:

- Usernames such as `deploy` and `ops`
- Documentation IPs `203.0.113.42` and `203.0.113.43`
- Host names such as `prod-api-01` and `staging-db-01`
- Placeholder terminal output, never a real shell history

Capture the hero at `1120x584` with a 2x scale and export it as lossless WebP to `assets/zh/hosts.webp` and `assets/en/hosts.webp`. Keep the gallery images in these same two folders with matching filenames. The English, Japanese and Korean pages use the app's English interface.

The README and social previews use the separate `2560x1640` workspace capture in `assets/workspace.png`.

Recommended refresh flow:

1. Launch the app with a temporary data directory and a throwaway vault password.
2. Add the two documentation hosts, mark their fingerprints as bound, open two local terminal tabs, and show one short placeholder command output.
3. Confirm no real hostname, IP, username, key, path, or terminal history is visible.
4. Save the 2x PNG as `website/assets/workspace.png`.
5. Regenerate the optimized variants:

```bash
cwebp -q 82 website/assets/workspace.png -o website/assets/workspace.webp
avifenc -q 70 -s 6 website/assets/workspace.png website/assets/workspace.avif
```

Refresh the app icon with:

```bash
sips -Z 512 resources/icon.png --out website/assets/icon.png
```

Keep the hero image dimensions and the `width`/`height` attributes in `index.html` in sync so the page reserves layout space before the image arrives.

## Deployment

The site deploys through `.github/workflows/deploy-homepage.yml` using GitHub Pages:

1. Push `website/**` changes to the default branch.
2. The workflow runs `node --test website/tests/*.test.mjs`.
3. It runs `node website/scripts/build-locales.mjs`, which writes `website/dist/` with four locale pages and a generated `sitemap.xml`.
4. CI writes `website/dist/latest-release.json` with the published `tag_name`, `html_url`, and each asset’s `name` and `browser_download_url`.
5. It uploads `website/dist` as the Pages artifact.

`dist/` is generated and git-ignored. `sitemap.xml` is no longer checked in — the build writes it with a fresh `lastmod` and `xhtml:link` alternates.

The expected default URL is `https://pandasir.github.io/ssh-guard/`. A custom domain is not selected yet. When one is, change `SITE_ORIGIN` and `SITE_BASE_PATH` in `lib/i18n.mjs` — canonical URLs, `hreflang` alternates, the sitemap, and the Open Graph image URL all derive from them.

## Release checklist

- Update the two static fallback version labels in `index.html` (`data-version`, `data-release-version`) on every release; they are what a visitor sees before the GitHub API resolves.
- Keep the release asset names in this document and `lib/release.mjs` synchronized with the packaging workflow.
- Recheck every product claim against the README, OpenSpec specs, and shipped app behavior.
- Re-capture the workspace screenshot after any material desktop UI redesign.
- Run `node --test website/tests/*.test.mjs` and `node website/scripts/build-locales.mjs`.
- Preview Chinese, English, Japanese, and Korean at `/`, `/en/`, `/ja/`, `/ko/` at 375, 768, 1120, and 1440 CSS pixels; confirm no horizontal page scroll, clipped headings, or hidden download action.
- Verify keyboard focus, reduced-motion behavior, and the no-JavaScript download fallback.
- Re-submit `https://pandasir.github.io/ssh-guard/sitemap.xml` in Google Search Console after changing the locale URLs.

## Privacy boundary

The site makes no outbound requests with user data: aside from cookie-free Cloudflare Web Analytics beacons, the only runtime API request is the public GitHub latest-release lookup. No request sends any SSH-Guard credential, vault data, host metadata, audit log, or recording. The page does not set cookies and writes nothing to local storage.
