// KIN-374: the owner's pictures of the icon pack, taken from the gallery: every icon by theme, and what is where, light and dark.
// `node tooling/iconSheets.ts` (from web/) writes them to docs/brand/icons. A browser: CHROME=<path>, else Playwright's own.
import { fileURLToPath } from "node:url";
import { chromium } from "@playwright/test";
import { createServer } from "vite";

const out = fileURLToPath(new URL("../../docs/brand/icons/", import.meta.url));
const web = fileURLToPath(new URL("../", import.meta.url));
const SHEETS = [
  { name: "contact-sheet", layer: "icons", part: ".gallery-icons", width: 1500 },
  { name: "what-is-where-ru", layer: "navigation", part: ".gallery-map", width: 1280 },
] as const;

const server = await createServer({ root: web, configFile: `${web}vite.gallery.config.ts`, logLevel: "warn", server: { port: 0, host: "127.0.0.1" } });
await server.listen();
const address = server.httpServer!.address();
if (address === null || typeof address === "string") throw new Error("the gallery has no port");
const browser = await chromium.launch({ executablePath: process.env.CHROME });
try {
  for (const colorScheme of ["light", "dark"] as const) {
    for (const { name, layer, part, width } of SHEETS) {
      const page = await browser.newPage({ colorScheme, locale: "ru-RU", viewport: { width, height: 1000 }, deviceScaleFactor: 1.5 });
      await page.goto(`http://127.0.0.1:${address.port}/gallery/gallery.html?layer=${layer}`);
      // Room around the part: a picture of its own, not a cut-out.
      await page.addStyleTag({ content: `${part} { padding: 32px; background: var(--bg) }` });
      await page.evaluate(() => document.fonts.ready);
      await page.locator(part).screenshot({ path: `${out}${name}-${colorScheme}.png` });
      await page.close();
    }
  }
} finally {
  await browser.close();
  await server.close();
}
