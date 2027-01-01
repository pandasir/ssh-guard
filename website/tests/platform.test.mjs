import test from "node:test";
import assert from "node:assert/strict";

import {
  detectPlatform,
  downloadKindForOverride,
  primaryActionFor,
  platformCopy,
} from "../lib/platform.mjs";

test("detects Apple Silicon macOS with high-entropy architecture", () => {
  const platform = detectPlatform({
    userAgent:
      "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/140 Safari/537.36",
    platform: "MacIntel",
    architecture: "arm",
  });
  assert.equal(platform.id, "macos-arm64");
  assert.equal(platform.supported, true);
  assert.equal(platform.downloadKind, "macos");
});

test("selects the Intel DMG from macOS architecture hints and manual overrides", () => {
  const signals = { platform: "MacIntel", architecture: "x86" };
  const links = { macos: "arm64.dmg", "macos-intel": "amd64.dmg" };
  const action = { kind: "macos-intel", label: "下载 Intel Mac 版", useReleasePage: false };
  for (const architecture of ["x86", "x86_64", "x64", "amd64"]) {
    const platform = detectPlatform({ ...signals, architecture, bitness: "64" });
    assert.equal(platform.id, "macos-intel");
    assert.equal(platform.supported, true);
    assert.deepEqual(primaryActionFor(platform, "auto", links), action);
    assert.match(platformCopy(platform, "auto", "zh", links).summary, /Intel Mac/);
    assert.equal(platformCopy(platform, "auto", "zh", links).banner, "");
    assert.equal(primaryActionFor(platform, "macos", links).kind, "macos");
  }
  assert.equal(detectPlatform({ ...signals, bitness: "32" }).downloadKind, null);
  const apple = detectPlatform({ platform: "MacIntel", architecture: "arm" });
  assert.deepEqual(primaryActionFor(apple, "macos-intel", links), action);
  assert.match(platformCopy(apple, "macos-intel", "en", links).summary, /Intel Mac/);
});

test("offers Releases instead of an Apple Silicon DMG when the Intel DMG is missing", () => {
  const intel = detectPlatform({ platform: "MacIntel", architecture: "x86" });
  const links = { macos: "arm64.dmg", "macos-intel": null };
  for (const override of ["auto", "macos-intel"]) {
    assert.deepEqual(primaryActionFor(intel, override, links), {
      kind: null,
      label: "查看全部版本",
      useReleasePage: true,
    });
    assert.match(platformCopy(intel, override, "zh", links).banner, /Intel Mac.*GitHub Releases/);
  }
});

test("does not guess a Mac architecture when only MacIntel is available", () => {
  const platform = detectPlatform({
    userAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)",
    platform: "MacIntel",
  });
  assert.equal(platform.id, "macos-unknown");
  assert.equal(platform.supported, false);
  assert.equal(platform.downloadKind, null);
  assert.match(platformCopy(platform).banner, /Apple Silicon.*Intel/);
});

test("detects Windows x64", () => {
  const platform = detectPlatform({
    userAgent: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36",
    platform: "Win32",
    architecture: "x86",
  });
  assert.equal(platform.id, "windows-x64");
  assert.equal(platform.supported, true);
  assert.equal(platform.downloadKind, "windows-installer");
});

test("detects unsupported Windows ARM64", () => {
  const platform = detectPlatform({
    userAgent: "Mozilla/5.0 (Windows NT 10.0; Win64; ARM64)",
    platform: "Win32",
    architecture: "arm",
  });
  assert.equal(platform.id, "windows-arm64");
  assert.equal(platform.supported, false);
});

test("recognizes a 32-bit browser on a WOW64 host while respecting ARM64", () => {
  const browser = { platform: "Windows", architecture: "x86", bitness: "32" };
  const userAgent = "Mozilla/5.0 (Windows NT 10.0; WOW64)";
  assert.equal(detectPlatform({ ...browser, userAgent }).id, "windows-x64");
  assert.equal(detectPlatform({ ...browser, wow64: true }).id, "windows-x64");
  assert.equal(detectPlatform({ ...browser, wow64: true, architecture: "arm" }).id, "windows-arm64");
});

