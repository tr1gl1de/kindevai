import type { Page } from "@playwright/test";

// KIN-185: the Overview's layout rules, measured in the browser (jsdom has no layout): every KPI delta is one line at
// the compact size or larger, the tiles of a row share one height and fill the row (no empty grid cell), and the page
// stays short enough to scan — the overview's own content, from the top of the document to the end of <main>.

export interface OverviewLayout {
  /** Deltas taller than one line, or set below --size-compact (14 px): "text (height px, size px)". */
  deltas: string[];
  /** Rows of KPI tiles with unequal heights or an empty cell: "row N: …". */
  rows: string[];
  /** The bottom of the metrics, the fourth block: everything up to it answers "what now" (KIN-273). */
  metricsBottom: number;
  /** The bottom of the overview's content in document pixels. */
  contentBottom: number;
}

export function measureOverview(page: Page): Promise<OverviewLayout> {
  return page.evaluate(() => {
    const deltas: string[] = [];
    for (const d of document.querySelectorAll<HTMLElement>(".stat-delta")) {
      const cs = getComputedStyle(d);
      const line = parseFloat(cs.lineHeight);
      const size = parseFloat(cs.fontSize);
      const h = d.getBoundingClientRect().height;
      if (h > line + 1 || size < 14) deltas.push(`${d.textContent} (${Math.round(h)} px, ${size} px)`);
    }
    const rows: string[] = [];
    const grid = document.querySelector<HTMLElement>(".stat-tiles");
    if (grid) {
      const g = grid.getBoundingClientRect();
      const byTop = new Map<number, DOMRect[]>();
      for (const li of grid.querySelectorAll<HTMLElement>(":scope > .stat-tile")) {
        const r = li.getBoundingClientRect();
        const key = Math.round(r.top);
        byTop.set(key, [...(byTop.get(key) ?? []), r]);
      }
      [...byTop.values()].forEach((rs, i) => {
        const heights = rs.map((r) => Math.round(r.height));
        if (new Set(heights).size > 1) rows.push(`row ${i + 1}: heights ${heights.join("/")}`);
        const left = Math.min(...rs.map((r) => r.left));
        const right = Math.max(...rs.map((r) => r.right));
        if (left - g.left > 1 || g.right - right > 1) rows.push(`row ${i + 1}: empty cell (${Math.round(g.right - right)} px left)`);
      });
    }
    const main = document.querySelector("main");
    const last = main?.lastElementChild?.getBoundingClientRect();
    const metrics = document.querySelector(".kpi-section")?.getBoundingClientRect();
    return { deltas, rows, metricsBottom: Math.round((metrics?.bottom ?? 0) + window.scrollY), contentBottom: Math.round((last?.bottom ?? 0) + window.scrollY) };
  });
}
