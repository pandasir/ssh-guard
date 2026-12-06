# Tasks

## 1. Package Manager Manifest Generator

- [x] 1.1 Implement `scripts/generate-package-manifests.go` to parse `SHA256SUMS.txt` and generate deterministic macOS Homebrew Cask (`Casks/ssh-guard.rb`), Windows Scoop (`bucket/ssh-guard.json`), and Windows Winget (`pandasir.SSH-Guard` multi-file YAML) manifests with strict version and 64-hex SHA-256 validation, and verify generation against a fixture `SHA256SUMS.txt` via `go run ./scripts/generate-package-manifests.go`.
- [x] 1.2 Add unit tests in `scripts/generate-package-manifests_test.go` covering Homebrew Cask fields (`arm64`, `>= :ventura`, `zap`, Gatekeeper `caveats`), Scoop JSON validity, Winget `nullsoft` `/S` manifest output, and non-zero failure with no partial writes on missing/malformed checksums, and verify `go test ./scripts/...` passes.

## 2. Post-Release Publishing Workflow

- [x] 2.1 Add non-blocking post-release jobs (`publish-self-hosted-taps` for `pandasir/homebrew-tap` and `pandasir/scoop-bucket`, plus `publish-winget` gated on `vars.WINGET_ENABLED == 'true'` for `pandasir.SSH-Guard`) after the `release` job in `.github/workflows/build-release.yml`, and verify the workflow YAML parses cleanly and leaves the primary `release` job independent of package manager credentials.
- [x] 2.2 Document the required external repositories (`pandasir/homebrew-tap`, `pandasir/scoop-bucket`), repository secrets/variables (`PACKAGE_MANAGER_TOKEN`, `WINGET_TOKEN`, `WINGET_ENABLED`), and initial `microsoft/winget-pkgs` submission command in `README.md`, `README.en.md`, `README.ja.md`, `README.ko.md`, and `website/README.md`, verifying that every documented command matches the generated manifest identifiers.

## 3. Homepage Package Manager Installation Panel

- [x] 3.1 Add a pure package-manager channel helper (defining `homebrew`, `scoop`, and `winget` commands, platform-default selection, and explicit `live` availability gating with `winget` gated off until merged) in `website/lib/platform.mjs` (or `website/lib/installers.mjs`) with unit tests in `website/tests/`, and verify `node --test website/tests/*.test.mjs` passes.
- [x] 3.2 Add the compact, accessible CLI installation panel (platform tabs, monospace command box, one-click copy button with localized feedback, and static Chinese no-JS fallback) to `website/index.html`, `website/styles.css`, `website/main.js`, and all four locale catalogs (`zh`, `en`, `ja`, `ko`) in `website/lib/i18n.mjs`, and verify `node --test website/tests/*.test.mjs` passes with zero missing translation keys.

## 4. End-to-End Verification

- [x] 4.1 Run `go test ./scripts/...` and `node --test website/tests/*.test.mjs`, and preview `website/` locally (`python3 -m http.server 8080 --directory website`) across `zh`, `en`, `ja`, and `ko` at desktop and mobile widths to verify tab switching, clipboard copy feedback, keyboard focus visibility, and no horizontal overflow.

## Workflow follow-up

- Create public GitHub repositories `pandasir/homebrew-tap` and `pandasir/scoop-bucket`, push initial manifests generated for the latest release, and configure `PACKAGE_MANAGER_TOKEN` in `pandasir/ssh-guard` repository secrets.
- Submit the initial `pandasir.SSH-Guard` manifest PR to `microsoft/winget-pkgs`; once merged, configure `WINGET_TOKEN` and `WINGET_ENABLED=true` and flip `winget` to `live: true` in `website/`.
- Archive the change after implementation and review are complete.
