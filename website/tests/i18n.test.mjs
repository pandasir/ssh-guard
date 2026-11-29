import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

import {
  LOCALES,
  messageKeys,
  messagesFor,
  normalizeLocale,
  resolveLocale,
  t,
} from "../lib/i18n.mjs";

test("keeps every locale catalog in sync", () => {
  const expected = messageKeys().sort();
  for (const locale of LOCALES) {
    assert.deepEqual(Object.keys(messagesFor(locale)).sort(), expected, locale);
    for (const key of expected) {
      assert.ok(t(locale, key).trim(), `${locale}:${key} should not be empty`);
    }
  }
});

test("resolves query, storage, and browser preferences in order", () => {
  assert.equal(
    resolveLocale({
      search: "?lang=ja",
      stored: "ko",
      languages: ["en-US"],
    }),
    "ja",
  );
  assert.equal(resolveLocale({ stored: "ko", languages: ["en-US"] }), "ko");
  assert.equal(resolveLocale({ languages: ["fr-FR", "ja-JP"] }), "ja");
  assert.equal(resolveLocale({ languages: ["fr-FR"] }), "zh");
});

test("normalizes regional and underscore locale tags", () => {
  assert.equal(normalizeLocale("zh_CN"), "zh");
  assert.equal(normalizeLocale("en-US"), "en");
  assert.equal(normalizeLocale("JA_jp"), "ja");
  assert.equal(normalizeLocale("ko-KR"), "ko");
  assert.equal(normalizeLocale("de-DE"), "");
});

test("falls back to Chinese and then the key", () => {
  assert.equal(t("de", "nav.download"), "下载");
  assert.equal(t("en", "missing.key"), "missing.key");
});

test("every translation hook in index.html has a catalog entry", () => {
  const html = readFileSync(new URL("../index.html", import.meta.url), "utf8");
  const hooks = [
    ...html.matchAll(/data-i18n(?:-html|-aria-label|-alt)?="([^"]+)"/g),
  ].map((match) => match[1]);
  const known = new Set(messageKeys());

  assert.ok(hooks.length > 80);
  for (const key of hooks) {
    assert.ok(known.has(key), `Missing translation key: ${key}`);
  }
});
