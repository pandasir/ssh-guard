/**
 * Package manager installation channels for the SSH-Guard homepage.
 * Toggle `live: true` on `winget` once the initial microsoft/winget-pkgs PR is merged.
 */
export const PACKAGE_MANAGERS = Object.freeze([
  Object.freeze({
    id: "homebrew",
    os: "macos",
    label: "macOS · Homebrew",
    command: "brew install --cask pandasir/tap/ssh-guard",
    live: true,
  }),
  Object.freeze({
    id: "winget",
    os: "windows",
    label: "Windows · Winget",
    command: "winget install pandasir.SSH-Guard",
    live: false,
  }),
  Object.freeze({
    id: "scoop",
    os: "windows",
    label: "Windows · Scoop",
    command:
      "scoop bucket add pandasir https://github.com/pandasir/scoop-bucket\nscoop install pandasir/ssh-guard",
    live: true,
  }),
]);

export function liveInstallers(channels = PACKAGE_MANAGERS) {
  return channels.filter((channel) => Boolean(channel?.live));
}

export function defaultInstallerId(
  platform = {},
  override = "auto",
  channels = PACKAGE_MANAGERS,
) {
  const available = liveInstallers(channels);
  if (!available.length) return "";

  const findById = (id) => available.find((item) => item.id === id)?.id || "";
  const findByOS = (os) => available.find((item) => item.os === os)?.id || "";

  if (override === "macos") {
    return findByOS("macos") || available[0].id;
  }
  if (override === "windows-installer") {
    return findById("winget") || findByOS("windows") || available[0].id;
  }
  if (override === "windows-portable") {
    return findById("scoop") || findByOS("windows") || available[0].id;
  }

  if (platform?.os === "windows") {
    return findByOS("windows") || available[0].id;
  }
  if (platform?.os === "macos") {
    return findByOS("macos") || available[0].id;
  }

  return available[0].id;
}

export function getInstallerById(id, channels = PACKAGE_MANAGERS) {
  const available = liveInstallers(channels);
  return available.find((item) => item.id === id) || available[0] || null;
}
