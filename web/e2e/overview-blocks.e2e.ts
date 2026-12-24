import { expect, type Page } from "@playwright/test";
import { axeViolations, unknownViolations } from "./support/axe";
import { layoutShift, recordLayoutShift } from "./support/layoutShift";
import type { Variant } from "./support/matrix";
import { measureOverview } from "./support/overviewLayout";
import { ids, miniAppFragment, prepare, settle, test } from "./support/page";
import { screens } from "./support/screens";
import { smallTouchTargets } from "./support/touch";

// KIN-643: the Overview's blocks. At first only what is needed at once is open; every folded block opens with one click,
// passes the page checks open, and comes back open after a reload without the page moving. Takes no pictures.
test.use({ storageState: JSON.parse(process.env.VISUAL_STATE ?? "{}") });

const overview = screens.find((s) => s.name === "overview")!;

/** The names of the folded blocks' buttons that are shut now. */
const shut = (page: Page) => page.locator('.section-toggle[aria-expanded="false"]');
const wide = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);

test("the Overview's blocks fold, open, pass the checks and are remembered", async ({ page }, info) => {
  const v = info.project.metadata as Variant;
  const path = () => overview.path(ids()) + (v.miniApp ? miniAppFragment(v) : "");
  await prepare(page, v, overview);
  await recordLayoutShift(page);
  await page.goto(path());
  await settle(page);

  // Folded at first: metrics, hours, states, events (and for the Owner the integrations); what waits and runs is not.
  await expect(page.locator(".section-block.waiting-card")).toBeVisible();
  await expect(page.locator(".section-block.working-card")).toBeVisible();
  await expect(page.locator(".section-block .section-toggle")).toHaveCount(0);
  await expect(page.locator(".kpi-section .section-toggle")).toHaveAttribute("aria-expanded", "false");
  await expect(page.locator(".stat-tiles")).toBeHidden();

  // Each opens with one activation of its row, from the keyboard too.
  await page.locator(".kpi-section .section-toggle").focus();
  await page.keyboard.press("Enter");
  await expect(page.locator(".stat-tiles")).toBeVisible();
  while (await shut(page).count()) await shut(page).first().click();
  await settle(page);

  expect.soft(await wide(page), "horizontal scroll (px)").toBeLessThanOrEqual(0);
  expect.soft(unknownViolations(await axeViolations(page), "overview", v), "axe WCAG 2.2 AA violations").toEqual([]);
  if (v.mobile) expect.soft(await smallTouchTargets(page), "touch targets under 44×44 px").toEqual([]);
  // KIN-185: one-line deltas, full KPI rows of equal height.
  const o = await measureOverview(page);
  expect.soft(o.deltas, "KPI deltas over one line or under the compact size").toEqual([]);
  expect.soft(o.rows, "KPI rows with unequal tiles or an empty cell").toEqual([]);

  // Remembered: the same blocks are open after a reload, drawn open from the start.
  await page.reload();
  await settle(page);
  await expect(shut(page)).toHaveCount(0);
  const shift = await layoutShift(page);
  expect.soft(shift.total, `layout shift with every block open: ${shift.worst.join("; ")}`).toBeLessThanOrEqual(0.1);
});
