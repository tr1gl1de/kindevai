import { useCallback, useEffect, useEffectEvent, useRef, useState } from "react";

/**
 * A row of tabs wider than its box scrolls (KIN-179). Keeps the current tab in view, also when the address selects one
 * that starts off-screen or a tab grows (a counter arrives, KIN-306), but not once the user scrolled it away. Returns the
 * side(s) with hidden tabs for `data-more`, which fade out (styles/tabs.css).
 */
export function useTabRow(list: HTMLElement | null, find: (key: string) => HTMLElement | null | undefined, current: string | undefined) {
  const [more, setMore] = useState<"start" | "end" | "both">();
  const measure = useCallback(() => {
    if (!list) return;
    const start = list.scrollLeft > 1;
    const end = list.scrollLeft + list.clientWidth < list.scrollWidth - 1;
    setMore(start && end ? "both" : start ? "start" : end ? "end" : undefined);
  }, [list]);
  // Where the row stood when the current tab was chosen, and where it was scrolled to for it. A change of size places the
  // row anew from the same start, so the place depends on the sizes and not on the order they came in.
  const placed = useRef<{ from: number; to: number }>(undefined);
  // Clear of the fade. Only the row scrolls: scrollIntoView would scroll the page too.
  const show = useEffectEvent((row: HTMLElement, resized: boolean) => {
    const tab = current === undefined ? undefined : find(current);
    if (!tab) return;
    const now = row.scrollLeft;
    const end = Math.max(0, row.scrollWidth - row.clientWidth);
    let from = now;
    if (resized && placed.current) {
      if (Math.abs(now - Math.min(placed.current.to, end)) > 1) return; // the user scrolled the row: it stays there
      from = placed.current.from;
    }
    const fade = 32; // --scroll-fade
    const box = row.getBoundingClientRect();
    const at = tab.getBoundingClientRect();
    const left = at.left - box.left + now;
    const right = at.right - box.left + now;
    let to = from;
    // A side that has more fades: a tab under it is not in view, though it fits (KIN-686).
    if (left < from + (from > 0 ? fade : 0)) to = left - fade;
    else if (right > from + box.width - (from < end ? fade : 0)) to = right - box.width + fade;
    to = Math.min(Math.max(to, 0), end);
    placed.current = { from, to };
    if (to !== now) row.scrollTo?.({ left: to });
  });
  useEffect(() => {
    if (!list) return;
    list.addEventListener("scroll", measure, { passive: true });
    if (typeof ResizeObserver === "undefined") return () => list.removeEventListener("scroll", measure);
    // The observer reports the first sizes by itself, so the fade is measured without a render-time read. It watches the
    // tabs too: one that grows changes neither the row's own size nor its scroll position.
    const ro = new ResizeObserver(() => {
      show(list, true);
      measure();
    });
    const watch = () => {
      ro.disconnect();
      for (const el of [list, ...list.children]) ro.observe(el);
    };
    watch();
    const tabs = new MutationObserver(watch);
    tabs.observe(list, { childList: true });
    return () => {
      list.removeEventListener("scroll", measure);
      ro.disconnect();
      tabs.disconnect();
    };
  }, [list, measure]);
  useEffect(() => {
    if (list && current !== undefined) show(list, false);
  }, [list, current]);
  return more;
}
