import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

import {
  LOCALES,
  LOCALE_META,
  initialLocaleForPath,
  localeFromPath,
  localePath,
  localeUrl,
  messagesFor,
} from "../lib/i18n.mjs";
import { renderLocalePage, renderSitemap } from "../lib/prerender.mjs";

const template = readFileSync(new URL("../index.html", import.meta.url), "utf8");

test("derives the locale from the trailing path segment", () => {
  assert.equal(localeFromPath("/ssh-guard/"), "");
  assert.equal(localeFromPath("/ssh-guard/en/"), "en");
  assert.equal(localeFromPath("/ssh-guard/ja"), "ja");
  assert.equal(localeFromPath("/ssh-guard/ko/"), "ko");
  assert.equal(localeFromPath("/"), "");
  assert.equal(localeFromPath("/ssh-guard/english/"), "");
});

test("falls back to Chinese when the path carries no locale", () => {
  assert.equal(initialLocaleForPath("/ssh-guard/"), "zh");
  assert.equal(initialLocaleForPath("/"), "zh");
  assert.equal(initialLocaleForPath("/ssh-guard/en/"), "en");
});

test("builds locale paths and canonical urls", () => {
  assert.equal(localePath("zh"), "/ssh-guard/");
  assert.equal(localePath("en"), "/ssh-guard/en/");
  assert.equal(localePath("ko", "/"), "/ko/");
  assert.equal(localePath("de"), "/ssh-guard/");
  assert.equal(localeUrl("ja"), "https://pandasir.github.io/ssh-guard/ja/");
});

test("prerenders each locale as a distinct indexable document", () => {
  for (const locale of LOCALES) {
    const html = renderLocalePage(template, locale);
    const catalog = messagesFor(locale);

    assert.ok(
      html.includes(`<html lang="${LOCALE_META[locale].htmlLang}"`),
      `${locale}: html lang`,
    );
    assert.ok(
      html.includes(`<link rel="canonical" href="${localeUrl(locale)}" />`),
      `${locale}: canonical`,
    );
    assert.ok(
      html.includes(`<meta property="og:locale" content="${LOCALE_META[locale].ogLocale}" />`),
      `${locale}: og:locale`,
    );
    assert.ok(
      html.includes(`<title>${catalog["meta.title"]}</title>`),
      `${locale}: title`,
    );
    assert.ok(html.includes(catalog["hero.lede"]), `${locale}: hero lede`);
    assert.ok(
      html.includes(`hreflang="x-default" href="${localeUrl("zh")}"`),
      `${locale}: x-default`,
    );
    for (const other of LOCALES) {
      assert.ok(
        html.includes(`hreflang="${other === "zh" ? "zh-CN" : other}" href="${localeUrl(other)}"`),
        `${locale}: alternate ${other}`,
      );
    }
  }
});

test("replaces every translation hook instead of leaking catalog keys", () => {
  for (const locale of LOCALES) {
    const html = renderLocalePage(template, locale);
    const keys = [
      ...html.matchAll(/data-i18n(?:-html)?="([^"]+)"/g),
    ].map((match) => match[1]);

    for (const key of keys) {
      assert.ok(!html.includes(`>${key}<`), `${locale}: leaked ${key}`);
    }
    assert.doesNotMatch(html, /data-i18n(?:-html)?="[^"]+">\s*<\//);
    assert.doesNotMatch(html, /<a\b[^>]*\saria-label="(?:a11y|nav)\./);
    assert.doesNotMatch(html, /<img\b[^>]*\salt="(?:a11y|hero)\./);
  }
});

test("keeps per-locale copy distinct", () => {  const zh = renderLocalePage(template, "zh");
  const en = renderLocalePage(template, "en");
  assert.ok(zh.includes("危险命令"));
  assert.ok(!en.includes("危险命令"));
  assert.ok(en.includes("Dangerous commands"));
});

test("rewrites relative asset urls for pages one level down", () => {
  const zh = renderLocalePage(template, "zh");
  const en = renderLocalePage(template, "en");

  assert.ok(zh.includes('src="main.js"'));
  assert.ok(zh.includes('href="styles.css"'));
  assert.ok(en.includes('src="../main.js"'));
  assert.ok(en.includes('href="../styles.css"'));
  assert.ok(en.includes('src="../assets/icon.png"'));
  assert.ok(en.includes('href="https://github.com/pandasir/ssh-guard"'));
  assert.ok(en.includes('href="#security"'));
});

test("writes one sitemap entry per locale with alternates", () => {
  const sitemap = renderSitemap("2026-12-09");

  for (const locale of LOCALES) {
    assert.ok(sitemap.includes(`<loc>${localeUrl(locale)}</loc>`), locale);
  }
  assert.equal(sitemap.match(/<loc>/g).length, LOCALES.length);
  assert.ok(sitemap.includes('hreflang="x-default"'));
  assert.ok(sitemap.includes("<lastmod>2026-12-09</lastmod>"));
});
