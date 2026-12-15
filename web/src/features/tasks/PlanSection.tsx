import { useEffect, useRef } from "react";
import { useTranslation } from "react-i18next";
import { Link, useLocation } from "react-router";
import type { Blocker, BlockerRunner, Execution, PlanningRun, TaskDetail, TaskRevision } from "../../api/types";
import { formatDateTime } from "../../ui/format";
import { DiscussionPanel } from "../planDiscussion/DiscussionPanel";
import { taskChatHash } from "../telegram/webapp";
import { useMachineName } from "../runners/queries";
import { revisionPath, useTaskApprovals } from "./api";
import { AttemptDisclosure } from "./AttemptRow";
import { PlanRepositories } from "./PlanRepositories";
import { PlanView, type StepLive, type StepTools } from "./PlanView";
import { useTaskBlockers } from "../blockers/api";
import { InstallTools } from "../blockers/BlockerItem";
import { canWork } from "./taskActivity";
import { PlanningBadge } from "./workBadges";
import { RelativeTime } from "../../ui/RelativeTime";
import { agentLabel, authorLabel } from "../../ui/labels";

const shortHash = (h: string) => h.slice(0, 12);

/** The task's plan: the current revision with its steps and declared impact, and the AI planner's latest run. */
export function PlanSection({ d, isOwner }: { d: TaskDetail; isOwner: boolean }) {
  const { t } = useTranslation();
  const approvals = useTaskApprovals(d.task.id, d.canManage);
  // A notification link (/tasks/<id>#chat, KIN-145) opens the plan chat at its latest message; a task without a plan
  // yet has no chat, so the plan section is shown instead.
  const toChat = useLocation().hash === taskChatHash;
  const heading = useRef<HTMLHeadingElement>(null);
  const noChat = toChat && !d.revision;
  useEffect(() => {
    if (!noChat) return;
    heading.current?.scrollIntoView?.({ block: "start" });
    heading.current?.focus({ preventScroll: true });
  }, [noChat]);
  return (
    <section aria-labelledby="task-plan" className="section">
      <h2 id="task-plan" ref={heading} tabIndex={-1}>
        {t("tasks.planTitle")}
      </h2>
      {d.planning && <PlannerRun taskId={d.task.id} run={d.planning} isOwner={isOwner} />}
      {d.revision ? <Revision taskId={d.task.id} rev={d.revision} execution={d.execution} /> : !d.planning && <p className="muted">{t("tasks.noPlan")}</p>}
      {d.revision && (
        <DiscussionPanel taskId={d.task.id} currentRevision={d.task.planRevision} canManage={canWork(d)}
          approvals={approvals.data} focusLatest={toChat} />
      )}
    </section>
  );
}

/** The running plan's steps by key (KIN-406 criterion 4): only an execution of this revision speaks for its steps. */
function liveSteps(rev: TaskRevision, execution: Execution | null): Record<string, StepLive> | undefined {
  if (!execution || execution.planRevision !== rev.number) return undefined;
  return Object.fromEntries(execution.steps.map((s) => [s.key, { state: s.state, waitReason: s.waitReason }]));
}

/** One step's no_runner blockers as one (KIN-406 review): every tool and every machine without them, the pinned machine. */
function mergeBlockers(bs: Blocker[]): Blocker {
  const runners = new Map<string, BlockerRunner>();
  for (const r of bs.flatMap((b) => b.lackingRunners ?? [])) {
    const seen = runners.get(r.id);
    runners.set(r.id, seen ? { ...seen, name: seen.name ?? r.name, missing: [...new Set([...seen.missing, ...r.missing])] } : r);
  }
  return {
    ...bs[0]!,
    missingTools: [...new Set(bs.flatMap((b) => b.missingTools ?? []))],
    lackingRunners: [...runners.values()],
    runnerId: bs.find((b) => b.runnerId)?.runnerId,
  };
}

/**
 * By step key: the tools in its way (KIN-405). A waiting step's no_runner blockers name the tools no machine of the
 * project has, or — pinned to the machine that holds its work — the ones that machine lacks, with the install commands
 * of the blockers page. A blocker is polled and can outlive the wait, so it speaks only for a step that waits now. The
 * revision names the tools the platform left out, whatever the step's state.
 */
function stepTools(taskId: string, rev: TaskRevision, live: Record<string, StepLive> | undefined, blockers: Blocker[] | undefined): Record<string, StepTools> {
  const out: Record<string, StepTools> = {};
  const of = (key: string) => (out[key] ??= { missing: [] });
  for (const d of rev.droppedCapabilities ?? []) of(d.step).dropped = [...(of(d.step).dropped ?? []), d.capability];
  const byStep = new Map<string, Blocker[]>();
  for (const b of blockers ?? []) {
    if (b.taskId !== taskId || !b.stepKey || !b.missingTools?.length || live?.[b.stepKey]?.state !== "WAITING") continue;
    byStep.set(b.stepKey, [...(byStep.get(b.stepKey) ?? []), b]);
  }
  for (const [key, bs] of byStep) {
    const b = mergeBlockers(bs);
    const notes = of(key);
    notes.missing = b.missingTools ?? [];
    // A name only the Owner sees; the others read "the machine that holds this step's work", never its id in a sentence.
    notes.pinned = !!b.runnerId;
    notes.machine = b.runnerId ? b.lackingRunners?.find((r) => r.id === b.runnerId)?.name : undefined;
    notes.help = <InstallTools b={b} />;
  }
  return out;
}

