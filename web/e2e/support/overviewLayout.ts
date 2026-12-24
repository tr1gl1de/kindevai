import type { Page } from "@playwright/test";

// KIN-185: the Overview's layout rules, measured in the browser (jsdom has no layout): every KPI delta is one line at
// the compact size or larger, the tiles of a row share one height and fill the row (no empty grid cell), and the page
// stays short enough to scan — the overview's own content, from the top of the document to the end of <main>.

export interface OverviewLayout {
  /** Deltas taller than one line, or set below --size-compact (14 px): "text (height px, size px)". */
  deltas: string[];
  /** Rows of KPI tiles with unequal heights or an empty cell: "row N: …". */
  rows: string[];
  /** The bottom of the metrics, the fourth block: everything up to it, counted from the page's top, answers "what now" (KIN-273). */
  metricsBottom: number;
  /** The bottom of the overview's content, counted from the page's top. */
  contentBottom: number;
}

/**
 * KIN-557: the top of the page's own content in document pixels: the top of the main pane plus its padding. The shell's
 * chrome above it (top bar, open-tasks strip, 113 px in the hybrid shell, KIN-396) is not the page, so a page budget
 * counts from here, as it did when the page began at the top of the document. Runs in the browser.
 */
export function pageTopInDocument(): number {
  const main = document.getElementById("main");
  if (!main) return 0;
  return Math.round(main.getBoundingClientRect().top + window.scrollY - main.scrollTop + (parseFloat(getComputedStyle(main).paddingTop) || 0));
}

/**
 * Runs `body(pageTop)` in the browser with the page's top read in the same evaluation, so a pane that scrolls between two
 * reads cannot skew the difference. `body` must not use anything outside itself (it is sent as source).
 */
export function inPageFrame<T>(page: Page, body: (pageTop: number) => T): Promise<T> {
  return page.evaluate(`(${body.toString()})((${pageTopInDocument.toString()})())`) as Promise<T>;
}

/**
 * KIN-549/KIN-557: what the centre column is taller than its page by. The centre's own border sits outside its content
 * box, so it is not a stretch (the 1 px frame of a floating panel, 2 px in all); a pane stretching the row is. Runs in
 * the browser.
 */
export function centreStretch(): number {
  const main = document.getElementById("main");
  const centre = document.querySelector<HTMLElement>(".wb-centre");
  if (!main || !centre) return 0;
  const others = [...centre.children].filter((c) => c !== main).reduce((h, c) => h + c.getBoundingClientRect().height, 0);
  return Math.round(centre.clientHeight - others - main.getBoundingClientRect().height);
}

/**
 * KIN-567: what is left of the window under the one-screen frame (the hybrid shell) and what the window can scroll: both 0,
 * for a short page and a long one, on screen and in the full-page picture's window. null without the frame (a phone).
 * Runs in the browser.
 */
export function frameGap(): { under: number; scroll: number } | null {
  const frame = document.querySelector<HTMLElement>(".workbench");
  if (!frame) return null;
  const pad = parseFloat(getComputedStyle(document.body).paddingBottom) || 0;
  return {
    under: Math.round(window.innerHeight - pad - frame.getBoundingClientRect().bottom),
    scroll: Math.max(0, document.documentElement.scrollHeight - window.innerHeight),
  };
}

/**
 * KIN-549/KIN-557: the blank part at the pane's scrollable end under the page's last content, less the pane's padding
 * (the KIN-505 failure: an empty dvh-sized box, which does not count as content). Only a pane that scrolls has one: a short page in a tall pane is free room,
 * not a tail. Runs in the browser.
 */
export function blankTail(): number {
  const main = document.getElementById("main");
  if (!main || main.scrollHeight <= main.clientHeight) return 0;
  const end = main.getBoundingClientRect().top - main.scrollTop + main.scrollHeight;
  let last = 0;
  for (const el of main.querySelectorAll<HTMLElement>("*")) {
    const r = el.getBoundingClientRect();
    const cs = getComputedStyle(el);
    if (r.height <= 0 || cs.position === "fixed") continue;
    // Only what shows: text of its own, media or a control, or a border. An empty box (a dvh-sized spacer) is the tail itself.
    const own = [...el.childNodes].some((n) => n.nodeType === Node.TEXT_NODE && !!n.textContent?.trim());
    const media = /^(IMG|SVG|CANVAS|VIDEO|INPUT|BUTTON|SELECT|TEXTAREA|HR|PROGRESS|METER)$/i.test(el.tagName);
    const border = ["Top", "Right", "Bottom", "Left"].some((side) => parseFloat(cs.getPropertyValue(`border-${side.toLowerCase()}-width`)) > 0 && cs.getPropertyValue(`border-${side.toLowerCase()}-style`) !== "none");
    if (own || media || border) last = Math.max(last, r.bottom);
  }
  const pad = parseFloat(getComputedStyle(main).paddingBottom) || 0;
  return Math.round(end - pad - last);
}

