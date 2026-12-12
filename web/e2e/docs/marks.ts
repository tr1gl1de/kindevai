// KIN-294: numbered markers over a page, drawn in the page itself so they use the app's font. A popover is in the top
// layer, so the markers lie above an open dialog too.
import type { Locator, Page } from "@playwright/test";

export interface Box {
  x: number;
  y: number;
  width: number;
  height: number;
}

/** Space around what is shown: an outline and half a number stand out of their target. */
const PAD = 18;

/** The smallest box around all of them with the padding, inside the page. Whole pixels, so a picture never blurs. */
export function frame(boxes: Box[], page: { width: number; height: number }, pad = PAD): Box {
  const left = Math.max(0, Math.floor(Math.min(...boxes.map((b) => b.x)) - pad));
  const top = Math.max(0, Math.floor(Math.min(...boxes.map((b) => b.y)) - pad));
  const right = Math.min(page.width, Math.ceil(Math.max(...boxes.map((b) => b.x + b.width)) + pad));
  const bottom = Math.min(page.height, Math.ceil(Math.max(...boxes.map((b) => b.y + b.height)) + pad));
  return { x: left, y: top, width: right - left, height: bottom - top };
}

export async function boxOf(l: Locator, what: string): Promise<Box> {
  const box = await l.boundingBox();
  if (!box || box.width < 1 || box.height < 1) throw new Error(`${what} has no size on the page`);
  return box;
}

/** Draws an outline and the number of the step at the top right corner of each box (labels start at the left). Brand colours: Honey and Charcoal (docs/brand). */
export async function drawMarks(page: Page, boxes: Box[]) {
  await page.evaluate((list) => {
    const layer = document.createElement("div");
    layer.popover = "manual";
    Object.assign(layer.style, { position: "fixed", inset: "0", width: "100vw", height: "100vh", margin: "0", padding: "0", border: "0", background: "transparent", overflow: "visible", pointerEvents: "none" });
    for (const [i, b] of list.entries()) {
      const ring = document.createElement("div");
      Object.assign(ring.style, {
        position: "absolute", left: `${b.x - 4}px`, top: `${b.y - 4}px`, width: `${b.width + 8}px`, height: `${b.height + 8}px`, boxSizing: "border-box",
        border: "3px solid #ffb928", borderRadius: "12px", outline: "1px solid #242420",
      });
      const number = document.createElement("div");
      number.textContent = String(i + 1);
      Object.assign(number.style, {
        position: "absolute", left: `${b.x + b.width - 11}px`, top: `${b.y - 15}px`, width: "26px", height: "26px", boxSizing: "border-box", borderRadius: "50%",
        background: "#242420", color: "#ffb928", border: "2px solid #ffb928", font: "800 14px/22px 'Nunito Sans Variable', sans-serif", textAlign: "center",
      });
      layer.prepend(ring); // every number above every outline
      layer.append(number);
    }
    document.body.append(layer);
    layer.showPopover();
  }, boxes);
}
