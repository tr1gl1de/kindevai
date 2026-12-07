import { useEffect, useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { NavLink, useLocation, useMatch } from "react-router";
import { BrandLogo } from "../ui/BrandLogo";
import type { Me } from "../api/types";
import { useLogout } from "../features/identity/api";
import { LanguageSwitcher } from "../i18n/LanguageSwitcher";
import { useAlerts } from "../features/alerts/api";
import { MaintenanceBanner } from "../features/maintenance/MaintenanceBanner";
import { DemoBadge } from "../features/demo/DemoBadge";
import { useTelegramLaunch } from "../features/telegram/TelegramContext";
import { useTask } from "../features/tasks/api";
import { ContextPanelSlotContext } from "../ui/ContextPanelSlot";
import { useMediaQuery } from "../ui/useMediaQuery";
import { ContextPanel } from "./ContextPanel";
import { ProjectTree } from "./ProjectTree";

/**
 * Where the context panel goes (KIN-136): a third column from 1440 px, a drawer behind a header toggle from 1024 px,
 * and a section after the page on phones and tablets and in the Telegram Mini App (KIN-120 layout unchanged there).
 */
type PanelMode = "column" | "drawer" | "inline";

export function AppShell({ me, children }: { me: Me; children: ReactNode }) {
  const { t } = useTranslation();
  const logout = useLogout();
  const alerts = useAlerts("active");
  const open = alerts.data?.filter((a) => a.state === "OPEN").length ?? 0;
  const drawer = useDrawer();
  const telegram = useTelegramLaunch() !== null;
  const desktop = useMediaQuery("(min-width: 1024px)");
  const wide = useMediaQuery("(min-width: 1440px)");
  const mode: PanelMode = telegram || !desktop ? "inline" : wide ? "column" : "drawer";
  const panel = useContextPanel(me.id, mode);
  // The panel's slot: the page is not inside the panel, so the shell hands the slot to it (ContextPanelContent).
  const [slot, setSlot] = useState<HTMLDivElement | null>(null);
  const taskId = useMatch("/tasks/:id/*")?.params.id ?? null;
  const task = useTask(taskId ?? "", taskId !== null && mode === "column");
  const openAlerts = open > 0 && (
    <span className="nav-count">
      {open}
      <span className="visually-hidden"> {t("nav.alertsOpen", { count: open })}</span>
    </span>
  );
  return (
    <div
      className={mode === "inline" ? "shell" : "shell ide"}
      data-nav={drawer.open ? "open" : "closed"}
      data-panel={panel.shown ? "open" : mode === "column" ? "collapsed" : "closed"}
    >
      <a className="skip-link" href="#main">
        {t("app.skipToContent")}
      </a>
      <header className="topbar">
        <button
          ref={drawer.buttonRef}
          type="button"
          className="button subtle menu-button"
          aria-expanded={drawer.open}
          aria-controls="main-nav"
          onClick={drawer.toggle}
        >
          <svg className="menu-icon" aria-hidden="true" focusable="false" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round">
            <path d="M4 6h16M4 12h16M4 18h16" />
          </svg>
          {t("nav.menu")}
          {!drawer.open && openAlerts}
        </button>
        <span className="brand">
          <BrandLogo />
        </span>
        <DemoBadge />
        <div className="user-area">
          {mode !== "inline" && (
            <button
              ref={panel.buttonRef}
              type="button"
              className="button subtle panel-toggle"
              aria-expanded={panel.shown}
              aria-controls="context-panel"
              onClick={panel.toggle}
            >
              <svg className="menu-icon" aria-hidden="true" focusable="false" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinejoin="round">
                <rect x="3" y="4" width="18" height="16" rx="2" />
                <path d="M15 4v16" />
              </svg>
              {t("workspace.panelToggle")}
            </button>
          )}
          <span className="user">
            <span className="visually-hidden">{t("app.signedInAs")} </span>
            <span>{me.login}</span>
          </span>
          <LanguageSwitcher />
          <button type="button" className="button subtle" onClick={() => logout.mutate()} disabled={logout.isPending}>
            {t("login.signOut")}
          </button>
        </div>
      </header>
      {/* The context drawer covers the page's right side: what lies under it is inert while it is open (WCAG 2.4.11). */}
      <nav id="main-nav" aria-label={t("nav.label")} className="sidebar" inert={panel.drawer || undefined}>
        <NavLink to="/" end>
          {t("nav.overview")}
        </NavLink>
        <NavLink to="/projects">{t("nav.projects")}</NavLink>
        <NavLink to="/tasks">{t("nav.tasks")}</NavLink>
        <NavLink to="/approvals">{t("nav.approvals")}</NavLink>
        <NavLink to="/alerts">
          {t("nav.alerts")}
          {openAlerts}
        </NavLink>
        {me.role === "owner" && <NavLink to="/users">{t("nav.users")}</NavLink>}
        {me.role === "owner" && <NavLink to="/runners">{t("nav.runners")}</NavLink>}
        {me.role === "owner" && <NavLink to="/infrastructure/storage">{t("nav.storage")}</NavLink>}
        {me.role === "owner" && <NavLink to="/integrations">{t("nav.integrations")}</NavLink>}
        {me.role === "owner" && <NavLink to="/agents">{t("nav.agents")}</NavLink>}
        {me.role === "owner" && <NavLink to="/network">{t("nav.network")}</NavLink>}
        {me.role === "owner" && <NavLink to="/audit">{t("nav.audit")}</NavLink>}
        {me.role === "owner" && <NavLink to="/settings/telegram">{t("nav.telegram")}</NavLink>}
        {me.role === "owner" && <NavLink to="/settings/maintenance">{t("nav.maintenance")}</NavLink>}
        <NavLink to="/account/password" className="nav-account">
          {t("nav.changePassword")}
        </NavLink>
        {mode === "column" && <ProjectTree currentTaskId={taskId} currentProjectId={task.data?.task.projectId ?? null} />}
      </nav>
      <main id="main" className="content" tabIndex={-1} inert={panel.drawer || undefined}>
        <MaintenanceBanner owner={me.role === "owner"} />
        <ContextPanelSlotContext.Provider value={panel.shown ? slot : null}>{children}</ContextPanelSlotContext.Provider>
      </main>
      {panel.shown && <ContextPanel ref={panel.panelRef} slotRef={setSlot} taskId={taskId} isOwner={me.role === "owner"} />}
    </div>
  );
}

/**
 * The navigation drawer below 1024 px (CSS shows the sidebar instead on wider screens): the Menu button toggles it,
 * Escape closes it and returns focus to the button, and choosing a page closes it.
 */
function useDrawer() {
  // Open for the page it was opened on: any navigation closes it without an extra render pass.
  const { pathname } = useLocation();
  const [openOn, setOpenOn] = useState<string | null>(null);
  const open = openOn === pathname;
  const buttonRef = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      // A dialog over the page owns Escape and focus.
      if (e.key !== "Escape" || e.defaultPrevented || document.querySelector('[role="dialog"], [role="alertdialog"]')) return;
      setOpenOn(null);
      buttonRef.current?.focus();
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [open]);
  return { open, buttonRef, toggle: () => setOpenOn(open ? null : pathname) };
}

