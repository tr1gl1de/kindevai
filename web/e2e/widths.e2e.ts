import { expect, type Locator, type Page } from "@playwright/test";
import { en } from "../src/i18n/locales/en";
import { ru } from "../src/i18n/locales/ru";
import type { Variant } from "./support/matrix";
import { ids, prepare, settle, test } from "./support/page";
import { screens, type Screen } from "./support/screens";

// KIN-632: what depends on the width of its container, at the widths panels, tablets and zoom give it. The container is
// set to the width itself, in one wide window in each language.
test.use({ storageState: JSON.parse(process.env.VISUAL_STATE ?? "{}") });
// oxlint-disable-next-line no-empty-pattern -- Playwright wants the fixtures object, and none is used
test.beforeEach(({}, info) => test.skip(!["desktop-light-en", "desktop-light-ru"].includes(info.project.name), "one wide window in each language"));

const at = "2026-11-30T10:00:00Z";
const frames = (page: Page) => page.evaluate(() => new Promise((next) => requestAnimationFrame(() => requestAnimationFrame(next))));

async function open(page: Page, v: Variant, s: Screen) {
  await prepare(page, v, s);
  await page.goto(s.path(ids()));
  await settle(page);
}

/** Gives the element's parent the width, and the element with it. */
async function narrow(page: Page, el: Locator, width: number) {
  await el.evaluate((x, w) => (x.parentElement!.style.width = `${w}px`), width);
  await expect.poll(() => el.evaluate((x) => Math.round(x.getBoundingClientRect().width))).toBe(width);
  await frames(page);
}

const repositories = [
  { name: "settlement-reconciliation-service", role: "infrastructure", main: true, branch: "integration", missing: false },
  { name: "merchant-onboarding-application", role: "mobile", main: false, branch: "integration", missing: true },
  { name: "payment-provider-contracts-library", role: "library", main: false, branch: "dev", missing: false },
];

const longRepositories: Screen = {
  name: "repositories-width",
  path: (i) => `/projects/${i.project}/repositories`,
  answer: {
    path: /^\/api\/projects\/[^/]+\/integrations$/,
    json: async () => ({
      projectId: "shop", youtrackProject: "", youtrackLink: "",
      repositories: repositories.map((r) => ({
        id: r.name, owner: "acme-payments", name: r.name, fullName: `acme-payments/${r.name}`, integrationBranch: r.branch, testCommand: "make test", role: r.role,
        description: "Payment providers, refunds and the daily settlement with the bank", descriptionFromGithub: false, main: r.main, protectedBranches: ["main"], createdAt: at, updatedAt: at,
        github: { installed: true, defaultBranch: "main", protection: "protected", unprotected: [], noBranchRules: false, branchMissing: r.missing, sync: { status: "ok", requestedAt: at, checkedAt: at } },
      })),
    }),
  },
};

for (const width of [700, 768, 786, 830, 900, 1000]) {
  test(`the repositories fit ${width} px with nothing left out`, async ({ page }, info) => {
    const v = info.project.metadata as Variant;
    await open(page, v, longRepositories);
    const wrap = page.locator(".table-wrap").first();
    await narrow(page, wrap, width);
    expect(await wrap.evaluate((el) => el.scrollWidth - el.clientWidth), "px cut off at the side").toBeLessThanOrEqual(0);
    const roles = v.lang === "ru" ? ["Инфраструктура", "Мобильное приложение", "Библиотека"] : ["Infrastructure", "Mobile app", "Library"];
    for (const [i, r] of repositories.entries()) {
      const row = wrap.locator("tbody tr, .data-list-row").nth(i);
      for (const text of [r.name, roles[i]!, r.branch]) await expect(row.getByText(text, { exact: false }).first()).toBeVisible();
    }
  });
}

for (const width of [600, 786, 800, 940]) {
  test(`the audit's two dates stay together at ${width} px`, async ({ page }, info) => {
    await open(page, info.project.metadata as Variant, screens.find((x) => x.name === "audit")!);
    const bar = page.locator(".filter-bar");
    await narrow(page, bar, width);
    const boxes = await bar.locator("input, select").evaluateAll((all) => all.map((x) => x.getBoundingClientRect()).map((b) => ({ top: Math.round(b.top), bottom: Math.round(b.bottom), right: b.right })));
    const [from, to] = boxes.slice(-2);
    expect(to!.top, "the second date beside the first").toBe(from!.top);
    // Whatever shares their line stands level with them.
    for (const b of boxes.slice(0, -2)) if (b.bottom > from!.top && b.top < from!.bottom) expect(b.bottom).toBe(from!.bottom);
    expect(await bar.evaluate((el) => el.scrollWidth - el.clientWidth), "px cut off at the side").toBeLessThanOrEqual(0);
  });
}

// KIN-634: narrower than three fields the line is a button and, under it, the set filters in words; the dates open in the sheet.
for (const { width, text } of [{ width: 394, text: 100 }, { width: 540, text: 100 }, { width: 599, text: 100 }, { width: 940, text: 200 }]) {
  test(`the audit's filters are compact at ${width} px and ${text}% text`, async ({ page }, info) => {
    const v = info.project.metadata as Variant;
    const t = v.lang === "ru" ? ru : en;
    await open(page, v, { name: "audit-set", path: () => "/audit?actor=demo&from=2026-11-01&to=2026-11-30" });
    await page.evaluate((size) => (document.documentElement.style.fontSize = size), `${text}%`);
    const bar = page.locator(".filter-bar");
    await narrow(page, bar, width);
    await expect(bar.locator("input, select")).toHaveCount(0);
    const button = bar.getByRole("button", { name: t.ui.filtersSet.replace("{{count}}", "3") });
    await expect(button).toHaveAccessibleDescription(new RegExp(`^${t.audit.actor}: demo · ${t.audit.from}: .+ · ${t.audit.to}: `));
    await expect(bar.locator(".filter-named")).toBeVisible();
    expect(await bar.evaluate((el) => el.scrollWidth - el.clientWidth), "px cut off at the side").toBeLessThanOrEqual(0);
    await button.focus();
    await page.keyboard.press("Enter");
    const sheet = page.getByRole("dialog", { name: t.audit.filters });
    await expect(sheet.locator(":focus")).toHaveCount(1);
    await expect(sheet.locator("input, select")).toHaveCount(5);
    expect(await sheet.locator(".filter-sheet").evaluate((el) => el.scrollWidth - el.clientWidth), "px cut off in the sheet").toBeLessThanOrEqual(0);
    await page.keyboard.press("Escape");
    await expect(button).toBeFocused();
  });
}

