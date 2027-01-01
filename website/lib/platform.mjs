import { normalizeLocale, t } from "./i18n.mjs";

const MOBILE_PATTERN = /iPhone|iPad|iPod|Android|Mobile|Windows Phone/i;
const WINDOWS_PATTERN = /Windows/i;
const MAC_PATTERN = /Macintosh|Mac OS X|MacIntel|macOS/i;
const LINUX_PATTERN = /\bLinux\b/i;
const CHROMEOS_PATTERN = /\bCrOS\b|Chrome OS/i;

function normalizeArchitecture(value) {
  const arch = String(value || "").toLowerCase();
  if (!arch) return "unknown";
  if (/^(arm|arm64|aarch64)$/.test(arch)) return "arm64";
  if (/^(x86|x86_64|x64|amd64)$/.test(arch)) return "x64";
  return "unknown";
}

function linuxArchitecture(signals, userAgent, navigatorPlatform) {
  const family = String(signals.architecture || "").toLowerCase();
  const bitness = String(signals.bitness || "");
  if (bitness === "32" || /^(armv[5-8]l|i[3-6]86|riscv\w*|ppc\w*|s390\w*|loongarch\w*)$/.test(family)) {
    return "unsupported";
  }
  if (/^(arm64|aarch64)$/.test(family) || (family === "arm" && bitness === "64")) {
    return "arm64";
  }
  if (/^(x86_64|amd64|x64)$/.test(family) || (family === "x86" && bitness === "64")) {
    return "amd64";
  }
  if (family) return "unknown";

  const explicit = `${userAgent} ${navigatorPlatform}`;
  if (/\b(aarch64|arm64)\b/i.test(explicit)) return "arm64";
  if (/\b(i[3-6]86|armv\d+l|riscv\w*|ppc\w*|s390\w*|loongarch\w*)\b/i.test(explicit)) {
    return "unsupported";
  }
  // Chromium can report an invariant x86_64 User-Agent on Linux. Its
  // architecture and bitness client hints are needed for that signal.
  if (!/Chrom(?:e|ium)\//i.test(userAgent) && /\b(x86_64|amd64|x64)\b/i.test(explicit)) {
    return "amd64";
  }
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
    const explicit = `${userAgent} ${navigatorPlatform}`;
    const arm = architecture === "arm64" || /\b(arm64|aarch64)\b/i.test(explicit);
    const wow64 = signals.wow64 === true || /\bwow64\b/i.test(explicit);
    const x64Signal = architecture === "x64" || (
      !signals.architecture && /\b(x64|amd64|x86_64)\b/i.test(explicit)
    );
    const x64Host = wow64 || (x64Signal && Number(signals.bitness) !== 32);
    if (arm || !x64Host) {
      const reason = arm ? "windows-arm64" : "windows-unsupported";
      return {
        id: reason,
        os: "windows",
        architecture: arm ? "arm64" : "unknown",
        supported: false,
        downloadKind: null,
        reason,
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
    // Both Mac families may report "MacIntel". Use the architecture client hint.
    if (architecture !== "unknown" && Number(signals.bitness) !== 32) {
      const intel = architecture === "x64";
      return {
        id: intel ? "macos-intel" : "macos-arm64",
        os: "macos",
        architecture,
        supported: true,
        downloadKind: intel ? "macos-intel" : "macos",
        reason: "",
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

  if (
    (LINUX_PATTERN.test(userAgent) || /^Linux/i.test(reportedPlatform)) &&
    !CHROMEOS_PATTERN.test(`${userAgent} ${reportedPlatform}`)
  ) {
    const arch = linuxArchitecture(signals, userAgent, navigatorPlatform);
    const supported = arch === "amd64" || arch === "arm64";
    return {
      id: `linux-${arch}`,
      os: "linux",
      architecture: arch,
      supported,
      downloadKind: supported ? `linux-${arch}` : null,
      reason: supported ? "" : `linux-${arch}`,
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

const DOWNLOAD_LABELS = {
  macos: "platform.downloadMac",
  "macos-intel": "platform.downloadMacIntel",
  "windows-installer": "platform.downloadWindows",
  "windows-portable": "platform.downloadWindows",
  "linux-amd64": "platform.downloadLinuxAMD64",
  "linux-arm64": "platform.downloadLinuxARM64",
};

export function downloadKindForOverride(override) {
  return Object.hasOwn(DOWNLOAD_LABELS, override) ? override : null;
}

export function primaryActionFor(
  platform,
  override = "auto",
  links = {},
  locale = "zh",
) {
  const lang = normalizeLocale(locale) || "zh";
  const overrideKind = downloadKindForOverride(override);
  const kind = overrideKind || platform.downloadKind;
  const hasAsset = Boolean(links[kind]);

  if (!kind || (!hasAsset && (kind === "macos-intel" || kind.startsWith("linux-")))) {
    return {
      kind: null,
      label: t(lang, "platform.downloadAll"),
      useReleasePage: true,
    };
  }

  return {
    kind,
    label: t(lang, DOWNLOAD_LABELS[kind]),
    useReleasePage: !hasAsset,
  };
}

export function platformCopy(platform, override = "auto", locale = "zh", links = {}) {
  const lang = normalizeLocale(locale) || "zh";
  const tr = (key) => t(lang, key);
  const overrideKind = downloadKindForOverride(override);
  const kind = overrideKind || platform.downloadKind;
  if (kind === "macos-intel") {
    const missing = Object.hasOwn(links, kind) && !links[kind];
    const note = tr(missing ? "platform.macIntelMissing" : "platform.supportedNote");
    return {
      summary: tr(overrideKind ? "platform.overrideMacIntel" : "platform.macIntelSummary"),
      note,
      banner: missing ? note : "",
    };
  }
  if (kind?.startsWith("linux-")) {
    const note = tr(links[kind] ? "platform.linuxBaseline" : "platform.linuxMissing");
    return { summary: tr(kind === "linux-amd64" ? "platform.linuxAMD64" : "platform.linuxARM64"), note, banner: "" };
  }

  if (overrideKind) {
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
    case "linux-unknown":
      return {
        summary: tr("platform.linuxSummary"),
        note: tr("platform.linuxNote"),
        banner: tr("platform.linuxNote"),
      };
    case "linux-unsupported":
      return {
        summary: tr("platform.linuxSummary"),
        note: tr("platform.linuxUnsupported"),
        banner: tr("platform.linuxUnsupported"),
      };
    case "macos-unknown":
      return {
        summary: tr("platform.macUnknownSummary"),
        note: tr("platform.macUnknownNote"),
        banner: tr("platform.macUnknownNote"),
      };
    case "windows-arm64":
    case "windows-unsupported":
      return {
        summary: tr(platform.reason === "windows-arm64" ? "platform.windowsArmSummary" : "platform.windowsX64Only"),
        note: tr("platform.windowsX64Only"),
        banner: tr("platform.windowsX64Only"),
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
