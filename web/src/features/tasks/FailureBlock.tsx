import { useTranslation } from "react-i18next";
import type { Blocker, TaskDetail } from "../../api/types";
import { blockerTodo } from "../blockers/BlockerItem";
import { whoIs } from "../blockers/who";
import type { Failure } from "./failure";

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
  const { cause, others, attempts, ciRounds, ciMax } = failure;
  const { state, blockReason } = d.task;
  // KIN-528: the server's typed reason of a refused merge, worded, goes under this line.
  const happened = cause ? t(`blockers.kind_${cause.kind}`)
    : state === "BLOCKED" && blockReason ? t(`tasks.block_${blockReason}`)
    : known ? t("failure.unknown")
    : t(`taskPage.status_${state}`);
  const todo = (b: Blocker) => (
    <>
      {(b.actionable || b.who.kind === "system") && <span>{blockerTodo(t, b)}</span>}{" "}
      {b.who.kind !== "system" && <span>{t("blockers.who")}: {b.actionable ? t("blockers.whoIs_you") : whoIs(t, b.who)}</span>}
    </>
  );
  return (
    <>
      <span className="failure-label">{t("failure.happened")}</span>
      <strong>{happened}</strong>
      <span className="failure-label">{t("failure.tried")}</span>
      <span>
        {attempts === 0 && ciRounds === 0 && <span className="failure-fact">{t("failure.nothing")}</span>}
        {attempts > 0 && <span className="failure-fact">{t("failure.attempts", { n: attempts })}</span>}
        {ciRounds > 0 && <span className="failure-fact">{t("failure.ciFixes", { n: ciRounds, max: ciMax })}</span>}
      </span>
      <span className="failure-label">{t("failure.todo")}</span>
      <span>
        {cause ? <span className="failure-fact">{todo(cause)}</span> : (
          <span className="failure-fact">
            {work ? t(state === "FAILED" ? "failure.advise_failed" : "failure.advise_blocked")
              : `${t("blockers.who")}: ${t("blockers.whoIs_task_worker")}`}
          </span>
        )}
        {others.map((b) => <span key={b.id} className="failure-fact small"><strong>{t(`blockers.kind_${b.kind}`)}</strong>{" "}{todo(b)}</span>)}
      </span>
    </>
  );
}
