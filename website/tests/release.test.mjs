import test from "node:test";
import assert from "node:assert/strict";

import {
  fetchLatestRelease,
  formatVersion,
  normalizeRelease,
  resolveReleaseLinks,
  selectReleaseAsset,
} from "../lib/release.mjs";

const releasePayload = {
  tag_name: "v0.8.0",
  html_url: "https://github.com/pandasir/ssh-guard/releases/tag/v0.8.0",
  assets: [
    {
      name: "SSH-Guard-macOS-arm64.dmg",
      browser_download_url: "https://example.test/mac.dmg",
    },
    {
      name: "SSH-Guard-Windows-amd64-installer.exe",
      browser_download_url: "https://example.test/setup.exe",
    },
    {
      name: "SSH-Guard-Windows-amd64-portable.exe",
      browser_download_url: "https://example.test/portable.exe",
    },
    { name: "SHA256SUMS.txt", browser_download_url: "https://example.test/sums.txt" },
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
  assert.equal(selectReleaseAsset(release, "macos").browser_download_url, "https://example.test/mac.dmg");
  assert.equal(
    selectReleaseAsset(release, "windows-installer").browser_download_url,
    "https://example.test/setup.exe",
  );
  assert.equal(
    selectReleaseAsset(release, "windows-portable").browser_download_url,
    "https://example.test/portable.exe",
  );
});

test("falls back to suffix matching when release asset names are versioned", () => {
  const release = normalizeRelease({
    ...releasePayload,
    assets: [
      {
        name: "SSH-Guard-v0.8.0-macOS-arm64.dmg",
        browser_download_url: "https://example.test/versioned-mac.dmg",
      },
      {
        name: "SSH-Guard-v0.8.0-Windows-amd64-installer.exe",
        browser_download_url: "https://example.test/versioned-setup.exe",
      },
    ],
  });
  assert.equal(
    selectReleaseAsset(release, "macos").browser_download_url,
    "https://example.test/versioned-mac.dmg",
  );
  assert.equal(
    selectReleaseAsset(release, "windows-installer").browser_download_url,
    "https://example.test/versioned-setup.exe",
  );
});

test("returns null for missing assets and complete link maps", () => {
  const release = normalizeRelease({
    tag_name: "0.8.0",
    assets: [],
  });
  assert.equal(selectReleaseAsset(release, "macos"), null);
  assert.deepEqual(resolveReleaseLinks(release), {
    macos: null,
    "windows-installer": null,
    "windows-portable": null,
  });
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
