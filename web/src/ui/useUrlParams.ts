import { useCallback, useLayoutEffect, useRef } from "react";
import { useNavigationType, useSearchParams } from "react-router";

/**
 * The page's filters in the URL (KIN-300): useSearchParams whose changes add up. The router draws a new address in a
 * transition, so a second change may come before the first is drawn; useSearchParams would build it from the old
 * address and undo the first. Here a change edits the address written last, also when it comes late from an earlier drawing (a
 * timer). It replaces the history entry.
 */
export function useUrlParams(): [URLSearchParams, (edit: (p: URLSearchParams) => void) => void] {
  const [params, setParams] = useSearchParams();
  const type = useNavigationType();
  const shown = useRef(params);
  const written = useRef<URLSearchParams | null>(null); // the last change, until it is drawn
  useLayoutEffect(() => {
    shown.current = params;
    // Drawn, or overtaken by another navigation (a link, the back button): the address shown counts again.
    if (type !== "REPLACE" || written.current?.toString() === params.toString()) written.current = null;
  }, [type, params]);
  const change = useCallback(
    (edit: (p: URLSearchParams) => void) => {
      const next = new URLSearchParams(written.current ?? shown.current);
      edit(next);
      written.current = next;
      setParams(next, { replace: true });
    },
    [setParams],
  );
  return [params, change];
}
