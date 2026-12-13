import { useId, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { useWaiting } from "../features/inbox/useWaiting";
import { Badge } from "../ui/Badge";
import { NavIcon } from "./NavIcon";
import { navPath, type NavPage } from "./navigation";

/** How many things wait behind a link. The visible number is decorative; the hidden text reads "3 items" after the name. */
export function NavCount({ count }: { count: number }) {
  const { t } = useTranslation();
  if (count === 0) return null;
  return (
    <>
      {" "}
      <Badge tone="warning" className="nav-count">
        <span aria-hidden="true">{count}</span>
        <span className="visually-hidden">{t("nav.items", { count })}</span>
      </Badge>
    </>
  );
}

/** A labelled group of the main navigation (KIN-157): a list named by its visible label. */
export function NavGroup({ label, children }: { label: string; children: ReactNode }) {
  const id = useId();
  return (
    <div className="nav-group">
      <span id={id} className="nav-group-label">
        {label}
      </span>
      <ul className="nav-list" aria-labelledby={id}>
        {children}
      </ul>
    </div>
  );
}

/** A menu item: its icon, its name and, when something waits there, a counter that says what it counts. */
export function NavItem({ page, current, onClick }: { page: NavPage; current: boolean; onClick?: () => void }) {
  const { t } = useTranslation();
  return (
    <li>
      <Link to={navPath[page]} aria-current={current ? "page" : undefined} onClick={onClick}>
        <NavIcon page={page} />
        <span className="nav-text">{t(`nav.${page}`)}</span>
        {page === "inbox" && <InboxCount />}
      </Link>
    </li>
  );
}

/** The entries of "Waiting for you": a task that waits with several things counts once. */
export const InboxCount = () => <NavCount count={useWaiting().items.length} />;
