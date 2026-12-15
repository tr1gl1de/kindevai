import { useCallback, useState } from "react";

/**
 * Where a floating layer (menu, popover, tooltip) is portalled (KIN-432): into the native <dialog> its trigger is in, else the body (Radix's default). A modal <dialog> sits in the top layer and makes the rest of the page inert, so a
 * layer portalled to the body would be hidden behind it and could not be used.
 */
export function overlayHost(trigger: Element | null | undefined): HTMLElement | undefined {
  return trigger?.closest<HTMLElement>("dialog") ?? undefined;
}

/** A ref for the trigger that keeps its host in state, so the portal can use it while rendering. */
export function useOverlayHost(): [HTMLElement | undefined, (trigger: Element | null) => void] {
  const [host, setHost] = useState<HTMLElement>();
  const ref = useCallback((trigger: Element | null) => setHost(overlayHost(trigger)), []);
  return [host, ref];
}
