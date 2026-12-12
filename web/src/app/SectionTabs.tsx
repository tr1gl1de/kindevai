import { useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { NavLink, useLocation } from "react-router";
import { useTabRow } from "../ui/useTabRow";
import { useWaiting } from "./NavLinks";
import { SectionPages } from "./SectionPages";

/**
 * The lists behind one menu item (KIN-271), as tabs over their pages. They are links, not ARIA tabs: each one is a page
 * with its own address and filters. KIN-274 and KIN-275 replace them with one page each.
 */
export function InboxTabs() {
  const { t } = useTranslation();
  const waiting = useWaiting();
  return (
    <Tabs label={t("nav.inbox")}>
      <Tab to="/approvals">
        {t("approvals.title")}
        {waiting.approvals}
      </Tab>
      <Tab to="/blockers">{t("blockers.title")}</Tab>
      <Tab to="/queues">{t("queues.title")}</Tab>
      <Tab to="/alerts">
        {t("alerts.title")}
        {waiting.alerts}
      </Tab>
    </Tabs>
  );
}

export function MachineTabs() {
  const { t } = useTranslation();
  return (
    <Tabs label={t("nav.machines")}>
      <Tab to="/servers">{t("servers.title")}</Tab>
      <Tab to="/runners">{t("runners.title")}</Tab>
    </Tabs>
  );
}

function Tabs({ label, children }: { label: string; children: ReactNode }) {
  const [row, setRow] = useState<HTMLElement | null>(null);
  const { pathname } = useLocation();
  const more = useTabRow(row, (path) => row?.querySelector<HTMLElement>(`a[href="${path}"]`), pathname);
  return (
    <>
      <nav ref={setRow} className="tab-list section-tabs" aria-label={label} data-more={more}>
        {children}
      </nav>
      <SectionPages />
    </>
  );
}

const Tab = ({ to, children }: { to: string; children: ReactNode }) => (
  <NavLink to={to} className="tab">
    {children}
  </NavLink>
);
