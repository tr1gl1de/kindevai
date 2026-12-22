import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Blocker, TaskDetail } from "../../api/types";
import { blockerTodo } from "../blockers/BlockerItem";
import { whoIs } from "../blockers/who";
import type { Failure } from "./failure";
import { mergeRefusalOf, mergeRefusalWords } from "./mergeRefusal";
import { ConflictFiles, PullRequestLink } from "./MergeRefusalParts";

/**
 * KIN-583: a FAILED or BLOCKED task in plain words: what happened, what was tried, what to do and who does it. It is
 * the content of the header's status line (spans only: an <output> takes phrasing content), so the change is announced
 * and the line stays in place. The button and the folded original text follow in the header.
 */
export function FailureStatus({ d, failure, known, work }: {
  d: TaskDetail;
  failure: Failure;
  /** The blockers were read: without them "not determined" would be a guess. */
  known: boolean;
  /** The reader starts, retries and cancels this task. */
  work: boolean;
}) {
  const { t } = useTranslation();
  const { cause, others, attempts, ciRounds, ciMax, where } = failure;
  const { state, blockReason } = d.task;
  // KIN-528: a refused merge is told by its typed cause: the sentence, and the step that fits it.
  const refusal = !cause || cause.kind === "merge_failed" ? mergeRefusalOf(d) : undefined;
  const words = refusal && mergeRefusalWords(t, refusal);
  // "The agent's work failed" says nothing: the step and how it failed does, or that no reason is known.
  const vague = !cause || cause.kind === "failed";
  const happened = words ? words.happened
    : vague && where ? t(`failure.at_${where.why}`, { step: where.step ?? "" })
    : !vague ? t(`blockers.kind_${cause.kind}`)
    : state === "BLOCKED" && blockReason ? t(`tasks.block_${blockReason}`)
    : known ? t("failure.unknown")
    : t(`taskPage.status_${state}`);
  const attemptAt = where?.stepId && where.attempt
    ? `/tasks/${encodeURIComponent(d.task.id)}?tab=steps#attempt-${encodeURIComponent(where.stepId)}-${where.attempt}` : undefined;
  const todo = (b: Blocker) => (
    <>
      {(b.actionable || b.who.kind === "system") && (
        <span>{words && b === cause ? words.todo : b.kind === "failed" && b.action === "retry_task" ? t("failure.advise_retry") : blockerTodo(t, b)}</span>
      )}{" "}
      {b.who.kind !== "system" && <span>{t("blockers.who")}: {b.actionable ? t("blockers.whoIs_you") : whoIs(t, b.who)}</span>}
    </>
  );
  return (
    <>
      <span className="failure-label">{t("failure.happened")}</span>
      <span>
        <strong>{happened}</strong>
        {refusal && <ConflictFiles refusal={refusal} />}
      </span>
      <span className="failure-label">{t("failure.tried")}</span>
      <span>
        {attempts === 0 && ciRounds === 0 && <span className="failure-fact">{t("failure.nothing")}</span>}
        {attempts > 0 && <span className="failure-fact">{t("failure.attempts", { n: attempts })}</span>}
        {ciRounds > 0 && <span className="failure-fact">{t("failure.ciFixes", { n: ciRounds, max: ciMax })}</span>}
      </span>
      <span className="failure-label">{t("failure.todo")}</span>
      <span>
        {attemptAt && <span className="failure-fact"><Link to={attemptAt} className="tap-link">{t("failure.openAttempt")}</Link></span>}
        {words && !cause && <span className="failure-fact">{words.todo}</span>}
        {cause ? <span className="failure-fact">{todo(cause)}</span> : !words && (
          <span className="failure-fact">
            {work ? t(state === "FAILED" ? "failure.advise_failed" : "failure.advise_blocked")
              : `${t("blockers.who")}: ${t("blockers.whoIs_task_worker")}`}
          </span>
        )}
        {refusal && <PullRequestLink refusal={refusal} />}
        {others.map((b) => <span key={b.id} className="failure-fact small"><strong>{t(`blockers.kind_${b.kind}`)}</strong>{" "}{todo(b)}</span>)}
      </span>
    </>
  );
}
