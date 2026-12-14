import { useCallback, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Approval, MockScenario, PullRequest, TaskDetail } from "../../api/types";
import { Badge, type Tone } from "../../ui/Badge";
import { Button, buttonClass } from "../../ui/Button";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { SelectField } from "../../ui/Field";
import { FormAlert, PageHeading } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { Menu } from "../../ui/Menu";
import { useNotify } from "../../ui/notify";
import { useMockControls } from "../demo/api";
import {
  useCancelTask, useMergeWithoutCI, useMockRun, usePlanTask, useResumeCI, useRetryMerge, useRetryTask,
} from "./api";
import { AgentTimeValue, TaskStateBadge } from "./badges";
import { taskActions, type TaskActionId } from "./taskActivity";

const CI_TONE: Record<string, Tone> = { passed: "success", failed: "danger", pending: "info", none: "neutral" };
const MERGE_TONE: Record<string, Tone> = { merged: "success", failed: "danger", waiting: "neutral" };

/**
 * The task header (KIN-159): title and state, the facts that matter (project, YouTrack issue, pull requests with CI
 * and merge, the review, agent time), what happens now, one primary next action and the rest in an overflow menu.
 * The mock planner is a secondary "Demo" action, only in demo mode or a developer build (KIN-154).
 */
export function TaskHeader({ d, projectName, approvals }: { d: TaskDetail; projectName: string; approvals?: Approval[] }) {
  const { t } = useTranslation();
  const task = d.task;
  const actions = taskActions(d, approvals);
  const pending = approvals?.find((a) => a.state === "pending");
  return (
    <header className="task-header">
      <div className="task-title-row">
        <PageHeading>{task.title}</PageHeading>
        <TaskStateBadge state={task.state} />
      </div>
      <ul className="task-chips" aria-label={t("taskPage.facts")}>
        <li className="task-chip">
          <span className="task-chip-label">{t("tasks.project")}</span>
          <Link to={`/tasks?projectId=${encodeURIComponent(task.projectId)}`}>{projectName}</Link>
        </li>
        {task.youtrackIssue && (
          <li className="task-chip">
            <span className="task-chip-label">{t("taskPage.youtrack")}</span>
            <code>{task.youtrackIssue}</code>
          </li>
        )}
        {task.issue?.provider === "local" && (
          <li className="task-chip">
            <span className="task-chip-label">{t("issue.title")}</span>
            <Link to={`/issues/${encodeURIComponent(task.issue.key)}`}>{task.issue.key}</Link>
          </li>
        )}
        {(d.pullRequests ?? []).filter((p) => p.number).map((p) => (
          <PrChip key={`${p.repository}/${p.branch}`} p={p} />
        ))}
        <ReviewChip d={d} />
        <li className="task-chip">
          <span className="task-chip-label">{t("tasks.agentTime")}</span>
          <AgentTimeValue ms={d.time.agentMs} status={d.time.agentStatus} />
        </li>
      </ul>
      {/* KIN-164: one polite status region (<output>, implicit role="status") that stays in place, so a state change is
          announced (a region inserted together with its text is not); its look follows the state. */}
      <output className={task.blockReason ? "card warn task-status" : "task-status muted"}>
        {task.blockReason
          ? `${t(`tasks.block_${task.blockReason}`)}${task.reason ? ` — ${task.reason}` : ""}`
          : t(`taskPage.status_${task.state}`)}
      </output>
      {d.canManage && <ActionBar d={d} primary={actions.primary} more={actions.more} approval={pending} />}
    </header>
  );
}

function PrChip({ p }: { p: PullRequest }) {
  const { t } = useTranslation();
  return (
    <li className="task-chip">
      {p.url ? <a href={p.url} target="_blank" rel="noreferrer">{t("taskPage.pr", { n: p.number ?? 0 })}</a> : t("taskPage.pr", { n: p.number ?? 0 })}
      <PrBadges p={p} />
    </li>
  );
}

