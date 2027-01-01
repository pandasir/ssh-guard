export const LATEST_RELEASE_API =
  "https://api.github.com/repos/pandasir/ssh-guard/releases/latest";
const RELEASE_SNAPSHOT = new URL("../latest-release.json", import.meta.url).href;
export const RELEASES_URL = "https://github.com/pandasir/ssh-guard/releases";
export const LATEST_RELEASE_PAGE = `${RELEASES_URL}/latest`;

const TRUSTED_RELEASE_ORIGIN = "https://github.com";
const TRUSTED_RELEASE_PATH_PREFIX = "/pandasir/ssh-guard/releases/";

export function isTrustedReleaseUrl(rawUrl) {
  if (typeof rawUrl !== "string" || !rawUrl.trim()) {
    return false;
  }
  try {
    const parsed = new URL(rawUrl);
    return (
      parsed.protocol === "https:" &&
      parsed.origin === TRUSTED_RELEASE_ORIGIN &&
      !parsed.username &&
      !parsed.password &&
      parsed.pathname.startsWith(TRUSTED_RELEASE_PATH_PREFIX)
    );
  } catch {
    return false;
  }
}

export const RELEASE_ASSET_NAMES = {
  macos: "SSH-Guard-macOS-arm64.dmg",
  "macos-intel": "SSH-Guard-macOS-amd64.dmg",
  "windows-installer": "SSH-Guard-Windows-amd64-installer.exe",
  "windows-portable": "SSH-Guard-Windows-amd64-portable.exe",
};

const SUFFIX_PATTERNS = {
  macos: /macos[-_. ]?arm64.*\.dmg$/i,
  "macos-intel": /macos[-_. ]?amd64\.dmg$/i,
  "windows-installer": /windows[-_. ]?(?:amd64|x64).*installer\.exe$/i,
  "windows-portable": /windows[-_. ]?(?:amd64|x64).*portable\.exe$/i,
};
const LINUX_TARGETS = ["linux-amd64", "linux-arm64", "linux-amd64-deb", "linux-arm64-deb"];

function linuxAssetName(tag, kind) {
  if (!tag) return null;
  const version = tag.slice(1);
  if (!kind.endsWith("-deb")) return `ssh-guard-${version}-${kind}.tar.gz`;

  // Match MyGo's debVersion. This name also appears in a copyable apt command.
  if (!/^[0-9][0-9A-Za-z.+-]*$/.test(version)) return null;
  const debVersion = version.replace("-", "~").replaceAll("-", ".").replaceAll("+", "~");
  const arch = kind.split("-")[1];
  return `ssh-guard_${debVersion}_${arch}.deb`;
}

export function normalizeRelease(input) {
  if (!input || typeof input !== "object") {
    throw new Error("Release metadata is not an object");
  }
  const tagName = typeof input.tag_name === "string" ? input.tag_name.trim() : "";
  const assets = Array.isArray(input.assets)
    ? input.assets.filter(
        (asset) =>
          asset &&
          typeof asset.name === "string" &&
          isTrustedReleaseUrl(asset.browser_download_url),
      )
    : [];
  if (!tagName) {
    throw new Error("Release metadata is missing tag_name");
  }
  return {
    tagName: tagName.startsWith("v") ? tagName : `v${tagName}`,
    pageUrl: isTrustedReleaseUrl(input.html_url)
      ? input.html_url
      : LATEST_RELEASE_PAGE,
    assets,
  };
}

export function selectReleaseAsset(release, kind) {
  const isLinux = LINUX_TARGETS.includes(kind);
  const isMac = kind === "macos" || kind === "macos-intel";
  const exactName = isLinux
    ? linuxAssetName(release?.tagName, kind)
    : RELEASE_ASSET_NAMES[kind];
  const suffix = SUFFIX_PATTERNS[kind];
  if (!exactName || (!isLinux && !suffix) || !release || !Array.isArray(release.assets)) {
    return null;
  }

  const validAssets = release.assets.filter((asset) => {
    if (!asset || typeof asset.name !== "string" || !isTrustedReleaseUrl(asset.browser_download_url)) {
      return false;
    }
    if (!isLinux && !isMac) return true;
    const path = new URL(asset.browser_download_url).pathname.replace(/\+|%2b/gi, "%2B");
    return path === `${TRUSTED_RELEASE_PATH_PREFIX}download/${encodeURIComponent(release.tagName)}/${encodeURIComponent(asset.name)}`;
  });

  const exact = validAssets.find((asset) => asset.name === exactName);
  if (exact || isLinux) return exact || null;

  return (
    validAssets.find((asset) => suffix.test(asset.name)) ||
    validAssets.find((asset) =>
      asset.name.toLowerCase().endsWith(exactName.toLowerCase()),
    ) ||
    null
  );
}

export function resolveReleaseLinks(release) {
  const links = {};
  for (const kind of [...Object.keys(RELEASE_ASSET_NAMES), ...LINUX_TARGETS]) {
    links[kind] = selectReleaseAsset(release, kind)?.browser_download_url || null;
  }
  return links;
}

async function fetchRelease(fetchImpl, url, signal) {
  const controller = new AbortController();
  const timeout = setTimeout(() => controller.abort(), 8000);
  try {
    const response = await fetchImpl(url, {
      headers: { Accept: url === LATEST_RELEASE_API ? "application/vnd.github+json" : "application/json" },
      signal: signal ? AbortSignal.any([signal, controller.signal]) : controller.signal,
    });
    if (!response?.ok) {
      throw new Error(`GitHub release lookup failed (${response?.status || "unknown"})`);
    }
    return normalizeRelease(await response.json());
  } finally {
    clearTimeout(timeout);
  }
}

export async function fetchLatestRelease(fetchImpl = globalThis.fetch, signal) {
  if (typeof fetchImpl !== "function") {
    throw new Error("Fetch is unavailable");
  }
  try {
    return await fetchRelease(fetchImpl, LATEST_RELEASE_API, signal);
  } catch (error) {
    if (signal?.aborted) throw error;
    return fetchRelease(fetchImpl, RELEASE_SNAPSHOT, signal);
  }
}

export function formatVersion(tagName) {
  const text = String(tagName || "").trim();
  if (!text) return "";
  return text.startsWith("v") ? text : `v${text}`;
}
