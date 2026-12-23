import { useLayoutEffect, useRef } from "react";

/**
 * KIN-428: as a screen the chat takes what is left of the view below its own top edge (its least height, measured, not
 * guessed; more when the field, its files and an error need it: the page scrolls then, nothing is covered): header, back link and title above it are whatever they are in this shell and language. Measured again when the
 * window or Telegram's viewport changes; the keyboard's room is taken by the composer's own inset (ui/Composer).
 */
export function useFillView<T extends HTMLElement>(on: boolean) {
  const el = useRef<T>(null);
  useLayoutEffect(() => {
    const node = el.current;
    if (!on || !node) return;
    // Without the line under the header (ui/notify): it comes and goes, and its height is a variable.
    const top = () => node.getBoundingClientRect().top - (parseFloat(document.documentElement.style.getPropertyValue("--notice-line")) || 0);
    const measure = () => node.style.minBlockSize = `max(18rem, calc(100dvh - ${Math.max(0, Math.round(top()))}px - var(--notice-line) - var(--bottom-bar) - var(--safe-bottom, 0px) - var(--space-16)))`;
    measure();
    window.addEventListener("resize", measure);
    return () => window.removeEventListener("resize", measure);
  }, [on]);
  return el;
}
