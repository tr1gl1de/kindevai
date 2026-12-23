import type { TFunction } from "i18next";
import { useEffect, useId, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { isApiError } from "../../../api/client";
import type { Blocker, IssueDetail, IssueRun, TaskState } from "../../../api/types";
import { Button, buttonClass } from "../../../ui/Button";
import { Card } from "../../../ui/Card";
import { ConfirmDialog } from "../../../ui/ConfirmDialog";
import { CliText } from "../../../ui/CliText";
import { errorMessage } from "../../../ui/errors";
import { FormAlert } from "../../../ui/feedback";
import { formatDateTime } from "../../../ui/format";
import { useNotify } from "../../../ui/notify";
import { RelativeTime } from "../../../ui/RelativeTime";
import { useIssueBlockers } from "../../blockers/api";
import { blockerDetail, destination, detailLang } from "../../blockers/model";
import { whoIs } from "../../blockers/who";
import { blockerTodo } from "../../blockers/BlockerItem";
import { TaskStateBadge } from "../../tasks/badges";
import type { Held } from "../../tasks/ownerState";
import { useIssueRuns, useRunAgent } from "./api";
import { isArchived } from "./model";

const ended = (s: TaskState) => s === "COMPLETED" || s === "FAILED" || s === "CANCELLED";

/** Why the agent did not start, for every answer of POST /api/issues/{key}/run. */
export function runErrorMessage(t: TFunction, e: unknown): string {
  if (isApiError(e)) {
    switch (e.code) {
      case "blocked_by_open_issue":
        return t("issue.err_blocked");
      case "task_active":
        return t("issue.err_active");
      case "not_local_tracker":
        return t("issue.err_youtrack");
      case "planner_unavailable":
        return t("issue.err_planner");
      case "member_starts_off":
        return t("issue.runNoRight");
      case "daily_start_limit":
        return t("errors.daily_start_limit");
      case "forbidden":
        return t("issue.err_forbidden");
      case "not_found":
        return t("issue.err_gone");
      case "conflict":
        return t("issue.err_conflict");
      case "card_changed":
        return t("issue.err_changed");
      case "validation":
        return t("issue.err_title");
    }
  }
  return errorMessage(t, e);
}

/**
 * The card's agent: its task's live state, "Run with agent" with the reason when it is not available (role, YouTrack
 * project, active task, open blocking cards — which only the Owner may override, confirmed), and the previous runs.
 */
export function AgentPanel({ issue, isOwner }: { issue: IssueDetail; isOwner: boolean }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const run = useRunAgent(issue);
  const runs = useIssueRuns(issue.key);
  const [confirm, setConfirm] = useState<"run" | "force">();
  // The card as the person saw it when they chose to run it: a change while the dialog is open is not started (KIN-385).
  const seen = useRef("");
  const ask = (what: "run" | "force") => {
    seen.current = issue.runVersion;
    setConfirm(what);
  };
  const [error, setError] = useState<string>();
  const archived = isArchived(issue);
  const task = issue.task;
  const active = !!task && !ended(task.state);
  const blockers = issue.links.filter((l) => l.kind === "blocked_by" && !l.issue.done);
  const blocked = blockers.length > 0;
  // Who acts and where (KIN-287); until it is known the blocking cards stand alone.
  const held = useIssueBlockers(issue.key, !archived).data?.blockers ?? [];
  const waiting = blocked && !active && !archived;
  const others = archived ? [] : held.filter((b) => !(waiting && b.kind === "dependency"));
  const previous = (runs.data ?? []).filter((r) => r.taskId !== task?.id);
  const reason = archived ? t("issue.runYouTrack") : !issue.canRun ? t("issue.runNoRight") : active ? t("issue.runActive") : undefined;
  const how = task?.state === "FAILED" ? "retry" : task || previous.length > 0 ? "runAgain" : "run";
  const label = t(`issue.${how}`);
  const whyId = useId();
  const force = confirm === "force";
  // The Run button goes away once the agent works: the focus it had moves to the task's state, not to the page.
  const stateRef = useRef<HTMLOutputElement>(null);
  const started = useRef(false);
  useEffect(() => {
    if (!active || !started.current || confirm) return;
    started.current = false;
    if (!document.activeElement || document.activeElement === document.body) stateRef.current?.focus();
  }, [active, confirm]);

  return (
    <Card title={t("issue.agentPanel")} className="issue-agent">
      {/* Always in place, so a change of the task's state is announced. */}
      <output ref={stateRef} tabIndex={-1} className="row issue-task">{task && <TaskStateLine state={task.state} reason={task.blockReason} holds={held.filter((b) => b.taskId === task.id)} />}</output>
      {task && (
        <p>
          <Link className={buttonClass(active ? "primary" : "secondary")} to={`/tasks/${encodeURIComponent(task.id)}`}>
            {t("issue.openTask")}
          </Link>
        </p>
      )}
      {waiting && (
        <div className="issue-blocked" id={reason ? undefined : whyId}>
          <h3>{t("issue.blockedTitle")}</h3>
          <p>{t("issue.blockedText")}</p>
          <ul className="plain-list touch-links">
            {blockers.map((b) => (
              <li key={b.issue.id}>
                <Link to={`/issues/${encodeURIComponent(b.issue.key)}`}>
                  {b.issue.key} {b.issue.title}
                </Link>
                {held.filter((h) => h.blockedBy?.key === b.issue.key).map((h) => <WhoActs key={h.id} b={h} />)}
              </li>
            ))}
          </ul>
          {issue.canRun && !isOwner && <p>{t("issue.forceOwnerOnly")}</p>}
        </div>
      )}
      {others.length > 0 && (
        <div className="issue-blocked">
          <h3>{t("blockers.heldBy")}</h3>
          <ul className="plain-list touch-links">
            {others.map((b) => <HeldBy key={b.id} b={b} issueKey={issue.key} />)}
          </ul>
        </div>
      )}
      <FormAlert message={error} />
      {!active && !archived && (
        <div className="actions issue-form-actions">
          <Button
            variant="primary"
            disabled={!!reason || blocked}
            aria-describedby={whyId}
            loading={run.isPending}
            loadingText={t("issue.running")}
            onClick={() => ask("run")}
          >
            {label}
          </Button>
          {blocked && isOwner && !reason && (
            <Button disabled={run.isPending} onClick={() => ask("force")}>
              {t("issue.force")}
            </Button>
          )}
        </div>
      )}
      {(reason || !blocked) && <p id={whyId} className="muted small">{reason ?? t("issue.runHint")}</p>}
      {previous.length > 0 && <PreviousRuns runs={previous} held={held} />}
      {confirm && (
        <ConfirmDialog
          tone={force ? "danger" : "primary"}
          title={t(force ? "issue.forceTitle" : "issue.runTitle", { key: issue.key })}
          text={
            force
              ? t("issue.forceText", { keys: blockers.map((b) => b.issue.key).join(", ") })
              : t(`issue.${how}Text`, { title: issue.title })
          }
          confirmLabel={force ? t("issue.force") : label}
          cancelLabel={t("issue.runCancel")}
          busy={run.isPending}
          onCancel={() => setConfirm(undefined)}
          onConfirm={() => {
            setError(undefined);
            run.mutate({ force, version: seen.current }, {
              onSuccess: () => {
                started.current = true;
                notify(t("issue.runStarted", { key: issue.key }));
              },
              onError: (e) => setError(runErrorMessage(t, e)),
              onSettled: () => setConfirm(undefined),
            });
          }}
        />
      )}
    </Card>
  );
}

/** Who settles a blocker and what they do, in a line. */
function WhoActs({ b }: { b: Blocker }) {
  const { t } = useTranslation();
  return (
    <p className="small">
      {t("blockers.who")}: {b.actionable ? t("blockers.whoIs_you") : whoIs(t, b.who)}. {blockerTodo(t, b)}
    </p>
  );
}

/** One blocker of the card: what holds it, who acts, what to do and where. Its detail is untrusted: text only. */
export function HeldBy({ b, issueKey }: { b: Blocker; issueKey: string }) {
  const { t, i18n } = useTranslation();
  const detail = blockerDetail(b);
  const to = destination(b.where.href);
  const here = b.where.href === `/issues/${issueKey}`;
  return (
    <li>
      <strong>{t(`blockers.kind_${b.kind}`)}</strong>
      {b.blockedBy && <> {b.blockedBy.key} {b.blockedBy.title}</>}
      {detail && <p className="small" lang={detailLang(b, i18n.language)}><CliText>{detail}</CliText></p>}
      <WhoActs b={b} />
      {!here && (
        <Link to={b.where.href}>
          {to === "approval" && b.actionable ? t("blockers.decide") : t(`blockers.open_${to}`, { key: b.blockedBy?.key ?? "" })}
        </Link>
      )}
    </li>
  );
}

export function TaskStateLine({ state, reason, holds }: { state: TaskState } & Held) {
  const { t } = useTranslation();
  return (
    <>
      <TaskStateBadge state={state} reason={reason} holds={holds} /> <span>{reason ? t(`tasks.block_${reason}`) : t(`taskPage.status_${state}`)}</span>
    </>
  );
}

/** The tasks of earlier runs: a new run of a finished card leaves them without a card, so the card keeps the way back. */
function PreviousRuns({ runs, held }: { runs: IssueRun[]; held: Blocker[] }) {
  const { t, i18n } = useTranslation();
  return (
    <div className="issue-runs">
      <h3>{t("issue.previousRuns")}</h3>
      <ul className="plain-list touch-links">
        {runs.map((r) => (
          <li key={r.taskId}>
            <TaskStateBadge state={r.state} holds={held.filter((b) => b.taskId === r.taskId)} />{" "}
            <Link
              to={`/tasks/${encodeURIComponent(r.taskId)}`}
              aria-label={r.startedAt && t("issue.openTaskOf", { date: formatDateTime(r.startedAt, i18n.language) })}
            >
              {t("issue.openTask")}
            </Link>
            <span className="muted small">
              {r.startedAt && <RelativeTime iso={r.startedAt} />}
              {r.startedByName && ` · ${t("issue.runBy", { name: r.startedByName })}`}
            </span>
          </li>
        ))}
      </ul>
    </div>
  );
}
