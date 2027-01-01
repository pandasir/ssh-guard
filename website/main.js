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
  initialLocaleForPath,
  localePath,
  normalizeLocale,
  t,
} from "./lib/i18n.mjs";
import {
  installerOptions,
  getInstallerById,
} from "./lib/installers.mjs";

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
let cliInstallers = [];
// null follows the platform default. An archive download clears the selection.
let manualInstaller = null;
let cliCopyTimers = new Map();

const elements = {
  primaryDownloads: document.querySelectorAll("[data-primary-download]"),
  primaryLabels: document.querySelectorAll("[data-primary-label]"),
  platformBanner: document.querySelector("[data-platform-banner]"),
  platformSelect: document.querySelector("[data-platform-select]"),
  versionLabels: document.querySelectorAll("[data-version], [data-release-version]"),
  downloadLinks: document.querySelectorAll("[data-download-link]"),
  downloadCards: document.querySelectorAll("[data-download-card]"),
  debNote: document.querySelector("[data-deb-note]"),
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
  cliTabs: document.querySelector("[data-cli-tabs]"),
  cliPanels: document.querySelector("[data-cli-panels]"),
  cliStatus: document.querySelector("[data-cli-status]"),
  year: document.querySelector("[data-year]"),
};

function prefersReducedMotion() {
  return reduceMotionQuery.matches;
}

function siteBasePath() {
  const stripped = window.location.pathname.replace(/\/(?:en|ja|ko)\/?$/, "/");
  return stripped.endsWith("/") ? stripped : `${stripped}/`;
}

function localeHref(nextLocale) {
  return `${localePath(nextLocale, siteBasePath())}${window.location.hash}`;
}

