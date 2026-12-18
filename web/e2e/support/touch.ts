import type { Page } from "@playwright/test";

// KIN-155 (asked by KIN-163): on phones and in the Mini App every tap target is at least 44×44 px (the app's --tap).
// What counts as the target:
// - buttons, standalone links, summary, select, [role=button|tab|menuitem|switch];
// - a checkbox, radio or file input, or a [role=checkbox|radio|switch] box (KIN-434), wrapped in (or named by) a
//   <label>: the label's box;
// - a stretched link (its ::after covers the row card, DataTable on phones): the card's box;
// - links inside running text are exempt (WCAG 2.5.8 "inline" exception), as are hidden and off-screen elements
//   (the skip link until focused).
// The rendered check complements the CSS contract in src/test/layout.test.ts.

export const TAP = 44;

export interface SmallTarget {
  target: string;
  width: number;
  height: number;
}

export async function smallTouchTargets(page: Page, min = TAP): Promise<SmallTarget[]> {
  return page.evaluate((least) => {
    const sel = 'a[href], button, summary, select, input:not([type="hidden"]), [role="button"], [role="tab"], [role="menuitem"], [role="switch"]';
    const describe = (el: Element): string => {
      const id = el.id ? `#${el.id}` : "";
      const cls = typeof el.className === "string" && el.className.trim() ? "." + el.className.trim().split(/\s+/).join(".") : "";
      const name = (el.getAttribute("aria-label") ?? el.textContent ?? "").trim().replace(/\s+/g, " ").slice(0, 40);
      return `${el.tagName.toLowerCase()}${id}${cls}${name ? ` "${name}"` : ""}`;
    };
    const inRunningText = (el: Element): boolean => {
      if (el.tagName !== "A" || getComputedStyle(el).display !== "inline") return false;
      const own = (el.textContent ?? "").trim().length;
      const around = (el.parentElement?.textContent ?? "").trim().length;
      return around > own;
    };
    const box = (el: Element): DOMRect => {
      const type = (el as HTMLInputElement).type;
      // KIN-434: the boxes of ui/Choice are Radix buttons with these roles, wrapped in their label like an input.
      const choice = /^(checkbox|radio|switch)$/.test(el.getAttribute("role") ?? "");
      if ((el.tagName === "INPUT" && (type === "checkbox" || type === "radio" || type === "file")) || choice) {
        const label = el.closest("label") ?? (el.id ? document.querySelector(`label[for="${CSS.escape(el.id)}"]`) : null);
        if (label) return label.getBoundingClientRect();
      }
      const after = getComputedStyle(el, "::after");
      if (after.content !== "none" && after.position === "absolute") {
        // The containing block of the ::after: the nearest positioned ancestor (offsetParent would stop at a <td>).
        let card = el.parentElement;
        while (card && getComputedStyle(card).position === "static") card = card.parentElement;
        if (card) return card.getBoundingClientRect();
      }
      return el.getBoundingClientRect();
    };
    const out: { target: string; width: number; height: number }[] = [];
    for (const el of Array.from(document.querySelectorAll(sel))) {
      // The gallery draws the pressed state, which is a little smaller; a target is measured at rest (KIN-333).
      if ((el as HTMLElement).dataset.show === "active") continue;
      const style = getComputedStyle(el);
      if (style.visibility === "hidden" || style.display === "none" || (el as HTMLElement).inert) continue;
      if ((el as HTMLInputElement).type === "hidden" || el.closest("[hidden], [inert]")) continue;
      const own = el.getBoundingClientRect();
      if (own.width <= 1 || own.height <= 1) continue; // display: contents, collapsed or visually hidden
      if (own.right <= 0 || own.bottom <= 0 || own.left >= document.documentElement.clientWidth) continue;
      if (inRunningText(el)) continue;
      const r = box(el);
      // Half a pixel of slack for subpixel layout (44px of 0.5px borders + padding can round to 43.98).
      if (r.width < least - 0.5 || r.height < least - 0.5) {
        out.push({ target: describe(el), width: Math.round(r.width * 10) / 10, height: Math.round(r.height * 10) / 10 });
      }
    }
    return out;
  }, min);
}
