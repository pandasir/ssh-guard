import { normalizeLocale, t } from "./i18n.mjs";

const MOBILE_PATTERN = /iPhone|iPad|iPod|Android|Mobile|Windows Phone/i;
const WINDOWS_PATTERN = /Windows/i;
const MAC_PATTERN = /Macintosh|Mac OS X|MacIntel|macOS/i;
const LINUX_PATTERN = /Linux|X11|CrOS/i;

function normalizeArchitecture(value) {
  const arch = String(value || "").toLowerCase();
  if (!arch) return "unknown";
  if (arch.includes("arm") || arch.includes("aarch64")) return "arm64";
  if (arch.includes("x86") || arch.includes("x64") || arch.includes("amd64")) return "x64";
  return "unknown";
}

/**
 * Detect the visitor's desktop platform from browser signals.
 * Accepts a plain object so the behavior can be tested without a DOM.
 */
export function detectPlatform(signals = {}) {
  const userAgent = String(signals.userAgent || "");
  const navigatorPlatform = String(signals.platform || "");
  const userAgentData = signals.userAgentData || {};
  const reportedPlatform = String(userAgentData.platform || navigatorPlatform || "");
  const architecture = normalizeArchitecture(signals.architecture);
  const maxTouchPoints = Number(signals.maxTouchPoints || 0);
  const isMobile =
    Boolean(userAgentData.mobile || signals.mobile) ||
    MOBILE_PATTERN.test(userAgent) ||
    (reportedPlatform === "MacIntel" && maxTouchPoints > 1);

  if (isMobile) {
    return {
      id: "mobile",
      os: "mobile",
      architecture: "unknown",
      supported: false,
      downloadKind: null,
      reason: "mobile",
    };
  }

  if (WINDOWS_PATTERN.test(userAgent) || /^Windows/i.test(reportedPlatform)) {
    if (architecture === "arm64") {
      return {
        id: "windows-arm64",
        os: "windows",
        architecture: "arm64",
        supported: false,
        downloadKind: null,
        reason: "windows-arm64",
      };
    }
    return {
      id: "windows-x64",
      os: "windows",
      architecture: "x64",
      supported: true,
      downloadKind: "windows-installer",
      reason: "",
    };
  }

  if (MAC_PATTERN.test(userAgent) || /^Mac/i.test(reportedPlatform)) {
    if (architecture === "arm64") {
      return {
        id: "macos-arm64",
        os: "macos",
        architecture: "arm64",
        supported: true,
        downloadKind: "macos",
        reason: "",
      };
    }
    if (architecture === "x64") {
      return {
        id: "macos-intel",
        os: "macos",
        architecture: "x64",
        supported: false,
        downloadKind: null,
        reason: "macos-intel",
      };
    }
    return {
      id: "macos-unknown",
      os: "macos",
      architecture: "unknown",
      supported: false,
      downloadKind: null,
      reason: "macos-unknown",
    };
  }

  if (LINUX_PATTERN.test(userAgent) || /^Linux|^CrOS/i.test(reportedPlatform)) {
    return {
      id: "linux",
      os: "linux",
      architecture: architecture === "unknown" ? "x64" : architecture,
      supported: false,
      downloadKind: null,
      reason: "linux",
    };
  }

  return {
    id: "unknown",
    os: "unknown",
    architecture: "unknown",
    supported: false,
    downloadKind: null,
    reason: "unknown",
  };
}

export function downloadKindForOverride(override) {
  if (override === "macos" || override === "windows-installer" || override === "windows-portable") {
    return override;
  }
  return null;
}

export function primaryActionFor(
  platform,
  override = "auto",
  hasLatestRelease = true,
  locale = "zh",
) {
  const lang = normalizeLocale(locale) || "zh";
  const overrideKind = downloadKindForOverride(override);
  const kind = overrideKind || platform.downloadKind;

  if (!kind) {
    return {
      kind: null,
      label: t(lang, "platform.downloadAll"),
      useReleasePage: true,
    };
  }

  return {
    kind,
    label: t(
      lang,
      kind === "macos" ? "platform.downloadMac" : "platform.downloadWindows",
    ),
    useReleasePage: !hasLatestRelease,
  };
}

export function platformCopy(platform, override = "auto", locale = "zh") {
  const lang = normalizeLocale(locale) || "zh";
  const tr = (key) => t(lang, key);

  if (downloadKindForOverride(override)) {
    return {
      summary:
        override === "macos"
          ? tr("platform.overrideMac")
          : override === "windows-portable"
            ? tr("platform.overrideWindowsPortable")
            : tr("platform.overrideWindowsInstaller"),
      note: tr("platform.supportedNote"),
      banner: "",
    };
  }

  switch (platform.reason) {
    case "linux":
      return {
        summary: tr("platform.linuxSummary"),
        note: tr("platform.linuxNote"),
        banner: tr("platform.linuxNote"),
      };
    case "macos-intel":
      return {
        summary: tr("platform.macIntelSummary"),
        note: tr("platform.macIntelNote"),
        banner: tr("platform.macIntelNote"),
      };
    case "macos-unknown":
      return {
        summary: tr("platform.macUnknownSummary"),
        note: tr("platform.macUnknownNote"),
        banner: tr("platform.macUnknownNote"),
      };
    case "windows-arm64":
      return {
        summary: tr("platform.windowsArmSummary"),
        note: tr("platform.windowsArmNote"),
        banner: tr("platform.windowsArmNote"),
      };
    case "mobile":
      return {
        summary: tr("platform.mobileSummary"),
        note: tr("platform.mobileNote"),
        banner: tr("platform.mobileNote"),
      };
    case "unknown":
      return {
        summary: tr("platform.unknownSummary"),
        note: tr("platform.unknownNote"),
        banner: tr("platform.unknownNote"),
      };
    default:
      return {
        summary:
          platform.id === "macos-arm64"
            ? tr("platform.macArmSummary")
            : tr("platform.windowsX64Summary"),
        note: tr("platform.supportedNote"),
        banner: "",
      };
  }
}
