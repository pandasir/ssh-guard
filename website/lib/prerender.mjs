import { LOCALES, LOCALE_META, localeUrl, messagesFor } from "./i18n.mjs";

const VOID_ELEMENTS = new Set([
  "area",
  "base",
  "br",
  "col",
  "embed",
  "hr",
  "img",
  "input",
  "link",
  "meta",
  "param",
  "source",
  "track",
  "wbr",
]);

const HREFLANG = {
  zh: "zh-CN",
  en: "en",
  ja: "ja",
  ko: "ko",
};

const TAG_PATTERN = /<(\/?)([a-zA-Z][\w:-]*)((?:"[^"]*"|'[^']*'|[^>"'])*)>/g;

// Locale pages live one directory below the site root, so their relative asset
// references need a `../` prefix to keep resolving.
const RELATIVE_URL_PATTERN = /(\s(?:href|src|srcset)=")(?!https?:|\/\/|#|\/)([^"]*)"/g;

function escapeText(value) {
  return String(value)
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;");
}

function escapeAttribute(value) {
  return escapeText(value).replace(/"/g, "&quot;");
}

function readAttribute(attributes, name) {
  const match = new RegExp(`(?:^|\\s)${name}\\s*=\\s*"([^"]*)"`).exec(attributes);
  return match ? match[1] : "";
}

function setAttribute(tag, name, value) {
  const escaped = escapeAttribute(value);
  const existing = new RegExp(`(\\s${name}\\s*=\\s*)"[^"]*"`);
  if (existing.test(tag)) return tag.replace(existing, `$1"${escaped}"`);
  return tag.replace(/\s*(\/?)>$/, ` ${name}="${escaped}"$1>`);
}

function catalogFor(locale) {
  const messages = messagesFor(locale) || {};
  return (key) => (Object.hasOwn(messages, key) ? messages[key] : key);
}

function rewriteAssetUrls(html, prefix) {
  if (!prefix) return html;
  return html.replace(
    RELATIVE_URL_PATTERN,
    (_match, head, path) => {
      // The desktop app ships Chinese and English interfaces.
      const localizedPath = path.replace(/^assets\/zh\//, "assets/en/");
      return `${head}${prefix}${localizedPath}"`;
    },
  );
}

function applyDocumentHead(html, locale) {
  const copy = catalogFor(locale);
  const meta = LOCALE_META[locale];
  const canonical = localeUrl(locale);

  const alternates = LOCALES.map(
    (code) =>
      `    <link rel="alternate" hreflang="${HREFLANG[code]}" href="${localeUrl(code)}" />`,
  );
  alternates.push(
    `    <link rel="alternate" hreflang="x-default" href="${localeUrl("zh")}" />`,
  );

  return html
    .replace(/<html\s+lang="[^"]*"/, `<html lang="${meta.htmlLang}"`)
    .replace(/<title>[^<]*<\/title>/, `<title>${escapeText(copy("meta.title"))}</title>`)
    .replace(
      /<meta\s+name="description"\s+content="[^"]*"\s*\/?>/,
      `<meta name="description" content="${escapeAttribute(copy("meta.description"))}" />`,
    )
    .replace(
      /<meta\s+property="og:title"\s+content="[^"]*"\s*\/?>/,
      `<meta property="og:title" content="${escapeAttribute(copy("meta.ogTitle"))}" />`,
    )
    .replace(
      /<meta\s+property="og:description"\s+content="[^"]*"\s*\/?>/,
      `<meta property="og:description" content="${escapeAttribute(copy("meta.ogDescription"))}" />`,
    )
    .replace(
      /<meta\s+property="og:locale"\s+content="[^"]*"\s*\/?>/,
      `<meta property="og:locale" content="${meta.ogLocale}" />`,
    )
    .replace(
      /<meta\s+property="og:url"\s+content="[^"]*"\s*\/?>/,
      `<meta property="og:url" content="${canonical}" />`,
    )
    .replace(
      /<link\s+rel="canonical"\s+href="[^"]*"\s*\/?>/,
      `<link rel="canonical" href="${canonical}" />`,
    )
    .replace(/\n\s*<\/head>/, `\n${alternates.join("\n")}\n  </head>`);
}

/**
 * Renders the single-page template into one locale.
 *
 * The transformation mirrors what main.js does in the browser: `data-i18n`
 * replaces an element's text, `data-i18n-html` replaces its inner HTML, and the
 * aria-label/alt hooks rewrite those attributes. Doing it at build time is what
 * makes each language a real, indexable document instead of a client-side swap.
 */
export function renderLocalePage(template, locale) {
  const normalized = LOCALE_META[locale] ? locale : "zh";
  const copy = catalogFor(normalized);

  let output = "";
  let cursor = 0;
  const stack = [];
  let match;

  TAG_PATTERN.lastIndex = 0;
  while ((match = TAG_PATTERN.exec(template))) {
    output += template.slice(cursor, match.index);

    const closing = match[1] === "/";
    const name = match[2].toLowerCase();
    const attributes = match[3] || "";

    if (closing) {
      let openIndex = -1;
      for (let index = stack.length - 1; index >= 0; index -= 1) {
        if (stack[index].name === name) {
          openIndex = index;
          break;
        }
      }

      if (openIndex === -1) {
        output += match[0];
      } else {
        const entry = stack[openIndex];
        stack.length = openIndex;
        if (entry.directive !== null) {
          output = output.slice(0, entry.contentStart) + entry.directive;
        }
        output += match[0];
      }

      cursor = TAG_PATTERN.lastIndex;
      continue;
    }

    let tag = match[0];
    const ariaKey = readAttribute(attributes, "data-i18n-aria-label");
    const altKey = readAttribute(attributes, "data-i18n-alt");
    if (ariaKey) tag = setAttribute(tag, "aria-label", copy(ariaKey));
    if (altKey) tag = setAttribute(tag, "alt", copy(altKey));

    output += tag;

    const selfClosing = VOID_ELEMENTS.has(name) || /\/\s*>$/.test(match[0]);
    if (!selfClosing) {
      const htmlKey = readAttribute(attributes, "data-i18n-html");
      const textKey = readAttribute(attributes, "data-i18n");
      let directive = null;
      if (htmlKey) directive = copy(htmlKey);
      else if (textKey) directive = escapeText(copy(textKey));
      stack.push({
        name,
        contentStart: output.length,
        directive,
      });
    }

    cursor = TAG_PATTERN.lastIndex;
  }

  output += template.slice(cursor);
  return applyDocumentHead(rewriteAssetUrls(output, normalized === "zh" ? "" : "../"), normalized);
}

export function renderSitemap(lastmod) {
  const alternates = LOCALES.map(
    (code) =>
      `    <xhtml:link rel="alternate" hreflang="${HREFLANG[code]}" href="${localeUrl(code)}" />`,
  );
  alternates.push(
    `    <xhtml:link rel="alternate" hreflang="x-default" href="${localeUrl("zh")}" />`,
  );

  const entries = LOCALES.map((code) =>
    [
      "  <url>",
      `    <loc>${localeUrl(code)}</loc>`,
      `    <lastmod>${lastmod}</lastmod>`,
      "    <changefreq>weekly</changefreq>",
      `    <priority>${code === "zh" ? "1.0" : "0.8"}</priority>`,
      ...alternates,
      "  </url>",
    ].join("\n"),
  );

  return [
    '<?xml version="1.0" encoding="UTF-8"?>',
    '<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9" xmlns:xhtml="http://www.w3.org/1999/xhtml">',
    ...entries,
    "</urlset>",
    "",
  ].join("\n");
}
