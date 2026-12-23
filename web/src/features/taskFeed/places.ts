import { useEffect } from "react";
import { useLocation } from "react-router";

// Where on the task's page the forms stand that the feed only points at (KIN-435): each has one place, whatever is open.
export const decideHash = "#decide";
export const askHash = (decisionId: string) => `#ask-${decisionId}`;
export const stepHash = (stepId: string) => `#step-${stepId}`;
export const placeId = (hash: string) => hash.slice(1);

/**
 * A link of the feed (#decide, #ask-…, #step-…) brings its place into view and gives it the focus; pressed again, again.
 * `ready`: the page's content is there. A place that is gone (answered meanwhile) leaves the page as it is.
 */
export function useFeedPlace(ready = true) {
  const { hash, key } = useLocation();
  useEffect(() => {
    if (!ready || !(hash === decideHash || hash.startsWith("#ask-") || hash.startsWith("#step-"))) return;
    const el = document.getElementById(decodeURIComponent(placeId(hash)));
    if (!el) return;
    el.scrollIntoView?.({ block: "start" });
    el.focus({ preventScroll: true });
    // oxlint-disable-next-line react/exhaustive-effect-dependencies -- `key` is the trigger: the same link pressed again
  }, [hash, key, ready]);
}
