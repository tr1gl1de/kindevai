import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { NavIcon, placeIcon } from "../app/NavIcon";
import { navPath, navSections, type NavPage } from "../app/navigation";
import { sections } from "../features/settings/sections";
import { Icon, type IconNode } from "../ui/Icon";
import * as icons from "../ui/icons";
import { Group, Part, Specimen } from "./parts";
import type { Strings } from "./strings";

const pages = navSections(true);

/** The menu's own classes without its counters, which ask the server. */
const Menu = ({ className, label }: { className?: string; label: string }) => {
  const { t } = useTranslation();
  return (
    <nav className={["nav-sheet gallery-menu", className].filter(Boolean).join(" ")} aria-label={label}>
      {pages.map((group) => (
        <div key={group.label} className="nav-group">
          <span className="nav-group-label">{t(group.label)}</span>
          <ul className="nav-list">
            {group.pages.map((p) => (
              <li key={p}>
                <Link to={navPath[p]} aria-current={p === "board" ? "page" : undefined}>
                  <NavIcon page={p} />
                  <span className="nav-text">{t(`nav.${p}`)}</span>
                </Link>
              </li>
            ))}
          </ul>
        </div>
      ))}
    </nav>
  );
};

/** The narrow menu a new frame may have: the icon alone, its name for a screen reader and, at a pointer or the focus, for everyone. */
const Rail = ({ label }: { label: string }) => {
  const { t } = useTranslation();
  const [current, setCurrent] = useState<NavPage>("board");
  return (
    <nav className="gallery-menu gallery-rail" aria-label={label}>
      <ul className="nav-list">
        {pages.flatMap((g) => g.pages).map((p) => (
          <li key={p}>
            <Link to={navPath[p]} aria-current={p === current ? "page" : undefined} onClick={() => setCurrent(p)}>
              <NavIcon page={p} />
              <span>{t(`nav.${p}`)}</span>
            </Link>
          </li>
        ))}
      </ul>
    </nav>
  );
};

/** Sections with one sentence each on what you do there: the owner's one-page picture (docs/brand/icons). */
const Places = ({ title, places }: { title: string; places: { name: string; icon: IconNode; what: string }[] }) => (
  <>
    <h3>{title}</h3>
    <ul className="plain-list gallery-places">
      {places.map((p) => (
        <li key={p.name}>
          <Icon of={p.icon} size={24} />
          <div>
            <strong>{p.name}</strong>
            <p className="muted small">{p.what}</p>
          </div>
        </li>
      ))}
    </ul>
  </>
);

/** The words of each row of tabs: a tab has no icon (KIN-676). */
const ROWS = {
  inbox: ["inbox.all", "inbox.decisions", "inbox.blockers", "inbox.failures"],
  project: [
    "projectPage.tab_overview", "projectPage.tab_members", "projectPage.tab_repositories", "projectPage.tab_tracker",
    "projectPage.tab_autonomy", "projectPage.tab_risk-policy", "projectPage.tab_agents",
  ],
  machine: ["machines.tab_overview", "machines.tab_work", "machines.tab_github", "machines.tab_limits", "machines.tab_storage", "machines.tab_access"],
  task: ["taskPage.activity", "tasks.planTitle", "tasks.stepsTitle", "tasks.details"],
} as const;

/** What is where (KIN-375): each section with its icon, the words of each row of tabs, and the menu without its words. */
export function Navigation({ s }: { s: Strings }) {
  const { t } = useTranslation();
  return (
    <>
      <section className="gallery-group gallery-map">
        <h2>{s.whatIsWhere}</h2>
        {pages.map((g) => (
          <Places key={g.label} title={t(g.label)} places={g.pages.map((p) => ({ name: t(`nav.${p}`), icon: placeIcon(navPath[p])!, what: s.what[p] }))} />
        ))}
        <Places title={t("nav.settings")} places={sections.map((x) => ({ name: t(`settings.${x.name}`), icon: x.icon, what: t(`settings.${x.name}Hint`) }))} />
        <Places
          title={s.account}
          places={[
            { name: t("queues.title"), icon: icons.queuesIcon, what: s.what.queues },
            { name: t("nav.security"), icon: icons.securityIcon, what: s.what.security },
            { name: t("nav.notifications"), icon: icons.notificationsIcon, what: s.what.notifications },
          ]}
        />
      </section>
      <Group title={s.menu}>
        <div className="gallery-menus">
          <Specimen label={s.menu}><Menu label={s.menu} /></Specimen>
          <Specimen label={s.menuBlurred}><Menu className="gallery-blur" label={s.menuBlurred} /></Specimen>
          <Specimen label={s.menuRail}><Rail label={s.menuRail} /></Specimen>
        </div>
      </Group>
      <Group title={s.tabs}>
        {(Object.keys(ROWS) as (keyof typeof ROWS)[]).map((row) => (
          <Part key={row} name={s.tabRows[row]}>
            <div className="tab-list">
              {ROWS[row].map((label) => (
                <span key={label} className="tab">{t(label)}</span>
              ))}
            </div>
          </Part>
        ))}
      </Group>
    </>
  );
}
