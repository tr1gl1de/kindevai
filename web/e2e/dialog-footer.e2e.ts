import { expect } from "@playwright/test";
import type { Variant } from "./support/matrix";
import { ids, miniAppFragment, prepare, settle, test } from "./support/page";
import { screens } from "./support/screens";

// KIN-491: the sticky footer of a dialog never covers content: scrolled to its end, the last line of the form (the
// attachment hint of the new-task dialog) ends above the buttons. Takes no pictures; runs in every variant.
const taskNew = screens.find((s) => s.name === "task-new")!;
test.use({ storageState: JSON.parse(process.env.VISUAL_STATE ?? "{}") });

test("the footer and the title of the new-task dialog never lie over its content, scrolled or not", async ({ page }, info) => {
  const variant = info.project.metadata as Variant;
  await prepare(page, variant, taskNew);
  await page.goto(taskNew.path(ids()) + (variant.miniApp ? miniAppFragment(variant) : ""));
  await settle(page);
  const dialog = page.getByRole("dialog");
  await expect(dialog).toBeVisible();
  await taskNew.open!(page);

  // The body is the part that scrolls: wherever it stands, its box lies between the title and the footer.
  const overlap = () =>
    dialog.evaluate((el) => {
      const head = el.querySelector(".dialog-head")!.getBoundingClientRect();
      const body = el.querySelector(".dialog-body")!.getBoundingClientRect();
      const footer = el.querySelector(".dialog-actions")!.getBoundingClientRect();
      const scroller = [el, el.querySelector(".dialog-body")!].find((n) => n.scrollHeight > n.clientHeight);
      return { under: Math.round(body.bottom - footer.top), over: Math.round(head.bottom - body.top), scrolls: !!scroller };
    });
  const stand = async (where: "top" | "middle" | "end") => {
    await dialog.evaluate((el, w) => {
      const scroller = [el.querySelector(".dialog-body")!, el].find((n) => n.scrollHeight > n.clientHeight) ?? el;
      scroller.scrollTo(0, w === "top" ? 0 : w === "end" ? scroller.scrollHeight : (scroller.scrollHeight - scroller.clientHeight) / 2);
    }, where);
    return overlap();
  };
  for (const where of ["top", "middle", "end"] as const) {
    const o = await stand(where);
    expect(o.under, `the body runs ${o.under}px under the footer (${where})`).toBeLessThanOrEqual(0);
    expect(o.over, `the title lies ${o.over}px over the body (${where})`).toBeLessThanOrEqual(0);
  }
});
