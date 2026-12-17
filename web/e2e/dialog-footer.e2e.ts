import { expect, type Locator, type Page } from "@playwright/test";
import type { Variant } from "./support/matrix";
import { ids, miniAppFragment, prepare, settle, test } from "./support/page";
import { screens } from "./support/screens";

// KIN-491: the title and the footer of a dialog are rows of their own and never lie over its content. The body between
// them scrolls (above 480 px of height; below it the dialog scrolls as a whole), and at its end the last line of the form
// (the attachment hint of the new-task dialog) ends above the buttons. Takes no pictures; runs in every variant.
const taskNew = screens.find((s) => s.name === "task-new")!;
test.use({ storageState: JSON.parse(process.env.VISUAL_STATE ?? "{}") });

async function openTaskNew(page: Page, variant: Variant): Promise<Locator> {
  await prepare(page, variant, taskNew);
  await page.goto(taskNew.path(ids()) + (variant.miniApp ? miniAppFragment(variant) : ""));
  await settle(page);
  const dialog = page.getByRole("dialog");
  await expect(dialog).toBeVisible();
  await taskNew.open!(page);
  return dialog;
}

/** Where everything stands, measured in the page: the scrolling part, and the boxes of the title, body, footer and last line. */
const measure = (dialog: Locator) =>
  dialog.evaluate((el: HTMLElement) => {
    const part = (s: string) => el.querySelector<HTMLElement>(s)!;
    const box = (s: string) => part(s).getBoundingClientRect();
    const [head, body, footer] = [box(".dialog-head"), box(".dialog-body"), box(".dialog-actions")] as [DOMRect, DOMRect, DOMRect];
    const lastLine = [...part(".dialog-body").querySelectorAll("*")].reduce((m, n) => (n.getBoundingClientRect().height > 0 ? Math.max(m, n.getBoundingClientRect().bottom) : m), 0);
    const b = part(".dialog-body");
    return {
      dialogScrolls: el.scrollHeight > el.clientHeight,
      bodyScrolls: b.scrollHeight > b.clientHeight,
      bodyScrollsSideways: b.scrollWidth > b.clientWidth,
      under: Math.round(body.bottom - footer.top),
      over: Math.round(head.bottom - body.top),
      hintToFooter: Math.round(footer.top - lastLine),
      footerReach: Math.round(el.getBoundingClientRect().bottom - footer.bottom - (el.offsetHeight - el.clientHeight) / 2),
    };
  });

const scrollTo = (dialog: Locator, where: "top" | "middle" | "end") =>
  dialog.evaluate((el: HTMLElement, w) => {
    const scroller = [el.querySelector<HTMLElement>(".dialog-body")!, el].find((n) => n.scrollHeight > n.clientHeight) ?? el;
    scroller.scrollTo(0, w === "top" ? 0 : w === "end" ? scroller.scrollHeight : (scroller.scrollHeight - scroller.clientHeight) / 2);
  }, where);

test("the body of the new-task dialog scrolls between its title and footer, which never lie over it", async ({ page }, info) => {
  const variant = info.project.metadata as Variant;
  const dialog = await openTaskNew(page, variant);
  await page.setViewportSize({ width: variant.viewport.width, height: 640 }); // a tall tablet shows the whole form
  expect((await measure(dialog)).bodyScrolls, "the form is long enough to scroll").toBe(true);
  for (const where of ["top", "middle", "end"] as const) {
    await scrollTo(dialog, where);
    const m = await measure(dialog);
    expect(m.dialogScrolls, `the dialog itself scrolls (${where})`).toBe(false);
    expect(m.bodyScrollsSideways, `the body scrolls sideways (${where})`).toBe(false);
    expect(m.under, `the body runs ${m.under}px under the footer (${where})`).toBeLessThanOrEqual(0);
    expect(m.over, `the title lies ${m.over}px over the body (${where})`).toBeLessThanOrEqual(0);
  }
  await scrollTo(dialog, "end");
  const end = await measure(dialog);
  expect(end.hintToFooter, "at the end, the last line (the hint) ends above the footer").toBeGreaterThanOrEqual(0);
});

test("on a screen lower than 480px the whole dialog scrolls and its last line still ends above the footer", async ({ page }, info) => {
  const variant = info.project.metadata as Variant;
  const dialog = await openTaskNew(page, variant);
  await page.setViewportSize({ width: variant.viewport.width, height: 400 });
  const low = await measure(dialog);
  expect(low.dialogScrolls, "the dialog scrolls as a whole").toBe(true);
  expect(low.bodyScrolls, "the body does not scroll on its own").toBe(false);
  await scrollTo(dialog, "end");
  const end = await measure(dialog);
  expect(end.hintToFooter, "at the end, the last line ends above the footer").toBeGreaterThanOrEqual(0);
  expect(end.footerReach, "the footer can be scrolled into view").toBeLessThanOrEqual(1);
});
