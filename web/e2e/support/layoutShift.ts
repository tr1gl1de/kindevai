import type { Page } from "@playwright/test";

// How much the page moved by itself while it loaded (KIN-187, KIN-271): the sum of the layout shifts the browser
// recorded without a tap or a key press. The "good" CLS threshold is 0.1.

export interface Shift {
  total: number;
  /** The largest shifts and the elements they moved, with where from and to, for the failure message. */
  worst: string[];
}
type Recorded = { kindevaiShifts: { value: number; what: string }[] };

/** Starts recording; call it before the first navigation. */
export async function recordLayoutShift(page: Page) {
  await page.addInitScript(() => {
    const w = window as unknown as Recorded;
    w.kindevaiShifts = [];
    const name = (n: Node | null | undefined) =>
      n instanceof Element ? `${n.tagName.toLowerCase()}${n.getAttribute("class") ? `.${n.getAttribute("class")!.trim().split(/\s+/).join(".")}` : ""}` : "?";
    new PerformanceObserver((list) => {
      for (const e of list.getEntries() as unknown as { value: number; hadRecentInput: boolean; sources?: { node?: Node | null; previousRect: DOMRect; currentRect: DOMRect }[] }[]) {
        if (!e.hadRecentInput) w.kindevaiShifts.push({ value: e.value, what: (e.sources ?? []).map((s) => `${name(s.node)} y ${s.previousRect.y}→${s.currentRect.y}, height ${s.previousRect.height}→${s.currentRect.height}`).join(" | ") });
      }
    }).observe({ type: "layout-shift", buffered: true });
  });
}

export function layoutShift(page: Page): Promise<Shift> {
  return page.evaluate(() => {
    const all = (window as unknown as Recorded).kindevaiShifts;
    return {
      total: all.reduce((sum, s) => sum + s.value, 0),
      worst: [...all].sort((a, b) => b.value - a.value).slice(0, 3).map((s) => `${s.value.toFixed(3)} ${s.what}`),
    };
  });
}
