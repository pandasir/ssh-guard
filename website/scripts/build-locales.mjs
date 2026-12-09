#!/usr/bin/env node
import { cp, mkdir, readFile, rm, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

import { LOCALES } from "../lib/i18n.mjs";
import { renderLocalePage, renderSitemap } from "../lib/prerender.mjs";

const siteRoot = fileURLToPath(new URL("..", import.meta.url));
const distRoot = join(siteRoot, "dist");

const STATIC_ENTRIES = [
  "assets",
  "boot.js",
  "favicon.ico",
  "lib",
  "main.js",
  "robots.txt",
  "styles.css",
];

const LOCALE_DIRECTORY = { zh: "", en: "en", ja: "ja", ko: "ko" };

const template = await readFile(join(siteRoot, "index.html"), "utf8");
const lastmod = new Date().toISOString().slice(0, 10);

await rm(distRoot, { recursive: true, force: true });
await mkdir(distRoot, { recursive: true });

for (const entry of STATIC_ENTRIES) {
  await cp(join(siteRoot, entry), join(distRoot, entry), { recursive: true });
}

for (const locale of LOCALES) {
  const directory = join(distRoot, LOCALE_DIRECTORY[locale]);
  await mkdir(directory, { recursive: true });
  await writeFile(
    join(directory, "index.html"),
    renderLocalePage(template, locale),
    "utf8",
  );
}

await writeFile(join(distRoot, "sitemap.xml"), renderSitemap(lastmod), "utf8");

console.log(
  `Prerendered ${LOCALES.length} locale pages into ${distRoot} (lastmod ${lastmod})`,
);
