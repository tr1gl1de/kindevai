import { useId, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { useAlerts } from "../features/alerts/api";
import { useApprovals } from "../features/approvals/api";
import { Badge } from "../ui/Badge";
import { NavIcon } from "./NavIcon";
import { navPath, type NavPage } from "./navigation";

/** What waits for the user, for the counters of "Waiting for you" and its tabs. */
export function useWaiting() {
  const { t } = useTranslation();
  const alerts = useAlerts("active").data?.filter((a) => a.state === "OPEN").length ?? 0;
  const approvals = useApprovals("pending").data?.length ?? 0;
  const approvalsText = approvals > 0 ? t("nav.approvalsWaiting", { count: approvals }) : "";
  const alertsText = alerts > 0 ? t("nav.alertsOpen", { count: alerts }) : "";
  return {
    approvals: <NavCount count={approvals} text={approvalsText} />,
    alerts: <NavCount count={alerts} text={alertsText} />,
    all: <NavCount count={approvals + alerts} text={[approvalsText, alertsText].filter(Boolean).join(", ")} />,
  };
}

/** The visible number is decorative; the hidden text reads "3 open alerts" after the page name. */
function NavCount({ count, text }: { count: number; text: string }) {
  if (count === 0) return null;
  return (
    <>
      {" "}
      <Badge tone="warning" className="nav-count">
        <span aria-hidden="true">{count}</span>
        <span className="visually-hidden">{text}</span>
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

export const InboxCount = () => useWaiting().all;
