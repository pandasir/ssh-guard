# SSH-Guard Homepage

The public Chinese-first product homepage for SSH-Guard. It is a no-build static site: open `index.html` from a local HTTP server, and deploy the `website/` directory directly.

## Files

- `index.html`: page structure and locked product copy.
- `styles.css`: design tokens, responsive layout, and reduced-motion rules.
- `boot.js`: marks `<html>` with `.js` synchronously before paint without inline scripts.
- `main.js`: platform selection, latest-release lookup, section navigation, and the static command-guard demo.
- `lib/platform.mjs`: pure platform-detection and primary-action helpers.
- `lib/release.mjs`: pure GitHub release normalization and asset matching.
- `tests/`: Node built-in tests for the two pure modules.
- `assets/`: product icon and the seeded desktop workspace screenshot.
- `favicon.ico`: root favicon fallback for browsers that request it directly.

The page intentionally has no cookies, external font service, account system, or build framework. Website traffic is measured with Cloudflare Web Analytics, which is cookie-free and reports only aggregate page views and visits. The app itself has no telemetry. If the analytics script fails to load, the page is unaffected.

## Local preview

```bash
python3 -m http.server 8080 --directory website
```

Open `http://127.0.0.1:8080/`. If port 8080 is occupied, use another port and keep the `--directory website` flag.

Run the pure-function tests with:

```bash
node --test website/tests/*.test.mjs
```

## Download behavior

The static HTML defaults every download action to:

```text
https://github.com/pandasir/ssh-guard/releases/latest
```

On load, `main.js` makes one public, unauthenticated request to:

```text
https://api.github.com/repos/pandasir/ssh-guard/releases/latest
```

It matches these release assets:

| Platform | Asset |
| --- | --- |
| macOS Apple Silicon | `SSH-Guard-macOS-arm64.dmg` |
| Windows installer | `SSH-Guard-Windows-amd64-installer.exe` |
| Windows portable | `SSH-Guard-Windows-amd64-portable.exe` |

If the request fails, is rate-limited, or an asset is missing, the page keeps the latest-release links usable and exposes one manual retry action. No blocking modal or empty download state is allowed.

Platform detection is advisory only. It changes labels and recommendation badges; it never starts an automatic download. The download section always exposes all three platform cards plus the manual platform selector.

## Refreshing the screenshots

Use only seeded, non-sensitive demo data:

- Usernames such as `deploy` and `ops`
- Documentation IPs `203.0.113.42` and `203.0.113.43`
- Host names such as `prod-api-01` and `staging-db-01`
- Placeholder terminal output, never a real shell history

Capture the unlocked workspace at `1280x740` with a 2x scale so the source image is `2560x1480`. The hero and product-evidence sections both reuse `assets/workspace.*`.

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

Keep the PNG dimensions and the `width`/`height` attributes in `index.html` in sync so the hero reserves layout space before the image arrives.

## Deployment

The site deploys through `.github/workflows/deploy-homepage.yml` using GitHub Pages:

1. Push `website/**` changes to the default branch.
2. The workflow uploads the unmodified `website/` directory as the Pages artifact.
3. GitHub Pages serves the deployed artifact without a build step.

The expected default URL is `https://pandasir.github.io/ssh-guard/`. A custom domain is not selected yet; configure it in the repository's Pages settings and then update the README, canonical URL, and Open Graph metadata when that domain exists.

## Release checklist

- Update the static fallback `v0.8.0` labels in `index.html` when a new release should be advertised before the API resolves.
- Keep the release asset names in this document and `lib/release.mjs` synchronized with the packaging workflow.
- Recheck every product claim against the README, OpenSpec specs, and shipped app behavior.
- Re-capture the workspace screenshot after any material desktop UI redesign.
- Run `node --test website/tests/*.test.mjs`.
- Preview at 375, 768, 1120, and 1440 CSS pixels; confirm no horizontal page scroll, clipped headings, or hidden download action.
- Verify keyboard focus, reduced-motion behavior, and the no-JavaScript download fallback.

## Privacy boundary

The only outbound request made by the site is the public GitHub latest-release lookup. The release request sends no SSH-Guard credential, vault data, host metadata, audit log, or recording. The page does not set cookies.
