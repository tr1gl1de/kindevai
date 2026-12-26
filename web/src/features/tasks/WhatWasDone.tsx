import { useId } from "react";
import { useTranslation } from "react-i18next";
import type { PullRequest, Step, TaskDetail } from "../../api/types";
import { ExternalLink } from "../../ui/ExternalLink";
import { StepStateBadge } from "./badges";
import { TestsBadge, VerdictBadge } from "./workBadges";
import { Disclosure } from "../../ui/Disclosure";
import "./tasks.css";

/**
 * What the agents did, in their own plain words for the person (KIN-390), step by step in plan order: the report, then
 * the facts the runner and the reviewer gave — files as a count and names, tests, the review and the pull request.
 * Folded (KIN-684): what goes on now stands above it; a step that failed or whose checks did opens it, and its row counts
 * them. No code: the change itself is on GitHub. A composition without page or width assumptions, for the task page and
 * the shell's centre (KIN-393). The reports are untrusted model output: React renders them as text, never markup.
 */
export function WhatWasDone({ d }: { d: TaskDetail }) {
  const { t } = useTranslation();
  const id = useId();
  const steps = d.execution?.steps ?? [];
  if (steps.length === 0) return null;
  const done = t("tasks.doneSteps", { done: steps.filter((s) => s.state === "SUCCEEDED").length, count: steps.length });
  const wrong = steps.filter(wentWrong).length;
  return (
    <section className="section what-was-done" aria-labelledby={id}>
      <Disclosure variant="section" headingLevel={2} titleId={id} title={t("tasks.doneTitle")} reveal={wrong > 0}
        meta={wrong > 0 ? t("tasks.doneStepsWrong", { done, wrong }) : done}>
        <ol className="plain-list done-steps">
          {steps.map((s) => (
            <DoneStep key={s.id} s={s} pr={pullRequestOf(d.pullRequests ?? [], s)} several={steps.length > 1} />
          ))}
        </ol>
      </Disclosure>
    </section>
  );
}

/** The tests passed and the second agent asked for nothing, as far as either was run: only then may a step be folded. */
export const checksWell = ({ review }: Step) =>
  (!review?.handoff || review.handoff.testStatus === "passed") && review?.verdict?.verdict !== "changes_requested";
const wentWrong = (s: Step) => s.state === "FAILED" || !checksWell(s);

/** The step's pull request of the current run: the runner names its branch feature/<task>--<step id>. */
function pullRequestOf(prs: PullRequest[], s: Step): PullRequest | undefined {
  return prs.find((p) => p.current !== false && p.branch.endsWith(`--${s.id}`) && p.url && p.number);
}

function DoneStep({ s, pr, several }: { s: Step; pr?: PullRequest; several: boolean }) {
  const { t } = useTranslation();
  const handoff = s.review?.handoff;
  const verdict = s.review?.verdict;
  const pending = s.state !== "SUCCEEDED" && s.state !== "FAILED" && s.state !== "CANCELLED";
  return (
    <li className="done-step">
      {several && (
        <h3 className="heading-text">
          {s.title} <StepStateBadge state={s.state} />
        </h3>
      )}
      {s.report ? (
        <p className="report">{s.report}</p>
      ) : (
        <p className="muted">{pending ? t("tasks.doneLater") : t("tasks.doneNone")}</p>
      )}
      {(handoff || pr) && (
        <dl className="details done-facts">
          {handoff && handoff.filesTotal > 0 && (
            <>
              <dt>{t("tasks.doneFiles")}</dt>
              <dd>
                <FileLine files={handoff.files} total={handoff.filesTotal} />
              </dd>
            </>
          )}
          {handoff && (
            <>
              {/* KIN-583: a later attempt failed the step: these tests are not its outcome. */}
              <dt>{s.state === "FAILED" && s.attempts.at(-1)?.number !== handoff.attempt ? t("tasks.doneTestsAttempt", { n: handoff.attempt }) : t("tasks.doneTests")}</dt>
              <dd>
                <TestsBadge status={handoff.testStatus} />
              </dd>
            </>
          )}
          {verdict && (
            <>
              <dt>{t("tasks.doneReview")}</dt>
              <dd>
                <VerdictBadge verdict={verdict.verdict} />
              </dd>
            </>
          )}
          {pr && (
            <>
              <dt>{t("tasks.doneChange")}</dt>
              <dd>
                <ExternalLink href={pr.url!} className="touch-link">{t("tasks.donePullRequest", { n: pr.number!, repository: pr.repository })}</ExternalLink>
              </dd>
            </>
          )}
        </dl>
      )}
    </li>
  );
}

/** The count, and the names folded under it (owner, 15.12.2026: file names at most as a folded list with a count). */
export function FileLine({ files, total }: { files: string[]; total: number }) {
  const { t } = useTranslation();
  const more = total - files.length;
  return (
    <Disclosure title={t("tasks.doneFilesCount", { count: total })}>
      <ul className="plain-list">
        {files.map((f) => (
          <li key={f}>{f}</li>
        ))}
        {more > 0 && <li className="muted">{t("tasks.handoffFilesMore", { n: more })}</li>}
      </ul>
    </Disclosure>
  );
}
