// KIN-578: the home screen icons of public/manifest.webmanifest, drawn from the brand's app icon
// (docs/brand/app-light.svg). Run after it changes, in web/: node tooling/appIcons.ts
import { chromium } from "@playwright/test";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

const path = (p: string) => fileURLToPath(new URL(p, import.meta.url));
const svg = readFileSync(path("../../docs/brand/app-light.svg"), "utf8");
// Maskable: the system cuts its own shape, so the Cream fills the square. The mark already stands inside the safe circle.
const full = svg.replace(' rx="56"', "");

const browser = await chromium.launch();
const page = await browser.newPage();
for (const [file, size, source] of [["icon-192", 192, svg], ["icon-512", 512, svg], ["icon-maskable-512", 512, full]] as const) {
  await page.setViewportSize({ width: size, height: size });
  await page.setContent(`<style>html,body{margin:0}svg{display:block;width:${size}px;height:${size}px}</style>${source}`);
  await page.screenshot({ path: path(`../public/${file}.png`), omitBackground: true });
}
await browser.close();
