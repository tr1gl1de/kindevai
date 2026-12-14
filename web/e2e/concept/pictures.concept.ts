import { expect, test } from "@playwright/test";
import path from "node:path";
import { conceptAt, MOMENTS, VARIANTS } from "./page";

// The pictures for the owner: CONCEPT_PICTURES=<folder>. Without it there is nothing to do.
const folder = process.env.CONCEPT_PICTURES ?? "";
const SIZES = [
  { name: "1440", width: 1440, height: 900, phone: false },
  { name: "1920", width: 1920, height: 1080, phone: false },
  { name: "телефон", width: 390, height: 844, phone: true },
];
const THEMES = { light: "светлая", dark: "тёмная" } as const;

for (const v of VARIANTS)
  for (const size of SIZES)
    for (const theme of ["light", "dark"] as const)
      test(`${v} ${size.name} ${theme}`, async ({ browser }) => {
        test.skip(!folder, "CONCEPT_PICTURES is not set");
        const context = await browser.newContext({ viewport: size, colorScheme: theme, isMobile: size.phone, hasTouch: size.phone, deviceScaleFactor: size.phone ? 2 : 1, reducedMotion: "reduce" });
        for (const m of MOMENTS) {
          const page = await context.newPage();
          await page.goto(conceptAt(v, m.address));
          await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
          if (m.n === 2) {
            await page.getByLabel("Название").fill("Показывать комиссию до оплаты");
            await page.getByLabel("Что нужно сделать").fill("Сейчас покупатель видит комиссию только на последнем шаге и бросает корзину.\n\nПоказать её рядом с суммой, как только выбран способ оплаты. Получилось, если сумма в конце не меняется. Расчёт комиссии не трогать.");
          }
          await page.evaluate(() => document.fonts.ready);
          const dir = `вариант-${v === "a" ? "А-мастерская" : "Б-спокойный-стол"}`;
          await page.screenshot({ path: path.join(folder, dir, `${m.n}-${m.name}-${size.name}-${THEMES[theme]}.png`) });
          await page.close();
        }
        await context.close();
      });
