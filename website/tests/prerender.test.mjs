import test from "node:test";
import assert from "node:assert/strict";
import { existsSync, readFileSync } from "node:fs";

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
    assert.match(html, /connect-src [^;]*'self'/);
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

test("keeps per-locale copy distinct", () => {
  const zh = renderLocalePage(template, "zh");
  const en = renderLocalePage(template, "en");
  assert.ok(zh.includes("危险命令"));
  assert.ok(!en.includes("危险命令"));
  assert.ok(en.includes("Dangerous commands"));
});

test("the AI guide, approval requirements and privacy notes are available before hydration", () => {
  for (const locale of LOCALES) {
    const page = renderLocalePage(template, locale);
    const catalog = messagesFor(locale);
    const guide = page.match(/<section[^>]*id="ai"[^>]*>([\s\S]*?)<\/section>/)?.[1];
    assert.ok(guide && page.includes('href="#ai"'), locale);
    assert.ok(guide.includes(catalog["ai.setup"]), locale);
    for (const topic of ["fleet", "chat", "review", "summary"]) {
      assert.ok(guide.includes(catalog[`ai.${topic}Body`]), `${locale}: ${topic}`);
      assert.ok(guide.includes(`/ai-${topic}.webp`), `${locale}: ${topic} preview`);
    }
    assert.ok(page.includes(catalog["faq.aiAnswer"]), locale);
    assert.ok(page.includes(catalog["faq.upgradeAnswer"]), locale);
  }
});

test("offers both Mac chips with a Releases fallback in each locale", () => {
  for (const locale of LOCALES) {
    const html = renderLocalePage(template, locale);
    const links = [...html.matchAll(/<a\b[^>]*\bdata-download-link="([^"]+)"[^>]*>/g)];
    for (const kind of ["macos", "macos-intel"]) {
      assert.ok(html.includes('<option value="' + kind + '">'));
      const dmg = links.find(([, id]) => id === kind)[0];
      assert.match(dmg, /href="https:\/\/github.com\/pandasir\/ssh-guard\/releases\/latest"/);
    }
    const instructions = messagesFor(locale)["download.macCardCopy"];
    assert.ok(html.includes("<p>macOS · Homebrew</p>"));
    assert.ok(html.includes(instructions));
    assert.match(instructions, /arm64/);
    assert.match(instructions, /amd64/);
  }
});

test("keeps Linux archive fallbacks usable and optional Debian links hidden before lookup", () => {
  for (const locale of LOCALES) {
    const html = renderLocalePage(template, locale);
    const links = [...html.matchAll(/<a\b[^>]*\bdata-download-link="([^"]+)"[^>]*>/g)];
    for (const arch of ["amd64", "arm64"]) {
      const kind = `linux-${arch}`;
      const archive = links.find(([, id]) => id === kind)[0];
      const deb = links.find(([, id]) => id === `${kind}-deb`)[0];
      assert.match(archive, /href="https:\/\/github.com\/pandasir\/ssh-guard\/releases\/latest"/);
      assert.match(deb, /\bhidden\b/);
      assert.doesNotMatch(deb, /href=/);
    }
    assert.match(html, /data-deb-note[^>]*hidden/);
    assert.doesNotMatch(html, /winget install|<option[^>]*-deb/);
  }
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

test("preloads and opens the same localized screenshots the visitor sees", () => {
  for (const locale of LOCALES) {
    const page = renderLocalePage(template, locale);
    const folder = locale === "zh" ? "assets/zh/" : "../assets/en/";
    const previews = [...page.matchAll(/<a\b[^>]*\bdata-preview\b[^>]*>[\s\S]*?<\/a>/g)];
    assert.ok(previews.length > 1, locale);
    const preload = page.match(/<link\s+rel="preload"[^>]*href="([^"]+)"/)[1];
    assert.ok(previews[0][0].includes('src="' + preload + '"'), locale);
    for (const [preview] of previews) {
      const src = preview.match(/<img\b[^>]*\bsrc="([^"]+)"/)[1];
      assert.ok(src.startsWith(folder), src);
      assert.ok(preview.includes('href="' + src + '"'), src);
      const path = src.replace(/^\.\.\//, "");
      assert.ok(existsSync(new URL("../" + path, import.meta.url)), path);
    }
  }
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
