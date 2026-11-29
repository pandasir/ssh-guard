import {
  detectPlatform,
  primaryActionFor,
  platformCopy,
} from "./lib/platform.mjs";
import {
  LATEST_RELEASE_PAGE,
  fetchLatestRelease,
  isTrustedReleaseUrl,
  resolveReleaseLinks,
} from "./lib/release.mjs";

const reduceMotionQuery = window.matchMedia("(prefers-reduced-motion: reduce)");
const command = "rm -rf /";

let detectedPlatform = detectPlatform({});
let platformOverride = "auto";
let latestRelease = null;
let latestLinks = {};
let releaseLoading = false;
let guardRunning = false;
let guardTimers = [];

const elements = {
  primaryDownloads: document.querySelectorAll("[data-primary-download]"),
  primaryLabels: document.querySelectorAll("[data-primary-label]"),
  platformNote: document.querySelector("[data-platform-note]"),
  platformSummary: document.querySelector("[data-platform-summary]"),
  platformBanner: document.querySelector("[data-platform-banner]"),
  platformSelect: document.querySelector("[data-platform-select]"),
  versionLabels: document.querySelectorAll("[data-version], [data-release-version]"),
  downloadLinks: document.querySelectorAll("[data-download-link]"),
  downloadCards: document.querySelectorAll("[data-download-card]"),
  recommendBadges: document.querySelectorAll("[data-recommend]"),
  releaseRetry: document.querySelector("[data-release-retry]"),
  releaseMeta: document.querySelector("[data-release-meta]"),
  guardDemo: document.querySelector("[data-guard-demo]"),
  guardScreen: document.querySelector("[data-guard-screen]"),
  guardCommand: document.querySelector("[data-guard-command]"),
  guardBanner: document.querySelector("[data-guard-banner]"),
  guardStatus: document.querySelector("[data-guard-status]"),
  guardRun: document.querySelector("[data-guard-run]"),
  guardReset: document.querySelector("[data-guard-reset]"),
  year: document.querySelector("[data-year]"),
};

function prefersReducedMotion() {
  return reduceMotionQuery.matches;
}

function setHref(element, href) {
  if (
    element &&
    isTrustedReleaseUrl(href) &&
    element.getAttribute("href") !== href
  ) {
    element.setAttribute("href", href);
  }
}

function updateVersionLabels(version) {
  for (const node of elements.versionLabels) {
    node.textContent = version;
  }
}

function applyDownloadLinks() {
  for (const link of elements.downloadLinks) {
    const kind = link.dataset.downloadLink;
    setHref(link, latestLinks[kind] || LATEST_RELEASE_PAGE);
  }
}

function applyPlatformState() {
  const copy = platformCopy(detectedPlatform, platformOverride);
  if (elements.platformSummary) elements.platformSummary.textContent = copy.summary;
  if (elements.platformNote) elements.platformNote.textContent = copy.note;
  if (elements.platformBanner) elements.platformBanner.textContent = copy.banner;

  const action = primaryActionFor(
    detectedPlatform,
    platformOverride,
    Boolean(latestRelease),
  );
  const primaryHref =
    action.kind && !action.useReleasePage
      ? latestLinks[action.kind] || LATEST_RELEASE_PAGE
      : LATEST_RELEASE_PAGE;

  for (const link of elements.primaryDownloads) {
    setHref(link, primaryHref);
  }
  for (const label of elements.primaryLabels) {
    label.textContent = action.label;
  }

  for (const card of elements.downloadCards) {
    card.dataset.recommended = String(card.dataset.downloadCard === action.kind);
  }
  for (const badge of elements.recommendBadges) {
    badge.hidden = badge.dataset.platformChoice !== action.kind;
  }
  if (elements.platformSelect) {
    elements.platformSelect.value = platformOverride;
  }
}

async function detectVisitorPlatform() {
  let architecture = "";
  let reportedPlatform = "";
  let mobile = false;

  const userAgentData = navigator.userAgentData;
  if (userAgentData) {
    reportedPlatform = userAgentData.platform || "";
    mobile = Boolean(userAgentData.mobile);
    if (typeof userAgentData.getHighEntropyValues === "function") {
      try {
        const values = await userAgentData.getHighEntropyValues(["architecture"]);
        architecture = values.architecture || "";
      } catch {
        architecture = "";
      }
    }
  }

  detectedPlatform = detectPlatform({
    userAgent: navigator.userAgent,
    platform: navigator.platform,
    architecture,
    maxTouchPoints: navigator.maxTouchPoints,
    mobile,
    userAgentData: { platform: reportedPlatform, mobile },
  });
  applyPlatformState();
}

async function loadLatestRelease() {
  if (releaseLoading) return;
  releaseLoading = true;
  if (elements.releaseRetry) {
    elements.releaseRetry.disabled = true;
    elements.releaseRetry.hidden = true;
  }

  const controller = new AbortController();
  const timeout = window.setTimeout(() => controller.abort(), 8000);

  try {
    latestRelease = await fetchLatestRelease(window.fetch, controller.signal);
    latestLinks = resolveReleaseLinks(latestRelease);
    updateVersionLabels(latestRelease.tagName);
    applyDownloadLinks();
    applyPlatformState();
    if (elements.releaseMeta) {
      elements.releaseMeta.removeAttribute("title");
    }
    if (elements.releaseRetry) {
      elements.releaseRetry.removeAttribute("title");
    }
  } catch {
    if (elements.releaseRetry) {
      elements.releaseRetry.hidden = false;
      elements.releaseRetry.title = "无法获取最新版本信息，重试不会影响现有下载链接";
    }
    if (elements.releaseMeta) {
      elements.releaseMeta.title = "无法获取最新版本信息；下载仍会前往 GitHub Releases。";
    }
  } finally {
    window.clearTimeout(timeout);
    releaseLoading = false;
    if (elements.releaseRetry) {
      elements.releaseRetry.disabled = false;
    }
  }
}

