import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useLocation, useNavigate, useParams, useSearchParams } from "react-router";
import { taskChatHash } from "../telegram/webapp";
import { isApiError } from "../../api/client";
import type { AgentUsage, Attempt, Step, TaskDetail } from "../../api/types";
import { Tabs } from "../../ui/Tabs";
import { useFirstLoad } from "../../ui/useFirstLoad";
import { ErrorState, Loading, PageError, PageHeading, PageSkeleton } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { StateBadge } from "../approvals/badges";
import { TaskAutonomyControl, TaskAutonomyNotice } from "../autonomy/TaskAutonomy";
import { useProjects } from "../projects/api";
import { useDiscussion } from "../planDiscussion/api";
import { TaskArtifactsPanel } from "../artifacts/ArtifactsPanel";
import { AttemptLog } from "./AttemptLog";
import { AttemptWorkspace } from "./AttemptWorkspace";
import { PlanSection } from "./PlanSection";
import { ReviewSection } from "./ReviewSection";
import { PullRequestsSection, taskCIHash } from "./PullRequestsSection";
import { DocsSection, PublicationStatus } from "./YouTrackSync";
import { TaskHeader } from "./TaskHeader";
import { Timeline } from "./Timeline";
import { useTask, useTaskApprovals } from "./api";
import { AgentTimeValue, AttemptStateBadge, CalendarValue, StepStateBadge } from "./badges";
import "./tasks.css";
import { RelativeTime } from "../../ui/RelativeTime";
import { agentLabel } from "../../ui/labels";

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


const TABS = ["activity", "plan", "steps", "details"] as const;
type TabId = (typeof TABS)[number];

