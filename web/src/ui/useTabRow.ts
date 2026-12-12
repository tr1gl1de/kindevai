import { useCallback, useEffect, useEffectEvent, useState } from "react";

/**
 * A row of tabs wider than its box scrolls (KIN-179). Keeps the current tab in view, also when the address selects one
 * that starts off-screen, and returns the side(s) with hidden tabs for `data-more`, which fade out (styles/tabs.css).
 */
export function useTabRow(list: HTMLElement | null, find: (key: string) => HTMLElement | null | undefined, current: string | undefined) {
  const [more, setMore] = useState<"start" | "end" | "both">();
  const measure = useCallback(() => {
    if (!list) return;
    const start = list.scrollLeft > 1;
    const end = list.scrollLeft + list.clientWidth < list.scrollWidth - 1;
    setMore(start && end ? "both" : start ? "start" : end ? "end" : undefined);
  }, [list]);
  useEffect(() => {
    if (!list) return;
    // The observer reports the first size by itself, so the fade is measured without a render-time read.
    list.addEventListener("scroll", measure, { passive: true });
    const ro = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(measure);
    ro?.observe(list);
    return () => {
      list.removeEventListener("scroll", measure);
      ro?.disconnect();
    };
  }, [list, measure]);
  // Clear of the fade. Only the row scrolls: scrollIntoView would scroll the page too.
  const show = useEffectEvent((row: HTMLElement, key: string) => {
    const tab = find(key);
    if (!tab) return;
    const box = row.getBoundingClientRect();
    const at = tab.getBoundingClientRect();
    const fade = 32; // --scroll-fade
    if (at.left < box.left) row.scrollBy?.({ left: at.left - box.left - fade });
    else if (at.right > box.right) row.scrollBy?.({ left: at.right - box.right + fade });
  });
  useEffect(() => {
    if (list && current !== undefined) show(list, current);
  }, [list, current]);
  return more;
}
