import { downloadKindForOverride } from "./platform.mjs";
import { selectReleaseAsset } from "./release.mjs";

/**
 * Package manager installation channels for the SSH-Guard homepage.
 * Toggle `live: true` on `winget` once the initial microsoft/winget-pkgs PR is merged.
 */
export const PACKAGE_MANAGERS = Object.freeze([
  Object.freeze({
    id: "homebrew",
    kind: "macos",
    label: "macOS · Homebrew",
    command: "brew install --cask pandasir/tap/ssh-guard",
    live: true,
  }),
  Object.freeze({
    id: "winget",
    kind: "windows-installer",
    label: "Windows · Winget",
    command: "winget install pandasir.SSH-Guard",
    live: false,
  }),
  Object.freeze({
    id: "scoop",
    kind: "windows-portable",
    label: "Windows · Scoop",
    command:
      "scoop bucket add pandasir https://github.com/pandasir/scoop-bucket\nscoop install pandasir/ssh-guard",
    live: true,
  }),
]);

export function liveInstallers(channels = PACKAGE_MANAGERS) {
  return channels.filter((channel) => Boolean(channel?.live));
}

export function installerOptions(platform, override, release, channels = PACKAGE_MANAGERS) {
  const kind = downloadKindForOverride(override) || platform?.downloadKind;
  const available = liveInstallers(channels);
  if (kind?.startsWith("linux-")) {
    const deb = selectReleaseAsset(release, `${kind}-deb`);
    if (deb) {
      available.push({
        id: "apt",
        kind,
        label: "Ubuntu · .deb",
        command: `sudo apt install ./${deb.name}`,
        live: true,
      });
    }
  }
  const channelKind = kind === "macos-intel" && selectReleaseAsset(release, kind) ? "macos" : kind;
  return { available, preferred: available.find((item) => item.kind === channelKind)?.id || "" };
}

export function getInstallerById(id, channels = PACKAGE_MANAGERS) {
  return liveInstallers(channels).find((item) => item.id === id) || null;
}