/** A pull request's CI and merge state, as text with a tone (never colour alone). */
export function PrBadges({ p }: { p: PullRequest }) {
  const { t } = useTranslation();
  const ci = p.ci === "pending" && p.ciNoChecksSince ? "noChecks" : (p.ci ?? "none");
  return (
    <>
      <Badge tone={CI_TONE[ci] ?? "warning"}>{t(`tasks.ci_${ci}`)}</Badge>
      {p.merge && <Badge tone={MERGE_TONE[p.merge] ?? "neutral"}>{t(`tasks.merge_${p.merge}`)}</Badge>}
    </>
  );
}

/** The latest review verdict of the execution, or the round in progress. */
function ReviewChip({ d }: { d: TaskDetail }) {
  const { t } = useTranslation();
  const loops = (d.execution?.steps ?? []).map((s) => s.review).filter((r) => !!r);
  if (loops.length === 0) return null;
  const changes = loops.some((r) => r.verdict?.verdict === "changes_requested" && r.phase !== "publish");
  const inReview = loops.find((r) => r.phase === "review");
  const approved = loops.some((r) => r.verdict?.verdict === "approve");
  let label: string;
  let tone: Tone;
  // Rounds count from 0 (the first review); people count from 1.
  if (inReview) [label, tone] = [t("taskPage.reviewRound", { n: inReview.round + 1 }), "info"];
  else if (changes) [label, tone] = [t("taskPage.reviewChanges"), "warning"];
  else if (approved) [label, tone] = [t("taskPage.reviewApproved"), "success"];
  else [label, tone] = [t("taskPage.reviewPending"), "neutral"];
  return (
    <li className="task-chip">
      <span className="task-chip-label">{t("taskPage.review")}</span>
      <Badge tone={tone}>{label}</Badge>
    </li>
  );
}

const scenarios: MockScenario[] = ["success", "fail", "flaky", "crash", "hang", "gate", "scope"];

