import test from "node:test";
import assert from "node:assert/strict";

import {
  PACKAGE_MANAGERS,
  installerOptions,
  getInstallerById,
  liveInstallers,
} from "../lib/installers.mjs";
import { detectPlatform } from "../lib/platform.mjs";
import { normalizeRelease } from "../lib/release.mjs";

const mac = detectPlatform({ platform: "MacIntel", architecture: "arm" });
const windows = detectPlatform({ platform: "Windows", architecture: "x86", bitness: "64" });

test("exposes only verified live package manager channels by default", () => {
  const live = liveInstallers();
  assert.deepEqual(
    live.map((item) => item.id),
    ["homebrew", "scoop"],
  );
  const winget = PACKAGE_MANAGERS.find((item) => item.id === "winget");
  assert.equal(winget?.live, false);
  assert.equal(winget?.command, "winget install pandasir.SSH-Guard");
});

test("matches the actual download, including manual switches and unavailable channels", () => {
  assert.equal(installerOptions(mac, "auto").preferred, "homebrew");
  assert.equal(installerOptions(windows, "auto").preferred, "");
  assert.equal(installerOptions(mac, "windows-installer").preferred, "");
  assert.equal(installerOptions(mac, "windows-portable").preferred, "scoop");
  assert.equal(installerOptions(windows, "macos").preferred, "homebrew");
  assert.equal(installerOptions(windows, "linux-arm64").preferred, "");
  assert.equal(installerOptions(mac, "auto", null, []).preferred, "");
});

test("prefers Homebrew for detected or selected Intel Macs only with a matching DMG", () => {
  const intel = detectPlatform({ platform: "MacIntel", architecture: "x86" });
  const release = normalizeRelease({ tag_name: "v1.8.0", assets: [] });
  const name = "SSH-Guard-macOS-amd64.dmg";
  const url = "https://github.com/pandasir/ssh-guard/releases/download/v1.8.0/" + name;
  release.assets.push({ name, browser_download_url: url.replace("amd64", "arm64") });
  assert.equal(installerOptions(intel, "auto", release).preferred, "");
  assert.equal(installerOptions(mac, "macos-intel", release).preferred, "");
  release.assets.push({ name, browser_download_url: url });
  assert.equal(installerOptions(intel, "auto", release).preferred, "homebrew");
  assert.equal(installerOptions(mac, "macos-intel", release).preferred, "homebrew");
  assert.equal(getInstallerById("homebrew").label, "macOS · Homebrew");
});

test("unsupported or undetected platforms leave commands available for manual selection", () => {
  for (const signals of [
    { platform: "MacIntel" },
    { userAgent: "Windows NT 10.0; ARM64" },
    { platform: "Linux riscv64" },
    { platform: "Linux" },
    { userAgent: "Android" },
    {},
  ]) {
    const { available, preferred } = installerOptions(detectPlatform(signals), "auto");
    assert.equal(preferred, "");
    assert.ok(getInstallerById("scoop", available));
  }
});

test("offers apt only for a matching verified Linux download", () => {
  const linux = detectPlatform({ platform: "Linux aarch64" });
  const name = "ssh-guard_1.8.0_arm64.deb";
  const url = `https://github.com/pandasir/ssh-guard/releases/download/v1.8.0/${name}`;
  const release = normalizeRelease({
    tag_name: "v1.8.0",
    assets: [{ name, browser_download_url: url }],
  });
  const { available, preferred } = installerOptions(linux, "auto", release);
  assert.equal(preferred, "apt");
  assert.equal(getInstallerById(preferred, available).command, `sudo apt install ./${name}`);
  assert.equal(installerOptions(mac, "linux-arm64", release).preferred, "apt");
  assert.equal(installerOptions(linux, "linux-amd64", release).preferred, "");
  assert.equal(installerOptions(linux, "auto", null).preferred, "");
  assert.equal(getInstallerById("apt", installerOptions(linux, "macos", release).available), null);
});

test("prefers winget for Windows installer once winget is enabled", () => {
  const withWingetLive = PACKAGE_MANAGERS.map((item) =>
    item.id === "winget" ? { ...item, live: true } : item,
  );
  assert.equal(installerOptions(windows, "auto", null, withWingetLive).preferred, "winget");
  assert.equal(installerOptions(mac, "windows-installer", null, withWingetLive).preferred, "winget");
  assert.equal(installerOptions(mac, "windows-portable", null, withWingetLive).preferred, "scoop");
});

test("unknown and disabled installers never resolve to an unrelated command", () => {
  assert.equal(getInstallerById("scoop")?.id, "scoop");
  assert.equal(getInstallerById("winget"), null);
  assert.equal(getInstallerById("unknown"), null);
});
