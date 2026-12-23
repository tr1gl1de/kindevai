import { useEffect } from "react";
import { useLocation } from "react-router";

// Where on the task's page the forms stand that the feed only points at (KIN-435): each has one place, whatever is open.
export const decideHash = "#decide";
export const askHash = (decisionId: string) => `#ask-${decisionId}`;
export const stepHash = (stepId: string) => `#step-${stepId}`;
/** Why the task stands still, and the button that moves it on. */
export const holdHash = "#hold";
export const placeId = (hash: string) => hash.slice(1);

/** An address typed or cut by hand may hold a broken escape: it leads nowhere, and breaks nothing. */
function decoded(id: string): string {
  try {
    return decodeURIComponent(id);
  } catch {
    return id;
  }
}

/**
 * A link of the feed (#decide, #hold, #ask-…, #step-…) brings its place into view and gives it the focus; pressed again, again.
 * `ready`: the page's content is there. A place that is gone (answered meanwhile) leaves the page as it is.
 */
export function useFeedPlace(ready = true) {
  const { hash, key } = useLocation();
  useEffect(() => {
    if (!ready || !(hash === decideHash || hash === holdHash || hash.startsWith("#ask-") || hash.startsWith("#step-"))) return;
    const el = document.getElementById(decoded(placeId(hash)));
    if (!el) return;
    el.scrollIntoView?.({ block: "start" });
    el.focus({ preventScroll: true });
    // oxlint-disable-next-line react/exhaustive-effect-dependencies -- `key` is the trigger: the same link pressed again
  }, [hash, key, ready]);
}