function ActionBar({ d, primary, more, approval }: {
  d: TaskDetail;
  primary?: TaskActionId;
  more: TaskActionId[];
  approval?: Approval;
}) {
  const { t } = useTranslation();
  const notify = useNotify();
  const task = d.task;
  const planAI = usePlanTask(task.id);
  const resumeCI = useResumeCI(task.id);
  const retry = useRetryTask(task.id);
  const retryMerge = useRetryMerge(task.id);
  const mergeWithoutCI = useMergeWithoutCI(task.id);
  const cancel = useCancelTask(task.id);
  const mock = useMockRun(task.id);
  const showDemo = useMockControls() && task.state === "CREATED";
  const [confirming, setConfirming] = useState<TaskActionId | "demo">();
  const [scenario, setScenario] = useState<MockScenario>("success");
  const [error, setError] = useState<string>();
  const close = useCallback(() => setConfirming(undefined), []);

  const run: Record<Exclude<TaskActionId, "approve">, { busy: boolean; go: () => void }> = {
    planAI: { busy: planAI.isPending, go: () => planAI.mutate(undefined, done(t("tasks.planAIDone"))) },
    replanAI: { busy: planAI.isPending, go: () => planAI.mutate(undefined, done(t("tasks.planAIDone"))) },
    resumeCI: { busy: resumeCI.isPending, go: () => resumeCI.mutate(undefined, done(t("tasks.resumeCIDone"))) },
    retry: { busy: retry.isPending, go: () => retry.mutate(undefined, done(t("tasks.retryDone"))) },
    retryMerge: { busy: retryMerge.isPending, go: () => retryMerge.mutate(undefined, done(t("tasks.retryMergeDone"))) },
    mergeWithoutCI: { busy: mergeWithoutCI.isPending, go: () => mergeWithoutCI.mutate(undefined, done(t("tasks.mergeWithoutCIDone"))) },
    cancel: { busy: cancel.isPending, go: () => cancel.mutate(t("tasks.cancelReason"), done(t("tasks.cancelDone"))) },
  };
  function done(message: string) {
    return {
      onSuccess: () => notify(message),
      onError: (e: unknown) => setError(errorMessage(t, e)),
      onSettled: () => setConfirming(undefined),
    };
  }
  const label = (a: TaskActionId): string => {
    switch (a) {
      case "approve": return t("taskPage.approve");
      case "planAI": return t("tasks.planAI");
      case "replanAI": return t("tasks.replanAI");
      case "resumeCI": return t("tasks.resumeCI");
      case "retry": return t("tasks.retry");
      case "retryMerge": return t("tasks.retryMerge");
      case "mergeWithoutCI": return t("tasks.mergeWithoutCI");
      case "cancel": return t("tasks.cancel");
    }
  };
  // KIN-188: no hint for approve — the status line above already says the plan waits for approval.
  const hint = (a: TaskActionId): string | undefined => {
    switch (a) {
      case "approve": return undefined;
      case "planAI": return t("tasks.planAIHint");
      case "replanAI": return t("tasks.replanAIHint");
      case "resumeCI": return t("tasks.resumeCIHint");
      case "retry": return t("tasks.retryHint");
      case "retryMerge": return t("tasks.retryMergeHint");
      case "mergeWithoutCI": return t("tasks.mergeWithoutCIText");
      case "cancel": return t("tasks.cancelText");
    }
  };
  if (!primary && more.length === 0 && !showDemo) return null;

  return (
    <div className="task-actions-bar">
      <FormAlert message={error} />
      <div className="task-actions-row">
        {primary === "approve" && approval ? (
          <Link to={`/approvals/${encodeURIComponent(approval.id)}`} className={buttonClass("primary")}>
            {label("approve")}
          </Link>
        ) : primary && primary !== "approve" ? (
          <Button variant="primary" loading={run[primary].busy} onClick={() => {
            setError(undefined);
            // A replan drops the current revision's approvals: it confirms even as the next action.
            if (primary === "replanAI") setConfirming(primary);
            else run[primary].go();
          }}>
            {label(primary)}
          </Button>
        ) : null}
        {showDemo && (
          <Button variant="secondary" onClick={() => setConfirming("demo")}>
            {t("tasks.demoLabel")}
          </Button>
        )}
        {more.length > 0 && (
          <Menu
            label={t("taskPage.more")}
            items={more.map((a) => ({ id: a, label: label(a), danger: a === "cancel" || a === "mergeWithoutCI", onSelect: () => setConfirming(a) }))}
          />
        )}
      </div>
      {primary && hint(primary) && <p className="muted small task-action-hint">{hint(primary)}</p>}
      {confirming === "demo" && (
        <ConfirmDialog
          title={t("tasks.demoRunTitle")}
          text={t("tasks.scenarioHint")}
          confirmLabel={t("taskPage.demoRun")}
          cancelLabel={t("taskPage.demoClose")}
          tone="primary"
          busy={mock.isPending}
          onCancel={close}
          onConfirm={() => {
            setError(undefined);
            mock.mutate(scenario, done(t("tasks.mockRunDone")));
          }}
        >
          <SelectField label={t("tasks.scenario")} value={scenario} onChange={(e) => setScenario(e.target.value as MockScenario)}>
            {scenarios.map((s) => (
              <option key={s} value={s}>
                {t(`tasks.scenario_${s}`)}
              </option>
            ))}
          </SelectField>
        </ConfirmDialog>
      )}
      {confirming && confirming !== "demo" && confirming !== "approve" && (
        <ConfirmDialog
          title={confirming === "cancel" ? t("tasks.cancelTitle", { title: task.title }) : t(`taskPage.confirm_${confirming}`)}
          text={hint(confirming) ?? ""}
          confirmLabel={label(confirming)}
          cancelLabel={confirming === "cancel" ? t("tasks.cancelKeep") : confirming === "mergeWithoutCI" ? t("tasks.mergeWithoutCIKeep") : t("taskPage.keep")}
          tone={confirming === "cancel" || confirming === "mergeWithoutCI" ? "danger" : "primary"}
          busy={run[confirming].busy}
          onCancel={close}
          onConfirm={() => {
            setError(undefined);
            run[confirming].go();
          }}
        />
      )}
    </div>
  );
}
