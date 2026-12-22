import { useEffect } from "react";
import { useTranslation } from "react-i18next";
import { useLocation } from "react-router";
import { useMe } from "../features/identity/api";
import { navPageOf } from "./navigation";

const APP = "Kindevai";
const LIMIT = 80;

/**
 * A title or name as one part of the tab's title: plain text, no control or direction characters (they could reorder what
 * follows), at most 80 characters.
 */
export function boundTitlePart(text: string): string {
  const clean = text
    .replace(/[\u061c\u200e\u200f\u202a-\u202e\u2066-\u2069]/g, "")
    .replace(/[\s\p{Cc}]+/gu, " ")
    .trim();
  const chars = [...clean];
  return chars.length > LIMIT ? `${chars.slice(0, LIMIT - 1).join("")}…` : clean;
}

/** The words of a chosen tab: its own text, without the count beside it. */
function chosenTab(): string {
  const words = [...(document.querySelector('main .section-tabs a[aria-current="page"]')?.childNodes ?? [])];
  return boundTitlePart(words.find((n) => n.nodeType === Node.TEXT_NODE)?.textContent ?? "");
}

const FILTERS = /^\/(approvals|blockers|alerts)$/;

/**
 * A chat and a log grow for minutes, and nothing that names the tab stands inside one. Everything else is read again.
 */
const insideLog = ({ target }: MutationRecord) =>
  !!(target instanceof Element ? target : target.parentElement)?.closest('[role="log"]');

/**
 * KIN-578: names the browser tab "<the thing> · <its section> · Kindevai" after what is on screen, the page's heading. It
 * reads the heading that is drawn, so loading, failure, "not found", sign-out and a lost access need nothing from the
 * pages, and the title never says more than the screen does.
 */
export function DocumentTitle() {
  const { t } = useTranslation();
  const { pathname } = useLocation();
  const me = useMe(false).data;
  const inside = !!me && !me.mustChangePassword;
  useEffect(() => {
    const update = () => {
      const text = (selector: string) => boundTitlePart(document.querySelector(selector)?.textContent ?? "");
      // Without a heading (the server cannot be reached, a page's code failed) the error card names the screen: the one in
      // the page, not in a side panel; where there is no page at all, the one that stands instead of it.
      const heading = text("h1.page-heading") || text(document.querySelector("main") ? "main .error-state-title" : ".error-state-title");
      const parts = [heading];
      if (inside) {
        // Filters of one page share its heading: the chosen one names itself first. "All" is the page itself.
        if (FILTERS.test(pathname)) parts.unshift(chosenTab());
        // A screen headed by its kind ("Chat", "Plan revision 2") says whose it is in the breadcrumb, once known.
        parts.push(text("main .breadcrumbs a.object-name"));
        const page = navPageOf(pathname);
        if (page) parts.push(t(`nav.${page}`));
      }
      const title = [...new Set([...parts.filter(Boolean), APP])].join(" · ");
      if (document.title !== title) document.title = title;
    };
    update();
    // At most once a frame. A hidden tab gets no frames and still has to be named: there it is read at once.
    let frame = 0;
    const flush = () => {
      cancelAnimationFrame(frame);
      frame = 0;
      update();
    };
    const observer = new MutationObserver((records) => {
      if (records.every(insideLog)) return;
      if (document.hidden) flush();
      else frame ||= requestAnimationFrame(flush);
    });
    observer.observe(document.body, { subtree: true, childList: true, characterData: true });
    document.addEventListener("visibilitychange", flush);
    return () => {
      observer.disconnect();
      document.removeEventListener("visibilitychange", flush);
      cancelAnimationFrame(frame);
    };
  }, [pathname, inside, t]);
  return null;
}
