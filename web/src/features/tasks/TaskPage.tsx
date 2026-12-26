import { Suspense } from "react";
import { useTranslation } from "react-i18next";
import { Link, useLocation, useNavigate, useParams, useSearchParams } from "react-router";
import { taskChatHash } from "../telegram/webapp";
import { isApiError } from "../../api/client";
import type { TaskDetail } from "../../api/types";
import { Tabs } from "../../ui/Tabs";
import { useFirstLoad } from "../../ui/useFirstLoad";
import { ErrorState, Loading, PageError, PageHeading, PageSkeleton } from "../../ui/feedback";
import { errorMessage, useLoadFailed, useShownData } from "../../ui/errors";
import { ChunkErrorBoundary } from "../../app/ChunkErrorBoundary";
import { page } from "../../app/page";
import { Skeleton } from "../../ui/Skeleton";
import { StateBadge } from "../approvals/badges";
import { TaskAutonomy } from "../autonomy/TaskAutonomy";
import { useProjects } from "../projects/api";
import { useTaskAutonomy } from "../autonomy/api";
import { useTaskBlockers } from "../blockers/api";
import { useDiscussion } from "../planDiscussion/api";
import { TaskArtifactsPanel } from "../artifacts/ArtifactsPanel";
import { useMe } from "../identity/api";
import { MergeReview } from "../taskChat/MergeReview";
import { ReviewLeftover } from "../taskChat/ReviewLeftover";
import { useTaskChat } from "../taskChat/api";
import { decideHash, placeId, useFeedPlace } from "../taskFeed/places";
import { StepsSection } from "./StepsSection";
import { PlanSection } from "./PlanSection";
import { PullRequestsSection, taskCIHash } from "./PullRequestsSection";
import { DocsSection, PublicationStatus } from "./YouTrackSync";
import { useRepositoryChoices } from "./RepositoryField";
import { canWork } from "./taskActivity";
import { TaskHeader } from "./TaskHeader";
import { TaskRelations } from "./TaskRelations";
import { useTaskLinks } from "./useTaskLinks";
import { useCappedWait } from "../../ui/useCappedWait";
import { WhatWasDone } from "./WhatWasDone";
import { OpenDecisions } from "../decisions/AgentDecisions";
import { TaskTrackerActionsPanel } from "../trackeractions/TrackerActionsPanel";
import { TaskRequest } from "../request/TaskRequest";
import { Timeline } from "./Timeline";
import { tasksPath, useTask, useTaskApprovals } from "./api";
import { AgentTimeValue, CalendarValue } from "./badges";
import "./tasks.css";
import { RelativeTime } from "../../ui/RelativeTime";

/** One task: its plan revision, the steps of its latest execution with attempts, logs and agent time, actions. */
export function TaskPage({ isOwner }: { isOwner: boolean }) {
  const { t } = useTranslation();
  const { id = "" } = useParams();
  const q = useTask(id);
  const failed = useLoadFailed(q);

  const back = { to: "/tasks", label: t("tasks.back") };
  if (q.isPending) return <PageSkeleton back={back} title={t("tasks.detailTitle")} />;
  // A foreign task answers 404; 403 is treated the same, so a deep link never shows an error for it (KIN-145).
  if (isApiError(q.error, "not_found") || isApiError(q.error, "forbidden")) {
    return (
      <>
        <p className="breadcrumbs">
          <Link to="/tasks">{t("tasks.back")}</Link>
        </p>
        <PageHeading>{t("tasks.notFound")}</PageHeading>
        <p>{t("tasks.notFoundText")}</p>
        <p>
          <Link to="/tasks" className="button">
            {t("tasks.openList")}
          </Link>
        </p>
      </>
    );
  }
  if (failed || !q.data) {
    return <PageError title={t("tasks.detailTitle")} back={back} message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />;
  }
  return <TaskCard d={q.data} isOwner={isOwner} />;
}


// The task's chat loads when its tab is first chosen.
const TaskFeed = page(() => import("../taskFeed/TaskFeed"), "TaskFeed");

const TABS = ["activity", "chat", "plan", "steps", "details"] as const;
type TabId = (typeof TABS)[number];

/**
 * The task page (KIN-159): the header with the next action, what runs without approval (KIN-291), then tabs — the activity timeline with the chat (default),
 * the plan, the steps with their pull requests, and the details. Files, the runner and CLI limits live in the
 * context panel (KIN-135/136/143), never here.
 */
