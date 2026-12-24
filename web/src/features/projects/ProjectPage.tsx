import { Suspense, lazy, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, Navigate, useLocation, useNavigate, useParams } from "react-router";
import { isApiError } from "../../api/client";
import type { Me, Project } from "../../api/types";
import { buttonClass } from "../../ui/Button";
import { Dialog } from "../../ui/Dialog";
import { Icon, type IconNode } from "../../ui/Icon";
import { agentIcon, autonomyIcon, boardIcon, chatIcon, overviewIcon, repositoriesIcon, riskPolicyIcon, trackerIcon, usersIcon } from "../../ui/icons";
import { Tabs } from "../../ui/Tabs";
import { Loading, PageError, PageSkeleton } from "../../ui/feedback";
import { PageHeader } from "../../ui/PageHeader";
import { errorMessage, useLoadFailed } from "../../ui/errors";
import { UnsavedChangesGuard, useConfirmLeave } from "../../ui/unsaved";
import { Skeleton } from "../../ui/Skeleton";
import { useFirstLoad } from "../../ui/useFirstLoad";
import { useNotificationPreferences } from "../alerts/api";
import { useProjectIntegrations } from "../integrations/api";
import { useProject } from "./api";
import { ProjectIntegrationsPanel } from "../integrations/ProjectIntegrationsPanel";
import { YOUTRACK_ANCHOR, youtrackPlace } from "../integrations/youtrackPlace";
import { RiskPolicyPanel } from "../approvals/RiskPolicyPanel";
import { ProjectAgentsPanel } from "../agents/ProjectAgentsPanel";
import { MuteProjectSwitch } from "../alerts/MuteProjectSwitch";
import { TrackerSettingsPanel } from "../tracker/settings/TrackerSettingsPanel";
import { Members } from "./Members";
import { NotFoundPage } from "./NotFoundPage";
import { Overview } from "./Overview";
import { RoleLabel } from "./RoleLabel";
import { canChat, useChatInPanel } from "../projectChat/panel";
import "./projects.css";

const AutonomyPanel = lazy(() => import("../autonomy/AutonomyPanel").then((m) => ({ default: m.AutonomyPanel }))); // KIN-291

// KIN-542: `/projects/:id/chat` is the orchestrator chat, a page of its own inside this route (no extra route in the app's startup chunk).
const ProjectChatPage = lazy(() => import("../projectChat/ProjectChatPage").then((m) => ({ default: m.ProjectChatPage })));

const ReadAccessPanel = lazy(() => import("../integrations/ReadAccessPanel").then((m) => ({ default: m.ReadAccessPanel }))); // KIN-329

/** The project page's sections (KIN-160), each a tab and a deep link `/projects/:id/<tab>`. */
const TABS = ["overview", "members", "repositories", "tracker", "autonomy", "risk-policy", "agents"] as const;
type Tab = (typeof TABS)[number];
const TAB_ICONS: Record<Tab, IconNode> = {
  overview: overviewIcon,
  members: usersIcon,
  repositories: repositoriesIcon,
  tracker: trackerIcon,
  autonomy: autonomyIcon,
  "risk-policy": riskPolicyIcon,
  agents: agentIcon,
};
const MANAGERS_ONLY: readonly Tab[] = ["autonomy", "risk-policy", "agents"];
/** KIN-589: YouTrack left this tab for "tracker"; what stayed is the Owner's alone. */
const OWNER_ONLY: readonly Tab[] = ["repositories"];

export function ProjectPage({ me }: { me: Me }) {
  const { t } = useTranslation();
  const { id = "", tab } = useParams();
  const project = useProject(id);
  const failed = useLoadFailed(project);

  const back = { to: "/projects", label: t("projects.back"), className: "tap-link" };
  if (project.isPending) return <PageSkeleton back={back} title={t("projects.detailTitle")} />;
  if (isApiError(project.error, "not_found")) return <NotFoundPage />;
  if (failed || !project.data) {
    return <PageError title={t("projects.detailTitle")} back={back} message={errorMessage(t, project.error)} onRetry={() => void project.refetch()} />;
  }
  if (tab === "chat") {
    // Not a manager: no request, the project's overview instead (the server would answer 404).
    if (!canChat(project.data)) return <Navigate to={`/projects/${encodeURIComponent(project.data.id)}`} replace />;
    return (
      <Suspense fallback={<PageSkeleton back={back} title={t("projectChat.title")} />}>
        <ProjectChatPage me={me} project={project.data} />
      </Suspense>
    );
  }
  return (
    // Keyed by project: following a link to another project starts with fresh forms, not this one's drafts.
    <UnsavedChangesGuard key={project.data.id}>
      <ProjectView me={me} project={project.data} />
    </UnsavedChangesGuard>
  );
}

