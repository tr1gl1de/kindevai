import { expect, type Page } from "@playwright/test";
import { layoutShift, recordLayoutShift } from "./support/layoutShift";
import type { Variant } from "./support/matrix";
import { ids, prepare, settle, test } from "./support/page";
import { screens } from "./support/screens";

// KIN-272: motion in a real browser: what moves and for how long, that the page takes clicks and keys meanwhile, and
// that nothing moves with reduced motion (which the rest of the visual suite runs with). Takes no pictures.
test.use({ storageState: JSON.parse(process.env.VISUAL_STATE ?? "{}") });
const only = (name: string, where: string[]) => test.skip(!where.includes(name), "checked in other variants");

/** The page with motion on and every animation nearly stopped, so a check never races it; the durations stay the real ones. */
async function open(page: Page, v: Variant, path: string, { reduced = false, rate = 0.001, screen = "runner-add" } = {}) {
  // Opening "Add machine" asks for a token: the suite answers, or the other screens' demo data would change.
  await prepare(page, v, screens.find((s) => s.name === screen)!);
  await page.emulateMedia({ reducedMotion: reduced ? "reduce" : "no-preference" });
  await page.goto(path);
  await settle(page);
  const cdp = await page.context().newCDPSession(page);
  await cdp.send("Animation.enable");
  const speed = (playbackRate: number) => cdp.send("Animation.setPlaybackRate", { playbackRate });
  await speed(rate);
  return speed;
}

/** Running animations, but for a skeleton or spinner and the colours of a hovered control. */
const running = (page: Page) =>
  page.evaluate(() =>
    document.getAnimations().flatMap((a) => {
      const effect = a.effect as KeyframeEffect;
      const name = (a as CSSAnimation).animationName as string | undefined;
      if ((a as CSSTransition).transitionProperty?.includes("color") || name === "skeleton-pulse" || name === "spin") return [];
      const props = new Set(effect.getKeyframes().flatMap((k) => Object.keys(k).filter((x) => !["offset", "computedOffset", "easing", "composite"].includes(x))));
      const el = effect.target!;
      return [{ el: `${el.tagName.toLowerCase()}${el.classList.length ? `.${el.classList[0]}` : ""}${effect.pseudoElement ?? ""}`, ms: effect.getTiming().duration, props: [...props].sort() }];
    }),
  );

