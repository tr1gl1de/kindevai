import { useId, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { useLocation } from "react-router";
import type { Step, StepState, TaskDetail, TaskRevision } from "../../api/types";
import { Disclosure } from "../../ui/Disclosure";
import { Icon } from "../../ui/Icon";
import { TechnicalDetails } from "../../ui/TechnicalDetails";
import { agentIcon, doneIcon, errorIcon } from "../../ui/icons";
import { placeId, stepHash, useFeedPlace } from "../taskFeed/places";
import { AttemptRow } from "./AttemptRow";
import { AgentTimeValue, StepStateBadge } from "./badges";
import { ReviewSection } from "./ReviewSection";
import { stages, useAttemptLink } from "./StepsSection";
import { checksWell, FileLine } from "./WhatWasDone";
import { TestsBadge, VerdictBadge } from "./workBadges";
import "./stepFeed.css";

/**
 * The one feed of a task's steps (KIN-563): the plan, what was done, the checks and the attempts stood in three places
 * with the same facts. A step says where it stands; the last one that ran says what was done in the agent's plain words
 * (KIN-390). The checks, the files, the handoff and the attempts with their logs are folded (KIN-684), with the checks'
 * result on the fold's row; what went wrong stands in view. No code is drawn unasked. The reports are untrusted model
 * output: plain text.
 * `onCard` are the steps whose pull request the merge card shows: their files and verdict are said there.
 */
export function StepFeed({ d, isOwner, onCard, planShown, told }: {
  d: TaskDetail;
  isOwner: boolean;
  onCard: ReadonlySet<string>;
  /** The decision above shows the plan's summary: the feed does not repeat it. */
  planShown: boolean;
  /** The other program's words the header already holds folded: no step repeats them. */
  told?: string;
}) {
  const { t } = useTranslation();
  const id = useId();
  useAttemptLink();
  useFeedPlace();
  const e = d.execution;
  // A new plan that has not run yet stands above what ran under the old one.
  const steps = stages(e?.steps ?? []).flat();
  const last = steps.filter((s) => s.state === "SUCCEEDED").at(-1)?.id;
  const planned = d.revision && (!e || e.planRevision !== d.revision.number) ? d.revision : undefined;
  return (
    <section aria-labelledby={id} className="step-feed">
      <h2 id={id} className="visually-hidden">{t("tasks.stepsTitle")}</h2>
      {/* Folded once its steps run; a plan that has not run yet is what the reader came for. */}
      {d.revision?.summary && !planShown && (!planned
        ? <Disclosure title={t("tasks.planTitle")}><p className="step-feed-summary">{d.revision.summary}</p></Disclosure>
        : <p className="step-feed-summary">{d.revision.summary}</p>)}
      {/* What another program said: once, and only on demand (KIN-393). */}
      {e?.reason && e.reason !== told && !e.steps.some((s) => s.reason === e.reason || s.attempts.some((a) => a.error === e.reason))
        && <TechnicalDetails>{e.reason}</TechnicalDetails>}
      {!d.revision && !e && <p className="muted">{t("tasks.noExecution")}</p>}
      {planned && <Planned revision={planned} again={!!e} />}
      {e && (
        <ol className="plain-list feed-list">
          {steps.map((s, i) => <FeedStep key={s.id} n={i + 1} d={d} s={s} isOwner={isOwner} last={s.id === last} onCard={onCard.has(s.id)} verdictSaid={onCard.size === 1 && onCard.has(s.id)} told={told} />)}
        </ol>
      )}
    </section>
  );
}

function Planned({ revision, again }: { revision: TaskRevision; again: boolean }) {
  const { t } = useTranslation();
  return (
    <>
      {again && <h3 className="heading-text">{t("workbench.feedNewPlan", { n: revision.number })}</h3>}
      <ol className="plain-list feed-list">
        {revision.steps.map((s, i) => (
          <li key={s.key} className="feed-step">
            <span className="feed-mark">{i + 1}</span>
            <div className="feed-body">
              <h3 className="feed-title">{s.title}</h3>
            </div>
          </li>
        ))}
      </ol>
    </>
  );
}

const MARK: Partial<Record<StepState, { icon: typeof doneIcon; tone: string }>> = {
  SUCCEEDED: { icon: doneIcon, tone: "tone-success" },
  FAILED: { icon: errorIcon, tone: "tone-danger" },
  RUNNING: { icon: agentIcon, tone: "tone-info" },
  CLAIMED: { icon: agentIcon, tone: "tone-info" },
};

function FeedStep({ n, d, s, isOwner, last, onCard, verdictSaid, told }: {
  n: number;
  d: TaskDetail;
  s: Step;
  isOwner: boolean;
  /** The last step that is done: its report is the news. */
  last: boolean;
  onCard: boolean;
  /** The merge card's verdict is this step's: it covers one step only. */
  verdictSaid: boolean;
  told?: string;
}) {
  const { t } = useTranslation();
  const handoff = s.review?.handoff;
  const verdict = s.review?.verdict;
  const mark = MARK[s.state];
  const quiet = s.state === "SUCCEEDED" || s.state === "PENDING"; // the mark says it
  const running = s.state === "RUNNING" || s.state === "CLAIMED";
  const ended = s.state === "SUCCEEDED" || s.state === "FAILED" || s.state === "CANCELLED";
  const files = !onCard && handoff && handoff.filesTotal > 0;
  const shownVerdict = !verdictSaid && verdict;
  // What a person should look at is not folded away: only a done step whose checks went well is.
  const well = s.state === "SUCCEEDED" && checksWell(s);
  const reason = s.reason !== told && !s.attempts.some((a) => a.error === s.reason) ? s.reason : undefined;
  const report = s.report ? <p className="report">{s.report}</p>
    : running ? <p className="muted">{t("tasks.doneLater")}</p>
    : ended && <p className="muted">{t("tasks.doneNone")}</p>;
  const facts = (handoff || shownVerdict) && (
    <dl className="feed-facts">
      {handoff && (
        <div>
          {/* KIN-583: a later attempt failed the step: these tests are not its outcome. */}
          <dt>{s.state === "FAILED" && s.attempts.at(-1)?.number !== handoff.attempt ? t("tasks.doneTestsAttempt", { n: handoff.attempt }) : t("tasks.doneTests")}</dt>
          <dd><TestsBadge status={handoff.testStatus} /></dd>
        </div>
      )}
      {shownVerdict && (
        <div>
          <dt>{t("tasks.doneReview")}</dt>
          <dd>
            <VerdictBadge verdict={shownVerdict.verdict} />
            {shownVerdict.findings.length > 0 && <span className="muted">{t("workbench.deskFindings", { count: shownVerdict.findings.length })}</span>}
          </dd>
        </div>
      )}
      {files && (
        <div>
          <dt>{t("tasks.doneFiles")}</dt>
          <dd><FileLine files={handoff.files} total={handoff.filesTotal} /></dd>
        </div>
      )}
    </dl>
  );
  const checks = [
    handoff && `${t("tasks.doneTests")}: ${t(`tasks.tests_${handoff.testStatus}`)}`,
    shownVerdict && t(`tasks.verdict_${shownVerdict.verdict}`),
  ].filter((x): x is string => !!x);
  return (
    <li className="feed-step" id={placeId(stepHash(s.id))} tabIndex={-1}>
      <span className={`feed-mark ${mark?.tone ?? ""}`}>
        {mark ? <Icon of={mark.icon} size={16} /> : <span aria-hidden="true">{n}</span>}
        {quiet && <span className="visually-hidden">{t(`tasks.step_${s.state}`)}</span>}
      </span>
      <div className="feed-body">
        <h3 className="feed-title">
          {s.title} {!quiet && <StepStateBadge state={s.state} />}
        </h3>
        {s.waitReason && <p className="muted">{t(`tasks.block_${s.waitReason}`)}</p>}
        {reason && <TechnicalDetails>{reason}</TechnicalDetails>}
        {(!well || last) && report}
        {!well && facts}
        <How d={d} s={s} isOwner={isOwner} told={told} checks={well ? checks : undefined}>
          {well && !last && report}
          {well && facts}
        </How>
      </div>
    </li>
  );
}

/**
 * Where and how the step ran. Open by itself while something in it goes on or went wrong, and when a link leads to the
 * step. `checks`: how the folded checks went, said on the row.
 */
function How({ d, s, isOwner, told, checks = [], children }: {
  d: TaskDetail; s: Step; isOwner: boolean; told?: string; checks?: string[]; children?: ReactNode;
}) {
  const { t } = useTranslation();
  const linked = useLocation().hash === stepHash(s.id);
  const urgent = linked || s.state === "FAILED" || s.attempts.some((a) => a.state === "RUNNING" || a.state === "UNKNOWN" || a.interruptPending);
  const [open, setOpen] = useState(urgent);
  const [wasUrgent, setWasUrgent] = useState(urgent);
  if (urgent !== wasUrgent) {
    setWasUrgent(urgent);
    if (urgent) setOpen(true);
  }
  const [review, setReview] = useState(false);
  return (
    <Disclosure title={t("tasks.feedHow")} meta={[...checks, s.attempts.length > 0 ? t("tasks.feedAttempts", { count: s.attempts.length }) : t("tasks.noAttempts")].join(", ")}
      open={open} onOpenChange={setOpen} className="feed-how">
      {children}
      <p className="muted small">
        {t("tasks.repository")}: <code>{s.repository}</code> · <code>{s.key}</code>
        {s.dependsOn.length > 0 && <> · {t("tasks.dependsOn", { keys: s.dependsOn.join(", ") })}</>}
        {" · "}{t("tasks.agentTime")}: <AgentTimeValue ms={s.agentTime.ms} status={s.agentTime.status} />
      </p>
      {/* The attempts' own parts are level 5 headings. */}
      {s.attempts.length > 0 && <h4 className="visually-hidden">{t("tasks.attemptsCaption", { step: s.key })}</h4>}
      {s.attempts.length > 0 && (
        <ul className="plain-list attempt-list" aria-label={t("tasks.attemptsCaption", { step: s.key })}>
          {s.attempts.map((a) => (
            <li key={a.number}>
              {/* The verdict stands on the step: not again on the attempt that gave it. */}
              <AttemptRow taskId={d.task.id} stepId={s.id} a={a} isOwner={isOwner} foldError={{ told }} />
            </li>
          ))}
        </ul>
      )}
      {s.review && (
        <Disclosure title={t("tasks.feedHandoff")} open={review} onOpenChange={setReview}>
          {review && <ReviewSection review={s.review} stepKey={s.key} isOwner={isOwner} brief />}
        </Disclosure>
      )}
    </Disclosure>
  );
}
