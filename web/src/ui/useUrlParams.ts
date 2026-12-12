import { useCallback, useLayoutEffect, useRef } from "react";
import { useNavigationType, useSearchParams } from "react-router";

/**
 * The page's filters in the URL (KIN-300): useSearchParams whose changes add up. The router draws a new address in a
 * transition, so a second change may come before the first is drawn; useSearchParams would build it from the old
 * address and undo the first. Here a change edits the address written last. It replaces the history entry.
 */
export function useUrlParams(): [URLSearchParams, (edit: (p: URLSearchParams) => void) => void] {
  const [params, setParams] = useSearchParams();
  const type = useNavigationType();
  const written = useRef<URLSearchParams | null>(null); // the last change, until it is drawn
  useLayoutEffect(() => {
    // Drawn, or overtaken by another navigation (a link, the back button): the address shown counts again.
    if (type !== "REPLACE" || written.current?.toString() === params.toString()) written.current = null;
  }, [type, params]);
  const change = useCallback(
    (edit: (p: URLSearchParams) => void) => {
      const next = new URLSearchParams(written.current ?? params);
      edit(next);
      written.current = next;
      setParams(next, { replace: true });
    },
    [params, setParams],
  );
  return [params, change];
}