const panelKey = (userId: string) => `kindevai.context-panel.${userId}`;

function readCollapsed(userId: string): boolean {
  try {
    return window.localStorage.getItem(panelKey(userId)) === "collapsed";
  } catch {
    return false; // storage blocked: the panel starts open
  }
}

/**
 * The context panel's state: in the column it is open unless the user collapsed it (remembered per user in
 * localStorage); as a drawer it starts closed, opens with focus on the panel and closes on Escape (focus returns to
 * the toggle), on a press outside it and on navigation; inline it is always shown.
 */
function useContextPanel(userId: string, mode: PanelMode) {
  const [collapsed, setCollapsed] = useState(() => readCollapsed(userId));
  // Open for the page it was opened on: choosing another page closes it.
  const { pathname } = useLocation();
  const [openOn, setOpenOn] = useState<string | null>(null);
  const drawerOpen = openOn === pathname;
  const setDrawerOpen = (open: boolean) => setOpenOn(open ? pathname : null);
  const buttonRef = useRef<HTMLButtonElement>(null);
  const panelRef = useRef<HTMLElement>(null);
  const drawer = mode === "drawer" && drawerOpen;
  const shown = mode === "inline" || (mode === "column" ? !collapsed : drawerOpen);

  useEffect(() => {
    if (!drawer) return;
    panelRef.current?.focus();
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || e.defaultPrevented || document.querySelector('[role="dialog"], [role="alertdialog"]')) return;
      setOpenOn(null);
      buttonRef.current?.focus();
    };
    // A press outside the drawer (and its toggle, which toggles by itself) closes it.
    const onPointer = (e: PointerEvent) => {
      const target = e.target as Node;
      if (panelRef.current?.contains(target) || buttonRef.current?.contains(target)) return;
      if (document.querySelector('[role="dialog"], [role="alertdialog"]')) return;
      setOpenOn(null);
    };
    document.addEventListener("keydown", onKey);
    document.addEventListener("pointerdown", onPointer);
    return () => {
      document.removeEventListener("keydown", onKey);
      document.removeEventListener("pointerdown", onPointer);
    };
  }, [drawer]);

  const toggle = () => {
    if (mode === "drawer") {
      setDrawerOpen(!drawerOpen);
      return;
    }
    const next = !collapsed;
    setCollapsed(next);
    try {
      if (next) window.localStorage.setItem(panelKey(userId), "collapsed");
      else window.localStorage.removeItem(panelKey(userId));
    } catch {
      // storage blocked: the choice lasts for this page only
    }
  };
  return { shown, drawer, toggle, buttonRef, panelRef };
}