test("a new page fades in and takes the focus and clicks meanwhile", async ({ page, errors }, info) => {
  only(info.project.name, ["desktop-light-en", "mobile-dark-en"]);
  await recordLayoutShift(page);
  const speed = await open(page, info.project.metadata as Variant, "/projects");
  const menu = page.getByRole("navigation", { name: "Main" }).last();
  await menu.getByRole("link", { name: "Tasks" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Tasks" })).toBeFocused();
  await expect(page.locator(".row-link").first()).toBeAttached();
  expect(await running(page)).toEqual([{ el: "div", ms: 180, props: ["opacity"] }]);
  // Still almost invisible, and already usable: a row opens its page.
  await page.locator(".row-link").first().click();
  await expect(page).toHaveURL(/\/tasks\/[^/?]+$/);
  await speed(1);
  await settle(page);
  await expect.poll(() => running(page)).toEqual([]);
  expect((await layoutShift(page)).total).toBeLessThanOrEqual(0.1);
  expect(errors).toEqual([]);
});

test("a section's page takes what is typed while it fades in, and its navigation stands still", async ({ page, errors }, info) => {
  only(info.project.name, ["desktop-light-en"]);
  await open(page, info.project.metadata as Variant, "/users");
  const link = page.locator("main nav").getByRole("link", { name: "Audit log" });
  await link.click();
  await expect(page.getByRole("heading", { level: 1 })).toBeFocused();
  const field = page.getByLabel("Actor");
  await field.click();
  await page.keyboard.type("demo");
  await expect(field).toHaveValue("demo");
  expect(await running(page)).toEqual([{ el: "div", ms: 180, props: ["opacity"] }]);
  // Its own hover colour aside, nothing around the link moves.
  expect(await link.evaluate((a) => document.getAnimations().map((x) => (x.effect as KeyframeEffect).target!).some((el) => el !== a && el.contains(a)))).toBe(false);
  expect(errors).toEqual([]);
});

test("a tab's panel comes from the side of its tab", async ({ page, errors }, info) => {
  only(info.project.name, ["desktop-light-en", "mobile-light-ru"]);
  await open(page, info.project.metadata as Variant, `/projects/${ids().project}`);
  const wide = () => page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
  const shift = () => page.locator(".tab-panel").evaluate((el) => Math.round(new DOMMatrix(getComputedStyle(el).transform).e));
  await page.getByRole("tab").nth(1).click();
  await expect(page.locator(".tab-panel h2").first()).toBeFocused();
  // KIN-485: the chosen tab's mark grows from its middle and the old one's shrinks (180 ms, transform only); the
  // panel itself comes in 120 ms from the tab's side.
  const mark = { el: "button.tab::after", ms: 180, props: ["transform"] };
  const byEl = (a: { el: string }, b: { el: string }) => a.el.localeCompare(b.el);
  expect([...(await running(page))].sort(byEl)).toEqual([mark, mark, { el: "div.tab-panel", ms: 120, props: ["opacity", "transform"] }].sort(byEl));
  expect(await shift()).toBe(8);
  expect(await wide(), "horizontal scroll meanwhile (px)").toBeLessThanOrEqual(0);
  await page.getByRole("tab").nth(0).click();
  await expect.poll(shift).toBe(-8);
  expect(errors).toEqual([]);
});

test("a dialog opens in 180 ms and leaves in 120 ms, with the page usable at once", async ({ page, errors }, info) => {
  only(info.project.name, ["desktop-light-en", "mobile-dark-en"]);
  const phone = info.project.name === "mobile-dark-en";
  const speed = await open(page, info.project.metadata as Variant, "/machines");
  const opener = page.getByRole("button", { name: "Add machine" });
  await opener.click();
  const dialog = page.getByRole("dialog", { name: "Add machine" });
  await expect(dialog.getByRole("heading", { name: "Add machine" })).toBeFocused();
  const moves = phone ? ["transform"] : ["opacity", "transform"];
  expect(await running(page)).toEqual([{ el: "dialog.dialog", ms: 180, props: moves }, { el: "dialog.dialog::backdrop", ms: 180, props: ["opacity"] }]);
  await speed(1);
  await expect.poll(() => running(page)).toEqual([]);
  expect(await dialog.evaluate((d) => getComputedStyle(d).transform)).toBe("none"); // the notices inside are fixed to the screen
  await expect(dialog.locator(".add-runner-token")).toBeVisible();
  const box = await dialog.boundingBox();
  await speed(0.001);
  await page.keyboard.press("Escape");
  await expect(opener).toBeFocused();
  await expect(dialog).toHaveCount(0);
  const leaving = page.locator("dialog[data-leaving]");
  expect(await running(page)).toEqual([{ el: "dialog.dialog", ms: 120, props: moves }, { el: "dialog.dialog::backdrop", ms: 120, props: ["opacity"] }]);
  const left = (await leaving.boundingBox())!;
  for (const side of ["x", "y", "width", "height"] as const) expect(Math.abs(left[side] - box![side]), side).toBeLessThanOrEqual(2);
  // What lies under it takes the click.
  await opener.click();
  await expect(dialog).toBeVisible();
  await speed(1);
  await expect(leaving).toHaveCount(0);
  await expect(dialog).toBeVisible();
  expect(errors).toEqual([]);
});

test("rows close up after the user removed one, and stay still when the list changes by itself", async ({ page, errors }, info) => {
  only(info.project.name, ["desktop-light-en", "mobile-dark-en"]);
  const v = info.project.metadata as Variant;
  let members = ["ann", "bob", "eve"].map((login) => ({ userId: login, login, role: "member" }));
  await prepare(page, v, screens.find((s) => s.name === "projects")!);
  await page.route("**/api/projects/*/members**", (route) => {
    if (route.request().method() === "DELETE") {
      members = members.filter((m) => !route.request().url().endsWith(`/${m.login}`));
      return route.fulfill({ status: 204 });
    }
    return route.fulfill({ json: members });
  });
  await page.emulateMedia({ reducedMotion: "no-preference" });
  await page.goto(`/projects/${ids().project}/members`);
  await settle(page);
  const cdp = await page.context().newCDPSession(page);
  await cdp.send("Animation.enable");
  const rows = async () => (await running(page)).filter((a) => /^(tr|li)(?!\.notice)/.test(a.el)); // a toast (li.notice) is no row
  const toasts = async () => (await running(page)).filter((a) => a.el === "li.notice");
  await page.getByRole("button", { name: "Remove ann" }).click();
  const confirm = page.getByRole("alertdialog").getByRole("button", { name: "Remove" });
  await confirm.click({ trial: true }); // the dialog has arrived
  await cdp.send("Animation.setPlaybackRate", { playbackRate: 0.001 });
  await confirm.click();
  await expect(page.getByRole("button", { name: "Remove ann" })).toHaveCount(0);
  await expect.poll(async () => (await rows()).map((a) => [a.ms, a.props])).toEqual([[180, ["transform"]], [180, ["transform"]]]);
  // The "removed" toast arrives on its own timing: wait for it here, so it never falls into a later measurement.
  await expect.poll(async () => (await toasts()).map((a) => [a.ms, a.props])).toEqual([[180, ["opacity", "transform"]]]);
  await cdp.send("Animation.setPlaybackRate", { playbackRate: 1 });
  await expect.poll(rows).toEqual([]);
  await cdp.send("Animation.setPlaybackRate", { playbackRate: 0.001 });
  // Somebody else removes one: the window gets the focus again and the list is read anew.
  members = members.filter((m) => m.login !== "bob");
  await page.clock.setFixedTime(new Date(Date.parse("2026-12-01T09:05:00Z")));
  await page.evaluate(() => window.dispatchEvent(new Event("visibilitychange")));
  await expect(page.getByRole("button", { name: "Remove bob" })).toHaveCount(0);
  expect(await rows()).toEqual([]);
  expect(errors).toEqual([]);
});

test("nothing moves with reduced motion, view transitions included", async ({ page, errors }, info) => {
  only(info.project.name, ["desktop-light-en", "mobile-dark-en"]);
  await open(page, info.project.metadata as Variant, "/projects", { reduced: true });
  await page.getByRole("navigation", { name: "Main" }).last().getByRole("link", { name: "Tasks" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Tasks" })).toBeFocused();
  expect(await page.evaluate(() => document.getAnimations().length)).toBe(0);
  await page.goto("/machines");
  await settle(page);
  await page.getByRole("button", { name: "Add machine" }).click();
  await expect(page.getByRole("dialog")).toBeVisible();
  expect(await page.evaluate(() => document.getAnimations().length)).toBe(0);
  await page.keyboard.press("Escape");
  await expect(page.locator("dialog")).toHaveCount(0);
  const transition = await page.evaluate(async () => {
    const t = document.startViewTransition(() => document.body.append("."));
    await t.ready;
    const moving = document.getAnimations().length;
    await t.finished;
    return moving;
  });
  expect(transition).toBe(0);
  expect(errors).toEqual([]);
});

test("a browser without the newer APIs changes pages at once", async ({ page, errors }, info) => {
  only(info.project.name, ["desktop-light-en"]);
  await page.addInitScript(() => {
    // What an old WebView lacks; the app must not ask for any of it unguarded.
    for (const [proto, name] of [[Document.prototype, "startViewTransition"], [Element.prototype, "animate"], [HTMLElement.prototype, "showPopover"]] as const)
      delete (proto as unknown as Record<string, unknown>)[name];
  });
  await open(page, info.project.metadata as Variant, "/projects");
  await page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: "Machines" }).click();
  await expect(page.locator("h1")).toBeFocused();
  expect(await running(page)).toEqual([]);
  await page.goto("/machines");
  await settle(page);
  await page.getByRole("button", { name: "Add machine" }).click();
  await page.keyboard.press("Escape");
  await expect(page.locator("dialog")).toHaveCount(0);
  expect(errors).toEqual([]);
});

// KIN-341: the effects of the screens explain a change and then end.
test("a changed number comes from its side, and the page takes a click meanwhile", async ({ page, errors }, info) => {
  only(info.project.name, ["desktop-light-en", "mobile-dark-en"]);
  await recordLayoutShift(page);
  const speed = await open(page, info.project.metadata as Variant, "/?view=overview"); // KIN-657
  await page.locator(".kpi-section .section-toggle").click(); // KIN-643: the metrics are folded at first
  const figure = page.locator(".stat-value").first();
  const week = await figure.textContent();
  const place = () => figure.evaluate((el: HTMLElement) => [el.offsetLeft, el.offsetTop, el.offsetHeight]);
  const before = await place();
  const shifted = (await layoutShift(page)).total;
  await page.getByText("30 days", { exact: true }).click();
  await expect(figure).not.toHaveText(week!);
  const moving = (await running(page)).filter((a) => a.el === "span.figure");
  expect(moving.length).toBeGreaterThan(0);
  for (const a of moving) expect(a).toEqual({ el: "span.figure", ms: 240, props: ["opacity", "transform"] });
  expect(await place()).toEqual(before);
  // The numbers are still on their way, and the choice is already free again.
  await page.getByText("7 days", { exact: true }).click();
  await expect(figure).toHaveText(week!);
  await speed(1);
  await expect.poll(() => running(page)).toEqual([]);
  expect((await layoutShift(page)).total, "the numbers push nothing").toBe(shifted);
  expect(errors).toEqual([]);
});

test.describe("signed out", () => {
  test.use({ storageState: { cookies: [], origins: [] } });

  test("the comb of the sign-in page lights up once while the login is typed, and then stands still", async ({ page, errors }, info) => {
    only(info.project.name, ["desktop-light-en", "mobile-dark-en"]);
    const speed = await open(page, info.project.metadata as Variant, "/", { screen: "login" });
    const cells = await running(page);
    expect(cells.length).toBeGreaterThan(0); // the first ones may have finished before the slow-down
    for (const a of cells) expect(a).toEqual({ el: "path", ms: 480, props: ["opacity", "transform"] });
    const login = page.getByLabel("Login");
    await login.click();
    await page.keyboard.type("demo");
    await expect(login).toHaveValue("demo");
    await speed(1);
    await expect.poll(() => running(page)).toEqual([]);
    await expect(page.locator(".comb path").first()).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBeLessThanOrEqual(0);
    expect(errors).toEqual([]);
  });

  test("the comb is simply there with reduced motion", async ({ page, errors }, info) => {
    only(info.project.name, ["desktop-light-en"]);
    await open(page, info.project.metadata as Variant, "/", { reduced: true, screen: "login" });
    expect(await running(page)).toEqual([]);
    await expect(page.locator(".comb path").first()).toBeVisible();
    expect(errors).toEqual([]);
  });
});
