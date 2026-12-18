import { expect, type Page } from "@playwright/test";
import type { Variant } from "./support/matrix";
import { ids, prepare, settle, test } from "./support/page";
import { screens } from "./support/screens";

// KIN-284: a walk through the main pages with the Tab key alone. Everything it stops at shows its focus, has a name and is
// in view, not under the header or a bar at the bottom edge (WCAG 2.4.3, 2.4.7, 2.4.11, 4.1.2), and the walk gets to the
// end of the page: nothing keeps the focus. Takes no pictures.
test.use({ storageState: JSON.parse(process.env.VISUAL_STATE ?? "{}") });

const walks = ["overview", "inbox", "approval", "board", "issue", "tasks", "task-blocked", "task-chat", "machines", "machine-access", "github-runners", "server-policy", "settings", "users", "account-notifications"];

interface Stop {
  what: string;
  name: string;
  focusShown: boolean;
  inView: boolean;
  covered: string;
  jump: boolean;
}

const stop = (page: Page) =>
  page.evaluate((): Stop | null => {
    const el = document.activeElement as HTMLElement | null;
    if (!el || el === document.body) return null;
    const shows = (x: Element, pseudo?: string) => {
      const s = getComputedStyle(x, pseudo);
      return (s.outlineStyle !== "none" && parseFloat(s.outlineWidth) >= 1) || s.boxShadow !== "none";
    };
    // What the user looks at: the button that stands for a hidden file field.
    const seen = (el.classList.contains("visually-hidden") && el.nextElementSibling) || el;
    const box = seen.getBoundingClientRect();
    const x = Math.min(Math.max(box.left + box.width / 2, 0), innerWidth - 1);
    const y = Math.min(Math.max(box.top + Math.min(box.height / 2, 20), 0), innerHeight - 1);
    const top = document.elementFromPoint(x, y);
    // KIN-434: a checkbox, radio or switch is a <button> in its <label> (Radix): named by the label like an input.
    const labelled = el instanceof HTMLInputElement || el instanceof HTMLSelectElement || el instanceof HTMLTextAreaElement || el instanceof HTMLButtonElement;
    const label = labelled ? [...(el.labels ?? [])].map((l) => l.textContent).join(" ") : "";
    const by = (el.getAttribute("aria-labelledby") ?? "").split(" ").map((id) => document.getElementById(id)?.textContent ?? "").join(" ");
    const related = !!top && (seen.contains(top) || top.contains(seen) || (el as HTMLInputElement).labels?.[0]?.contains(top));
    return {
      what: `${el.tagName.toLowerCase()}.${el.className} "${(el.textContent ?? "").trim().slice(0, 40)}"`,
      name: (el.getAttribute("aria-label") || by || label || el.textContent || el.title).trim(),
      // On itself, or where it is drawn instead: the whole row of a list (::after), a tree item's row (its first child), the
      // button next to a hidden file field.
      // KIN-430: a field in a frame that draws the ring for it (ui/Composer: the frame's outline at :focus-within).
      focusShown: shows(el) || shows(el, "::after") || [el.firstElementChild, el.nextElementSibling].some((near) => !!near && shows(near)) ||
        (!!el.parentElement && el.parentElement.matches(":focus-within") && getComputedStyle(el.parentElement).outlineStyle !== "none" &&
          parseFloat(getComputedStyle(el.parentElement).outlineWidth) >= 1),
      inView: box.bottom > 0 && box.top < innerHeight && box.right > 0 && box.left < innerWidth,
      // KIN-501: the floating "Jump to latest" button of a chat list never overlaps anything focused in the message list, not even by an edge (KIN-502).
      jump: !!el.closest(".message-list") && [...document.querySelectorAll(".message-list-jump")].some((j) => {
        const b = j.getBoundingClientRect();
        return b.width > 0 && box.left < b.right && box.right > b.left && box.top < b.bottom && box.bottom > b.top;
      }),
      covered: related ? "" : top ? `${top.tagName.toLowerCase()}.${top.className}` : "nothing",
    };
  });

for (const name of walks) {
  test(`${name} can be walked with the Tab key`, async ({ page }, info) => {
    test.skip(!["desktop-light-en", "mobile-dark-ru"].includes(info.project.name), "one desktop and one phone");
    const s = screens.find((x) => x.name === name)!;
    await prepare(page, info.project.metadata as Variant, s);
    await page.goto(s.path(ids()));
    await settle(page);
    // The page puts the focus on its heading; the walk starts above it, at the first thing a keyboard meets.
    await page.locator(".skip-link").focus();
    expect((await stop(page))?.what, "the first stop").toContain("skip-link");
    const bad: string[] = [];
    let stops = 1;
    let sawJump = false;
    for (; stops < 250; stops++) {
      // The overlap check proves something only if the button was there at some point of the walk.
      sawJump ||= (await page.locator(".message-list-jump").count()) > 0;
      await page.keyboard.press("Tab");
      const at = await stop(page);
      if (!at) break; // past the last control: the browser's own
      const wrong = [!at.name && "no name", !at.focusShown && "focus not shown", !at.inView && "out of view", at.covered && `under ${at.covered}`, at.jump && "overlaps the jump button"].filter(Boolean);
      if (wrong.length) bad.push(`${at.what}: ${wrong.join(", ")}`);
    }
    expect(bad).toEqual([]);
    // On the phone the approval chat overflows its box; on the wide screen it fits.
    if (name === "approval" && info.project.name === "mobile-dark-ru") expect(sawJump, "the jump button showed during the walk").toBe(true);
    expect(stops, "the walk ends").toBeLessThan(250);
    expect(stops, "controls on the page").toBeGreaterThan(8);
  });
}