function redirectLegacyLangParam() {
  const legacy = normalizeLocale(
    new URLSearchParams(window.location.search).get("lang"),
  );
  if (!legacy || legacy === locale) return false;
  window.location.replace(localeHref(legacy));
  return true;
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

function applyLocale(nextLocale) {
  const normalized = normalizeLocale(nextLocale) || "zh";
  locale = normalized;

  if (elements.languageSelect) elements.languageSelect.value = normalized;
  applyDocumentCopy();
  applyTranslations();
  applyDownloadLinks();
  applyPlatformState();
  applyReleaseErrorState();
  renderCliInstallerLabels();
  finishGuardDemo();
}

function setLocale(nextLocale) {
  const normalized = normalizeLocale(nextLocale);
  if (!normalized || normalized === locale) return;
  window.location.assign(localeHref(normalized));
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
  elements.debNote.hidden = !latestLinks["linux-amd64-deb"] && !latestLinks["linux-arm64-deb"];
  for (const link of elements.downloadLinks) {
    const kind = link.dataset.downloadLink;
    const available = latestLinks[kind];
    if (kind.endsWith("-deb")) {
      link.hidden = !available;
      if (!available) {
        link.removeAttribute("href");
        continue;
      }
    }
    setHref(link, available || LATEST_RELEASE_PAGE);
    link.classList.toggle("direct-download", Boolean(available));
    link.querySelector("use").setAttribute("href", available ? "#download-icon" : "#arrow");
    const action = available ? link.dataset.downloadAction : "download.viewRelease";
    link.querySelector("[data-action]").textContent = t(locale, action);
  }
}

function applyPlatformState() {
  const copy = platformCopy(detectedPlatform, platformOverride, locale, latestLinks);
  elements.platformBanner.textContent = copy.banner;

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

  const manualWindows = platformOverride.startsWith("windows-");
  elements.platformSelect.value = platformOverride;
  elements.platformSelect.title = copy.summary;
  for (const link of elements.primaryDownloads) {
    setHref(link, primaryHref);
    link.dataset.primaryDownload = action.kind || "";
    link.title = copy.note;
  }
  for (const label of elements.primaryLabels) {
    label.textContent = manualWindows
      ? elements.platformSelect.selectedOptions[0].textContent
      : action.label;
  }

  for (const card of elements.downloadCards) {
    card.dataset.recommended = String(card.dataset.downloadCard === action.kind);
  }
  for (const badge of elements.recommendBadges) {
    badge.hidden = badge.dataset.platformChoice !== action.kind;
  }
  syncCliInstallerSelection();
}

function renderCliInstallers(channels) {
  // Keep existing controls focused if a matching .deb arrives after detection.
  for (const previous of cliInstallers) {
    const current = getInstallerById(previous.id, channels);
    if (current?.command === previous.command) continue;
    document.getElementById(`cli-tab-${previous.id}`).remove();
    document.getElementById(`cli-panel-${previous.id}`).remove();
  }
  for (const channel of channels) {
    if (document.getElementById(`cli-tab-${channel.id}`)) continue;
    const tab = document.createElement("button");
    tab.className = "cli-install-tab";
    tab.type = "button";
    tab.id = `cli-tab-${channel.id}`;
    tab.setAttribute("aria-controls", `cli-panel-${channel.id}`);
    tab.setAttribute("aria-pressed", "false");
    tab.dataset.cliTab = channel.id;
    tab.textContent = channel.label;
    elements.cliTabs.appendChild(tab);

    const panel = document.createElement("div");
    panel.className = "cli-install-panel";
    panel.setAttribute("role", "region");
    panel.id = `cli-panel-${channel.id}`;
    panel.setAttribute("aria-labelledby", tab.id);
    panel.dataset.cliPanel = channel.id;
    panel.hidden = true;

    const pre = document.createElement("pre");
    pre.className = "cli-install-code";
    const code = document.createElement("code");
    code.textContent = channel.command;
    pre.appendChild(code);

    const copyBtn = document.createElement("button");
    copyBtn.className = "cli-install-copy";
    copyBtn.type = "button";
    copyBtn.dataset.cliCopy = channel.id;
    copyBtn.textContent = t(locale, "download.cliCopy");

    panel.append(pre, copyBtn);
    elements.cliPanels.appendChild(panel);
  }
  cliInstallers = channels;
}

function renderCliInstallerLabels() {
  if (!elements.cliPanels) return;
  for (const btn of elements.cliPanels.querySelectorAll("[data-cli-copy]")) {
    const isCopied = btn.dataset.copied === "true";
    btn.textContent = t(locale, isCopied ? "download.cliCopied" : "download.cliCopy");
  }
}

function selectCliInstaller(id) {
  for (const tab of elements.cliTabs.querySelectorAll("[data-cli-tab]")) {
    tab.setAttribute("aria-pressed", String(tab.dataset.cliTab === id));
  }
  for (const panel of elements.cliPanels.querySelectorAll("[data-cli-panel]")) {
    panel.hidden = panel.dataset.cliPanel !== id;
  }
}

function syncCliInstallerSelection() {
  const { available, preferred } = installerOptions(detectedPlatform, platformOverride, latestRelease);
  renderCliInstallers(available);
  selectCliInstaller(manualInstaller ?? preferred);
}

async function copyTextToClipboard(text) {
  if (navigator.clipboard?.writeText) {
    await navigator.clipboard.writeText(text);
    return;
  }
  const textarea = document.createElement("textarea");
  textarea.value = text;
  textarea.setAttribute("readonly", "");
  textarea.style.position = "fixed";
  textarea.style.opacity = "0";
  document.body.appendChild(textarea);
  textarea.select();
  const ok = document.execCommand("copy");
  document.body.removeChild(textarea);
  if (!ok) throw new Error("Clipboard copy unavailable");
}

async function handleCliCopy(button) {
  const installer = getInstallerById(button.dataset.cliCopy, cliInstallers);
  if (!installer) return;

  const existingTimer = cliCopyTimers.get(button);
  if (existingTimer) window.clearTimeout(existingTimer);

  try {
    await copyTextToClipboard(installer.command);
    button.dataset.copied = "true";
    button.textContent = t(locale, "download.cliCopied");
    if (elements.cliStatus) {
      elements.cliStatus.textContent = t(locale, "download.cliCopied");
    }
  } catch {
    button.dataset.copied = "false";
    button.textContent = t(locale, "download.cliCopyFailed");
    if (elements.cliStatus) {
      elements.cliStatus.textContent = t(locale, "download.cliCopyFailed");
    }
  }

  const timer = window.setTimeout(() => {
    delete button.dataset.copied;
    button.textContent = t(locale, "download.cliCopy");
    cliCopyTimers.delete(button);
  }, 1800);
  cliCopyTimers.set(button, timer);
}

async function detectVisitorPlatform() {
  let architecture = "";
  let bitness = "";
  let wow64 = false;
  let reportedPlatform = "";
  let mobile = false;

  const userAgentData = navigator.userAgentData;
  if (userAgentData) {
    reportedPlatform = userAgentData.platform || "";
    mobile = Boolean(userAgentData.mobile);
    if (typeof userAgentData.getHighEntropyValues === "function") {
      try {
        const values = await userAgentData.getHighEntropyValues(["architecture", "bitness", "wow64"]);
        architecture = values.architecture || "";
        bitness = values.bitness || "";
        wow64 = values.wow64 === true;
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
    wow64,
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
  elements.guardCommand.textContent = command;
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

function setupSectionNavigation() {
  const header = document.querySelector("[data-header]");
  const toggle = header.querySelector("[data-nav-toggle]");
  const nav = header.querySelector(".main-nav");
  const links = [...nav.querySelectorAll("a")];
  const sections = links.map((link) => document.querySelector(link.hash));
  let currentLink;

  function updateSection() {
    header.classList.toggle("is-scrolled", window.scrollY > 10);
    const atBottom = window.scrollY + window.innerHeight >= document.documentElement.scrollHeight - 1;
    const marker = Math.max(header.offsetHeight + 20, window.innerHeight * 0.34);
    let active = links[0];
    for (const [index, section] of sections.entries()) {
      if (atBottom || section.getBoundingClientRect().top <= marker) active = links[index];
    }
    if (active === currentLink) return;
    currentLink?.removeAttribute("aria-current");
    active.setAttribute("aria-current", "location");
    currentLink = active;
  }

  const menuOpen = () => toggle.getAttribute("aria-expanded") === "true";
  const closeMenu = () => toggle.setAttribute("aria-expanded", "false");
  toggle.addEventListener("click", () => {
    toggle.setAttribute("aria-expanded", String(!menuOpen()));
  });
  document.addEventListener("click", (event) => {
    if (menuOpen() && !toggle.contains(event.target)) closeMenu();
  });
  header.addEventListener("focusout", (event) => {
    if (!header.contains(event.relatedTarget)) closeMenu();
  });
  header.addEventListener("keydown", (event) => {
    if (event.key === "Escape" && menuOpen()) {
      closeMenu();
      toggle.focus();
    }
  });
  window.matchMedia("(max-width: 930px)").addEventListener("change", closeMenu);
  window.addEventListener("scroll", updateSection, { passive: true });
  window.addEventListener("resize", updateSection);
  updateSection();
}

function setupShowcases() {
  const desktop = window.matchMedia("(min-width: 741px)");
  const demo = elements.guardDemo.closest("details");
  for (const group of document.querySelectorAll("[data-showcase]")) {
    const items = [...group.querySelectorAll("details")];
    function selectItem(selected) {
      for (const item of items) item.open = item === selected;
    }

    // Keep one preview in the side column. Inline previews can collapse on mobile.
    function syncSelection() {
      if (desktop.matches && !items.some((item) => item.open)) items[0].open = true;
      for (const item of items) {
        const summary = item.querySelector("summary");
        if (desktop.matches && item.open) summary.setAttribute("aria-disabled", "true");
        else summary.removeAttribute("aria-disabled");
      }
    }
    group.addEventListener("click", (event) => {
      const summary = event.target.closest("summary");
      if (!summary) return;
      event.preventDefault();
      const selected = summary.parentElement;
      selectItem(selected.open && !desktop.matches ? null : selected);
      if (!desktop.matches) {
        summary.scrollIntoView({ block: "nearest", behavior: "instant" });
      }
    });
    group.addEventListener("toggle", syncSelection, true);
    desktop.addEventListener("change", syncSelection);
    syncSelection();

    if (group.contains(demo)) {
      document.querySelector("[data-show-demo]").addEventListener("click", (event) => {
        if (event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
        selectItem(demo);
        runGuardDemo();
      });
    }
  }
}

function setupLightbox() {
  const dialog = document.querySelector("[data-lightbox]");
  if (!dialog?.showModal) return;
  const body = dialog.querySelector(".lightbox-body");
  const zoom = dialog.querySelector(".lightbox-zoom");
  for (const preview of document.querySelectorAll("[data-preview]")) {
    preview.setAttribute("aria-haspopup", "dialog");
    preview.addEventListener("click", (event) => {
      if (event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
      event.preventDefault();
      const image = preview.querySelector("img").cloneNode();
      image.loading = "eager";
      zoom.replaceChildren(image);
      // WebKit does not always focus links activated with a pointer.
      preview.focus({ preventScroll: true });
      dialog.showModal();
    });
  }
  dialog.querySelector(".lightbox-close").addEventListener("click", () => dialog.close());
  dialog.addEventListener("click", (event) => {
    if (event.target === dialog) dialog.close();
  });
  dialog.addEventListener("close", () => {
    zoom.setAttribute("aria-pressed", "false");
    zoom.replaceChildren();
  });
  zoom.addEventListener("click", (event) => {
    const image = zoom.querySelector("img");
    const bounds = image.getBoundingClientRect();
    const x = event.detail ? (event.clientX - bounds.left) / bounds.width : 0.5;
    const y = event.detail ? (event.clientY - bounds.top) / bounds.height : 0.5;
    const enlarge = zoom.getAttribute("aria-pressed") !== "true";
    zoom.setAttribute("aria-pressed", String(enlarge));
    if (enlarge) {
      body.scrollLeft = x * image.width - body.clientWidth / 2;
      body.scrollTop = y * image.height - body.clientHeight / 2;
    }
  });
}

function setupDetails() {
  const fit = document.getElementById("fit");
  function openCompatibility() {
    if (window.location.hash === "#fit") fit.open = true;
  }
  openCompatibility();
  window.addEventListener("hashchange", openCompatibility);
  document.addEventListener("keydown", (event) => {
    if (event.key !== "Escape") return;
    const detail = event.target.closest(".faq-list details[open], .install-notes details[open]");
    if (!detail) return;
    detail.open = false;
    detail.querySelector("summary").focus();
  });
}

function selectPlatform(kind, installer = null) {
  platformOverride = kind;
  manualInstaller = installer;
  applyPlatformState();
}

function bindEvents() {
  elements.languageSelect?.addEventListener("change", (event) => {
    setLocale(event.target.value);
  });
  elements.platformSelect?.addEventListener("change", (event) => {
    selectPlatform(event.target.value);
  });
  for (const link of [...elements.downloadLinks, ...elements.primaryDownloads]) {
    link.addEventListener("click", () => {
      const kind = link.dataset.downloadLink || link.dataset.primaryDownload;
      if (!latestLinks[kind]) return;
      const archive = kind === "linux-amd64" || kind === "linux-arm64";
      if (link.dataset.primaryDownload && !archive) return;
      const target = link.dataset.downloadLink?.replace(/-deb$/, "") || platformOverride;
      selectPlatform(target, archive ? "" : null);
    });
  }
  elements.cliTabs?.addEventListener("click", (event) => {
    const tab = event.target.closest("[data-cli-tab]");
    if (!tab) return;
    manualInstaller = tab.dataset.cliTab;
    selectCliInstaller(manualInstaller);
  });
  elements.cliTabs?.addEventListener("keydown", (event) => {
    if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
    const tabs = [...elements.cliTabs.querySelectorAll("[data-cli-tab]")];
    const currentIndex = tabs.indexOf(document.activeElement);
    if (currentIndex === -1 || !tabs.length) return;
    event.preventDefault();
    const delta = event.key === "ArrowRight" ? 1 : -1;
    const nextTab = tabs[(currentIndex + delta + tabs.length) % tabs.length];
    manualInstaller = nextTab.dataset.cliTab;
    selectCliInstaller(manualInstaller);
    nextTab.focus();
  });
  elements.cliPanels?.addEventListener("click", (event) => {
    const copyBtn = event.target.closest("[data-cli-copy]");
    if (!copyBtn) return;
    handleCliCopy(copyBtn);
  });
  elements.releaseRetry?.addEventListener("click", loadLatestRelease);
  elements.guardRun?.addEventListener("click", runGuardDemo);
  elements.guardReset?.addEventListener("click", resetGuardDemo);
}

function init() {
  if (elements.year) elements.year.textContent = String(new Date().getFullYear());
  locale = initialLocaleForPath(window.location.pathname);
  if (redirectLegacyLangParam()) return;
  elements.cliPanels.replaceChildren();
  bindEvents();
  applyLocale(locale);
  setupShowcases();
  setupLightbox();
  setupSectionNavigation();
  setupDetails();
  document.documentElement.classList.add("js");

  detectVisitorPlatform();
  loadLatestRelease();
}

init();
