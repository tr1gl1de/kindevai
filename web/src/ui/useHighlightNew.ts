import { useEffect, useRef, type RefObject } from "react";

/**
 * Marks list items that arrived after the list was first shown (KIN-161): the item at the same index as a new key
 * gets data-fresh="true", which the stylesheet highlights briefly (off with reduced motion). Items present on the
 * first render are never marked, so opening a page does not flash its whole history: while that is loading, give no keys.
 * What has been there before is no news when it comes back or moves; keys beyond the shown items only tell what is known.
 */
export function useHighlightNew(list: RefObject<HTMLElement | null>, keys: readonly string[] | undefined) {
  const seen = useRef<Set<string> | null>(null);
  const signature = keys?.join("\u0000");
  useEffect(() => {
    if (signature === undefined) return;
    const current = signature === "" ? [] : signature.split("\u0000");
    const before = seen.current;
    if (before && list.current) {
      current.forEach((k, i) => {
        if (!before.has(k)) list.current?.children[i]?.setAttribute("data-fresh", "true");
      });
    }
    seen.current = new Set([...(before ?? []), ...current]);
  }, [list, signature]);
}
