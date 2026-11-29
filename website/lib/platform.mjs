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

export function primaryActionFor(platform, override = "auto", hasLatestRelease = true) {
  const overrideKind = downloadKindForOverride(override);
  const kind = overrideKind || platform.downloadKind;

  if (!kind) {
    return {
      kind: null,
      label: "查看全部版本",
      useReleasePage: true,
    };
  }

  return {
    kind,
    label: kind === "macos" ? "下载 macOS 版" : "下载 Windows 版",
    useReleasePage: !hasLatestRelease,
  };
}

export function platformCopy(platform, override = "auto") {
  if (downloadKindForOverride(override)) {
    return {
      summary:
        override === "macos"
          ? "手动选择：macOS Apple Silicon"
          : override === "windows-portable"
            ? "手动选择：Windows 绿色版"
            : "手动选择：Windows 安装版",
      note: "当前支持 macOS 13+ (Apple Silicon) 与 Windows 10 (1809+) / 11 (x64)",
      banner: "",
    };
  }

  switch (platform.reason) {
    case "linux":
      return {
        summary: "已识别：Linux（暂不支持）",
        note: "当前版本暂不支持 Linux 桌面端，可前往 GitHub Releases 查看全部产物。",
        banner: "当前版本暂不支持 Linux 桌面端，可前往 GitHub Releases 查看全部产物。",
      };
    case "macos-intel":
      return {
        summary: "已识别：Intel Mac（暂不支持）",
        note: "当前版本暂不支持 Intel Mac，可前往 GitHub Releases 查看全部产物。",
        banner: "当前版本暂不支持 Intel Mac，可前往 GitHub Releases 查看全部产物。",
      };
    case "macos-unknown":
      return {
        summary: "macOS：无法确认芯片架构",
        note: "无法确认 Mac 芯片架构，请选择 Apple Silicon 版本；Intel Mac 暂不支持。",
        banner: "无法确认这台 Mac 的芯片架构。请选择 Apple Silicon 版本；Intel Mac 暂不支持。",
      };
    case "windows-arm64":
      return {
        summary: "已识别：Windows ARM64（暂不支持）",
        note: "当前版本仅支持 Windows x64，可前往 GitHub Releases 查看全部产物。",
        banner: "当前版本仅支持 Windows x64，可前往 GitHub Releases 查看全部产物。",
      };
    case "mobile":
      return {
        summary: "已识别：移动设备",
        note: "请在 macOS 或 Windows 电脑上打开本页下载桌面端。",
        banner: "请在 macOS 或 Windows 电脑上打开本页下载桌面端。",
      };
    case "unknown":
      return {
        summary: "无法自动识别当前平台",
        note: "请选择下方对应平台下载，或前往 GitHub Releases 查看全部产物。",
        banner: "无法自动识别当前平台。请选择下方对应平台下载，或前往 GitHub Releases 查看全部产物。",
      };
    default:
      return {
        summary:
          platform.id === "macos-arm64"
            ? "已识别：macOS Apple Silicon"
            : "已识别：Windows x64",
        note: "当前支持 macOS 13+ (Apple Silicon) 与 Windows 10 (1809+) / 11 (x64)",
        banner: "",
      };
  }
}
