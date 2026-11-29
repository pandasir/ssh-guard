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

test("detects Intel Mac and marks it unsupported", () => {
  const platform = detectPlatform({
    userAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)",
    platform: "MacIntel",
    architecture: "x86",
  });
  assert.equal(platform.id, "macos-intel");
  assert.equal(platform.supported, false);
  assert.equal(platform.reason, "macos-intel");
});

test("does not guess a Mac architecture when only MacIntel is available", () => {
  const platform = detectPlatform({
    userAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)",
    platform: "MacIntel",
  });
  assert.equal(platform.id, "macos-unknown");
  assert.equal(platform.supported, false);
  assert.equal(platform.downloadKind, null);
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

test("detects Linux", () => {
  const platform = detectPlatform({
    userAgent: "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36",
    platform: "Linux x86_64",
  });
  assert.equal(platform.id, "linux");
  assert.equal(platform.supported, false);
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
  assert.deepEqual(primaryActionFor(mac, "auto", true), {
    kind: "macos",
    label: "下载 macOS 版",
    useReleasePage: false,
  });
  assert.deepEqual(primaryActionFor(mac, "windows-portable", true), {
    kind: "windows-portable",
    label: "下载 Windows 版",
    useReleasePage: false,
  });
  assert.deepEqual(primaryActionFor(mac, "auto", false), {
    kind: "macos",
    label: "下载 macOS 版",
    useReleasePage: true,
  });

  const unknown = detectPlatform({});
  assert.deepEqual(primaryActionFor(unknown, "auto", true), {
    kind: null,
    label: "查看全部版本",
    useReleasePage: true,
  });
});

test("provides plain platform-specific copy", () => {
  const linux = detectPlatform({
    userAgent: "Mozilla/5.0 (X11; Linux x86_64)",
    platform: "Linux x86_64",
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
