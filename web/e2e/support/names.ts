import type { Page } from "@playwright/test";

// KIN-195: how Name (src/ui/CliText.tsx) wraps, measured in the browser with the app's own stylesheet (jsdom has no
// layout). The fixtures are Name's markup, which its unit tests pin: parts split after each "/" with a <wbr> between,
// each run of hyphens glued to the character after it.

/** Name's markup for a name. */
export function nameMarkup(name: string): string {
  const esc = (s: string) => s.replace(/&/g, "&amp;").replace(/</g, "&lt;");
  const part = (p: string) =>
    p.split(/(-+[^-]?)/u).map((s, i) => (i % 2 === 1 ? `<span class="name-glue">${esc(s)}</span>` : esc(s))).join("");
  return `<span class="name-text">${name.split(/(?<=\/)/).map((p) => `<span class="name-part">${part(p)}</span>`).join("<wbr>")}</span>`;
}

export interface NameLayout {
  /** The name's line boxes (one per line it takes). */
  lines: number;
  /** How far the name reaches past its box's right edge (px, ≤ 0 when it stays inside). */
  overflow: number;
  /** The text of each line of the name. */
  text: string[];
}

/**
 * Lays out `before` + the name in a box `width` px wide on the current page (width "fit" = the name's own one-line
 * width plus 4 px: it fits alone on a line, not after `before`) and reports how the name wrapped.
 */
export function layOutName(page: Page, name: string, before: string, width: number | "fit"): Promise<NameLayout> {
  return page.evaluate(
    ([html, lead, w]) => {
      const box = document.createElement("p");
      box.style.cssText = "position:absolute;left:0;top:0;margin:0;padding:0";
      box.textContent = lead as string;
      box.insertAdjacentHTML("beforeend", html as string);
      document.body.append(box);
      const el = box.querySelector<HTMLElement>(".name-text")!;
      box.style.width = w === "fit" ? `${Math.ceil(nameWidth(el)) + 4}px` : `${w}px`;
      // One line box per distinct top of the name's characters.
      const tops = new Map<number, string>();
      const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
      for (let n = walker.nextNode(); n; n = walker.nextNode()) {
        const text = n.textContent ?? "";
        for (let i = 0; i < text.length; i++) {
          const r = document.createRange();
          r.setStart(n, i);
          r.setEnd(n, i + 1);
          const top = Math.round(r.getBoundingClientRect().top);
          tops.set(top, (tops.get(top) ?? "") + text[i]);
        }
      }
      const overflow = Math.max(...Array.from(el.getClientRects(), (r) => r.right)) - box.getBoundingClientRect().right;
      box.remove();
      return { lines: tops.size, overflow: Math.round(overflow), text: [...tops.entries()].sort((a, b) => a[0] - b[0]).map(([, t]) => t) };

      function nameWidth(e: HTMLElement): number {
        const probe = e.cloneNode(true) as HTMLElement;
        probe.style.whiteSpace = "nowrap";
        const host = document.createElement("p");
        host.style.cssText = "position:absolute;left:0;top:0;margin:0;width:max-content";
        host.append(probe);
        document.body.append(host);
        const measured = probe.getBoundingClientRect().width;
        host.remove();
        return measured;
      }
    },
    [nameMarkup(name), before, width] as const,
  );
}