function ProjectView({ me, project: p }: { me: Me; project: Project }) {
  const { t } = useTranslation();
  const { tab } = useParams();
  const { hash } = useLocation();
  const navigate = useNavigate();
  const confirmLeave = useConfirmLeave();
  const owner = me.role === "owner";
  const inPanel = useChatInPanel(); // the workbench has the chat in its right panel
  const manages = owner || p.myRole === "project_admin";
  const available = TABS.filter((x) => (manages || !MANAGERS_ONLY.includes(x)) && (owner || !OWNER_ONLY.includes(x)));
  // KIN-589: an address from before YouTrack moved leads to where it is now.
  const moved = tab === "repositories" && (!owner || hash === `#${YOUTRACK_ANCHOR}`);
  const current: Tab = moved ? "tracker" : (available.find((x) => x === tab) ?? "overview");
  const base = `/projects/${encodeURIComponent(p.id)}`;
  const [muting, setMuting] = useState(false);
  const muted = useNotificationPreferences().data?.mutedProjects?.includes(p.id) ?? false;
  const tabs = useRef<HTMLDivElement>(null);
  const byKeyboard = useRef(false);
  const shown = useRef(current);

  // An unknown tab, or one this user may not open, falls back to the overview.
  useEffect(() => {
    if (moved) void navigate(youtrackPlace(p.id), { replace: true });
    else if (tab !== undefined && tab !== current) void navigate(base, { replace: true });
  }, [moved, tab, current, base, p.id, navigate]);

  // On a phone the tab list scrolls sideways: keep the selected tab in view (also after a deep link).
  useEffect(() => {
    tabs.current?.querySelector<HTMLElement>(`[role=tab][id$="-tab-${current}"]`)?.scrollIntoView?.({ block: "nearest", inline: "nearest" });
  }, [current]);

  // A new section is announced like a new page: focus its heading, unless the arrow keys are moving along the tabs.
  useEffect(() => {
    if (shown.current === current) return;
    shown.current = current;
    if (byKeyboard.current) {
      byKeyboard.current = false;
      return;
    }
    const heading = tabs.current?.querySelector<HTMLElement>(".tab-panel h2");
    if (heading) {
      heading.tabIndex = -1;
      heading.focus();
    }
  }, [current, shown, byKeyboard, tabs]);

  const panel = (x: Tab) => {
    switch (x) {
      case "overview":
        return <Overview project={p} owner={owner} manages={manages} />;
      case "members":
        return <Members project={p} canManage={owner} />;
      case "repositories":
        return <Repositories project={p} />;
      case "tracker":
        return <TrackerSettingsPanel project={p} isOwner={owner} canManage={manages} />;
      case "autonomy":
        return (
          <Suspense fallback={<Loading />}>
            <AutonomyPanel projectId={p.id} isOwner={owner} />
          </Suspense>
        );
      case "risk-policy":
        return <RiskPolicyPanel projectId={p.id} canEdit={owner} />;
      case "agents":
        return (
          <>
            <ProjectAgentsPanel projectId={p.id} />
          </>
        );
    }
  };

  return (
    <>
      <PageHeader
        back={{ to: "/projects", label: t("projects.back"), className: "tap-link" }}
        title={p.name}
        status={<RoleLabel role={p.myRole} />}
        secondary={
          <>
            <Link className={buttonClass("secondary", "md", "project-board-link")} to={`${base}/board`}>
              <Icon of={boardIcon} />
              {t("board.open")}
            </Link>
            {/* KIN-542: the orchestrator chat, for those who manage the project (the server answers 404 to others). */}
            {manages && !inPanel && (
              <Link className={buttonClass("secondary", "md", "project-board-link")} to={`${base}/chat`}>
                <Icon of={chatIcon} />
                {t("projectChat.open")}
              </Link>
            )}
          </>
        }
        menu={{ label: t("projectPage.more", { project: p.name }), items: [{ id: "mute", label: t("projectPage.notifications"), onSelect: () => setMuting(true) }] }}
      />
      {/* One line with or without the note, so the tabs under it never move. */}
      <p className="muted project-slug">
        <span className="mono-value">{p.slug}</span>
        {muted && <span>{t("projectPage.muted")}</span>}
      </p>
      {muting && (
        <Dialog title={t("projectPage.notifications")} size="sm" onClose={() => setMuting(false)}>
          <MuteProjectSwitch projectId={p.id} projectName={p.name} />
        </Dialog>
      )}
      <div ref={tabs} className="project-tabs">
        <Tabs
          label={t("projectPage.tabs")}
          selected={current}
          onSelect={(x, via) =>
            x !== current &&
            confirmLeave(() => {
              byKeyboard.current = via === "keyboard";
              void navigate(x === "overview" ? base : `${base}/${x}`);
            })
          }
          tabs={available.map((x) => ({ id: x, label: t(`projectPage.tab_${x}`), icon: TAB_ICONS[x], content: panel(x) }))}
        />
      </div>
    </>
  );
}

/** The Owner's repositories, and where YouTrack went (KIN-589). */
function Repositories({ project }: { project: Project }) {
  const { t } = useTranslation();
  if (useFirstLoad(useProjectIntegrations(project.id))) return <Skeleton variant="card" lines={6} />;
  return (
    <>
      <ProjectIntegrationsPanel project={project} />
      <Suspense fallback={null}>
        <ReadAccessPanel projectId={project.id} />
      </Suspense>
      <p className="muted">
        {t("projectPage.youtrackMoved")} <Link to={youtrackPlace(project.id)}>{t("projectPage.youtrackOpen")}</Link>
      </p>
    </>
  );
}
