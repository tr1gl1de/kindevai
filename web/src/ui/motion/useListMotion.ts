import { useCallback, useLayoutEffect, useRef } from "react";
import { DURATION, EASE, play } from "./motion";

/** How long the server may take to show the user's change; after that a change is somebody else's. */
const EXPECT_MS = 5000;

/** Places in the list itself, so what moves the list as a whole does not count. Unlike rectangles they ignore transforms. */
function places(list: HTMLElement) {
  return new Map(
    ([...list.children] as HTMLElement[]).map((row) => {
      const own = row.offsetParent === list;
      return [row, { x: row.offsetLeft - (own ? 0 : list.offsetLeft), y: row.offsetTop - (own ? 0 : list.offsetTop) }];
    }),
  );
}

export interface ListMotion {
  /** The element whose children are the rows (a DataTable takes the whole object as `motion`). */
  ref: (list: HTMLElement | null) => void;
  /**
   * Call it when the user adds, removes or moves a row, before the rows change, with the request that does it: once it
   * fails no change is expected any more.
   */
  expectChange: (request?: Promise<unknown>) => void;
}

/**
 * Rows slide to their new places and a new one fades in, after the user's own change only: polling, sorting and filters
 * never move a row under the pointer. The component that calls it must render again when the rows change.
 */
export function useListMotion(): ListMotion {
  const list = useRef<HTMLElement | null>(null);
  const expected = useRef<{ since: number; before: ReturnType<typeof places> } | null>(null);
  const ref = useCallback((el: HTMLElement | null) => {
    list.current = el;
  }, []);
  const expectChange = useCallback((request?: Promise<unknown>) => {
    const change = list.current && { since: performance.now(), before: places(list.current) };
    expected.current = change;
    request?.catch(() => {
      if (expected.current === change) expected.current = null;
    });
  }, []);
  // After every render: which one brings the change is not known, and without an expected one it costs nothing.
  useLayoutEffect(() => {
    if (!list.current || !expected.current) return;
    const { since, before } = expected.current;
    const late = performance.now() - since > EXPECT_MS;
    const old = [...before.keys()];
    const rows = [...list.current.children];
    if (!late && rows.length === old.length && rows.every((row, i) => row === old[i])) return;
    expected.current = null;
    if (late || (old.length > 0 && !rows.some((row) => before.has(row as HTMLElement)))) return; // another list altogether
    for (const [row, { x, y }] of places(list.current)) {
      const was = before.get(row);
      if (!was) play(row, { opacity: 0 }, DURATION.base);
      else if (was.x !== x || was.y !== y) play(row, { transform: `translate(${was.x - x}px, ${was.y - y}px)` }, DURATION.base, EASE.move);
    }
  });
  return { ref, expectChange };
}
