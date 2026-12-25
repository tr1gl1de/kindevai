import { lazy, Suspense, useEffect, useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { useLocation, useMatch } from "react-router";
import type { Me } from "../api/types";
import { DemoBadge } from "../features/demo/DemoBadge";
import { MaintenanceBanner } from "../features/maintenance/MaintenanceBanner";
import { useTask } from "../features/tasks/queries";
import { useTelegramLaunch } from "../features/telegram/TelegramContext";
import { BrandLogo } from "../ui/BrandLogo";
import { Button } from "../ui/Button";
import { ContextPanelSlotContext } from "../ui/ContextPanelSlot";
import { Icon } from "../ui/Icon";
import { sidePanelIcon } from "../ui/icons";
import { Skeleton } from "../ui/Skeleton";
import { PlaceContext } from "../ui/feedback";
import { useMediaQuery } from "../ui/useMediaQuery";
import { ChunkErrorBoundary } from "./ChunkErrorBoundary";
import { navPageOf, navSections } from "./navigation";
import { NavGroup, NavItem } from "./NavLinks";
import { placeIcon } from "./NavIcon";
import { page } from "./page";
import { Search } from "./Search";
import { SetupReminder } from "./SetupReminder";
import { TabBar } from "./TabBar";
import { NoticeLine } from "../ui/notify";
import { UserMenu } from "./UserMenu";

// Only inside Telegram, so not in the first visit's JS (KIN-249). The page works without it if its chunk fails to load.
// KIN-643: only the desktop column shows it, which a phone never has: its code is not in the first load.
const ProjectTree = lazy(() => import("./ProjectTree").then((m) => ({ default: m.ProjectTree })));
const TelegramBackButton = lazy(() =>
  import("../features/telegram/buttons").then(
    (m) => ({ default: m.TelegramBackButton }),
    () => ({ default: () => null }),
  ),
);

// The panel's card loads when the panel first opens (KIN-271), with the strings the first visit does not need.
const RunnerStatusCard = page(() => import("./RunnerStatusCard"), "RunnerStatusCard");

/**
 * The frame around every page: header, main navigation (a sidebar from 1024 px, a tab bar below it), the page and the
 * context panel — a third column from 1440 px, a drawer elsewhere and in the Telegram Mini App (KIN-136, KIN-271).
 */
export function AppShell({ me, children }: { me: Me; children: ReactNode }) {
  const { t } = useTranslation();
  const telegram = useTelegramLaunch() !== null;
  const desktop = useMediaQuery("(min-width: 1024px)");
  const wide = useMediaQuery("(min-width: 1440px)");
  const column = wide && !telegram;
  const owner = me.role === "owner";
  const { pathname } = useLocation();
  const current = navPageOf(pathname);
  const taskId = useMatch("/tasks/:id/*")?.params.id ?? null;
  // A page that fills the panel opens it by itself: today a task (its files and its runner).
  const panel = useContextPanel(me.id, column, taskId !== null);
  // The panel's slot: the page is not inside the panel, so the shell hands the slot to it (ContextPanelContent).
  const [slot, setSlot] = useState<HTMLDivElement | null>(null);
  const task = useTask(taskId ?? "", taskId !== null && column);
  return (
    <div data-density="compact" className="shell" data-panel={!panel.shown ? "closed" : column ? "column" : "drawer"}>
      <a className="skip-link" href="#main">
        {t("app.skipToContent")}
      </a>
      <header className="topbar">
        <span className="brand">
          <BrandLogo />
        </span>
        <DemoBadge />
        <div className="user-area">
          <Search owner={owner} />
          <Button
            ref={panel.buttonRef}
            className="panel-toggle"
            aria-expanded={panel.shown}
            aria-controls="context-panel"
            onClick={panel.toggle}
          >
            <Icon of={sidePanelIcon} className="menu-icon" />
            <span className="panel-toggle-label">{t("workspace.panelToggle")}</span>
          </Button>
          <UserMenu me={me} themeChoice={!telegram} />
        </div>
      </header>
      {!desktop && <NoticeLine />}
      {telegram && (
        <Suspense fallback={null}>
          <TelegramBackButton />
        </Suspense>
      )}
      {/* The context drawer covers the page's right side: what lies under it is inert while it is open (WCAG 2.4.11). */}
      {desktop && (
        <nav id="main-nav" aria-label={t("nav.label")} className="sidebar" inert={panel.drawer || undefined}>
          {navSections(owner).map(({ label, pages }) => (
            <NavGroup key={label} label={t(label)}>
              {pages.map((p) => (
                <NavItem key={p} page={p} current={p === current} />
              ))}
            </NavGroup>
          ))}
          {owner && <SetupReminder />}
          {column && <Suspense fallback={null}><ProjectTree currentTaskId={taskId} currentProjectId={task.data?.task.projectId ?? null} /></Suspense>}
        </nav>
      )}
      <main id="main" className="content" tabIndex={-1} inert={panel.drawer || undefined}>
        <MaintenanceBanner owner={owner} />
        {/* On phones and in the Mini App a page keeps its own content instead of putting it behind a button. */}
        <ContextPanelSlotContext.Provider value={telegram || !desktop ? "page" : panel.shown ? slot : null}>
          <PlaceContext.Provider value={placeIcon(pathname)}>{children}</PlaceContext.Provider>
        </ContextPanelSlotContext.Provider>
      </main>
      {panel.shown && (
        <aside ref={panel.panelRef} id="context-panel" className="context-panel" aria-label={t("workspace.panel")} tabIndex={-1}>
          <div ref={setSlot} className="context-slot" />
          <ChunkErrorBoundary>
            <Suspense fallback={<Skeleton variant="card" />}>
              <RunnerStatusCard taskId={taskId} isOwner={owner} />
            </Suspense>
          </ChunkErrorBoundary>
        </aside>
      )}
      {!desktop && <TabBar userId={me.id} owner={owner} current={current} />}
    </div>
  );
}

/** Pages that fill the panel and the others remember the choice apart; only a choice against the default is stored. */
const panelKey = (userId: string, filled: boolean) => `kindevai.context-panel${filled ? "" : "-other"}.${userId}`;

function readFlipped(userId: string, filled: boolean): boolean {
  try {
    return window.localStorage.getItem(panelKey(userId, filled)) !== null;
  } catch {
    return false; // storage blocked: the default
  }
}

/**
 * The context panel's state. In the column it is open on pages that fill it and closed elsewhere (KIN-271), unless the
 * user chose otherwise (remembered per user in localStorage). As a drawer it starts closed, opens with focus on the
 * panel and closes on Escape (focus returns to the toggle), on a press outside it and on navigation.
 */
function useContextPanel(userId: string, column: boolean, filled: boolean) {
  const [flipped, setFlipped] = useState(() => ({ filled: readFlipped(userId, true), other: readFlipped(userId, false) }));
  const kind = filled ? "filled" : "other";
  // Open for the page it was opened on: choosing another page closes it.
  const { pathname } = useLocation();
  const [openOn, setOpenOn] = useState<string | null>(null);
  if (column && openOn !== null) setOpenOn(null); // the window grew: the drawer does not come back when it shrinks
  const drawerOpen = openOn === pathname;
  const buttonRef = useRef<HTMLButtonElement>(null);
  const panelRef = useRef<HTMLElement>(null);
  const drawer = !column && drawerOpen;
  const shown = column ? filled !== flipped[kind] : drawerOpen;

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
    if (!column) {
      setOpenOn(drawerOpen ? null : pathname);
      return;
    }
    const next = !flipped[kind];
    setFlipped({ ...flipped, [kind]: next });
    try {
      if (next) window.localStorage.setItem(panelKey(userId, filled), filled ? "collapsed" : "open");
      else window.localStorage.removeItem(panelKey(userId, filled));
    } catch {
      // storage blocked: the choice lasts until the app is reloaded
    }
  };
  return { shown, drawer, toggle, buttonRef, panelRef };
}