function TaskCard({ d, isOwner }: { d: TaskDetail; isOwner: boolean }) {
  const { t } = useTranslation();
  const task = d.task;
  const projects = useProjects();
  const projectName = projects.data?.find((p) => p.id === task.projectId)?.name ?? task.projectId;
  const approvals = useTaskApprovals(task.id, d.canManage);
  // On phones the files follow the chat in the page (KIN-271): they come after it, not under it and then away.
  const chatLoading = useFirstLoad(useDiscussion(task.id, !!d.revision));
  const [params] = useSearchParams();
  const location = useLocation();
  const navigate = useNavigate();
  const asked = params.get("tab");
  // A chat link (#chat, KIN-145) always lands on the task's chat; a CI blocker's (#ci) on the steps.
  const tab: TabId = location.hash === taskChatHash ? "chat" : location.hash === taskCIHash ? "steps" : TABS.includes(asked as TabId) ? (asked as TabId) : "activity";
  const select = (id: string) => {
    const next = new URLSearchParams(params);
    if (id === "activity") next.delete("tab");
    else next.set("tab", id);
    const search = next.toString();
    // Choosing a tab is not a chat link any more: the hash goes, so the choice sticks.
    void navigate({ search: search ? `?${search}` : "" }, { replace: true, preventScrollReset: true });
  };
  // KIN-187: the header's next action needs the approvals and its project link the name; KIN-277: what holds the task and
  // what ran without approval stand above the tabs too. The page stays a skeleton until they are known, then shows in
  // one step, so the tabs below never jump.
  const blockers = useTaskBlockers(task.id, task.state !== "COMPLETED" && task.state !== "CANCELLED");
  // The next step of a task without a plan depends on whether the project has a repository to plan in (KIN-351).
  const repositories = useRepositoryChoices(canWork(d) && !d.revision ? task.projectId : "");
  const headLoading = useFirstLoad(blockers, useTaskAutonomy(task.id, task.state), repositories);
  // KIN-574: they decide what the person does: refused ones offer nothing, old ones say so.
  const requests = useShownData(approvals);
  const holds = useShownData(blockers)?.blockers;
  const userId = useMe(true).data?.id ?? "";
  // The read may be older than the task: a merge decided elsewhere no longer waits.
  const chat = useTaskChat(task.id, task.state === "VERIFYING");
  const talk = useShownData(chat);
  const review = task.state === "VERIFYING" ? talk?.review : undefined;
  // KIN-690: the links stand above the tabs too; a slow read of the card does not hold the page back for long.
  const links = useTaskLinks(task);
  const linksLoading = useCappedWait(useFirstLoad(...links.reads));
  useFeedPlace(!headLoading && !linksLoading && !projects.isPending && !(d.canManage && approvals.isPending));
  if ((d.canManage && approvals.isPending) || projects.isPending || headLoading || linksLoading) {
    return <PageSkeleton back={{ to: tasksPath(task), label: t("tasks.back") }} title={t("tasks.detailTitle")} />;
  }

  // Without them the header would show neither the decision that waits nor the reason why the task stands still.
  const unknown = [...(d.canManage && !requests ? [approvals] : []), ...(!holds ? [blockers] : [])].filter((q) => q.isError);
  return (
    <>
      <p className="breadcrumbs">
        <Link to={tasksPath(task)}>{t("tasks.back")}</Link>
      </p>
      <TaskHeader d={d} projectName={projectName} approvals={requests} blockers={holds} isOwner={isOwner} decides={!review}
        summary={<TaskRelations projectId={task.projectId} links={links} />} />
      {unknown.length > 0 && (
        <ErrorState title={t("taskPage.waitUnknown")} message={errorMessage(t, unknown[0]!.error)} onRetry={() => unknown.forEach((q) => void q.refetch())} />
      )}
      {/* KIN-481: what the agent asks now, to answer here (the workbench shows it in the talk). */}
      <OpenDecisions d={d} />
      {/* KIN-435: the merge that waits has one form, on the page; the chat has a line that leads here. */}
      {review ? <div id={placeId(decideHash)} tabIndex={-1}><MergeReview taskId={task.id} card={review} level={2} /></div>
        : !(task.state === "VERIFYING" && chat.isPending) && <ReviewLeftover taskId={task.id} level={2} />}
      <TaskRequest d={d} />
      <TaskAutonomy taskId={task.id} state={task.state} />
      <WhatWasDone d={d} />
      <Tabs
        label={t("taskPage.sections")}
        selected={tab}
        onSelect={select}
        tabs={[
          { id: "activity", label: t("taskPage.activity"), content: <Timeline d={d} approvals={requests ?? []} isOwner={isOwner} /> },
          {
            id: "chat",
            label: t("taskFeed.title"),
            content: (
              <ChunkErrorBoundary>
                <Suspense fallback={<Skeleton variant="card" />}>
                  <TaskFeed key={task.id} taskId={task.id} userId={userId} as="tab" />
                </Suspense>
              </ChunkErrorBoundary>
            ),
          },
          { id: "plan", label: t("tasks.planTitle"), content: <PlanSection d={d} isOwner={isOwner} /> },
          {
            id: "steps",
            label: t("tasks.stepsTitle"),
            content: (
              <>
                <PullRequestsSection prs={d.pullRequests ?? []} />
                <StepsSection d={d} isOwner={isOwner} />
              </>
            ),
          },
          {
            id: "details",
            label: t("tasks.details"),
            content: <DetailsTab d={d} projectName={projectName} />,
          },
        ]}
      />
      <TaskTrackerActionsPanel taskId={task.id} state={task.state} />
      {!chatLoading && <TaskArtifactsPanel taskId={task.id} stepTitles={Object.fromEntries((d.execution?.steps ?? []).map((s) => [s.id, s.title]))} />}
    </>
  );
}

