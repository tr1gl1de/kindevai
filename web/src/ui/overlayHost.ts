import { useState } from "react";

/**
 * Where a floating layer (menu, popover, tooltip) is portalled (KIN-432): into the native <dialog> its trigger is in, else the body (Radix's default). A modal <dialog> sits in the top layer and makes the rest of the page inert, so a
 * layer portalled to the body would be hidden behind it and could not be used.
 */
export function overlayHost(trigger: Element | null | undefined): HTMLElement | undefined {
  return trigger?.closest<HTMLElement>("dialog") ?? undefined;
}

/**
 * A ref for the trigger that keeps it in state, so the portal can use its host while rendering, and the density of the
 * block the trigger is in (KIN-573): the portal leaves that block, so the layer carries `data-density` itself. The
 * compact tokens are refused on touch and in the Mini App whoever carries the attribute (styles/tokens.css).
 */
export function useOverlayHost(): [HTMLElement | undefined, (trigger: Element | null) => void, string | undefined] {
  const [trigger, ref] = useState<Element | null>(null);
  return [overlayHost(trigger), ref, trigger?.closest("[data-density]")?.getAttribute("data-density") ?? undefined];
}
