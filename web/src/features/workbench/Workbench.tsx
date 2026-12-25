import { Suspense, useCallback, useEffect, useRef, useState, type ReactNode, type RefObject } from "react";
import { useTranslation } from "react-i18next";
import { Link, Navigate, useLocation, useMatch } from "react-router";
import type { Me } from "../../api/types";
import { ChunkErrorBoundary } from "../../app/ChunkErrorBoundary";
import { navPageOf, navPath, navSections } from "../../app/navigation";
import { InboxCount } from "../../app/NavLinks";
import { NavIcon, placeIcon } from "../../app/NavIcon";
import { page } from "../../app/page";
import { ProjectTree } from "../../app/ProjectTree";
import { Search } from "../../app/Search";
import { SetupReminder } from "../../app/SetupReminder";
import { UserMenu } from "../../app/UserMenu";
import { BrandLogo } from "../../ui/BrandLogo";
import { IconButton } from "../../ui/Button";
import { ContextPanelSlotContext } from "../../ui/ContextPanelSlot";
import { PlaceContext } from "../../ui/feedback";
import { Icon } from "../../ui/Icon";
import { leftPanelIcon, sidePanelIcon } from "../../ui/icons";
import { Segmented } from "../../ui/Segmented";
import { Skeleton } from "../../ui/Skeleton";
import { useMediaQuery } from "../../ui/useMediaQuery";
import { DemoBadge } from "../demo/DemoBadge";
import { MaintenanceBanner } from "../maintenance/MaintenanceBanner";
import { useTask } from "../tasks/queries";
import { ChatInPanelContext, MainChatInPanelContext } from "../projectChat/panel";
import { mainChatUnknown, useHasMainChat } from "../projectChat/useHasMainChat";
import { useProjects } from "../projects/api";
import { PausedContext } from "../thinking/paused";
import { useShellKeys } from "./keys";
import { OpenTabs } from "./OpenTabs";
import { TalkSwitch, useKeptPlaces, useRightTalk } from "./RightTalk";
import { Splitter } from "./Splitter";
import { StatusBar } from "./StatusBar";
import { isBoolean, isWidthIn, useKept } from "./useKept";
import { WorkList } from "./WorkList";
import "./workbench.css";

// The panel's card loads when the panel first opens, as in the classic shell.
const RunnerStatusCard = page(() => import("../../app/RunnerStatusCard"), "RunnerStatusCard");

// KIN-435: the task's one chat, in the right panel beside the task.
const TaskFeed = page(() => import("../taskFeed/TaskFeed"), "TaskFeed");

// KIN-542: the project's chat, in the right panel while a project is open (managers only).
const ProjectChat = page(() => import("../projectChat/ProjectChat"), "ProjectChat");

// KIN-657: the chat over all projects, in the right panel outside a project's and a task's pages.
const MainChat = page(() => import("../projectChat/OrchestratorChat"), "OrchestratorChat");

const isView = (v: unknown): v is "list" | "projects" => v === "list" || v === "projects";

// At 1440 px the centre keeps some 740 px (a readable measure) beside both panels.
const LEFT = { first: 260, min: 200, max: 440 };
const RIGHT = { first: 360, min: 300, max: 640 };

/**
 * The hybrid shell (KIN-372, owner's choice 15.12.2026, RFC KIN-A-35 §36), from 1024 px: a rail of sections, the left
 * panel, the open tasks as tabs over the centre, the right panel and a status line. Panels change their width and fold;
 * both are remembered per person. Below 1280 px only one side panel shows at a time. Its content grows in KIN-392…394;
 * phones and the Mini App keep the classic shell (KIN-395).
 */
export function Workbench(props: { me: Me; children: ReactNode }) {
  const { me } = props;
  const projects = useProjects();
  const { pathname } = useLocation();
  // KIN-658: on the first visit of a project's admin only the list of projects says whether the right panel holds the
  // chat: the frame is drawn once it is known, so the panel does not push the page aside. Latched: never taken down again.
  const [drawn, setDrawn] = useState(() => me.role === "owner" || !mainChatUnknown(me.id));
  if (!drawn && (!projects.isPending || /^\/(tasks|projects)\/./.test(pathname))) setDrawn(true);
  return drawn ? <Frame {...props} /> : <Skeleton variant="page" />;
}