export async function measureOverview(page: Page): Promise<OverviewLayout> {
  return inPageFrame(page, (pageTop): OverviewLayout => {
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
    return { deltas, rows, metricsBottom: Math.round((metrics?.bottom ?? 0) + window.scrollY - pageTop), contentBottom: Math.round((last?.bottom ?? 0) + window.scrollY - pageTop) };
  });
}

/**
 * KIN-561: a phone's tab bar is away while a field has the focus, and returns a moment after the field loses it, taking its
 * room from the page. A picture is of the page once the bar is back. Runs in the browser.
 */
export async function tabBarBack(): Promise<void> {
  const frame = () => new Promise((next) => requestAnimationFrame(next));
  const bar = document.querySelector(".tab-bar");
  if (!bar || document.querySelector('main :is(textarea, input:not([type="checkbox"], [type="radio"], [type="file"], [type="range"])):focus')) return;
  while (getComputedStyle(bar).visibility !== "visible" || parseFloat(getComputedStyle(document.documentElement).getPropertyValue("--typing-room")) > 0) await frame();
  await frame(); // the app's size observers have answered
  await frame();
}

/**
 * Lets the frame's page flow for the full-page picture; returns what its pane still cuts off (px). A stylesheet, not inline
 * styles: a capture passes through a 1×1 window, where the shell drops its side panels and mounts new ones, which must be
 * flat too (KIN-561). Through the CSSOM: the server's CSP refuses a <style> tag. Runs in the browser.
 */
export function flattenFrame(): number {
  (window as { kdvHoldMedia?: boolean }).kdvHoldMedia = true;
  // The capture's small window also moves what a box was scrolled to (a chat at a message): put it back.
  // One that stood at its end goes to its end: its height may still change after this (a phone's tab bar comes back 240 ms
  // after the field loses the focus), and the old number would then be a scroll up, which a chat takes for the reader's (KIN-633).
  const scrolled = [...document.querySelectorAll("*")].filter((e) => e.scrollTop > 0)
    .map((e) => [e, e.scrollTop >= e.scrollHeight - e.clientHeight - 1 ? Infinity : e.scrollTop] as const);
  const restore = () => scrolled.forEach(([e, top]) => (e.scrollTop = Math.min(top, e.scrollHeight)));
  window.addEventListener("resize", restore);
  // And after the app's own size observers, which are told in the order they were made (a chat following its end).
  new ResizeObserver(restore).observe(document.documentElement);
  const workbench = document.querySelector<HTMLElement>(".workbench");
  const rules = [
    ".shell, .workbench { height: auto !important; overflow: visible !important }",
    ".wb-rail, .wb-left, .wb-right { contain: size !important }",
    "#main { overflow-y: visible !important }",
  ];
  if (workbench) rules.push(`.workbench { min-height: ${workbench.getBoundingClientRect().height}px !important }`);
  const sheet = new CSSStyleSheet();
  sheet.replaceSync(rules.join("\n"));
  document.adoptedStyleSheets = [...document.adoptedStyleSheets, sheet];
  const main = document.getElementById("main");
  return main ? main.scrollHeight - main.clientHeight : 0;
}

/**
 * A full-page capture passes through a 1×1 window: the app would see a phone for a moment, drop its side panels and mount
 * new ones, whose chat scrolls elsewhere (KIN-561). Once `window.kdvHoldMedia` is set (flattenFrame), every media query
 * answers as it did last. Installed before the app loads; runs in the browser.
 */
export function holdableMedia(): void {
  const real = Object.getOwnPropertyDescriptor(MediaQueryList.prototype, "matches")!.get!;
  const last = new Map<string, boolean>();
  Object.defineProperty(MediaQueryList.prototype, "matches", {
    configurable: true,
    get(this: MediaQueryList) {
      const held = (window as { kdvHoldMedia?: boolean }).kdvHoldMedia ? last.get(this.media) : undefined;
      if (held !== undefined) return held;
      const now = real.call(this) as boolean;
      last.set(this.media, now);
      return now;
    },
  });
}