function clearGuardTimers() {
  for (const timer of guardTimers) {
    window.clearTimeout(timer);
  }
  guardTimers = [];
}

function resetGuardDemo() {
  clearGuardTimers();
  guardRunning = false;
  if (elements.guardCommand) elements.guardCommand.textContent = "";
  if (elements.guardBanner) elements.guardBanner.hidden = true;
  if (elements.guardStatus) elements.guardStatus.textContent = "";
  if (elements.guardScreen) elements.guardScreen.classList.remove("is-blocked");
  if (elements.guardRun) {
    elements.guardRun.disabled = false;
    elements.guardRun.textContent = "执行示例";
  }
}

function finishGuardDemo() {
  if (!elements.guardBanner || !elements.guardStatus) return;
  elements.guardBanner.hidden = false;
  elements.guardStatus.textContent = "已发送 Ctrl+C · 已记录 BLOCKED_CMD";
  elements.guardScreen?.classList.add("is-blocked");
  guardRunning = false;
  if (elements.guardRun) {
    elements.guardRun.disabled = false;
    elements.guardRun.textContent = "再次演示";
  }
}

function typeGuardCommand(index = 0) {
  if (!elements.guardCommand) return;
  if (prefersReducedMotion()) {
    elements.guardCommand.textContent = command;
    finishGuardDemo();
    return;
  }

  if (index <= command.length) {
    elements.guardCommand.textContent = command.slice(0, index);
    guardTimers.push(window.setTimeout(() => typeGuardCommand(index + 1), 58));
    return;
  }
  guardTimers.push(window.setTimeout(finishGuardDemo, 420));
}

function runGuardDemo() {
  if (guardRunning) return;
  resetGuardDemo();
  guardRunning = true;
  if (elements.guardRun) {
    elements.guardRun.disabled = true;
    elements.guardRun.textContent = "匹配中…";
  }
  typeGuardCommand(0);
}

function setupRevealAnimations() {
  const items = [...document.querySelectorAll("[data-reveal]")];
  if (!items.length) return;

  if (prefersReducedMotion() || !("IntersectionObserver" in window)) {
    for (const item of items) item.classList.add("is-visible");
    return;
  }

  const observer = new IntersectionObserver(
    (entries) => {
      for (const entry of entries) {
        if (!entry.isIntersecting) continue;
        entry.target.classList.add("is-visible");
        observer.unobserve(entry.target);
      }
    },
    { rootMargin: "0px 0px -10% 0px", threshold: 0.08 },
  );
  for (const item of items) observer.observe(item);

  reduceMotionQuery.addEventListener("change", (event) => {
    if (!event.matches) return;
    for (const item of items) item.classList.add("is-visible");
    observer.disconnect();
  });
}

function setupSectionNavigation() {
  if (!("IntersectionObserver" in window)) return;
  const links = [...document.querySelectorAll(".main-nav a")];
  const sections = links
    .map((link) => {
      const id = link.getAttribute("href")?.slice(1);
      return id ? document.getElementById(id) : null;
    })
    .filter(Boolean);
  if (!sections.length) return;

  const setCurrent = (id) => {
    for (const link of links) {
      if (link.getAttribute("href") === `#${id}`) {
        link.setAttribute("aria-current", "true");
      } else {
        link.removeAttribute("aria-current");
      }
    }
  };

  const observer = new IntersectionObserver(
    (entries) => {
      const visible = entries
        .filter((entry) => entry.isIntersecting)
        .sort((a, b) => b.intersectionRatio - a.intersectionRatio)[0];
      if (visible) setCurrent(visible.target.id);
    },
    { rootMargin: "-28% 0px -58% 0px", threshold: [0.01, 0.2, 0.5] },
  );
  for (const section of sections) observer.observe(section);
}

function setupFaqEscape() {
  document.addEventListener("keydown", (event) => {
    if (event.key !== "Escape") return;
    const openDetail = document.querySelector(".faq-list details[open]");
    if (!openDetail || !openDetail.contains(document.activeElement)) return;
    openDetail.open = false;
    openDetail.querySelector("summary")?.focus();
  });
}

function bindEvents() {
  elements.platformSelect?.addEventListener("change", (event) => {
    platformOverride = event.target.value;
    applyPlatformState();
  });
  elements.releaseRetry?.addEventListener("click", loadLatestRelease);
  elements.guardRun?.addEventListener("click", runGuardDemo);
  elements.guardReset?.addEventListener("click", resetGuardDemo);
}

function init() {
  if (elements.year) elements.year.textContent = String(new Date().getFullYear());
  bindEvents();
  setupRevealAnimations();
  setupSectionNavigation();
  setupFaqEscape();
  resetGuardDemo();
  applyPlatformState();

  detectVisitorPlatform();
  loadLatestRelease();
}

init();
