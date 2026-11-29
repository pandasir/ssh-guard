# Proposal

## Why

SSH-Guard currently has no official product homepage; the GitHub README is the only entry point. That works for contributors, but a first-time visitor who wants to download the app must parse a long technical document before understanding what it is, whether their platform is supported, and why it is safer than a conventional SSH client. A download-first homepage can convert that intent quickly while preserving the security model as the second-screen story.

## What Changes

- Add a Chinese-first, single-page product homepage whose primary conversion goal is downloading the correct desktop build.
- Open with a direct value proposition, platform-aware download actions, and a real SSH-Guard workspace image rather than abstract security artwork.
- Present verifiable trust facts in the hero: no cloud account, no telemetry, no local listening port, and fully offline operation.
- Make the second screen the "three lines of defense" narrative: in-memory vault and key lifecycle, TOFU/MITM fingerprint verification, and high-risk command interception.
- Follow with an asymmetric feature bento, honest fit/non-fit guidance, system requirements, FAQ, checksum/release access, and open-source links.
- Keep the site static and privacy-respecting: no cookie banner, no third-party analytics, no account system, and no background tracking.
- Use the desktop app's existing midnight-navy, blue, green, and danger-red design tokens, with a restrained terminal-inspired visual language.
- Support responsive layouts, reduced-motion preferences, keyboard navigation, and visible focus states.
- Include an English version only as a later follow-up; this change covers the Chinese homepage first.

## Capabilities

### New Capabilities

- `product-homepage`: the public product entry page, covering download-first hero content, platform-aware release actions, the security narrative, product evidence sections, honest compatibility guidance, privacy-preserving presentation, and responsive/accessible behavior.

### Modified Capabilities

None.

## Impact

- New `website/` source directory for the static homepage, styling, minimal interaction scripts, shared product copy, and deployment configuration.
- Reuses `resources/icon.png` and the desktop palette defined in `internal/desktopui/theme_tokens.go`.
- Adds release metadata integration with GitHub Releases, with a static Releases-page fallback when metadata cannot be loaded.
- No changes to SSH, vault, terminal, storage, packaging, or desktop runtime behavior.
- Documentation will need a short section describing how to preview, build, and deploy the homepage.
