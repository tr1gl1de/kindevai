import { useEffect, useRef } from "react";

/** Takes the reader to a card of the page: in view and with the focus. */
export function show(selector: string) {
  const card = document.querySelector<HTMLElement>(selector);
  if (!card) return;
  card.tabIndex = -1;
  card.focus({ preventScroll: true });
  card.scrollIntoView?.({ block: "start" });
}

/** What can take the focus for a control that was in it. */
const HOLDERS = "li, article, section, aside, [role='log'], .card";

/** The containers around `el`, the closest first: asked for before `el` goes, handed to `keepFocus` once it has. */
export function holdersOf(el: Element) {
  const found: HTMLElement[] = [];
  for (let at = el.parentElement?.closest<HTMLElement>(HOLDERS); at; at = at.parentElement?.closest<HTMLElement>(HOLDERS)) found.push(at);
  return found;
}

/**
 * The control that was pressed may be gone: then the closest of `around` that is left, the element `next` finds or the
 * page's heading gets the focus instead of nothing. Never with a scroll: the reader stays where they are.
 */
export function keepFocus(next?: string, around: HTMLElement[] = []) {
  if (document.activeElement && document.activeElement !== document.body) return;
  if (document.querySelector("dialog[open]")) return; // the dialog keeps its own focus
  const holder = around.find((el) => el.isConnected);
  if (holder && !holder.hasAttribute("tabindex")) holder.tabIndex = -1;
  const to = holder ?? ((next && document.querySelector<HTMLElement>(next)) || document.querySelector<HTMLElement>("h1"));
  to?.focus({ preventScroll: true });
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
