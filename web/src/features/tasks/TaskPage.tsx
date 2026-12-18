import { Suspense } from "react";
import { useTranslation } from "react-i18next";
import { Link, useLocation, useNavigate, useParams, useSearchParams } from "react-router";
import { taskChatHash } from "../telegram/webapp";
import { isApiError } from "../../api/client";
import type { Step, TaskDetail } from "../../api/types";
import { Tabs } from "../../ui/Tabs";
import { useFirstLoad } from "../../ui/useFirstLoad";
import { ErrorState, Loading, PageError, PageHeading, PageSkeleton } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { activityIcon, chatIcon, infoIcon, planIcon, stepsIcon } from "../../ui/icons";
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
import { AttemptRow, UsageValue } from "./AttemptRow";
import { PlanSection } from "./PlanSection";
import { ReviewSection } from "./ReviewSection";
import { PullRequestsSection, taskCIHash } from "./PullRequestsSection";
import { DocsSection, PublicationStatus } from "./YouTrackSync";
import { useRepositoryChoices } from "./RepositoryField";
import { canWork } from "./taskActivity";
import { TaskHeader } from "./TaskHeader";
import { WhatWasDone } from "./WhatWasDone";
import { OpenDecisions } from "../decisions/AgentDecisions";
import { TaskTrackerActionsPanel } from "../trackeractions/TrackerActionsPanel";
import { TaskRequest } from "../request/TaskRequest";
import { Timeline } from "./Timeline";
import { tasksPath, useTask, useTaskApprovals } from "./api";
import { AgentTimeValue, CalendarValue, StepStateBadge } from "./badges";
import "./tasks.css";
import { RelativeTime } from "../../ui/RelativeTime";

/** One task: its plan revision, the steps of its latest execution with attempts, logs and agent time, actions. */
export function TaskPage({ isOwner }: { isOwner: boolean }) {
  const { t } = useTranslation();
  const { id = "" } = useParams();
  const q = useTask(id);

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
  if (q.isError) {
    return <PageError title={t("tasks.detailTitle")} back={back} message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />;
  }
  return <TaskCard d={q.data} isOwner={isOwner} />;
}


