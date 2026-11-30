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
import {
  LOCALE_META,
  LOCALE_STORAGE_KEY,
  normalizeLocale,
  resolveLocale,
  t,
} from "./lib/i18n.mjs";

const reduceMotionQuery = window.matchMedia("(prefers-reduced-motion: reduce)");
const command = "rm -rf /";

let detectedPlatform = detectPlatform({});
let platformOverride = "auto";
let latestRelease = null;
let latestLinks = {};
let releaseLoading = false;
let releaseFailed = false;
let guardRunning = false;
let guardTimers = [];
let locale = "zh";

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
  languageSelect: document.querySelector("[data-language-select]"),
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

function readStoredLocale() {
  try {
    return window.localStorage.getItem(LOCALE_STORAGE_KEY) || "";
  } catch {
    return "";
  }
}

function storeLocale(nextLocale) {
  try {
    window.localStorage.setItem(LOCALE_STORAGE_KEY, nextLocale);
  } catch {
    // Language switching still works when storage is unavailable.
  }
}

function detectInitialLocale() {
  return resolveLocale({
    search: window.location.search,
    stored: readStoredLocale(),
    languages:
      navigator.languages?.length > 0
        ? navigator.languages
        : [navigator.language || ""],
  });
}

function updateLocaleUrl(nextLocale) {
  const url = new URL(window.location.href);
  if (nextLocale === "zh") {
    url.searchParams.delete("lang");
  } else {
    url.searchParams.set("lang", nextLocale);
  }
  window.history.replaceState(window.history.state, "", url);
}

function applyDocumentCopy() {
  const meta = LOCALE_META[locale];
  document.documentElement.lang = meta.htmlLang;
  document.documentElement.dataset.locale = locale;
  document.title = t(locale, "meta.title");

  const description = document.querySelector('meta[name="description"]');
  const ogTitle = document.querySelector('meta[property="og:title"]');
  const ogDescription = document.querySelector('meta[property="og:description"]');
  const ogLocale = document.querySelector('meta[property="og:locale"]');

  if (description) description.setAttribute("content", t(locale, "meta.description"));
  if (ogTitle) ogTitle.setAttribute("content", t(locale, "meta.ogTitle"));
  if (ogDescription) {
    ogDescription.setAttribute("content", t(locale, "meta.ogDescription"));
  }
  if (ogLocale) ogLocale.setAttribute("content", meta.ogLocale);
}

function applyTranslations() {
  for (const node of document.querySelectorAll("[data-i18n]")) {
    const key = node.getAttribute("data-i18n");
    if (key) node.textContent = t(locale, key);
  }
  for (const node of document.querySelectorAll("[data-i18n-html]")) {
    const key = node.getAttribute("data-i18n-html");
    if (key) node.innerHTML = t(locale, key);
  }
  for (const node of document.querySelectorAll("[data-i18n-aria-label]")) {
    const key = node.getAttribute("data-i18n-aria-label");
    if (key) node.setAttribute("aria-label", t(locale, key));
  }
  for (const node of document.querySelectorAll("[data-i18n-alt]")) {
    const key = node.getAttribute("data-i18n-alt");
    if (key) node.setAttribute("alt", t(locale, key));
  }
}

function applyReleaseErrorState() {
  if (elements.releaseRetry) {
    elements.releaseRetry.hidden = !releaseFailed;
    elements.releaseRetry.title = releaseFailed
      ? t(locale, "download.releaseErrorRetry")
      : "";
  }
  if (elements.releaseMeta) {
    if (releaseFailed) {
      elements.releaseMeta.title = t(locale, "download.releaseErrorMeta");
    } else {
      elements.releaseMeta.removeAttribute("title");
    }
  }
}

function applyLocale(nextLocale, { persist = false, updateUrl = false } = {}) {
  const normalized = normalizeLocale(nextLocale) || "zh";
  locale = normalized;
  if (persist) storeLocale(normalized);
  if (updateUrl) updateLocaleUrl(normalized);

  if (elements.languageSelect) elements.languageSelect.value = normalized;
  applyDocumentCopy();
  applyTranslations();
  applyDownloadLinks();
  applyPlatformState();
  applyReleaseErrorState();
  resetGuardDemo();
}

function setLocale(nextLocale) {
  const normalized = normalizeLocale(nextLocale);
  if (!normalized || normalized === locale) return;
  applyLocale(normalized, { persist: true, updateUrl: true });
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
    const available = latestLinks[kind];
    setHref(link, available || LATEST_RELEASE_PAGE);
    if (kind.startsWith("linux-")) {
      link.textContent = t(locale, available ? "download.downloadArchive" : "download.viewRelease");
    }
  }
}

function applyPlatformState() {
  const copy = platformCopy(detectedPlatform, platformOverride, locale, latestLinks);
  if (elements.platformSummary) elements.platformSummary.textContent = copy.summary;
  if (elements.platformNote) elements.platformNote.textContent = copy.note;
  if (elements.platformBanner) elements.platformBanner.textContent = copy.banner;

  const action = primaryActionFor(
    detectedPlatform,
    platformOverride,
    latestLinks,
    locale,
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
  let bitness = "";
  let reportedPlatform = "";
  let mobile = false;

  const userAgentData = navigator.userAgentData;
  if (userAgentData) {
    reportedPlatform = userAgentData.platform || "";
    mobile = Boolean(userAgentData.mobile);
    if (typeof userAgentData.getHighEntropyValues === "function") {
      try {
        const values = await userAgentData.getHighEntropyValues(["architecture", "bitness"]);
        architecture = values.architecture || "";
        bitness = values.bitness || "";
      } catch {
        architecture = "";
      }
    }
  }

  detectedPlatform = detectPlatform({
    userAgent: navigator.userAgent,
    platform: navigator.platform,
    architecture,
    bitness,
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
    releaseFailed = false;
    applyPlatformState();
    applyReleaseErrorState();
  } catch {
    releaseFailed = true;
    applyReleaseErrorState();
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
    elements.guardRun.textContent = t(locale, "security.guardRun");
  }
}

function finishGuardDemo() {
  if (!elements.guardBanner || !elements.guardStatus) return;
  elements.guardBanner.hidden = false;
  elements.guardStatus.textContent = t(locale, "security.guardStatusBlocked");
  elements.guardScreen?.classList.add("is-blocked");
  guardRunning = false;
  if (elements.guardRun) {
    elements.guardRun.disabled = false;
    elements.guardRun.textContent = t(locale, "security.guardRunAgain");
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
    elements.guardRun.textContent = t(locale, "security.guardStatusRunning");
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
  elements.languageSelect?.addEventListener("change", (event) => {
    setLocale(event.target.value);
  });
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
  locale = detectInitialLocale();
  bindEvents();
  applyLocale(locale);
  setupRevealAnimations();
  setupSectionNavigation();
  setupFaqEscape();

  detectVisitorPlatform();
  loadLatestRelease();
}

init();
