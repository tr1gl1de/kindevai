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
  // Where the current tab was in the row, and how wide the row's box, when they were last laid out.
  const seen = useRef<{ left: number; right: number; width: number }>(undefined);
  // Clear of the fade. Only the row scrolls: scrollIntoView would scroll the page too.
  const show = useEffectEvent((row: HTMLElement, resized: boolean) => {
    const tab = current === undefined ? undefined : find(current);
    if (!tab) return;
    const box = row.getBoundingClientRect();
    const at = tab.getBoundingClientRect();
    const was = seen.current;
    const from = row.scrollLeft;
    seen.current = { left: at.left - box.left + from, right: at.right - box.left + from, width: box.width };
    if (resized && was && (was.left < from - 1 || was.right > from + was.width + 1)) return; // the user scrolled it away
    const fade = 32; // --scroll-fade
    if (at.left < box.left) row.scrollBy?.({ left: at.left - box.left - fade });
    else if (at.right > box.right) row.scrollBy?.({ left: at.right - box.right + fade });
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