/**
 * The task page (KIN-159): the header with the next action, then tabs — the activity timeline with the chat (default),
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
  // KIN-187: the header's next action needs the approvals and its project link the name: the page stays a skeleton
  // until they are known, then shows in one step, so the tabs below never jump.
  if ((d.canManage && approvals.isPending) || projects.isPending) {
    return <PageSkeleton back={{ to: `/tasks?projectId=${encodeURIComponent(task.projectId)}`, label: t("tasks.back") }} title={t("tasks.detailTitle")} />;
  }

  return (
    <>
      <p className="breadcrumbs">
        <Link to={`/tasks?projectId=${encodeURIComponent(task.projectId)}`}>{t("tasks.back")}</Link>
      </p>
      <TaskHeader d={d} projectName={projectName} approvals={approvals.data} />
      <TaskAutonomyNotice taskId={task.id} state={task.state} />
      <Tabs
        label={t("taskPage.sections")}
        selected={tab}
        onSelect={select}
        tabs={[
          { id: "activity", label: t("taskPage.activity"), content: <Timeline d={d} approvals={approvals.data ?? []} /> },
          { id: "plan", label: t("tasks.planTitle"), content: <PlanSection d={d} /> },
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
      <TaskAutonomyControl taskId={task.id} state={task.state} />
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

function StepsSection({ d, isOwner }: { d: TaskDetail; isOwner: boolean }) {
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
                <h3>{t("tasks.stage", { n: i + 1 })}</h3>
                <ul className="card-list">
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

function RunnerRef({ id, isOwner }: { id: string; isOwner: boolean }) {
  const short = id.slice(0, 10);
  return isOwner ? <Link to={`/machines/${encodeURIComponent(id)}`}>{short}</Link> : <code>{short}</code>;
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
      {s.review && <ReviewSection review={s.review} stepKey={s.key} />}
      <p>
        {t("tasks.agentTime")}: <AgentTimeValue ms={s.agentTime.ms} status={s.agentTime.status} />
      </p>
      {s.attempts.length === 0 ? (
        <p className="muted">{t("tasks.noAttempts")}</p>
      ) : (
        <Attempts taskId={taskId} s={s} isOwner={isOwner} />
      )}
    </li>
  );
}

function Attempts({ taskId, s, isOwner }: { taskId: string; s: Step; isOwner: boolean }) {
  const { t } = useTranslation();
  return (
    <>
      <div className="table-wrap">
        <table>
          <caption className="visually-hidden">{t("tasks.attemptsCaption", { step: s.key })}</caption>
          <thead>
            <tr>
              <th scope="col">{t("tasks.colAttempt")}</th>
              <th scope="col">{t("tasks.colRunner")}</th>
              <th scope="col">{t("tasks.colAgent")}</th>
              <th scope="col">{t("tasks.colState")}</th>
              <th scope="col">{t("tasks.colStarted")}</th>
              <th scope="col">{t("tasks.colWork")}</th>
              <th scope="col">{t("tasks.colUsage")}</th>
              <th scope="col">{t("tasks.colError")}</th>
            </tr>
          </thead>
          <tbody>
            {s.attempts.map((a) => (
              <tr key={a.number}>
                <td>{a.number}</td>
                <td>
                  <RunnerRef id={a.runnerId} isOwner={isOwner} />
                </td>
                <td>
                  {a.agent ? agentLabel(t, a.agent) : "—"}
                  {a.role && (
                    <div className="muted">
                      {t(a.role === "reviewer" ? "tasks.roleReviewer" : a.role === "publisher" ? "tasks.rolePublisher" : "tasks.roleImplementer")}
                      {a.round ? ` · ${t("tasks.roundShort", { n: a.round })}` : ""}
                    </div>
                  )}
                </td>
                <td>
                  <AttemptStateBadge state={a.state} />
                </td>
                <td><RelativeTime iso={a.workStartedAt ?? a.startedAt} /></td>
                <td>
                  <AgentTimeValue ms={a.workMs} status={a.workStatus} />
                </td>
                <td>
                  {a.usage ? <UsageValue u={a.usage} /> : "—"}
                  {(a.session || a.cliVersion) && (
                    <div className="muted">
                      {[a.session && t("tasks.usageSession", { session: a.session }), a.cliVersion && t("tasks.usageVersion", { version: a.cliVersion })]
                        .filter(Boolean)
                        .join(" · ")}
                    </div>
                  )}
                </td>
                <td>{a.error ?? ""}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {s.attempts.map((a) => (
        <AttemptDetails key={a.number} taskId={taskId} stepId={s.id} a={a} />
      ))}
    </>
  );
}

/** The log and the workspace load only when opened, so a long task page does not poll every attempt. */
function AttemptDetails({ taskId, stepId, a }: { taskId: string; stepId: string; a: Attempt }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const [wsOpen, setWsOpen] = useState(false);
  const live = a.state === "RUNNING" || a.state === "UNKNOWN";
  return (
    <>
      <details className="attempt-details" onToggle={(e) => setWsOpen(e.currentTarget.open)}>
        <summary>{t("tasks.wsShow", { n: a.number })}</summary>
        {wsOpen && <AttemptWorkspace taskId={taskId} stepId={stepId} fence={a.fence} number={a.number} live={live} />}
      </details>
      <details className="attempt-details" onToggle={(e) => setOpen(e.currentTarget.open)}>
        <summary>{t("tasks.logShow", { n: a.number })}</summary>
        {open && <AttemptLog taskId={taskId} stepId={stepId} fence={a.fence} number={a.number} live={live} />}
      </details>
    </>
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

/** AI CLI usage (KIN-79): total tokens, cost and turns; the token breakdown in the title. */
function UsageValue({ u }: { u: AgentUsage }) {
  const { t, i18n } = useTranslation();
  const n = new Intl.NumberFormat(i18n.language);
  const cost = new Intl.NumberFormat(i18n.language, { style: "currency", currency: "USD", maximumFractionDigits: 4 });
  const tokens = u.inputTokens + u.outputTokens + u.cacheReadTokens + u.cacheWriteTokens;
  return (
    <span
      title={t("tasks.usageTitle", {
        input: n.format(u.inputTokens),
        output: n.format(u.outputTokens),
        cacheRead: n.format(u.cacheReadTokens),
        cacheWrite: n.format(u.cacheWriteTokens),
      })}
    >
      {t("tasks.usageValue", { tokens: n.format(tokens), cost: cost.format(u.costUsd), turns: n.format(u.turns) })}
    </span>
  );
}
