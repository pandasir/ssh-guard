import test from "node:test";
import assert from "node:assert/strict";

import {
  PACKAGE_MANAGERS,
  defaultInstallerId,
  getInstallerById,
  liveInstallers,
} from "../lib/installers.mjs";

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

test("selects platform-appropriate default channel when winget is gated off", () => {
  assert.equal(defaultInstallerId({ os: "macos" }, "auto"), "homebrew");
  assert.equal(defaultInstallerId({ os: "windows" }, "auto"), "scoop");
  assert.equal(defaultInstallerId({ os: "linux" }, "auto"), "homebrew");
  assert.equal(defaultInstallerId({ os: "macos" }, "windows-installer"), "scoop");
  assert.equal(defaultInstallerId({ os: "macos" }, "windows-portable"), "scoop");
  assert.equal(defaultInstallerId({ os: "windows" }, "macos"), "homebrew");
});

test("prefers winget for Windows installer once winget is enabled", () => {
  const withWingetLive = PACKAGE_MANAGERS.map((item) =>
    item.id === "winget" ? { ...item, live: true } : item,
  );
  assert.equal(defaultInstallerId({ os: "windows" }, "auto", withWingetLive), "winget");
  assert.equal(
    defaultInstallerId({ os: "macos" }, "windows-installer", withWingetLive),
    "winget",
  );
  assert.equal(
    defaultInstallerId({ os: "macos" }, "windows-portable", withWingetLive),
    "scoop",
  );
});

test("getInstallerById falls back to the first live channel for non-live ids", () => {
  assert.equal(getInstallerById("scoop")?.id, "scoop");
  assert.equal(getInstallerById("winget")?.id, "homebrew");
  assert.equal(getInstallerById("unknown")?.id, "homebrew");
});
