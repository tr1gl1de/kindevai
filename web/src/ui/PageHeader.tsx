import type { ReactNode } from "react";
import type { IconNode } from "./Icon";
import { Breadcrumb, PageHeading, type BackLink } from "./feedback";
import { Menu, type MenuItem } from "./Menu";

/**
 * The head of every page (KIN-270): the way back, the title with its state right after it, and on the other side the
 * page's one primary action with the rest of the actions in "…". The title gets the focus when the page opens.
 */
export function PageHeader({ back, icon, title, status, action, secondary, menu }: {
  back?: BackLink;
  /** Only for a page that is not a section of the menu, Settings or the account: those have theirs (PlaceContext). */
  icon?: IconNode;
  title: ReactNode;
  /** Badges of the object's state. */
  status?: ReactNode;
  /** The one primary button or link; leave it out while the page's empty state offers it. */
  action?: ReactNode;
  /** An action used as often as the primary one; everything else goes to the menu. */
  secondary?: ReactNode;
  /** The label names the object: "More actions for build-01". */
  menu?: { label: string; items: MenuItem[] };
}) {
  const hasMenu = !!menu && menu.items.length > 0;
  return (
    <header>
      {back && <Breadcrumb back={back} />}
      <div className="page-head">
        <div className="page-head-title">
          <PageHeading icon={icon}>{title}</PageHeading>
          {status}
        </div>
        {(action || secondary || hasMenu) && (
          <div className="page-head-actions">
            {secondary}
            {action}
            {hasMenu && <Menu {...menu} />}
          </div>
        )}
      </div>
    </header>
  );
}
