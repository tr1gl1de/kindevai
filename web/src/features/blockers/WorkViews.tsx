import { useTranslation } from "react-i18next";
import { NavLink } from "react-router";
import { PageHeading } from "../../ui/feedback";

/**
 * The head of the two pages behind the one menu entry "Blockers & queue" (KIN-247): what is stuck and what runs next.
 * They are links, not ARIA tabs: each view is a page of its own with its filters in the URL.
 */
export function WorkViews({ title, intro }: { title: string; intro: string }) {
  const { t } = useTranslation();
  return (
    <>
      <PageHeading>{title}</PageHeading>
      <p className="muted">{intro}</p>
      <nav className="tab-list" aria-label={t("blockers.viewsLabel")}>
        <NavLink to="/blockers" className="tab">
          {t("blockers.title")}
        </NavLink>
        <NavLink to="/queues" className="tab">
          {t("queues.title")}
        </NavLink>
      </nav>
    </>
  );
}
