import test from "node:test";
import assert from "node:assert/strict";

import {
  LATEST_RELEASE_PAGE,
  fetchLatestRelease,
  formatVersion,
  isTrustedReleaseUrl,
  normalizeRelease,
  resolveReleaseLinks,
  selectReleaseAsset,
} from "../lib/release.mjs";

const RELEASE_DOWNLOAD_BASE =
  "https://github.com/pandasir/ssh-guard/releases/download/v0.8.0";

const releasePayload = {
  tag_name: "v0.8.0",
  html_url: "https://github.com/pandasir/ssh-guard/releases/tag/v0.8.0",
  assets: [
    {
      name: "SSH-Guard-macOS-arm64.dmg",
      browser_download_url: `${RELEASE_DOWNLOAD_BASE}/SSH-Guard-macOS-arm64.dmg`,
    },
    {
      name: "SSH-Guard-Windows-amd64-installer.exe",
      browser_download_url: `${RELEASE_DOWNLOAD_BASE}/SSH-Guard-Windows-amd64-installer.exe`,
    },
    {
      name: "SSH-Guard-Windows-amd64-portable.exe",
      browser_download_url: `${RELEASE_DOWNLOAD_BASE}/SSH-Guard-Windows-amd64-portable.exe`,
    },
    {
      name: "SHA256SUMS.txt",
      browser_download_url: `${RELEASE_DOWNLOAD_BASE}/SHA256SUMS.txt`,
    },
  ],
};

test("normalizes valid release metadata", () => {
  const release = normalizeRelease(releasePayload);
  assert.equal(release.tagName, "v0.8.0");
  assert.equal(release.assets.length, 4);
  assert.equal(formatVersion("0.9.0"), "v0.9.0");
  assert.equal(formatVersion("v0.9.0"), "v0.9.0");
});

test("prefers exact release asset names", () => {
  const release = normalizeRelease(releasePayload);
  assert.equal(
    selectReleaseAsset(release, "macos").browser_download_url,
    `${RELEASE_DOWNLOAD_BASE}/SSH-Guard-macOS-arm64.dmg`,
  );
  assert.equal(
    selectReleaseAsset(release, "windows-installer").browser_download_url,
    `${RELEASE_DOWNLOAD_BASE}/SSH-Guard-Windows-amd64-installer.exe`,
  );
  assert.equal(
    selectReleaseAsset(release, "windows-portable").browser_download_url,
    `${RELEASE_DOWNLOAD_BASE}/SSH-Guard-Windows-amd64-portable.exe`,
  );
});

test("falls back to suffix matching when release asset names are versioned", () => {
  const release = normalizeRelease({
    ...releasePayload,
    assets: [
      {
        name: "SSH-Guard-v0.8.0-macOS-arm64.dmg",
        browser_download_url: `${RELEASE_DOWNLOAD_BASE}/SSH-Guard-v0.8.0-macOS-arm64.dmg`,
      },
      {
        name: "SSH-Guard-v0.8.0-Windows-amd64-installer.exe",
        browser_download_url: `${RELEASE_DOWNLOAD_BASE}/SSH-Guard-v0.8.0-Windows-amd64-installer.exe`,
      },
    ],
  });
  assert.equal(
    selectReleaseAsset(release, "macos").browser_download_url,
    `${RELEASE_DOWNLOAD_BASE}/SSH-Guard-v0.8.0-macOS-arm64.dmg`,
  );
  assert.equal(
    selectReleaseAsset(release, "windows-installer").browser_download_url,
    `${RELEASE_DOWNLOAD_BASE}/SSH-Guard-v0.8.0-Windows-amd64-installer.exe`,
  );
});

