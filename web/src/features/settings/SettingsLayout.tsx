import { useTranslation } from "react-i18next";
import { Link, NavLink, useLocation } from "react-router";
import { Icon } from "../../ui/Icon";
import { SectionPages } from "../../app/SectionPages";
import { PlaceContext } from "../../ui/feedback";
import { sections } from "./sections";
import "./settingsHub.css";

/**
 * A settings page with the sections next to it (KIN-271). Where there is no room for the column, the link to the list of
 * sections stays (settingsHub.css).
 */
export function SettingsLayout() {
  const { t } = useTranslation();
  const { pathname } = useLocation();
  const here = sections.find(({ to }) => `${pathname}/`.startsWith(`${to}/`))?.icon;
  return (
    <div className="settings-hub">
      <nav className="settings-nav" aria-label={t("nav.settings")}>
        <Link to="/settings" className="settings-home">
          {t("nav.settings")}
        </Link>
        <ul>
          {sections.map(({ name, to, icon }) => (
            <li key={name}>
              <NavLink to={to}>
                <Icon of={icon} className="nav-icon" />
                {t(`settings.${name}`)}
              </NavLink>
            </li>
          ))}
        </ul>
      </nav>
      <div className="settings-page">
        <PlaceContext.Provider value={here}>
          <SectionPages />
        </PlaceContext.Provider>
      </div>
    </div>
  );
}