// The check of ui-components.e2e.ts allows the bar two rows; these are the heights the compact line may take, whatever is set.
const longSet = [
  { name: "a long actor", query: `actor=${"a-very-long-login-".repeat(6)}` },
  { name: "an actor and two dates", query: "actor=demo&from=2026-11-01&to=2026-11-30" },
];
const height = (bar: Locator) => bar.evaluate((el) => Math.round(el.getBoundingClientRect().height));

/** Every field of the sheet is inside it and shows all of its box; the two dates are side by side or one under the other. */
async function sheetFits(sheet: Locator) {
  await expect(sheet.locator("input, select")).toHaveCount(5);
  const boxes = await sheet.locator(".filter-sheet").evaluate((el) => {
    const own = el.getBoundingClientRect();
    return [...el.querySelectorAll<HTMLElement>("input, select")].map((x) => {
      const b = x.getBoundingClientRect();
      // The field's box, not the input's: a long typed value scrolls inside it.
      const field = x.closest<HTMLElement>(".field")!;
      return { spill: field.scrollWidth - field.clientWidth, outside: Math.round(Math.max(own.left - b.left, b.right - own.right)), top: Math.round(b.top), bottom: Math.round(b.bottom), left: Math.round(b.left), right: Math.round(b.right) };
    });
  });
  for (const b of boxes) {
    expect(b.spill, "px of a field wider than its place").toBeLessThanOrEqual(0);
    expect(b.outside, "px of a field outside the sheet").toBeLessThanOrEqual(0);
  }
  const [from, to] = boxes.slice(-2);
  if (to!.top === from!.top) expect(to!.left, "the second date right of the first").toBeGreaterThanOrEqual(from!.right);
  else {
    expect(to!.top, "the second date under the first").toBeGreaterThanOrEqual(from!.bottom);
    expect(to!.left, "in one column").toBe(from!.left);
  }
}

// KIN-634: at 1440 px with both panels open the fields are behind the button, and the bar stays as low as two rows.
for (const { name, query } of longSet) {
  test(`beside both panels the audit's filters stay low with ${name}`, async ({ page }, info) => {
    const v = info.project.metadata as Variant;
    const t = v.lang === "ru" ? ru : en;
    await open(page, v, { name: "audit-set", path: () => `/audit?${query}` });
    for (const label of [t.workbench.toggleLeft, t.workbench.toggleRight]) {
      const toggle = page.getByRole("button", { name: label });
      if ((await toggle.getAttribute("aria-expanded")) !== "true") await toggle.click();
      await expect(toggle).toHaveAttribute("aria-expanded", "true");
    }
    await settle(page);
    const bar = page.locator(".filter-bar");
    const button = bar.getByRole("button", { name: new RegExp(`^${t.ui.filters}`) });
    await expect(button).toBeVisible();
    await expect(bar.locator("input, select")).toHaveCount(0);
    expect(await height(bar), "height of the bar (px)").toBeLessThanOrEqual(76);
    expect(await bar.evaluate((el) => el.scrollWidth - el.clientWidth), "px cut off at the side").toBeLessThanOrEqual(0);
    await button.click();
    await sheetFits(page.getByRole("dialog", { name: t.audit.filters }));
  });
}

// The dates of the sheet, in the windows that open it (before KIN-634 these widths checked the dates in the line).
for (const width of [320, 390, 420, 480, 540]) {
  test(`the sheet's two dates are whole in a ${width} px window`, async ({ page }, info) => {
    const v = info.project.metadata as Variant;
    const t = v.lang === "ru" ? ru : en;
    await page.setViewportSize({ width, height: 844 });
    await open(page, v, { name: "audit-set", path: () => "/audit?from=2026-11-01&to=2026-11-30" });
    await page.locator(".filter-bar").getByRole("button", { name: new RegExp(`^${t.ui.filters}`) }).click();
    await sheetFits(page.getByRole("dialog", { name: t.audit.filters }));
  });
}

// A time that is short stays beside the state, however long the badge after it is.
test("a short time stays beside the state when it fits", async ({ page }, info) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await open(page, info.project.metadata as Variant, screens.find((x) => x.name === "alerts")!);
  const line = page.locator(".data-list-line").first();
  const time = line.locator(".data-list-fact").first();
  await line.locator(".data-list-facts").evaluate((facts) => facts.lastElementChild!.querySelector(":not(.visually-hidden)")!.append(" — and a state with a very long name"));
  const room = await line.evaluate((el) => el.clientWidth - el.querySelector(".data-list-status")!.getBoundingClientRect().width);
  const needs = await time.evaluate((el) => el.scrollWidth);
  test.skip(needs + 8 > room, "no room for this time in this language");
  const status = await line.locator(".data-list-status").boundingBox();
  const fact = await time.boundingBox();
  expect(Math.abs(fact!.y + fact!.height / 2 - (status!.y + status!.height / 2)), "the time is on the state's line").toBeLessThan(10);
});