test("rejects untrusted release and asset URLs", () => {
  assert.equal(
    isTrustedReleaseUrl("https://github.com/pandasir/ssh-guard/releases/latest"),
    true,
  );
  assert.equal(isTrustedReleaseUrl("javascript:alert(1)"), false);
  assert.equal(
    isTrustedReleaseUrl("http://github.com/pandasir/ssh-guard/releases/latest"),
    false,
  );
  assert.equal(
    isTrustedReleaseUrl("https://evil.example/pandasir/ssh-guard/releases/download/v0.8.0/mac.dmg"),
    false,
  );
  assert.equal(
    isTrustedReleaseUrl("https://github.com/other/repo/releases/download/v0.8.0/mac.dmg"),
    false,
  );
  assert.equal(
    isTrustedReleaseUrl("https://github.com/pandasir/ssh-guard/releases/../../other/repo/evil.dmg"),
    false,
  );
  assert.equal(
    isTrustedReleaseUrl("https://user:pass@github.com/pandasir/ssh-guard/releases/latest"),
    false,
  );

  const untrustedRelease = {
    tag_name: "v0.8.0",
    html_url: "javascript:alert(1)",
    assets: [
      {
        name: "SSH-Guard-macOS-arm64.dmg",
        browser_download_url: "javascript:alert(1)",
      },
      {
        name: "SSH-Guard-Windows-amd64-installer.exe",
        browser_download_url: "https://evil.example/setup.exe",
      },
      {
        name: "SSH-Guard-Windows-amd64-portable.exe",
        browser_download_url: `${RELEASE_DOWNLOAD_BASE}/SSH-Guard-Windows-amd64-portable.exe`,
      },
    ],
  };

  const normalized = normalizeRelease(untrustedRelease);
  assert.equal(normalized.pageUrl, LATEST_RELEASE_PAGE);
  assert.equal(normalized.assets.length, 1);
  assert.deepEqual(resolveReleaseLinks(normalized), {
    macos: null,
    "macos-intel": null,
    "windows-installer": null,
    "windows-portable": `${RELEASE_DOWNLOAD_BASE}/SSH-Guard-Windows-amd64-portable.exe`,
    "linux-amd64": null,
    "linux-arm64": null,
    "linux-amd64-deb": null,
    "linux-arm64-deb": null,
  });

  // Also verify direct calls that bypass normalizeRelease
  assert.equal(selectReleaseAsset(untrustedRelease, "macos"), null);
  assert.equal(selectReleaseAsset(untrustedRelease, "windows-installer"), null);
});

test("returns null for missing assets and complete link maps", () => {
  const release = normalizeRelease({
    tag_name: "0.8.0",
    assets: [],
  });
  assert.equal(selectReleaseAsset(release, "macos"), null);
  assert.deepEqual(resolveReleaseLinks(release), {
    macos: null,
    "macos-intel": null,
    "windows-installer": null,
    "windows-portable": null,
    "linux-amd64": null,
    "linux-arm64": null,
    "linux-amd64-deb": null,
    "linux-arm64-deb": null,
  });
});

test("keeps Intel and Apple Silicon DMGs separate and verifies each release download path", () => {
  const release = normalizeRelease(releasePayload);
  const name = "SSH-Guard-macOS-amd64.dmg";
  const intel = RELEASE_DOWNLOAD_BASE + "/" + name;
  const apple = RELEASE_DOWNLOAD_BASE + "/SSH-Guard-macOS-arm64.dmg";
  assert.equal(resolveReleaseLinks(release)["macos-intel"], null);
  release.assets.push(
    { name, browser_download_url: apple },
    { name, browser_download_url: intel.replace("v0.8.0", "v0.7.0") },
  );
  assert.equal(resolveReleaseLinks(release)["macos-intel"], null);
  release.assets.push({ name, browser_download_url: intel });
  const links = resolveReleaseLinks(release);
  assert.equal(links.macos, apple);
  assert.equal(links["macos-intel"], intel);
});

test("selects an architecture-matched Linux archive from the current release only", () => {
  const amd64 = "ssh-guard-0.8.0-linux-amd64.tar.gz";
  const arm64 = "ssh-guard-0.8.0-linux-arm64.tar.gz";
  const release = normalizeRelease({
    ...releasePayload,
    assets: [
      { name: arm64, browser_download_url: `${RELEASE_DOWNLOAD_BASE.replace("0.8.0", "0.7.0")}/${arm64}` },
      { name: amd64, browser_download_url: `${RELEASE_DOWNLOAD_BASE}/${amd64}` },
    ],
  });
  assert.equal(resolveReleaseLinks(release)["linux-amd64"], `${RELEASE_DOWNLOAD_BASE}/${amd64}`);
  assert.equal(resolveReleaseLinks(release)["linux-arm64"], null);
  release.assets.push({ name: arm64, browser_download_url: `${RELEASE_DOWNLOAD_BASE}/${arm64}` });
  assert.equal(resolveReleaseLinks(release)["linux-arm64"], `${RELEASE_DOWNLOAD_BASE}/${arm64}`);
  assert.equal(resolveReleaseLinks(normalizeRelease(releasePayload))["linux-amd64"], null);
});

