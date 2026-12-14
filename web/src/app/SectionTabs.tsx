import { useState, type ReactNode } from "react";
import { NavLink, useLocation } from "react-router";
import { Icon, type IconNode } from "../ui/Icon";
import { useTabRow } from "../ui/useTabRow";
import { SectionPages } from "./SectionPages";

/**
 * Pages of one menu item as a row of tabs (KIN-271). They are links, not ARIA tabs: each one is a page with its own
 * address. "Waiting for you" uses the row as its filter (features/inbox/InboxLayout.tsx).
 */
export function Tabs({ label, children }: { label: string; children: ReactNode }) {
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

export const Tab = ({ to, icon, children }: { to: string; icon: IconNode; children: ReactNode }) => (
  <NavLink to={to} className="tab">
    <Icon of={icon} />
    {children}
  </NavLink>
);
