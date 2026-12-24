import { useTranslation } from "react-i18next";
import type { Finding, Handoff, ReviewLoop, TestRun, Verdict } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { agentLabel } from "../../ui/labels";
import { useMachineName } from "../runners/queries";
import { TestsBadge, VerdictBadge } from "./workBadges";
import { numberFormat } from "../../ui/intl";
import { Disclosure } from "../../ui/Disclosure";

const shownFiles = 20;

/** A step's implementation and review loop (KIN-35): where it is, the latest handoff and the latest verdict. */
export function ReviewSection({ review, stepKey, isOwner, brief = false }: {
  review: ReviewLoop;
  stepKey: string;
  isOwner: boolean;
  /** KIN-563: the step above already says the tests' result, the verdict and the files: they are not said again. */
  brief?: boolean;
}) {
  const { t } = useTranslation();
  const phase =
    review.phase === "publish"
      ? t("tasks.reviewPhasePublish")
      : review.phase === "review"
      ? t("tasks.reviewPhaseReview")
      : review.round > 0
        ? t("tasks.reviewPhaseImplementFix", { round: review.round, max: review.maxRounds })
        : t("tasks.reviewPhaseImplement");
  const headingId = `review-${stepKey}`;
  // In the feed (brief) the step is a level 3 heading; on the classic page it is one level deeper.
  const Title = brief ? "h4" : "h5";
  return (
    <section className="review-loop" aria-labelledby={headingId}>
      <Title id={headingId}>{t("tasks.reviewTitle")}</Title>
      <p>
        <Badge>{phase}</Badge>
        {review.pinnedRunner && <PinnedMachine id={review.pinnedRunner} isOwner={isOwner} />}
      </p>
      {review.handoff && <HandoffBlock h={review.handoff} brief={brief} />}
      {review.verdict && <VerdictBlock v={review.verdict} stepKey={stepKey} brief={brief} />}
    </section>
  );
}

function PinnedMachine({ id, isOwner }: { id: string; isOwner: boolean }) {
  const { t } = useTranslation();
  return <span className="muted"> {t("tasks.reviewPinned", { runner: useMachineName(id, isOwner) })}</span>;
}

function HandoffBlock({ h, brief }: { h: Handoff; brief: boolean }) {
  const { t } = useTranslation();
  const Part = brief ? "h5" : "h6";
  return (
    <div className="handoff">
      <Part>{t("tasks.handoffTitle")}</Part>
      {h.agent && <p className="muted">{t("tasks.handoffAgent", { agent: agentLabel(t, h.agent), n: h.attempt })}</p>}
      {h.summary && <p className="prewrap">{h.summary}</p>}
      {h.baseSha && h.headSha && (
        <p className="muted">
          {t("tasks.handoffCommits", { base: h.baseSha.slice(0, 10), head: h.headSha.slice(0, 10) })}
        </p>
      )}
      <TestEvidence status={h.testStatus} run={h.tests} brief={brief} />
      {!brief && h.files.length > 0 && (
        <Disclosure title={t("tasks.handoffFiles", { n: h.filesTotal })}>
          <ul className="file-list">
            {h.files.slice(0, shownFiles).map((f) => (
              <li key={f}>
                <code>{f}</code>
              </li>
            ))}
          </ul>
          {h.filesTotal > shownFiles && <p className="muted">{t("tasks.handoffFilesMore", { n: h.filesTotal - shownFiles })}</p>}
        </Disclosure>
      )}
      {h.docs.length > 0 && <TextList title={t("tasks.handoffDocs")} items={h.docs} />}
      {h.openQuestions.length > 0 && <TextList title={t("tasks.handoffQuestions")} items={h.openQuestions} />}
    </div>
  );
}

function TextList({ title, items }: { title: string; items: string[] }) {
  return (
    <>
      <p className="list-title">{title}</p>
      <ul>
        {items.map((x, i) => (
          <li key={i}>{x}</li>
        ))}
      </ul>
    </>
  );
}

/** The runner's test evidence: the status is text, never colour alone. */
function TestEvidence({ status, run, brief }: { status: Handoff["testStatus"]; run: TestRun | null; brief: boolean }) {
  const { t, i18n } = useTranslation();
  const seconds = run ? numberFormat(i18n.language, { maximumFractionDigits: 1 }).format(run.durationMs / 1000) : "";
  return (
    <div className="tests">
      <p>
        {t("tasks.testsTitle")}: {!brief && <TestsBadge status={status} />}
        {run && (
          <span className="muted">
            {" "}
            {t("tasks.testsDetail", { command: run.command, code: run.exitCode, seconds })}
            {run.timedOut && ` · ${t("tasks.testsTimedOut")}`}
          </span>
        )}
      </p>
      {run && run.output && (
        <Disclosure title={t("tasks.testsOutput")}>
          {/* oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- a scrollable log must be reachable by keyboard (WCAG 2.1.1) */}
          <pre className="log" tabIndex={0} aria-label={t("tasks.testsOutput")}>
            {run.output}
          </pre>
        </Disclosure>
      )}
    </div>
  );
}

function VerdictBlock({ v, stepKey, brief }: { v: Verdict; stepKey: string; brief: boolean }) {
  const { t } = useTranslation();
  const Part = brief ? "h5" : "h6";
  return (
    <div className="verdict">
      <Part>{t("tasks.verdictTitle")}</Part>
      <p>
        {!brief && <VerdictBadge verdict={v.verdict} />}
        {v.agent && <span className="muted"> {t("tasks.verdictBy", { agent: agentLabel(t, v.agent), n: v.attempt })}</span>}
      </p>
      {v.summary && <p className="prewrap">{v.summary}</p>}
      {v.findings.length > 0 && (
        <div className="table-wrap">
          <table>
            <caption className="visually-hidden">
              {t("tasks.findingsCaption")} ({stepKey})
            </caption>
            <thead>
              <tr>
                <th scope="col">{t("tasks.colSeverity")}</th>
                <th scope="col">{t("tasks.colLocation")}</th>
                <th scope="col">{t("tasks.colFinding")}</th>
              </tr>
            </thead>
            <tbody>
              {v.findings.map((f, i) => (
                <tr key={i}>
                  <td>{t(`tasks.severity_${f.severity}`)}</td>
                  <td>{f.file ? <code>{location(f)}</code> : "—"}</td>
                  <td className="prewrap">{f.message}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}

function location(f: Finding): string {
  return f.line ? `${f.file}:${f.line}` : (f.file ?? "");
}