test("does not assume Windows x64 for absent or unsupported architecture signals", () => {
  for (const signals of [
    { userAgent: "Windows NT 10.0; Win64; ARM64" },
    { platform: "Windows", architecture: "x86", bitness: "32" },
    { platform: "Windows", architecture: "armv7l" },
    { platform: "Windows" },
  ]) {
    const platform = detectPlatform(signals);
    assert.equal(platform.downloadKind, null);
    assert.match(platformCopy(platform).banner, /Windows x64/);
    assert.equal(primaryActionFor(platform).useReleasePage, true);
  }
  assert.equal(detectPlatform({ userAgent: "Windows NT 10.0; Win64; x64" }).id, "windows-x64");
});

test("detects known and unknown Linux architectures without assuming amd64", () => {
  const amd64 = detectPlatform({
    userAgent: "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36",
    platform: "Linux x86_64",
  });
  assert.equal(amd64.downloadKind, "linux-amd64");
  assert.equal(amd64.supported, true);
  const arm64 = detectPlatform({ platform: "Linux", architecture: "arm", bitness: "64" });
  assert.equal(arm64.downloadKind, "linux-arm64");
  assert.equal(detectPlatform({ platform: "Linux aarch64" }).id, "linux-arm64");
  const unknown = detectPlatform({ platform: "Linux x86_64", userAgent: "Linux x86_64 Chrome/137.0.0.0" });
  assert.equal(unknown.id, "linux-unknown");
  assert.equal(unknown.downloadKind, null);
  assert.equal(detectPlatform({ platform: "Linux riscv64" }).id, "linux-unsupported");
  assert.equal(detectPlatform({ platform: "Linux", architecture: "x86", bitness: "32" }).supported, false);
  assert.equal(detectPlatform({ platform: "Linux", userAgent: "X11; CrOS x86_64" }).os, "unknown");
});

test("detects mobile browsers and touch-enabled iPad", () => {
  const iphone = detectPlatform({
    userAgent: "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X)",
    platform: "iPhone",
  });
  const ipad = detectPlatform({
    userAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)",
    platform: "MacIntel",
    maxTouchPoints: 5,
  });
  assert.equal(iphone.id, "mobile");
  assert.equal(ipad.id, "mobile");
});

test("returns unknown for insufficient signals", () => {
  const platform = detectPlatform({});
  assert.equal(platform.id, "unknown");
  assert.equal(platform.supported, false);
});

test("maps manual overrides and primary actions", () => {
  assert.equal(downloadKindForOverride("windows-portable"), "windows-portable");
  assert.equal(downloadKindForOverride("auto"), null);

  const mac = detectPlatform({
    userAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)",
    platform: "MacIntel",
    architecture: "arm",
  });
  const links = { macos: "example", "windows-portable": "example", "linux-arm64": "example" };
  assert.deepEqual(primaryActionFor(mac, "auto", links), {
    kind: "macos",
    label: "下载 macOS 版",
    useReleasePage: false,
  });
  assert.deepEqual(primaryActionFor(mac, "windows-portable", links), {
    kind: "windows-portable",
    label: "下载 Windows 版",
    useReleasePage: false,
  });
  assert.deepEqual(primaryActionFor(mac, "auto"), {
    kind: "macos",
    label: "下载 macOS 版",
    useReleasePage: true,
  });

  const unknown = detectPlatform({});
  assert.deepEqual(primaryActionFor(unknown, "auto", links), {
    kind: null,
    label: "查看全部版本",
    useReleasePage: true,
  });
  const arm = detectPlatform({ platform: "Linux aarch64" });
  assert.deepEqual(primaryActionFor(arm, "auto", links), {
    kind: "linux-arm64",
    label: "下载 Linux arm64 版",
    useReleasePage: false,
  });
  for (const unavailable of [{}, { "linux-amd64": "example" }]) {
    assert.deepEqual(primaryActionFor(arm, "auto", unavailable), {
      kind: null,
      label: "查看全部版本",
      useReleasePage: true,
    });
  }
  assert.equal(primaryActionFor(detectPlatform({ platform: "Linux" }), "linux-arm64", links).kind, "linux-arm64");
});

test("provides plain platform-specific copy", () => {
  const linux = detectPlatform({
    userAgent: "Mozilla/5.0 (X11; Linux)",
    platform: "Linux",
  });
  assert.match(platformCopy(linux).banner, /Linux/);
  assert.match(platformCopy(linux).note, /GitHub Releases/);

  const mac = detectPlatform({
    userAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)",
    platform: "MacIntel",
    architecture: "arm",
  });
  assert.equal(platformCopy(mac).banner, "");
  assert.match(platformCopy(mac, "windows-portable").summary, /Windows 绿色版/);
});