function Frame({ me, children }: { me: Me; children: ReactNode }) {
  const { t } = useTranslation();
  const owner = me.role === "owner";
  const { pathname } = useLocation();
  const current = navPageOf(pathname);
  const taskId = useMatch("/tasks/:id/*")?.params.id ?? null;
  const projectId = useMatch("/projects/:id/*")?.params.id ?? null;
  const chatAddress = useMatch("/projects/:id/chat");
  const roomy = useMediaQuery("(min-width: 1280px)");
  // Opened wide and then made narrow (KIN-399: the frame is never swapped while the app runs): one column, no side panels,
  // the sections as a bar at the bottom; a page's panel content stands in the page, as on a phone.
  const narrow = !useMediaQuery("(min-width: 1024px)");
  const [left, setLeft] = useKept("left", me.id, LEFT.first, isWidthIn(LEFT.min, LEFT.max));
  const [right, setRight] = useKept("right", me.id, RIGHT.first, isWidthIn(RIGHT.min, RIGHT.max));
  const [leftOn, setLeftOn] = useKept("leftOpen", me.id, true, isBoolean);
  // The right panel holds the talk on a task and is open there; elsewhere it holds little and starts closed. Each choice
  // is remembered apart, as the classic frame did (KIN-271).
  const [rightOnTask, setRightOnTask] = useKept("rightOpen", me.id, true, isBoolean);
  const [rightOnOther, setRightOnOther] = useKept("rightOpenElsewhere", me.id, false, isBoolean);
  const [rightOnProject, setRightOnProject] = useKept("rightOpenOnProject", me.id, true, isBoolean);
  // KIN-657: who manages a project has the chat over all of them in the panel elsewhere, open on "/". Until the projects
  // are read, what was so last time holds, so the panel does not come or go under the reader.
  const manages = useHasMainChat(me.id, owner);
  const [gone, setGone] = useState(false);
  const onUnavailable = useCallback(() => setGone(true), []);
  const mainSide = taskId === null && projectId === null && manages && !gone;
  const home = pathname === "/";
  const [rightOnMain, setRightOnMain] = useKept("rightOpenMain", me.id, true, isBoolean);
  const rightOn = taskId !== null ? rightOnTask : projectId !== null ? rightOnProject : mainSide && home ? rightOnMain : rightOnOther;
  const setRightOn = taskId !== null ? setRightOnTask : projectId !== null ? setRightOnProject : mainSide && home ? setRightOnMain : setRightOnOther;
  const arrived = useLocation();
  const wantMain = (arrived.state as { view?: unknown } | null)?.view === "chat" ? arrived.key : null;
  useEffect(() => {
    if (wantMain !== null) setRightOnMain(true); // "All projects" from a project's chat opens the panel that holds it
  }, [wantMain, setRightOnMain]);
  const [view, setView] = useKept<"list" | "projects">("leftView", me.id, "list", isView);
  const [slot, setSlot] = useState<HTMLDivElement | null>(null);
  const task = useTask(taskId ?? "", taskId !== null);
  const showRight = rightOn && !narrow;
  const talk = useRightTalk({ userId: me.id, taskId, task: task.data, taskPending: taskId !== null && task.isPending, projectId, shown: showRight });
  const projectSide = useRef<HTMLDivElement>(null);
  const taskSide = useRef<HTMLDivElement>(null);
  const keepPlace = useKeptPlaces(talk.side, talk.side === "task" ? taskId : talk.chatProject, projectSide, taskSide);
  const wantChat = !!chatAddress && !narrow;
  useEffect(() => {
    if (wantChat) setRightOnProject(true); // arriving by the chat's address opens the panel
  }, [wantChat, setRightOnProject]);
  const wantTalk = narrow ? null : talk.linked;
  const room = useRef(roomy);
  useEffect(() => {
    room.current = roomy;
  }, [roomy]);
  useEffect(() => {
    if (wantTalk === null) return;
    setRightOnTask(true); // a link to the task's chat opens the panel that holds it, once per arrival
    if (!room.current) setLeftOn(false);
  }, [wantTalk, setRightOnTask, setLeftOn]);
  const frame = useRef<HTMLDivElement>(null);
  const main = useRef<HTMLElement>(null);
  useMainHeight(frame, main);
  const showLeft = leftOn && !narrow && (roomy || !showRight);

  // A panel that folds while the focus is in it hands the focus to its toggle (WCAG 2.4.3).
  const keepFocus = (side: "left" | "right") => {
    if (!document.getElementById(`wb-${side}`)?.contains(document.activeElement)) return;
    requestAnimationFrame(() => document.getElementById(`wb-toggle-${side}`)?.focus());
  };
  const openLeft = (on: boolean) => {
    if (!on) keepFocus("left");
    setLeftOn(on);
    if (on && !roomy) setRightOn(false); // one side panel at a time when there is no room for two
  };
  const openRight = (on: boolean) => {
    if (!on) keepFocus("right");
    setRightOn(on);
    if (on && !roomy) setLeftOn(false);
  };
  useShellKeys({
    "Alt+1": () => openLeft(!showLeft),
    "Alt+2": () => openRight(!showRight),
    "Alt+0": () => {
      const any = showLeft || showRight;
      if (any) {
        keepFocus("left");
        keepFocus("right");
      }
      setLeftOn(!any);
      setRightOn(!any);
    },
    search: () => document.querySelector<HTMLButtonElement>("[data-palette-button]")?.click(),
  });

  return (
    <div ref={frame} data-density="compact" className="workbench" data-narrow={narrow || undefined} data-left={showLeft || undefined} data-right={showRight || undefined}>
      <a className="skip-link" href="#main">
        {t("app.skipToContent")}
      </a>
      <header className="wb-top">
        <span className="brand">
          <BrandLogo />
        </span>
        <DemoBadge />
        <div className="wb-top-end">
          <Search owner={owner} />
          <div className="wb-toggles button-track">
            <IconButton id="wb-toggle-left" label={t("workbench.toggleLeft")} size="sm" aria-pressed={showLeft} aria-controls={showLeft ? "wb-left" : undefined}
              icon={<Icon of={leftPanelIcon} size={16} />} onClick={() => openLeft(!showLeft)} />
            <IconButton id="wb-toggle-right" label={t("workbench.toggleRight")} size="sm" aria-pressed={showRight} aria-controls={showRight ? "wb-right" : undefined}
              icon={<Icon of={sidePanelIcon} size={16} />} onClick={() => openRight(!showRight)} />
          </div>
          <UserMenu me={me} themeChoice />
        </div>
      </header>
      <nav id="main-nav" className="wb-rail wb-float" aria-label={t("nav.label")}>
        <ul>
          {navSections(owner).flatMap((s) => s.pages).map((p) => (
            <li key={p}>
              <Link to={navPath[p]} aria-current={p === current ? "page" : undefined}>
                <NavIcon page={p} />
                <span className="wb-rail-name">{t(`nav.${p}`)}</span>
                {p === "inbox" && <InboxCount />}
              </Link>
            </li>
          ))}
        </ul>
      </nav>
      {showLeft && (
        <aside id="wb-left" className="wb-left wb-float" style={{ width: left }} aria-label={t("workbench.left")}>
          <div className="wb-panel-body">
            {owner && <SetupReminder />}
            <Segmented hideLegend label={t("workbench.view")} className="wb-views" value={view} onChange={setView}
              options={[{ value: "list", label: t("workbench.viewList") }, { value: "projects", label: t("workbench.viewProjects") }]} />
            {view === "list" ? (
              <WorkList userId={me.id} />
            ) : (
              <ProjectTree currentTaskId={taskId} currentProjectId={task.data?.task.projectId ?? null} />
            )}
          </div>
          <Splitter label={t("workbench.leftWidth")} controls="wb-left" side="left" size={left} {...LEFT}
            onSize={setLeft} onClose={() => openLeft(false)} />
        </aside>
      )}
      <div className="wb-centre wb-float">
        <OpenTabs userId={me.id} />
        <main ref={main} id="main" className="wb-main" tabIndex={-1}>
          <MaintenanceBanner owner={owner} />
          <ContextPanelSlotContext.Provider value={narrow ? "page" : showRight ? slot : null}>
            <MainChatInPanelContext.Provider value={!narrow}>
            <ChatInPanelContext.Provider value={talk.onProjectPage && showRight}>
              <PlaceContext.Provider value={placeIcon(pathname)}>
                {/* KIN-542: the chat's own address leads to the project, whose right panel holds the chat (as the talk's does). */}
                {chatAddress && !narrow ? <Navigate to={`/projects/${encodeURIComponent(chatAddress.params.id ?? "")}`} replace /> : children}
              </PlaceContext.Provider>
            </ChatInPanelContext.Provider>
            </MainChatInPanelContext.Provider>
          </ContextPanelSlotContext.Provider>
        </main>
      </div>
      {showRight && (
        <aside id="wb-right" className="wb-right wb-float" style={{ width: right }} aria-label={t("workbench.right")}>
          <Splitter label={t("workbench.rightWidth")} controls="wb-right" side="right" size={right} {...RIGHT}
            onSize={setRight} onClose={() => openRight(false)} />
          {/* Both conversations stay mounted beside a task (KIN-579): the one not chosen is only hidden. */}
          <div className="wb-panel-body" data-switch={talk.switchable || undefined} onScrollCapture={keepPlace}>
            {talk.switchable && <TalkSwitch side={talk.side} onPick={talk.pick} projectName={talk.projectName} task={task.data} />}
            <div ref={taskSide} className="wb-side" hidden={talk.side === "project" || talk.undecided}>
              {/* On a task the panel is the conversation; the machine is in the task's details. */}
              <PausedContext.Provider value={talk.side === "project" || talk.undecided}>
                {taskId && (
                  <ChunkErrorBoundary>
                    <Suspense fallback={<Skeleton variant="card" />}>
                      <TaskFeed key={taskId} taskId={taskId} userId={me.id} as="panel" heading={!talk.switchable} />
                    </Suspense>
                  </ChunkErrorBoundary>
                )}
              </PausedContext.Provider>
              <div ref={setSlot} className="context-slot" />
              {!taskId && !talk.onProjectPage && !talk.projectPending && (
                <ChunkErrorBoundary>
                  <Suspense fallback={<Skeleton variant="card" />}>
                    <RunnerStatusCard taskId={null} isOwner={owner} />
                  </Suspense>
                </ChunkErrorBoundary>
              )}
            </div>
            {talk.undecided && <Skeleton variant="card" />}
            {mainSide && (
              <div className="wb-side">
                <ChunkErrorBoundary>
                  <Suspense fallback={<Skeleton variant="card" />}>
                    <MainChat projectId={null} userId={me.id} onUnavailable={onUnavailable} />
                  </Suspense>
                </ChunkErrorBoundary>
              </div>
            )}
            <div ref={projectSide} className="wb-side" hidden={talk.side !== "project"}>
              {talk.chatProject && (
                <PausedContext.Provider value={talk.side !== "project"}>
                  <ChunkErrorBoundary>
                    <Suspense fallback={<Skeleton variant="card" />}>
                      <ProjectChat key={talk.chatProject} projectId={talk.chatProject} userId={me.id} />
                    </Suspense>
                  </ChunkErrorBoundary>
                </PausedContext.Provider>
              )}
            </div>
          </div>
        </aside>
      )}
      <StatusBar />
    </div>
  );
}

/**
 * KIN-421: the height of the centre's scrolling area inside its padding, as --wb-main-block on the workbench, so a part
 * that wants the view's height (the task chat's column) takes exactly what is visible: no fixed sizes of the tabs or the
 * status line in CSS.
 */
function useMainHeight(frame: RefObject<HTMLDivElement | null>, main: RefObject<HTMLElement | null>) {
  useEffect(() => {
    const el = main.current;
    const root = frame.current;
    if (!el || !root || typeof ResizeObserver === "undefined") return;
    const measure = () => {
      const style = getComputedStyle(el);
      const inner = el.clientHeight - parseFloat(style.paddingTop || "0") - parseFloat(style.paddingBottom || "0");
      if (inner > 0) root.style.setProperty("--wb-main-block", `${Math.floor(inner)}px`);
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => observer.disconnect();
  }, [frame, main]);
}
