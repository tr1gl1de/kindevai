import { lazy, Suspense, useEffect, useId, useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link, NavLink, useLocation, useMatch } from "react-router";
import { BrandLogo } from "../ui/BrandLogo";
import type { Me } from "../api/types";
import { useAlerts } from "../features/alerts/api";
import { useApprovals } from "../features/approvals/api";
import { MaintenanceBanner } from "../features/maintenance/MaintenanceBanner";
import { DemoBadge } from "../features/demo/DemoBadge";
import { useTelegramLaunch } from "../features/telegram/TelegramContext";
import { useTask } from "../features/tasks/api";
import { Badge } from "../ui/Badge";
import { ContextPanelSlotContext } from "../ui/ContextPanelSlot";
import { useMediaQuery } from "../ui/useMediaQuery";
import { ContextPanel } from "./ContextPanel";
import { NavIcon, type NavPage } from "./NavIcon";
import { ProjectTree } from "./ProjectTree";
import { UserMenu } from "./UserMenu";

// Only inside Telegram, so not in the first visit's JS (KIN-249). The page works without it if its chunk fails to load.
const TelegramBackButton = lazy(() =>
  import("../features/telegram/buttons").then(
    (m) => ({ default: m.TelegramBackButton }),
    () => ({ default: () => null }),
  ),
);

/**
 * Where the context panel goes (KIN-136): a third column from 1440 px, a drawer behind a header toggle from 1024 px,
 * and a section after the page on phones and tablets and in the Telegram Mini App (KIN-120 layout unchanged there).
 */
type PanelMode = "column" | "drawer" | "inline";

export function AppShell({ me, children }: { me: Me; children: ReactNode }) {
  const { t } = useTranslation();
  const alerts = useAlerts("active");
  const open = alerts.data?.filter((a) => a.state === "OPEN").length ?? 0;
  const waiting = useApprovals("pending").data?.length ?? 0;
  const drawer = useDrawer();
  const telegram = useTelegramLaunch() !== null;
  const desktop = useMediaQuery("(min-width: 1024px)");
  const wide = useMediaQuery("(min-width: 1440px)");
  const mode: PanelMode = telegram || !desktop ? "inline" : wide ? "column" : "drawer";
  const panel = useContextPanel(me.id, mode);
  // The panel's slot: the page is not inside the panel, so the shell hands the slot to it (ContextPanelContent).
  const [slot, setSlot] = useState<HTMLDivElement | null>(null);
  const taskId = useMatch("/tasks/:id/*")?.params.id ?? null;
  // KIN-245: the board is its own nav item; its cards' pages (KIN-246) belong to it.
  const boardMatch = useMatch("/projects/:id/board");
  const onBoard = useMatch("/issues/:key") !== null || boardMatch !== null;
  const onQueues = useMatch("/queues") !== null; // KIN-247: the second view of the Blockers entry
  const task = useTask(taskId ?? "", taskId !== null && mode === "column");
  const openAlerts = open > 0 && <NavCount count={open} text={t("nav.alertsOpen", { count: open })} />;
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
          <span className="menu-label">{t("nav.menu")}</span>{" "}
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
          <UserMenu me={me} themeChoice={!telegram} />
        </div>
      </header>
      {telegram && (
        <Suspense fallback={null}>
          <TelegramBackButton />
        </Suspense>
      )}
      {/* The context drawer covers the page's right side: what lies under it is inert while it is open (WCAG 2.4.11). */}
      <nav id="main-nav" aria-label={t("nav.label")} className="sidebar" inert={panel.drawer || undefined}>
        <NavGroup label={t("nav.groupWork")}>
          <NavItem to="/" page="overview" end />
          <NavItem to="/projects" page="projects" current={onBoard ? false : undefined} />
          <NavItem to="/board" page="board" current={onBoard ? true : undefined} />
          <NavItem to="/tasks" page="tasks" />
          <NavItem to="/blockers" page="blockers" current={onQueues ? true : undefined} />
          <NavItem to="/approvals" page="approvals" count={waiting} countText={t("nav.approvalsWaiting", { count: waiting })} />
          <NavItem to="/alerts" page="alerts" count={open} countText={t("nav.alertsOpen", { count: open })} />
        </NavGroup>
        {me.role === "owner" && (
          <>
            <NavGroup label={t("nav.groupInfrastructure")}>
              <NavItem to="/servers" page="servers" />
              <NavItem to="/runners" page="runners" />
              <NavItem to="/github-runners" page="ghRunners" />
              <NavItem to="/agents" page="agents" />
              <NavItem to="/network" page="network" />
              <NavItem to="/infrastructure/storage" page="storage" />
            </NavGroup>
            <NavGroup label={t("nav.groupAdministration")}>
              <NavItem to="/users" page="users" />
              <NavItem to="/integrations" page="integrations" />
              <NavItem to="/settings/telegram" page="telegram" />
              <NavItem to="/settings/maintenance" page="maintenance" />
              <NavItem to="/audit" page="audit" />
            </NavGroup>
          </>
        )}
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

/** A labelled group of the main navigation (KIN-157): a list named by its visible label. */
function NavGroup({ label, children }: { label: string; children: ReactNode }) {
  const id = useId();
  return (
    <div className="nav-group">
      <span id={id} className="nav-group-label">
        {label}
      </span>
      <ul className="nav-list" aria-labelledby={id}>
        {children}
      </ul>
    </div>
  );
}

/** A page link with its icon and, when something waits there, a counter badge that says what it counts. */
function NavItem({
  to,
  page,
  end,
  count = 0,
  countText,
  current,
}: {
  to: string;
  page: Exclude<NavPage, "account">;
  end?: boolean;
  count?: number;
  countText?: string;
  /** Overrides the path match: a page under another item's path (a project's board under /projects). */
  current?: boolean;
}) {
  const { t } = useTranslation();
  const inner = (
    <>
      <NavIcon page={page} />
      <span className="nav-text">{t(`nav.${page}`)}</span>
      {count > 0 && (
        <>
          {" "}
          <NavCount count={count} text={countText ?? ""} />
        </>
      )}
    </>
  );
  return (
    <li>
      {current === undefined ? (
        <NavLink to={to} end={end}>
          {inner}
        </NavLink>
      ) : (
        <Link to={to} aria-current={current ? "page" : undefined} className={current ? "active" : undefined}>
          {inner}
        </Link>
      )}
    </li>
  );
}

/** The visible number is decorative; the hidden text reads "3 open alerts" after the page name. */
function NavCount({ count, text }: { count: number; text: string }) {
  return (
    <Badge tone="warning" className="nav-count">
      <span aria-hidden="true">{count}</span>
      <span className="visually-hidden">{text}</span>
    </Badge>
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
