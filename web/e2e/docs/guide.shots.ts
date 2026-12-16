import { expect, test } from "@playwright/test";
import { mkdir, readdir, rm, writeFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import sharp from "sharp";
import type { Lang, Theme } from "../support/matrix";
import { ids, prepare, settle } from "../support/page";
import { main, shots, translate } from "./guide";
import { boxOf, drawMarks, frame } from "./marks";
import { DEMO_PASSWORD } from "../support/demo";
import { confirmStepUps } from "../support/stepUp";

// KIN-294: the pictures of the documentation site. `make docs-screenshots` writes docs/site/content/assets/screens;
// `make test-docs-shots` runs the same steps (one theme) and writes nothing. A step whose target is gone fails with
// the picture's name and the UI string it looked for.

const out = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../../../docs/site/content/assets/screens");
const write = process.env.DOCS_SHOTS === "write";
const langs: Lang[] = ["en", "ru"];
const themes: Theme[] = write ? ["light", "dark"] : ["light"];
const WIDTH = 1100; // the app's menu is open, its context panel is not
const HEIGHT = 4200; // taller than every page shown, so nothing has to scroll

for (const lang of langs) {
  for (const theme of themes) {
    for (const shot of shots) {
      test(`${shot.key} ${theme} ${lang}`, async ({ browser }) => {
        const t = translate(lang);
        const ctx = await browser.newContext({
          storageState: shot.screen.signedOut ? undefined : JSON.parse(process.env.VISUAL_STATE ?? "{}"),
          viewport: { width: WIDTH, height: shot.crop ? HEIGHT : (shot.height ?? 900) },
          deviceScaleFactor: 1.5,
          colorScheme: theme,
          locale: lang === "ru" ? "ru-RU" : "en-US",
          timezoneId: "UTC",
          reducedMotion: "reduce",
        });
        ctx.setDefaultTimeout(10_000);
        try {
          const page = await ctx.newPage();
          await confirmStepUps(page, DEMO_PASSWORD); // KIN-442: a guarded step answers the panel's step-up prompt
          await prepare(page, { name: shot.key, viewport: { width: WIDTH, height: HEIGHT }, theme, lang, mobile: false, miniApp: false }, { name: shot.key, ...shot.screen });
          await page.goto(shot.screen.path(ids()));
          await settle(page);
          await shot.act?.(page, t);
          await settle(page);
          // No field looks focused unless the step is about it, and no pointer hovers.
          await page.evaluate(() => (document.activeElement as HTMLElement | null)?.blur());
          await page.mouse.move(0, 0);

          const scope = shot.crop?.(page, t);
          if (scope) await expect(scope, `${shot.key}: the part of the page in the picture`).toBeVisible();
          const marks = [];
          for (const mark of shot.marks ?? []) {
            const target = mark.find(page, t).filter({ visible: true }).first();
            const what = `${shot.key}: "${t(mark.key)}" (${mark.key})`;
            await expect(target, what).toBeVisible();
            marks.push(await boxOf(target, what));
          }
          if (!write) return;
          await drawMarks(page, marks);
          const view = { width: WIDTH, height: shot.crop ? HEIGHT : (shot.height ?? 900) };
          const part = scope && (await boxOf(scope, shot.key));
          if (part && shot.height) part.height = Math.min(part.height, shot.height);
          const png = await page.screenshot({ animations: "disabled", caret: "hide", clip: part ? frame([part, ...marks], view, shot.crop === main ? 0 : undefined) : { x: 0, y: 0, ...view } });
          await mkdir(out, { recursive: true });
          await writeFile(path.join(out, `${shot.key}-${theme}-${lang}.webp`), await sharp(png).webp({ quality: 55, effort: 6, smartSubsample: true }).toBuffer());
        } finally {
          await ctx.close();
        }
      });
    }
  }
}

if (write) {
  test.afterAll("pictures no guide uses any more are removed", async () => {
    const known = new Set(shots.flatMap((s) => langs.flatMap((l) => themes.map((th) => `${s.key}-${th}-${l}.webp`))));
    for (const f of await readdir(out).catch(() => [] as string[])) if (f.endsWith(".webp") && !known.has(f)) await rm(path.join(out, f));
  });
}