test("matches both optional .deb packages and preserves older Linux archives", () => {
  const base = RELEASE_DOWNLOAD_BASE.replace("0.8.0", "1.7.0");
  const release = normalizeRelease({ tag_name: "v1.7.0", assets: [] });
  for (const arch of ["amd64", "arm64"]) {
    const kind = `linux-${arch}`;
    const name = `ssh-guard-1.7.0-${kind}.tar.gz`;
    const url = `${base}/${name}`;
    release.assets.push({ name, browser_download_url: url });
    const links = resolveReleaseLinks(release);
    assert.equal(links[kind], url);
    assert.equal(links[`${kind}-deb`], null);
  }
  for (const arch of ["amd64", "arm64"]) {
    const name = `ssh-guard_1.7.0_${arch}.deb`;
    const url = `${base}/${name}`;
    release.assets.push({ name, browser_download_url: url });
    assert.equal(resolveReleaseLinks(release)[`linux-${arch}-deb`], url);
  }
});

test("matches MyGo prerelease naming and rejects .deb path, version and architecture mismatches", () => {
  const tag = "v1.8.0-rc-1+build.2";
  const name = "ssh-guard_1.8.0~rc.1~build.2_amd64.deb";
  const base = RELEASE_DOWNLOAD_BASE.replace("v0.8.0", encodeURIComponent(tag));
  const release = normalizeRelease({
    tag_name: tag,
    assets: [
      { name, browser_download_url: `${RELEASE_DOWNLOAD_BASE}/${name}` },
      { name, browser_download_url: `${base}/${name.replace("amd64", "arm64")}` },
      { name: "ssh-guard_1.7.0_amd64.deb", browser_download_url: `${base}/${name}` },
      { name, browser_download_url: `${base.replace("github.com", "example.org")}/${name}` },
    ],
  });
  assert.equal(selectReleaseAsset(release, "linux-amd64-deb"), null);
  release.assets.push({ name, browser_download_url: `${base}/${name}` });
  assert.equal(resolveReleaseLinks(release)["linux-amd64-deb"], `${base}/${name}`);
  assert.equal(selectReleaseAsset(release, "linux-arm64-deb"), null);
});

test("keeps shell metacharacters out of copyable .deb names", () => {
  const tag = "v1.8.0;foo";
  const name = "ssh-guard_1.8.0;foo_arm64.deb";
  const base = RELEASE_DOWNLOAD_BASE.replace("v0.8.0", encodeURIComponent(tag));
  const release = normalizeRelease({
    tag_name: tag,
    assets: [{ name, browser_download_url: `${base}/${encodeURIComponent(name)}` }],
  });
  assert.equal(selectReleaseAsset(release, "linux-arm64-deb"), null);
});

test("accepts literal and escaped plus signs only in the matching Linux release path", () => {
  const tag = "v1.8.0+build.2";
  const archive = "ssh-guard-1.8.0+build.2-linux-arm64.tar.gz";
  const deb = "ssh-guard_1.8.0~build.2_arm64.deb";
  for (const plus of ["+", "%2B", "%2b"]) {
    const base = RELEASE_DOWNLOAD_BASE.replace("v0.8.0", tag.replace("+", plus));
    const release = normalizeRelease({
      tag_name: tag,
      assets: [archive, deb].map((name) => ({
        name,
        browser_download_url: `${base}/${name.replace("+", plus)}`,
      })),
    });
    assert.equal(selectReleaseAsset(release, "linux-arm64")?.name, archive);
    assert.equal(selectReleaseAsset(release, "linux-arm64-deb")?.name, deb);
    release.tagName = "v1.8.0-build.2";
    assert.equal(selectReleaseAsset(release, "linux-arm64-deb"), null);
  }
});

test("rejects malformed release metadata", () => {
  assert.throws(() => normalizeRelease(null), /not an object/);
  assert.throws(() => normalizeRelease({ assets: [] }), /tag_name/);
  assert.throws(() => normalizeRelease("bad"), /not an object/);
});

test("fetches and normalizes the latest release", async () => {
  const release = await fetchLatestRelease(async (url, options) => {
    assert.match(url, /releases\/latest$/);
    assert.equal(options.headers.Accept, "application/vnd.github+json");
    return {
      ok: true,
      status: 200,
      json: async () => releasePayload,
    };
  });
  assert.equal(release.tagName, "v0.8.0");
});

test("surfaces rate-limit and network failures without leaking HTML", async () => {
  await assert.rejects(
    fetchLatestRelease(async () => ({ ok: false, status: 403 })),
    /403/,
  );
  await assert.rejects(
    fetchLatestRelease(async () => {
      throw new Error("network down");
    }),
    /network down/,
  );
  await assert.rejects(
    fetchLatestRelease(async () => ({
      ok: true,
      status: 200,
      json: async () => {
        throw new Error("invalid json");
      },
    })),
    /invalid json/,
  );
});
