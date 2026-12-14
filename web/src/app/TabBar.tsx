import { lazy, Suspense, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link, useLocation } from "react-router";
import { BareButton } from "../ui/Button";
import { NavIcon } from "./NavIcon";
import { InboxCount } from "./NavLinks";
import { navPath, type NavPage } from "./navigation";

// Opened by a tap: not in the first visit's JS. Without its chunk (a deploy in between) the Settings page still opens.
const MoreSheet = lazy(() => import("./MoreSheet").then((m) => ({ default: m.MoreSheet })));

const TABS = ["overview", "inbox", "board", "tasks"] as const;

/**
 * The main navigation below 1024 px, so on phones and in the Telegram Mini App's window (KIN-271): four tabs and "More", a sheet with the rest
 * of the menu. A member has one page left, so it takes the fifth place itself. The bar steps aside for the on-screen
 * keyboard and for Telegram's Main button (styles/tab-bar.css).
 */
export function TabBar({ owner, current }: { owner: boolean; current: NavPage | undefined }) {
  const { t } = useTranslation();
  // Open for the page it was opened on: any navigation closes it.
  const { key } = useLocation();
  const [openOn, setOpenOn] = useState<string | null>(null);
  const open = openOn === key;
  const behindMore = owner && current !== undefined && !(TABS as readonly NavPage[]).includes(current);
  const tab = (page: NavPage, name: string) => (
    <li key={page}>
      <Link className="tab-link" to={navPath[page]} aria-current={page === current ? "page" : undefined}>
        <Face icon={<NavIcon page={page} />} name={name}>
          {page === "inbox" && <InboxCount />}
        </Face>
      </Link>
    </li>
  );
  return (
    <nav className="tab-bar" aria-label={t("nav.label")}>
      <ul>
        {TABS.map((page) => tab(page, t(page === "inbox" ? "nav.inboxShort" : `nav.${page}`)))}
        {owner ? (
          <li>
            <BareButton
              className="tab-link"
              aria-haspopup="dialog"
              aria-expanded={open}
              aria-current={behindMore ? "true" : undefined}
              onClick={() => setOpenOn(key)}
            >
              <Face icon={<NavIcon page="more" />} name={t("nav.more")} />
            </BareButton>
          </li>
        ) : (
          tab("projects", t("nav.projects"))
        )}
      </ul>
      {open && (
        <Suspense fallback={null}>
          <MoreSheet owner={owner} shown={TABS} current={current} onClose={() => setOpenOn(null)} />
        </Suspense>
      )}
    </nav>
  );
}

const Face = ({ icon, name, children }: { icon: ReactNode; name: string; children?: ReactNode }) => (
  <>
    {icon}
    <span className="tab-text">{name}</span>
    {children}
  </>
);
