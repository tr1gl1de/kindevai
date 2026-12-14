import { useTranslation } from "react-i18next";
import { Link, useLocation } from "react-router";
import { AuthHero } from "../ui/AuthHero";
import { buttonClass } from "../ui/Button";
import { NavIcon } from "./NavIcon";
import { navPageOf, navSections } from "./navigation";

/**
 * An unknown address (KIN-187): the auth/system layout — Kibi, title, tagline — and the three places to go next. A page
 * that only the Owner has says so to everybody else (KIN-284): a shared link would look broken to them.
 */
export function PageNotFound({ isOwner }: { isOwner: boolean }) {
  const { t } = useTranslation();
  const page = navPageOf(useLocation().pathname);
  const ownerOnly = !isOwner && page !== undefined && !navSections(false).some((s) => s.pages.includes(page));
  return (
    <div className="auth-card">
      <AuthHero title={ownerOnly ? t("nav.ownerOnly") : t("nav.notFound")} />
      <p className="not-found-text">{ownerOnly ? t("nav.ownerOnlyText") : t("nav.notFoundText")}</p>
      <nav className="not-found-links" aria-label={t("nav.notFoundNext")}>
        <Link className={buttonClass("primary")} to="/">
          <NavIcon page="overview" />
          {t("nav.overview")}
        </Link>
        <Link className={buttonClass()} to="/tasks">
          <NavIcon page="tasks" />
          {t("nav.tasks")}
        </Link>
        <Link className={buttonClass()} to="/projects">
          <NavIcon page="projects" />
          {t("nav.projects")}
        </Link>
      </nav>
    </div>
  );
}
