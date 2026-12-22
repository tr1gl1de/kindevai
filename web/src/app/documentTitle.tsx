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

/** Filters of one page that share its heading: each names itself first. */
const FILTERS: Record<string, string> = { "/approvals": "inbox.decisions", "/blockers": "inbox.blockers", "/alerts": "inbox.failures" };

/** Screens whose heading says what kind of screen it is; whose it is stands in the breadcrumb. */
const OF_AN_OBJECT = /^\/(tasks|projects)\/[^/]+\/(chat|talk|plan\/revisions\/)/;

/**
 * KIN-578: names the browser tab "<the thing> · <its section> · Kindevai" after what is on screen, the page's heading. It
 * reads the heading that is drawn, so loading, failure, "not found", sign-out and a lost access need nothing from the
 * pages, and the title never says more than the screen does.
 */
export function DocumentTitle() {
  const { t, i18n } = useTranslation();
  const { pathname } = useLocation();
  const me = useMe(false).data;
  const inside = !!me && !me.mustChangePassword;
  useEffect(() => {
    const update = () => {
      const text = (selector: string) => boundTitlePart(document.querySelector(selector)?.textContent ?? "");
      // Without a heading (the server cannot be reached, a page's code failed) the error card names the screen.
      const heading = text("h1.page-heading") || text(".error-state-title");
      const parts = [heading];
      if (inside) {
        const filter = FILTERS[pathname];
        if (filter && i18n.exists(filter)) parts.unshift(boundTitlePart(t(filter)));
        if (OF_AN_OBJECT.test(pathname)) {
          const name = text("main .breadcrumbs a");
          // Until the object is known the breadcrumb only says "Back to the task".
          if (name !== t("workbench.talkBack") && name !== t("planRevision.backToTask")) parts.push(name);
        }
        const page = navPageOf(pathname);
        if (page) parts.push(t(`nav.${page}`));
      }
      const title = [...new Set([...parts.filter(Boolean), APP])].join(" · ");
      if (document.title !== title) document.title = title;
    };
    update();
    const observer = new MutationObserver(update);
    observer.observe(document.body, { subtree: true, childList: true, characterData: true });
    return () => observer.disconnect();
  }, [pathname, inside, t, i18n, i18n.language]);
  return null;
}
