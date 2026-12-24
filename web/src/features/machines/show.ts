import { useEffect, useRef } from "react";

/** Takes the reader to a card of the page: in view and with the focus. */
export function show(selector: string) {
  const card = document.querySelector<HTMLElement>(selector);
  if (!card) return;
  card.tabIndex = -1;
  card.focus({ preventScroll: true });
  card.scrollIntoView?.({ block: "start" });
}

/**
 * The control that was pressed may be gone: then the element `next` finds, or the page's heading, gets the focus instead
 * of nothing.
 */
export function keepFocus(next?: string) {
  if (document.activeElement && document.activeElement !== document.body) return;
  if (document.querySelector("dialog[open]")) return; // the dialog keeps its own focus
  ((next && document.querySelector<HTMLElement>(next)) || document.querySelector<HTMLElement>("h1"))?.focus();
}

/** When `state` changes, the control that was pressed may be gone with the old one (`keepFocus`). */
export function useKeepFocus(state: string | number, next?: string) {
  const before = useRef(state);
  useEffect(() => {
    if (before.current === state) return;
    before.current = state;
    keepFocus(next);
  }, [before, state, next]);
}
