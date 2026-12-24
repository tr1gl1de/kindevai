import { useEffect, useId, useRef, useState, type FormEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { isApiError } from "../../api/client";
import type { Approval, ApprovalDetail } from "../../api/types";
import { Button } from "../../ui/Button";
import { DecisionShell } from "../../ui/DecisionCard";
import { ExternalLink } from "../../ui/ExternalLink";
import { TextAreaField } from "../../ui/Field";
import { FormAlert, Loading } from "../../ui/feedback";
import { errorMessage, validationMessage } from "../../ui/errors";
import { formatDateTime } from "../../ui/format";
import { approverLabel } from "../../ui/labels";
import { useNotify } from "../../ui/notify";
import { Spinner } from "../../ui/Spinner";
import { useMe } from "../identity/api";
import { limitHit } from "../planDiscussion/api";
import { DraftNotice } from "../request/DraftNotice";
import { LeftDrafts } from "../request/LeftDrafts";
import { useDraft } from "../request/useDraft";
import { MergeTogether } from "../tasks/MergeTogether";
import { PrBadges, VerdictBadge } from "../tasks/workBadges";
import { useTelegramMainButton } from "../telegram/buttons";
import { RiskBadge } from "./badges";
import { Markdown } from "../../ui/Markdown";
import { Paths } from "./Paths";
import { SETTLE_MS } from "../../ui/settle";
import { Resolution } from "./Resolution";
import type { Review } from "./useApprovalReview";
import { Disclosure } from "../../ui/Disclosure";
import "./approvals.css"; // it stands outside the approval page too (the workbench's desk, KIN-393)

/** What is asked: to run a plan, to accept files beyond it, to merge its result, or to merge a conflict resolution (KIN-389). */
export const subject = (a: Approval) =>
  a.reason === "scope_exceeded" ? "scope" : a.reason === "conflict_resolved" ? "resolution" : a.scope === "execute" ? "plan" : "merge";

/**
 * The decision (KIN-277, KIN-370), a security boundary: what will be done, in which repositories and files, how risky it is
 * and why, what happens after "Approve"; only then the ways to answer. Nothing of it is folded or shortened.
 */
export function ApprovalDecision({ review, onShowChanges }: { review: Review; onShowChanges: () => void }) {
  const { t } = useTranslation();
  const { d } = review;
  const a = d.approval;
  const about = subject(a);
  const title = useId();
  return (
    <DecisionShell className="approval-decision" state={a.state === "pending" ? "open" : "answered"}
      heading={t(`approvals.subject_${about}`, { number: a.planRevision })} headingId={title} level={2}>
      <div className="approval-decision-body">
      <Outcome d={d} />
      <Markdown text={d.revision.plan.summary} />
      {d.previous && d.changes.length > 0 && (
        <p>
          <Button variant="ghost" size="sm" className="approval-changed" onClick={onShowChanges}>
            {t("approvals.changedSince", { number: d.previous.number, count: d.changes.length })}
          </Button>
        </p>
      )}
      {about === "merge" && <Result review={review} />}
      {about === "resolution" && (
        <Part title={t("approvals.resolutionTitle")}>
          <Resolution a={a} />
        </Part>
      )}
      {about === "scope" && (
        <Part title={t("approvals.scopeTitle")}>
          <Paths paths={a.paths} label={t("approvals.scopeTitle")} />
        </Part>
      )}
      <Part title={t(about === "merge" || about === "resolution" ? "approvals.mayChangeMerge" : "approvals.mayChange")}>
        <Where d={d} />
      </Part>
      <Part title={t("approvals.risk")} className="approval-risk">
        <Risk a={a} />
      </Part>
      {a.state === "pending" && (
        <Part title={t("approvals.afterTitle")}>
          <ul className="approval-after">
            {after(d).map((key) => (
              <li key={key}>{t(`approvals.${key}`)}</li>
            ))}
          </ul>
        </Part>
      )}
      <Decision review={review} />
      <p className="approval-task muted small">
        {a.projectName && `${a.projectName} · `}
        {a.startedByMember && `${t("approvals.startedByMember", { member: a.startedByMember })} · `}
        <Link to={`/tasks/${encodeURIComponent(d.task.id)}`}>{t("approvals.openTask")}</Link>
      </p>
      </div>
    </DecisionShell>
  );
}

const Part = ({ title, className, children }: { title: ReactNode; className?: string; children: ReactNode }) => (
  <div className={className ? `approval-part ${className}` : "approval-part"}>
    <h3 className="heading-text">{title}</h3>
    {children}
  </div>
);

/** What follows "Approve", step by step, as far as it is known now. */
function after(d: ApprovalDetail) {
  const a = d.approval;
  if (subject(a) === "scope") return ["after_scopeGoesOn", "after_scopeRest"] as const;
  if (subject(a) === "merge" || subject(a) === "resolution") return ["after_mergeDev", "after_mergeMain"] as const;
  const merge = d.related.find((r) => r.scope === "integrate_dev" && r.planRevision === a.planRevision);
  return ["after_planStarts", "after_planReview",
    merge?.state === "pending" ? "after_planAsks" : merge?.state === "approved" ? "after_planMerges" : "after_planPolicy"] as const;
}

/** A decided request leads with the decision and, where a newer plan took its place, the way there. */
function Outcome({ d }: { d: ApprovalDetail }) {
  const { t, i18n } = useTranslation();
  const a = d.approval;
  if (a.state === "pending") return null;
  const at = a.decidedAt ? formatDateTime(a.decidedAt, i18n.language) : "";
  const current = a.state === "superseded" ? currentRequest(d) : undefined;
  return (
    <div className="approval-outcome">
      <p>
        <strong>
          {a.approver && a.decidedAt
            ? t("approvals.decidedBy", { state: t(`approvals.state_${a.state}`), approver: approverLabel(t, a.approver), at })
            : [t(`approvals.state_${a.state}`), at].filter(Boolean).join(" · ")}
        </strong>
      </p>
      {a.comment && (
        <p>
          {t("approvals.comment")}: {a.comment}
        </p>
      )}
      {a.state === "rejected" && <p>{t(`approvals.rejected_${subject(a)}`)}</p>}
      {current && <Link to={`/approvals/${encodeURIComponent(current.id)}`}>{t("approvals.staleOpen", { number: current.planRevision })}</Link>}
    </div>
  );
}

const currentRequest = (d: ApprovalDetail) =>
  d.related.find((r) => r.scope === "execute" && r.planRevision === d.task.planRevision && r.id !== d.approval.id && r.state === "pending");

/**
 * Every file the plan may change, by repository, with what happens there. Never shortened: this is what the approval
 * allows. What the revision before did not have is marked.
 */
function Where({ d }: { d: ApprovalDetail }) {
  const { t } = useTranslation();
  const scopes = (r: ApprovalDetail["revision"] | null) => {
    const by = new Map<string, Set<string>>();
    for (const s of r?.plan.steps ?? []) {
      const paths = by.get(s.repository) ?? new Set<string>();
      s.scope.forEach((p) => paths.add(p));
      by.set(s.repository, paths);
    }
    return by;
  };
  const before = scopes(d.previous);
  const now = [...scopes(d.revision)].filter(([, paths]) => paths.size > 0);
  if (now.length === 0) return <p>{t("tasks.scopeNone")}</p>;
  const { steps, repositories = [] } = d.revision.plan;
  return (
    <>
      {now.length > 1 && <p className="muted small">{t("tasks.planRepositories", { count: now.length })}</p>}
      <ul className="plain-list approval-where">
        {now.map(([repository, paths]) => (
          <li key={repository}>
            <strong>{repository}</strong>
            {/* Without a reason its steps tell what happens there; for a single step the plan's summary above has said it. */}
            {steps.length > 1 && <p>{repositories.find((r) => r.repository === repository)?.why || steps.filter((s) => s.repository === repository && s.scope.length > 0).map((s) => s.title).join("; ")}</p>}
            <Paths paths={[...paths]} label={t("approvals.mayChangeIn", { repository })}
              isNew={d.previous ? (p) => !before.get(repository)?.has(p) : undefined} />
          </li>
        ))}
      </ul>
      {now.length > 1 && <p className="muted small">{t("tasks.planRepositoriesHint")}</p>}
    </>
  );
}

function Risk({ a }: { a: Approval }) {
  const { t } = useTranslation();
  const raised = a.proposedRisk && a.proposedRisk !== a.risk;
  return (
    <>
      <p>
        <RiskBadge risk={a.risk} /> {t(`approvals.risk_${a.risk}`)}{" "}
        {raised ? t("approvals.riskRaised", { from: a.proposedRisk ?? "", to: a.risk }) : t("approvals.riskAsProposed")}
      </p>
      {a.findings.length > 0 && (
        // What raised the risk, by kind in the summary; the files under it (owner, 15.12.2026: names only folded).
        <Disclosure className="paths-fold" title={t("approvals.findingsFold", { count: a.findings.length,
          kinds: [...new Set(a.findings.map((f) => t(`approvals.category_${f.category}`)))].join(", ") })}>
          <ul className="paths" aria-label={t("approvals.findingsTitle")}>
            {a.findings.map((f) => (
              <li key={`${f.category}|${f.repository}|${f.path}`}>
                {t(`approvals.category_${f.category}`)} ({f.risk}): {`${f.repository}:${f.path}`}
              </li>
            ))}
          </ul>
        </Disclosure>
      )}
      <p className="muted">{t(`approvals.why_${subject(a)}`, { step: a.stepKey ?? "" })}</p>
    </>
  );
}

/** What a merge takes: the pull requests with their checks, and what the other AI said about the work. */
function Result({ review }: { review: Review }) {
  const { t } = useTranslation();
  const { data, error, refetch } = review.task;
  if (!data) {
    return error ? (
      <Part title={t("tasks.prsTitle")}>
        <p>{t("approvals.resultFailed")}</p>
        <Button size="sm" onClick={() => void refetch()}>{t("approvals.resultRetry")}</Button>
      </Part>
    ) : (
      <Loading />
    );
  }
  const prs = (data.pullRequests ?? []).filter((p) => p.current !== false);
  if (prs.length === 0) return null;
  const verdicts = (data.execution?.steps ?? []).flatMap((s) => (s.review?.verdict ? [{ step: s, v: s.review.verdict }] : []));
  return (
    <Part title={t("tasks.prsTitle")}>
      <ul className="plain-list approval-where">
        {prs.map((p) => (
          <li key={`${p.repository} ${p.branch}`} className="row">
            {p.state === "open" && p.url ? (
              <ExternalLink href={p.url} className="touch-link">{t("tasks.prLink", { repository: p.repository, n: p.number ?? 0 })}</ExternalLink>
            ) : (
              <strong>{p.repository}</strong>
            )}
            <PrBadges p={p} />
          </li>
        ))}
      </ul>
      <MergeTogether prs={prs} />
      {verdicts.map(({ step, v }) => (
        <div key={step.key}>
          {/* The verdict and how many remarks, never their text: it may quote code (owner, 15.12.2026). */}
          <p className="row">
            {step.title} <VerdictBadge verdict={v.verdict} />
            {v.findings.length > 0 && <span className="muted">{t("approvals.findingsCount", { count: v.findings.length })}</span>}
          </p>
        </div>
      ))}
    </Part>
  );
}

/** Who can decide now, and the form only for them. */
function Decision({ review }: { review: Review }) {
  const { t } = useTranslation();
  const { d } = review;
  const a = d.approval;
  const [stale, setStale] = useState(false);
  const me = useMe(true).data?.id;
  // KIN-609: a comment that did not go with a decision is offered for copying, and only that.
  const left = <LeftDrafts under={me ? `${me}/approval/${a.id}` : ""} sent={a.comment} />;
  if (a.state !== "pending") return <>{stale && <StaleRevision d={d} />}{left}</>;
  // Merging into dev is decided after verification: until then there is nothing to approve.
  if (a.scope === "integrate_dev" && d.task.state !== "VERIFYING") return <p className="warning">{t("approvals.integrateWait")}</p>;
  if (!d.canDecide) {
    return (
      <div className="approval-form">
        <p className="warning">{t("approvals.ownerOnly")}</p>
        {review.thread?.canWrite && <p className="muted">{t("approvals.ownerOnlyAsk")}</p>}
        {left}
      </div>
    );
  }
  // A merge is decided with its pull requests in view, or with the notice that they cannot be read.
  if (subject(a) === "merge" && !review.task.data && !review.task.error) return null;
  // Nobody approves a plan other than the one on this page, whatever the answer held.
  if (d.revision.hash !== a.planHash || d.revision.number !== a.planRevision) return <><StaleRevision d={d} />{left}</>;
  return <DecisionForm review={review} stale={stale} onStale={setStale} />;
}

type Answer = "approve" | "ask" | "reject";

function DecisionForm({ review, stale, onStale }: { review: Review; stale: boolean; onStale: (stale: boolean) => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const { d, thread } = review;
  const a = d.approval;
  const about = subject(a);
  // KIN-609: of this request and the plan it asks about, and of nothing else.
  const me = useMe(true).data?.id;
  const draft = useDraft(me ? `${me}/approval/${a.id}/${a.planHash}` : "");
  const comment = draft.text;
  // KIN-609: restored words go with the approval, and Telegram's Main button is pressed wherever the page is scrolled to:
  // until the field was visited or changed, the first press only shows them.
  const [seen, setSeen] = useState(false);
  const [check, setCheck] = useState(false);
  const [fieldError, setFieldError] = useState<string>();
  const [error, setError] = useState<string>();
  const [pending, setPending] = useState<Answer>();
  const [recorded, setRecorded] = useState(false);
  const id = useId();
  const ref = useRef<HTMLTextAreaElement>(null);
  const status = useRef<HTMLDivElement>(null);
  const sending = useRef(false);
  const shownAt = useRef(Number.POSITIVE_INFINITY);
  useEffect(() => {
    shownAt.current = performance.now();
  }, []);
  // In the Mini App approving is Telegram's Main button too (KIN-163); the form's button stays the web fallback.
  useTelegramMainButton({
    text: t("approvals.approve", { number: a.planRevision }),
    onClick: () => void submit("approve"),
    busy: pending !== undefined,
    hidden: stale || recorded,
  });
  // Changes are asked for in the plan's discussion: it must be open to this person and not busy with an answer.
  // And the thread speaks of the task's current plan: asking about one that was replaced meanwhile would mislead.
  const mayAsk = about === "plan" && !!thread?.canWrite && d.task.planRevision === a.planRevision;
  const answering = mayAsk && !!thread?.inFlight;

  const wrong = (message: string) => {
    setFieldError(message);
    setError(t("form.summary", { count: 1 }));
    ref.current?.focus();
  };

  async function submit(answer: Answer, ev?: FormEvent) {
    ev?.preventDefault();
    // A second press of Telegram's Main button can arrive before the re-render that disables it (KIN-163).
    if (sending.current || performance.now() - shownAt.current < SETTLE_MS) return;
    setError(undefined);
    onStale(false);
    if (answer !== "approve" && comment.trim() === "") return wrong(t(answer === "ask" ? "approvals.askRequired" : "validation.comment_required"));
    setFieldError(undefined);
    if (answer === "approve" && draft.restored && !seen) {
      setSeen(true);
      setCheck(true);
      shownAt.current = performance.now(); // the second half of a double press approves nothing
      ref.current?.scrollIntoView?.({ block: "center" });
      ref.current?.focus();
      return;
    }
    setCheck(false);
    sending.current = true;
    setPending(answer);
    try {
      if (answer === "ask") {
        await review.ask(comment.trim());
        sending.current = false;
        shownAt.current = performance.now(); // the second half of a double click asks for nothing
        draft.delivered(comment.trim());
        status.current?.focus(); // the button gives way to "an answer is on its way"
        notify(t("approvals.asked"));
        return;
      }
      await review.decide({ approve: answer === "approve", comment });
      draft.delivered(comment.trim());
      setRecorded(true); // one decision per request, also when the page could not be read again after it
      notify(t(answer === "approve" ? "approvals.approved" : "approvals.rejected"));
    } catch (err) {
      sending.current = false;
      const limit = answer === "ask" && limitHit(err);
      if (limit) setError(t(`planDiscussion.limits.${limit.code}`, { limit: limit.limit, minutes: Math.max(1, Math.ceil(limit.retryAfterSec / 60)) }));
      else if (isApiError(err, "stale_revision")) onStale(true);
      else if (isApiError(err, "validation") && err.field === "comment") wrong(validationMessage(t, err.detail) ?? t("errors.unknown"));
      else setError(errorMessage(t, err));
    } finally {
      setPending(undefined);
    }
  }

  if (recorded) return <p className="warning">{t("approvals.recorded")}</p>;

  return (
    <form noValidate className="approval-form" aria-labelledby={`${id}-title`} onSubmit={(e) => void submit("approve", e)}>
      <h3 id={`${id}-title`} className="visually-hidden">{t("approvals.decideTitle")}</h3>
      {stale ? <StaleRevision d={d} /> : <FormAlert message={error} />}
      <div ref={status} tabIndex={-1} aria-live="polite" className="approval-status">
        {check && <p className="warning">{t("approvals.checkRestored")}</p>}
        {answering && (
          <p className="warning line">
            <Spinner size="sm" /> {t("approvals.answering")}
          </p>
        )}
      </div>
      <DraftNotice draft={draft} onDiscard={() => ref.current?.focus()} />
      <TextAreaField
        ref={ref}
        label={t("approvals.comment")}
        hint={t(mayAsk ? "approvals.commentHintAsk" : "approvals.commentHint")}
        error={fieldError}
        measure="full"
        rows={2}
        maxLength={2000}
        value={comment}
        onFocus={() => setSeen(true)}
        onChange={(e) => {
          setCheck(false);
          draft.setText(e.target.value);
          if (fieldError && e.target.value.trim()) setFieldError(undefined);
        }}
      />
      <div className="approval-answers">
        <Button type="submit" variant="primary" loading={pending === "approve"} disabled={pending !== undefined && pending !== "approve"} loadingText={t("form.submitting")}>
          {t("approvals.approve", { number: a.planRevision })}
        </Button>
        {mayAsk && !answering && (
          <Button loading={pending === "ask"} disabled={pending !== undefined && pending !== "ask"} loadingText={t("form.submitting")} aria-describedby={`${id}-ask`}
            onClick={() => void submit("ask")}>
            {t("approvals.ask")}
          </Button>
        )}
        <Button variant="danger" loading={pending === "reject"} disabled={pending !== undefined && pending !== "reject"} loadingText={t("form.submitting")}
          aria-describedby={`${id}-reject`} onClick={() => void submit("reject")}>
          {t("approvals.rejectShort")} <span className="visually-hidden">{t("approvals.rejectWhat", { number: a.planRevision })}</span>
        </Button>
      </div>
      {mayAsk && !answering && <p id={`${id}-ask`} className="muted small">{t("approvals.askEffect")}</p>}
      <p id={`${id}-reject`} className="muted small">{t(`approvals.rejectEffect_${about}`)}</p>
    </form>
  );
}

/** A decision on a revision that is no longer current (409 stale_revision): say so and offer the current one. */
function StaleRevision({ d }: { d: ApprovalDetail }) {
  const { t } = useTranslation();
  const current = currentRequest(d);
  return (
    <div role="alert" className="card warn page-section">
      <p>{t("approvals.staleTitle", { number: d.approval.planRevision })}</p>
      {current ? (
        <Link className="button primary" to={`/approvals/${encodeURIComponent(current.id)}`}>
          {t("approvals.staleOpen", { number: current.planRevision })}
        </Link>
      ) : (
        <Link className="button" to={`/tasks/${encodeURIComponent(d.task.id)}`}>
          {t("approvals.staleTask")}
        </Link>
      )}
    </div>
  );
}
