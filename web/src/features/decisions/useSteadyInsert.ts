import { useLayoutEffect, useRef, useState } from "react";

/** The box that scrolls the element: the nearest one that can, else the page. */
function scrollerOf(el: Element): Element {
  for (let p = el.parentElement; p; p = p.parentElement) {
    if (p.scrollHeight > p.clientHeight && /auto|scroll/.test(getComputedStyle(p).overflowY)) return p;
  }
  return document.scrollingElement ?? document.documentElement;
}

/**
 * KIN-569: cards that come in after the screen is drawn must not move what the reader is using. A change of the list is
 * put on the screen one step later than it arrives: where the focused element stands is read before and after, and its
 * box is scrolled by the difference. A card that goes away leaves at once and is not compensated; without a focused
 * element the reading place is left to the browser's scroll anchoring. Returns the ids to draw now.
 */
export function useSteadyInsert(ids: string[]): ReadonlySet<string> {
  const wanted = ids.join(" ");
  const [placed, setPlaced] = useState(wanted);
  const before = useRef<{ el: Element; top: number } | null>(null);
  useLayoutEffect(() => {
    if (wanted === placed) return;
    const el = document.activeElement;
    before.current = el && el !== document.body ? { el, top: el.getBoundingClientRect().top } : null;
    // oxlint-disable-next-line react/set-state-in-effect -- the position has to be read before the cards are drawn (a layout measurement)
    setPlaced(wanted);
  }, [wanted, placed]);
  useLayoutEffect(() => {
    const was = before.current;
    before.current = null;
    if (!was?.el.isConnected) return;
    const moved = was.el.getBoundingClientRect().top - was.top;
    if (moved) scrollerOf(was.el).scrollTop += moved;
    // oxlint-disable-next-line react/exhaustive-effect-dependencies -- `placed` is the trigger: run once the cards are drawn
  }, [placed]);
  return new Set(placed.split(" "));
}