/** Tools the platform left out of steps this revision does not have (KIN-405): nowhere else to show them. */
function strayDropped(rev: TaskRevision) {
  const keys = new Set(rev.steps.map((s) => s.key));
  return (rev.droppedCapabilities ?? []).filter((d) => !keys.has(d.step));
}

function Revision({ taskId, rev, execution }: { taskId: string; rev: TaskRevision; execution: Execution | null }) {
  const { t } = useTranslation();
  const live = liveSteps(rev, execution);
  // The page above asks for the same list (TaskPage): this reads it from the cache. Blocked steps exist only while it runs.
  const blockers = useTaskBlockers(taskId, !!live);
  const stray = strayDropped(rev);
  return (
    <>
      <PlanView plan={rev} live={live} tools={stepTools(taskId, rev, live, blockers.data?.blockers)} />
      <dl className="details">
        <dt>{t("tasks.revision")}</dt>
        <dd>
          <code>{t("tasks.revisionValue", { number: rev.number, hash: shortHash(rev.hash) })}</code>{" "}
          <Link to={revisionPath(taskId, rev.number)}>
            {rev.number > 1 ? t("planDiscussion.diffLink", { n: rev.number - 1 }) : t("tasks.revisionDetails")}
          </Link>
        </dd>
        <PlanRepositories repositories={rev.repositories} steps={rev.steps} />
        <dt>{t("tasks.plannedBy")}</dt>
        <dd>
          {authorLabel(t, rev.createdBy)} · <RelativeTime iso={rev.createdAt} />
        </dd>
        {stray.length > 0 && (
          <>
            <dt>{t("tasks.droppedCapabilities")}</dt>
            <dd>
              <ul className="plain-list">
                {stray.map((d, i) => (
                  <li key={`${i}:${d.step}/${d.capability}`}>{t("tasks.droppedCapability", { capability: d.capability, step: d.step })}</li>
                ))}
              </ul>
            </dd>
          </>
        )}
      </dl>
    </>
  );
}

const activePlanning = (s: PlanningRun["state"]) => s === "PREPARING" || s === "QUEUED" || s === "RUNNING";

function PlannerMachine({ id, isOwner }: { id: string; isOwner: boolean }) {
  const { t } = useTranslation();
  return <div className="muted">{t("tasks.plannerRunner", { runner: useMachineName(id, isOwner) })}</div>;
}

/** The AI planner's run: its state, CLI, attempts, what its context package held and the attempt's log. */
function PlannerRun({ taskId, run, isOwner }: { taskId: string; run: PlanningRun; isOwner: boolean }) {
  const { t, i18n } = useTranslation();
  const context = [
    run.issueText ? t("tasks.plannerIssueText") : t("tasks.plannerNoIssueText"),
    run.articles.length > 0 && t("tasks.plannerArticles", { ids: run.articles.join(", ") }),
  ].filter(Boolean);
  return (
    <section className={`card planner planner-${run.state.toLowerCase()}`} aria-labelledby="task-planner">
      <h3 id="task-planner">{t("tasks.plannerTitle")}</h3>
      <dl className="details">
        <dt>{t("tasks.plannerState")}</dt>
        <dd>
          <PlanningBadge state={run.state} />
          {activePlanning(run.state) && run.state !== "RUNNING" && run.waitDetail && <div className="muted">{run.waitDetail}</div>}
          {run.notBefore && run.state === "QUEUED" && (
            <div className="muted">{t("tasks.plannerNotBefore", { at: formatDateTime(run.notBefore, i18n.language) })}</div>
          )}
        </dd>
        {run.agent && (
          <>
            <dt>{t("tasks.colAgent")}</dt>
            <dd>
              {run.model ? `${agentLabel(t, run.agent)} · ${run.model}` : agentLabel(t, run.agent)}
              {run.runnerId && <PlannerMachine id={run.runnerId} isOwner={isOwner} />}
            </dd>
          </>
        )}
        <dt>{t("tasks.plannerAttempts")}</dt>
        <dd>{t("tasks.plannerAttemptsValue", { used: run.used, max: run.maxAttempts })}</dd>
        <dt>{t("tasks.plannerContext")}</dt>
        <dd>
          {context.join(" · ")}
          {run.truncated && <div className="muted">{t("tasks.plannerTruncated")}</div>}
          {run.contextNote && <div className="muted">{run.contextNote}</div>}
          <div className="muted">{t("tasks.plannerUntrusted")}</div>
        </dd>
        {run.feedback && run.state !== "SUCCEEDED" && (
          <>
            <dt>{t("tasks.plannerRefused")}</dt>
            <dd>
              <code className="planner-feedback">{run.feedback}</code>
            </dd>
          </>
        )}
        {run.reason && (
          <>
            <dt>{t("tasks.reason")}</dt>
            <dd>{run.reason}</dd>
          </>
        )}
      </dl>
      {run.hasSession && <p className="muted">{t("tasks.plannerSession")}</p>}
      {run.attempt > 0 && (
        <AttemptDisclosure line={t("tasks.plannerAttempt", { n: run.attempt })}
          of={{ taskId, stepId: run.stepId, fence: run.attempt, number: run.attempt, live: run.state === "RUNNING", agent: run.agent }} />
      )}
    </section>
  );
}