// KIN-421: the task chat loads when its tab is first chosen.
const TaskChat = page(() => import("../taskChat/TaskChat"), "TaskChat");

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
  // A chat link (#chat, KIN-145) always lands on the activity, where the chat is; a CI blocker's (#ci) on the steps.
  const tab: TabId = location.hash === taskChatHash ? "activity" : location.hash === taskCIHash ? "steps" : TABS.includes(asked as TabId) ? (asked as TabId) : "activity";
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
  if ((d.canManage && approvals.isPending) || projects.isPending || headLoading) {
    return <PageSkeleton back={{ to: tasksPath(task), label: t("tasks.back") }} title={t("tasks.detailTitle")} />;
  }

  // Without them the header would show neither the decision that waits nor the reason why the task stands still.
  const unknown = [...(d.canManage ? [approvals] : []), blockers].filter((q) => q.isError && !q.data);
  return (
    <>
      <p className="breadcrumbs">
        <Link to={tasksPath(task)}>{t("tasks.back")}</Link>
      </p>
      <TaskHeader d={d} projectName={projectName} approvals={approvals.data} blockers={blockers.data?.blockers} isOwner={isOwner} />
      {unknown.length > 0 && (
        <ErrorState title={t("taskPage.waitUnknown")} message={errorMessage(t, unknown[0]!.error)} onRetry={() => unknown.forEach((q) => void q.refetch())} />
      )}
      {/* KIN-481: what the agent asks now, to answer here (the workbench shows it in the talk). */}
      <OpenDecisions d={d} />
      <TaskRequest d={d} />
      <TaskAutonomy taskId={task.id} state={task.state} />
      <WhatWasDone d={d} />
      <Tabs
        label={t("taskPage.sections")}
        selected={tab}
        onSelect={select}
        tabs={[
          { id: "activity", label: t("taskPage.activity"), icon: activityIcon, content: <Timeline d={d} approvals={approvals.data ?? []} isOwner={isOwner} /> },
          {
            id: "chat",
            label: t("taskPage.chat"),
            icon: chatIcon,
            content: (
              <ChunkErrorBoundary>
                <Suspense fallback={<Skeleton variant="card" />}>
                  <TaskChat taskId={task.id} canManage={d.canManage} />
                </Suspense>
              </ChunkErrorBoundary>
            ),
          },
          { id: "plan", label: t("tasks.planTitle"), icon: planIcon, content: <PlanSection d={d} isOwner={isOwner} /> },
          {
            id: "steps",
            label: t("tasks.stepsTitle"),
            icon: stepsIcon,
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
            icon: infoIcon,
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

/** Steps grouped into stages by dependency depth: a stage's steps can run in parallel once earlier stages succeeded. */
export function stages(steps: Step[]): Step[][] {
  const byKey = new Map(steps.map((s) => [s.key, s]));
  const depth = new Map<string, number>();
  const level = (s: Step, seen: Set<string>): number => {
    const known = depth.get(s.key);
    if (known !== undefined) return known;
    if (seen.has(s.key)) return 0; // a cycle cannot pass plan validation; never loop on bad data
    seen.add(s.key);
    const deps = s.dependsOn.map((k) => byKey.get(k)).filter((d): d is Step => d !== undefined);
    const n = deps.length === 0 ? 0 : 1 + Math.max(...deps.map((d) => level(d, seen)));
    depth.set(s.key, n);
    return n;
  };
  const out: Step[][] = [];
  for (const s of steps) (out[level(s, new Set())] ??= []).push(s);
  return out.filter(Boolean);
}

/** The steps with their attempts, logs and thinking: the classic page's tab and the workbench desk's (KIN-564). */
export function StepsSection({ d, isOwner }: { d: TaskDetail; isOwner: boolean }) {
  const { t } = useTranslation();
  const e = d.execution;
  return (
    <section aria-labelledby="task-steps" className="section">
      <h2 id="task-steps">{t("tasks.stepsTitle")}</h2>
      {!e ? (
        <p className="muted">{t("tasks.noExecution")}</p>
      ) : (
        <>
          <p>
            {t("tasks.execution")}: {t("tasks.executionValue", { state: t(`tasks.step_${e.state}`), revision: e.planRevision })} ·{" "}
            {t("tasks.agentTime")}: <AgentTimeValue ms={e.agentTime.ms} status={e.agentTime.status} />
            {e.usage && (
              <>
                {" · "}
                {t("tasks.usage")}: <UsageValue u={e.usage} />
              </>
            )}
          </p>
          {e.reason && <p className="muted">{e.reason}</p>}
          <ol className="stages">
            {stages(e.steps).map((stage, i) => (
              <li key={i}>
                <h3 className="heading-text">{t("tasks.stage", { n: i + 1 })}</h3>
                <ul className="card-list card-rows">
                  {stage.map((s) => (
                    <StepCard key={s.id} taskId={d.task.id} s={s} isOwner={isOwner} />
                  ))}
                </ul>
              </li>
            ))}
          </ol>
        </>
      )}
    </section>
  );
}

function StepCard({ taskId, s, isOwner }: { taskId: string; s: Step; isOwner: boolean }) {
  const { t } = useTranslation();
  return (
    <li className="card step-card">
      <div className="page-head">
        <h4>
          {s.title} <code className="muted">{s.key}</code>
        </h4>
        <StepStateBadge state={s.state} />
      </div>
      <p className="muted">
        {t("tasks.repository")}: <code>{s.repository}</code>
        {s.dependsOn.length > 0 && <> · {t("tasks.dependsOn", { keys: s.dependsOn.join(", ") })}</>}
        {s.waitReason && <> · {t(`tasks.block_${s.waitReason}`)}</>}
      </p>
      {s.reason && <p>{s.reason}</p>}
      {s.review && <ReviewSection review={s.review} stepKey={s.key} isOwner={isOwner} />}
      <p>
        {t("tasks.agentTime")}: <AgentTimeValue ms={s.agentTime.ms} status={s.agentTime.status} />
      </p>
      {s.attempts.length === 0 ? (
        <p className="muted">{t("tasks.noAttempts")}</p>
      ) : (
        <ul className="plain-list attempt-list" aria-label={t("tasks.attemptsCaption", { step: s.key })}>
          {s.attempts.map((a) => (
            <li key={a.number}>
              <AttemptRow taskId={taskId} stepId={s.id} a={a} isOwner={isOwner}
                verdict={s.review?.verdict?.attempt === a.number ? s.review.verdict : undefined} />
            </li>
          ))}
        </ul>
      )}
    </li>
  );
}

function TaskApprovals({ taskId }: { taskId: string }) {
  const { t } = useTranslation();
  const q = useTaskApprovals(taskId, true);
  return (
    <section aria-labelledby="task-approvals" className="section">
      <h2 id="task-approvals">{t("tasks.approvalsTitle")}</h2>
      {q.isPending ? (
        <Loading />
      ) : q.isError ? (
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
