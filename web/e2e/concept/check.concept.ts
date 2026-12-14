import { expect, test } from "@playwright/test";
import axe from "axe-core";
import { PLAN } from "../../src/concept/model";
import { conceptAt, MOMENTS, VARIANTS } from "./page";

// The concept is judged by the rules the product obeys (.claude/rules/ux.md).
for (const v of VARIANTS)
  for (const width of [320, 390, 768, 1024, 1440, 1920])
    for (const theme of ["light", "dark"] as const)
      test(`${v}, ${width} px, ${theme}: WCAG A and AA, no sideways scroll, no errors`, async ({ page }) => {
        const errors: string[] = [];
        page.on("pageerror", (e) => errors.push(e.message));
        page.on("console", (m) => m.type() === "error" && errors.push(m.text()));
        await page.setViewportSize({ width, height: 900 });
        await page.emulateMedia({ colorScheme: theme });
        for (const m of MOMENTS) {
          await page.goto("about:blank");
          await page.goto(conceptAt(v, m.address));
          await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
          await page.evaluate(axe.source);
          const found = await page.evaluate(async () => {
            const { violations } = await (window as unknown as { axe: typeof axe }).axe.run(document, { runOnly: ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"] });
            return violations.map((x) => `${x.id}: ${x.nodes.map((n) => n.target.join(" ")).slice(0, 3).join(" | ")}`);
          });
          expect(found, m.name).toEqual([]);
          expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth), m.name).toBeLessThanOrEqual(0);
        }
        expect(errors).toEqual([]);
      });

test("a: panels open, close and change their size from the keyboard, and the size is remembered", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(conceptAt("a", MOMENTS[3].address));
  const agent = page.getByRole("complementary", { name: "Агент" });
  await expect(agent).toBeVisible();
  const before = (await agent.boundingBox())!.width;
  await page.getByRole("separator", { name: "Ширина панели агента" }).focus();
  await page.keyboard.press("ArrowLeft");
  await expect.poll(async () => (await agent.boundingBox())!.width).toBe(before + 16);
  await page.keyboard.press("Alt+2");
  await expect(agent).toBeHidden();
  await page.reload();
  await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
  await expect(agent).toBeHidden();
  await page.keyboard.press("Alt+2");
  expect((await agent.boundingBox())!.width).toBe(before + 16);
  await page.keyboard.press("Alt+6");
  await expect(page.getByRole("tab", { name: /Проблемы/ })).toHaveAttribute("aria-selected", "true");
  await page.keyboard.press("Alt+0");
  await expect(page.getByRole("complementary")).toHaveCount(0);
});

for (const v of VARIANTS) {
  test(`${v}: a double Shift opens the search, Enter opens the first find`, async ({ page }) => {
    await page.goto(conceptAt(v, "/"));
    await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
    await page.keyboard.press("Shift");
    await page.keyboard.press("Shift");
    await page.getByRole("searchbox").fill("apple");
    await page.keyboard.press("Enter");
    await expect(page.getByRole("heading", { level: 1, name: "Add Apple Pay to checkout" })).toBeVisible();
  });

  test(`${v}: the second press of a double click on a task decides nothing`, async ({ page }) => {
    await page.goto(conceptAt(v, MOMENTS[3].address));
    const merge = page.getByRole("button", { name: "Слить в dev" });
    await merge.click();
    await expect(merge).toBeVisible();
    await page.waitForTimeout(700);
    await merge.click();
    await expect(page.getByText("Одобрено. Сливаем в dev.")).toBeVisible();
  });

  test(`${v}: an approval's address opens its task with the decision`, async ({ page }) => {
    await page.goto(conceptAt(v, `/approvals/${PLAN.approvals[0]!.id}`));
    await expect(page.getByRole("heading", { level: 1, name: PLAN.title })).toBeVisible();
    await expect(page.getByRole("button", { name: "Начать работу" })).toBeVisible();
    await expect(page.getByText("internal/cards, migrations").first()).toBeVisible();
  });
}
