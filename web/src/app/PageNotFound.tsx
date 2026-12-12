import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { AuthHero } from "../ui/AuthHero";
import { buttonClass } from "../ui/Button";

/** An unknown address (KIN-187): the auth/system layout — Kibi, title, tagline — and the three places to go next. */
export function PageNotFound() {
  const { t } = useTranslation();
  return (
    <div className="auth-card">
      <AuthHero title={t("nav.notFound")} />
      <p className="not-found-text">{t("nav.notFoundText")}</p>
      <nav className="not-found-links" aria-label={t("nav.notFoundNext")}>
        <Link className={buttonClass("primary")} to="/">
          {t("nav.overview")}
        </Link>
        <Link className={buttonClass()} to="/tasks">
          {t("nav.tasks")}
        </Link>
        <Link className={buttonClass()} to="/projects">
          {t("nav.projects")}
        </Link>
      </nav>
    </div>
  );
}