function DetailsTab({ d, projectName }: { d: TaskDetail; projectName: string }) {
  const { t } = useTranslation();
  const task = d.task;
  return (
    <>
      <section aria-labelledby="task-details" className="section">
        <h2 id="task-details">{t("tasks.details")}</h2>
        <dl className="details">
          <dt>{t("tasks.project")}</dt>
          <dd>{projectName}</dd>
          {task.youtrackIssue && (
            <>
              <dt>{t("tasks.youtrack")}</dt>
              <dd>
                <code>{task.youtrackIssue}</code>
              </dd>
            </>
          )}
          {d.publication && <PublicationStatus p={d.publication} />}
          <dt>{t("tasks.exactState")}</dt>
          <dd>{t(`tasks.state_${task.state}`)}</dd>
          {d.startedBy && (
            <>
              <dt>{t(d.planning ? "taskPage.startedBy" : "taskPage.createdBy")}</dt>
              <dd>{d.startedBy}</dd>
            </>
          )}
          <dt>{t("tasks.createdAt")}</dt>
          <dd><RelativeTime iso={task.createdAt} /></dd>
          <dt>{t("tasks.updatedAt")}</dt>
          <dd><RelativeTime iso={task.updatedAt} /></dd>
          {task.reason && !task.blockReason && (
            <>
              <dt>{t("tasks.reason")}</dt>
              <dd>{task.reason}</dd>
            </>
          )}
        </dl>
      </section>
      {d.docs && <DocsSection d={d.docs} />}
      <TimeSection d={d} />
      {d.canManage && <TaskApprovals taskId={task.id} />}
    </>
  );
}

function TimeSection({ d }: { d: TaskDetail }) {
  const { t } = useTranslation();
  return (
    <section aria-labelledby="task-time" className="section">
      <h2 id="task-time">{t("tasks.timeTitle")}</h2>
      <dl className="details">
        <dt>{t("tasks.agentTime")}</dt>
        <dd>
          <AgentTimeValue ms={d.time.agentMs} status={d.time.agentStatus} />
          <div className="muted">{t("tasks.totalHint")}</div>
        </dd>
        <dt>{t("tasks.calendar")}</dt>
        <dd>
          <CalendarValue time={d.time} />
          <div className="muted">{t("tasks.calendarHint")}</div>
        </dd>
      </dl>
      {d.time.agentStatus === "incomplete" && <p className="card warn">{t("tasks.incompleteHint")}</p>}
    </section>
  );
}

function TaskApprovals({ taskId }: { taskId: string }) {
  const { t } = useTranslation();
  const q = useTaskApprovals(taskId, true);
  const failed = useLoadFailed(q);
  return (
    <section aria-labelledby="task-approvals" className="section">
      <h2 id="task-approvals">{t("tasks.approvalsTitle")}</h2>
      {q.isPending ? (
        <Loading />
      ) : failed || !q.data ? (
        <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />
      ) : q.data.length === 0 ? (
        <p className="muted">{t("tasks.approvalsEmpty")}</p>
      ) : (
        <ul className="project-list">
          {q.data.map((a) => (
            <li key={a.id}>
              <Link to={`/approvals/${encodeURIComponent(a.id)}`}>
                {t("tasks.approvalRow", { scope: t(`approvals.scope_${a.scope}`), revision: a.planRevision })}
              </Link>
              <StateBadge state={a.state} />
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
