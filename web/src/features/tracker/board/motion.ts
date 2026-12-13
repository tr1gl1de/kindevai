import { useCallback, useEffect, useLayoutEffect, useRef, type RefObject } from "react";
import type { Board, IssueCard } from "../../../api/types";
import { DURATION, EASE, play } from "../../../ui/motion/motion";

// KIN-278: what moves on the board. The user's own move slides the cards to their places, between columns too, which
// ui/motion's useListMotion (one list) cannot; what other people and agents change is only highlighted.

/** A change the user waits for shows at once; one that comes later is somebody else's. */
const EXPECT_MS = 1000;

const cardsIn = (board: HTMLElement) => [...board.querySelectorAll<HTMLElement>("li[data-card]")];

/** Where the cards on the screen are, in the board itself, so scrolling it or the page does not count. */
function places(board: HTMLElement) {
  const at = new Map<string, { x: number; y: number }>();
  const origin = board.getBoundingClientRect();
  for (const li of cardsIn(board)) {
    const r = li.getBoundingClientRect();
    at.set(li.dataset.card!, { x: r.left - origin.left + board.scrollLeft, y: r.top - origin.top });
  }
  return at;
}

/** Returns expectMove: call it right before the cards change because of the user. */
export function useCardMotion(board: RefObject<HTMLElement | null>) {
  const expected = useRef<{ since: number; before: ReturnType<typeof places> } | null>(null);
  const expectMove = useCallback(() => {
    expected.current = board.current && { since: performance.now(), before: places(board.current) };
  }, [board]);
  // After every render: which one brings the change is not known, and without an expected one it costs nothing.
  useLayoutEffect(() => {
    if (!board.current || !expected.current) return;
    const { since, before } = expected.current;
    if (performance.now() - since > EXPECT_MS) {
      expected.current = null;
      return;
    }
    const now = places(board.current);
    const moved = cardsIn(board.current).flatMap((li) => {
      const was = before.get(li.dataset.card!);
      const is = now.get(li.dataset.card!)!;
      if (!was) return [{ li, by: "" }]; // created, or not shown before
      return was.x !== is.x || was.y !== is.y ? [{ li, by: `translate(${was.x - is.x}px, ${was.y - is.y}px)` }] : [];
    });
    if (moved.length === 0) return;
    expected.current = null;
    for (const { li, by } of moved) {
      if (!by) {
        play(li, { opacity: 0 }, DURATION.base);
        continue;
      }
      const { top, bottom } = li.getBoundingClientRect();
      const was = before.get(li.dataset.card!)!.y - now.get(li.dataset.card!)!.y;
      // A card that is off the screen before and after is not worth an animation.
      if (Math.max(bottom, bottom + was) < 0 || Math.min(top, top + was) > window.innerHeight) continue;
      play(li, { transform: by }, DURATION.base, EASE.move);
    }
  });
  return expectMove;
}

/** What a person would call a change of a card. An optimistic move keeps the version, so it is not one. */
const signature = (c: IssueCard) => `${c.version} ${c.task?.id ?? ""} ${c.task?.state ?? ""}`;

/**
 * Highlights the cards that are new or changed since the board was last read. view names what is shown (the filters;
 * null while the board of other filters is still up): another view is a fresh start, not a change. Returns ownChange:
 * call it with the card the server returned for what the user did.
 */
export function useChangedCards(el: RefObject<HTMLElement | null>, board: Board, view: string | null) {
  const seen = useRef<{ view: string | null; cards: Map<string, string> }>({ view: null, cards: new Map() });
  useEffect(() => {
    const before = seen.current;
    const cards = new Map(board.issues.map((c) => [c.id, signature(c)]));
    seen.current = { view, cards };
    if (view === null || before.view !== view || !el.current) return;
    const changed = new Set(board.issues.filter((c) => before.cards.get(c.id) !== cards.get(c.id)).map((c) => c.id));
    if (changed.size === 0) return;
    const shown = cardsIn(el.current).filter((li) => changed.has(li.dataset.card!));
    for (const li of shown) delete li.dataset.fresh;
    void el.current.offsetWidth; // a card that changes twice glows twice
    for (const li of shown) li.dataset.fresh = "true";
  }, [el, board, view]);
  return useCallback((c: IssueCard) => {
    seen.current.cards.set(c.id, signature(c));
  }, []);
}
