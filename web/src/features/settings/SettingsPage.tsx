import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { Icon } from "../../ui/Icon";
import { PageHeading } from "../../ui/feedback";
import { sections } from "./sections";
import "./settingsHub.css";

/** /settings (KIN-271): every section and what it is for. */
export function SettingsPage() {
  const { t } = useTranslation();
  return (
    <>
      <PageHeading>{t("nav.settings")}</PageHeading>
      <ul className="plain-list settings-list card-rows">
        {sections.map(({ name, to, icon }) => (
          <li key={name} className="card">
            <Icon of={icon} className="nav-icon" />
            <Link to={to} aria-describedby={`settings-${name}`}>
              {t(`settings.${name}`)}
            </Link>
            <p id={`settings-${name}`} className="muted small">
              {t(`settings.${name}Hint`)}
            </p>
          </li>
        ))}
      </ul>
    </>
  );
}
