import type { TFunction } from "i18next";
import { Fragment, useEffect, useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link, useParams } from "react-router";
import { isApiError } from "../../api/client";
import type { Approval, ApprovalDetail, PlanChange, PlanRevision } from "../../api/types";
import { Button } from "../../ui/Button";
import { TextAreaField } from "../../ui/Field";
import { FormAlert, PageError, PageHeading, PageSkeleton } from "../../ui/feedback";
import { PageHeader } from "../../ui/PageHeader";
import { errorMessage, validationMessage } from "../../ui/errors";
import { formatDateTime } from "../../ui/format";
import { useNotify } from "../../ui/notify";
import { DiscussionPanel } from "../planDiscussion/DiscussionPanel";
import { useTelegramMainButton } from "../telegram/buttons";
import { useApproval, useDecide } from "./api";
import { RiskBadge, StateBadge } from "./badges";
import { RelativeTime } from "../../ui/RelativeTime";
import { Card } from "../../ui/Card";
import { PlanRepositories } from "../tasks/PlanRepositories";
import { TaskStateBadge } from "../tasks/badges";
import { approverLabel } from "../../ui/labels";
import "./approvals.css";

/** One approval: why it is needed, the plan revision it binds to, what changed, and the Owner's decision. */
export function ApprovalPage() {
  const { t } = useTranslation();
  const { id = "" } = useParams();
  const q = useApproval(id);

  const back = { to: "/approvals", label: t("approvals.back") };
  if (q.isPending) return <PageSkeleton back={back} title={t("approvals.detailTitle")} />;
  if (isApiError(q.error, "not_found")) {
    return (
      <>
        <PageHeading>{t("approvals.notFound")}</PageHeading>
        <p>{t("approvals.notFoundText")}</p>
        <Link to="/approvals">{t("approvals.back")}</Link>
      </>
    );
  }
  // A failed refresh keeps the request on screen: after a decision that says it is recorded (KIN-277).
  if (!q.data) {
    return <PageError title={t("approvals.detailTitle")} back={back} message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />;
  }
  // A new request starts afresh: no comment, error or half-made decision of the last one (KIN-277).
  return <ApprovalCard key={q.data.approval.id} d={q.data} />;
}

/**
 * A security boundary (KIN-277): the first card says what exactly is decided — the plan revision, the files it may
 * change, the risk and why it is asked — and only then offers the decision. The changes, the plan and the discussion
 * follow; hashes and patterns are in the details at the end.
 */
function ApprovalCard({ d }: { d: ApprovalDetail }) {
  const { t } = useTranslation();
  const a = d.approval;
  const others = d.related.filter((r) => r.id !== a.id);

  return (
    <>
      <PageHeader back={{ to: "/approvals", label: t("approvals.back") }} title={a.taskTitle} status={<StateBadge state={a.state} />} />
      <section aria-labelledby="approval-subject" className="card approval-decision">
        <h2 id="approval-subject">{t(`approvals.subject_${subject(a)}`, { number: a.planRevision })}</h2>
        <Outcome a={a} />
        <Facts d={d} />
        <Decision d={d} />
      </section>

      {d.previous && <Diff previous={d.previous} changes={d.changes} />}
      <Plan revision={d.revision} />

      {a.scope === "execute" && d.revision.number > 0 && (
        <DiscussionPanel taskId={d.task.id} currentRevision={d.task.planRevision} approvals={d.related} level={2} />
      )}

      {others.length > 0 && (
        <Card title={t("approvals.relatedTitle")} className="page-section">
          <ul className="project-list">
            {others.map((r) => (
              <Related key={r.id} a={r} />
            ))}
          </ul>
        </Card>
      )}
      <Details d={d} />
    </>
  );
}

/** What is asked: to run a plan, to accept files beyond it, or to merge its result. */
const subject = (a: Approval) => (a.reason === "scope_exceeded" ? "scope" : a.scope === "execute" ? "plan" : "merge");

/** A decided request leads with the decision. */
function Outcome({ a }: { a: Approval }) {
  const { t, i18n } = useTranslation();
  if (a.state === "pending") return null;
  const at = a.decidedAt ? formatDateTime(a.decidedAt, i18n.language) : "";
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
    </div>
  );
}

function Facts({ d }: { d: ApprovalDetail }) {
  const { t } = useTranslation();
  const a = d.approval;
  const raised = a.proposedRisk && a.proposedRisk !== a.risk;
  return (
    <>
      <p className="approval-summary">{d.revision.plan.summary}</p>
      <dl className="details approval-facts">
        <dt>{t("approvals.why")}</dt>
        <dd>{t(`approvals.why_${subject(a)}`, { step: a.stepKey ?? "" })}</dd>
        <dt>{t("approvals.risk")}</dt>
        <dd>
          <RiskBadge risk={a.risk} /> {raised ? t("approvals.riskRaised", { from: a.proposedRisk ?? "", to: a.risk }) : t("approvals.riskAsProposed")}
          {a.findings.length > 0 && (
            <ul className="paths" aria-label={t("approvals.findingsTitle")}>
              {a.findings.map((f) => (
                <li key={`${f.category}|${f.repository}|${f.path}`}>
                  {t(`approvals.category_${f.category}`)} ({f.risk}): <code>{`${f.repository}:${f.path}`}</code>
                </li>
              ))}
            </ul>
          )}
        </dd>
        {subject(a) === "scope" && (
          <>
            <dt>{t("approvals.scopeTitle")}</dt>
            <dd><Paths paths={a.paths} label={t("approvals.scopeTitle")} /></dd>
          </>
        )}
        <PlanRepositories repositories={d.revision.plan.repositories} steps={d.revision.plan.steps} />
        <dt>{t("approvals.mayChange")}</dt>
        <dd><PlanScope revision={d.revision} /></dd>
        <dt>{t("approvals.project")}</dt>
        <dd>
          {a.projectName && `${a.projectName} · `}
          <Link to={`/tasks/${encodeURIComponent(d.task.id)}`}>{t("approvals.openTask")}</Link>
        </dd>
      </dl>
    </>
  );
}

/** Every file the plan may change, by repository. Never shortened: this is what the approval allows. */
function PlanScope({ revision }: { revision: PlanRevision }) {
  const { t } = useTranslation();
  const byRepository = new Map<string, Set<string>>();
  for (const s of revision.plan.steps) {
    const paths = byRepository.get(s.repository) ?? new Set<string>();
    s.scope.forEach((p) => paths.add(p));
    byRepository.set(s.repository, paths);
  }
  const changed = [...byRepository].filter(([, paths]) => paths.size > 0);
  if (changed.length === 0) return <>{t("tasks.scopeNone")}</>;
  return (
    <>
      {changed.map(([repository, paths]) => (
        <div key={repository} className="approval-scope">
          <strong>{repository}</strong>
          <Paths paths={[...paths]} label={t("approvals.mayChangeIn", { repository })} />
        </div>
      ))}
    </>
  );
}

function Paths({ paths, label }: { paths: string[]; label?: string }) {
  const { t } = useTranslation();
  return (
    <ul className="paths" aria-label={label}>
      {paths.map((p) => (
        // "." is the whole repository, which a dot does not tell anyone.
        <li key={p}>{p === "." ? <strong>{t("approvals.wholeRepository")}</strong> : <code>{p}</code>}</li>
      ))}
    </ul>
  );
}

/** For checking against the audit log or the API: hashes, times and the risk rules' patterns. */
function Details({ d }: { d: ApprovalDetail }) {
  const { t } = useTranslation();
  const a = d.approval;
  return (
    <Card title={t("approvals.details")} className="page-section">
      <dl className="details">
        <dt>{t("approvals.request")}</dt>
        <dd>{t(`approvals.scope_${a.scope}`)} · {t(`approvals.reason_${a.reason}`)}</dd>
        <dt>{t("approvals.taskState")}</dt>
        <dd>
          <TaskStateBadge state={d.task.state} />
        </dd>
        <dt>{t("approvals.requested")}</dt>
        <dd><RelativeTime iso={a.requestedAt} /></dd>
        <dt>{t("approvals.planHash")}</dt>
        <dd className="mono-value">{a.planHash}</dd>
        {a.findings.length > 0 && (
          <>
            <dt>{t("approvals.patterns")}</dt>
            <dd>
              <ul className="paths">
                {a.findings.map((f) => (
                  <li key={`${f.category}|${f.repository}|${f.path}`}>
                    {t(`approvals.category_${f.category}`)}: <code>{f.pattern}</code>
                  </li>
                ))}
              </ul>
            </dd>
          </>
        )}
      </dl>
    </Card>
  );
}

function Related({ a }: { a: Approval }) {
  const { t } = useTranslation();
  return (
    <li>
      <Link className="project-link" to={`/approvals/${encodeURIComponent(a.id)}`}>
        {t("tasks.approvalRow", { scope: t(`approvals.scope_${a.scope}`), revision: a.planRevision })}
      </Link>
      <StateBadge state={a.state} />
    </li>
  );
}

/** Who can decide now, and the form only for them. */
function Decision({ d }: { d: ApprovalDetail }) {
  const { t } = useTranslation();
  const a = d.approval;
  const [stale, setStale] = useState(false);
  if (a.state !== "pending") return stale ? <StaleRevision d={d} /> : null;
  // Merging into dev is decided after verification: until then there is nothing to approve.
  if (a.scope === "integrate_dev" && d.task.state !== "VERIFYING") return <p className="warning">{t("approvals.integrateWait")}</p>;
  if (!d.canDecide) return <p className="muted">{t("approvals.ownerOnly")}</p>;
  // Nobody approves a plan other than the one on this page, whatever the answer held.
  if (d.revision.hash !== a.planHash || d.revision.number !== a.planRevision) return <StaleRevision d={d} />;
  return <DecisionForm d={d} stale={stale} onStale={setStale} />;
}

/**
 * A tap that arrives this soon after the buttons appeared was not meant for them: it is the second tap of a double tap
 * on the link that led here, or one aimed at what stood in this place before.
 */
const SETTLE_MS = 600;

function DecisionForm({ d, stale, onStale }: { d: ApprovalDetail; stale: boolean; onStale: (stale: boolean) => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const a = d.approval;
  const decide = useDecide(a.id);
  const [comment, setComment] = useState("");
  const [fieldError, setFieldError] = useState<string>();
  const [error, setError] = useState<string>();
  const [recorded, setRecorded] = useState(false);
  const ref = useRef<HTMLTextAreaElement>(null);
  const sending = useRef(false);
  const shownAt = useRef(Number.POSITIVE_INFINITY);
  useEffect(() => {
    shownAt.current = performance.now();
  }, []);
  // In the Mini App approving is Telegram's Main button too (KIN-163); the form's button stays the web fallback.
  useTelegramMainButton({
    text: t("approvals.approve", { number: a.planRevision }),
    onClick: () => void submit(true),
    busy: decide.isPending,
    hidden: stale || recorded,
  });

  async function submit(approve: boolean, ev?: FormEvent) {
    ev?.preventDefault();
    // A second press of Telegram's Main button can arrive before the re-render that disables it (KIN-163).
    if (sending.current || performance.now() - shownAt.current < SETTLE_MS) return;
    setError(undefined);
    onStale(false);
    if (!approve && comment.trim() === "") {
      setFieldError(t("validation.comment_required"));
      setError(t("form.summary", { count: 1 }));
      ref.current?.focus();
      return;
    }
    setFieldError(undefined);
    sending.current = true;
    try {
      await decide.mutateAsync({ approve, planRevision: a.planRevision, planHash: a.planHash, comment });
      setRecorded(true); // one decision per request, also when the page could not be read again after it
      notify(t(approve ? "approvals.approved" : "approvals.rejected"));
      return;
    } catch (err) {
      sending.current = false;
      if (isApiError(err, "stale_revision")) {
        onStale(true);
        return;
      }
      if (isApiError(err, "validation") && err.field === "comment") {
        setFieldError(validationMessage(t, err.detail) ?? t("errors.unknown"));
        setError(t("form.summary", { count: 1 }));
        ref.current?.focus();
        return;
      }
      setError(errorMessage(t, err));
    }
  }

  if (recorded) return <p className="muted">{t("approvals.recorded")}</p>;

  return (
    <form noValidate className="approval-form" aria-labelledby="decide-title" onSubmit={(e) => void submit(true, e)}>
      <h3 id="decide-title">{t("approvals.decideTitle")}</h3>
      <p>{t(`approvals.effect_${subject(a)}`)}</p>
      {stale ? <StaleRevision d={d} /> : <FormAlert message={error} />}
      <TextAreaField
        ref={ref}
        label={t("approvals.comment")}
        hint={t("approvals.commentHint")}
        error={fieldError}
        rows={2}
        maxLength={2000}
        value={comment}
        onChange={(e) => {
          setComment(e.target.value);
          if (fieldError && e.target.value.trim()) setFieldError(undefined);
        }}
      />
      <div className="form-actions">
        <Button type="submit" variant="primary" loading={decide.isPending} loadingText={t("form.submitting")}>
          {t("approvals.approve", { number: a.planRevision })}
        </Button>
        <Button variant="danger" disabled={decide.isPending} onClick={() => void submit(false)}>
          {t("approvals.reject", { number: a.planRevision })}
        </Button>
      </div>
    </form>
  );
}

/** A decision on a revision that is no longer current (409 stale_revision): say so and offer the current one. */
function StaleRevision({ d }: { d: ApprovalDetail }) {
  const { t } = useTranslation();
  const current = d.related.find(
    (r) => r.scope === "execute" && r.planRevision === d.task.planRevision && r.id !== d.approval.id && r.state === "pending",
  );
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

function changeField(t: TFunction, c: PlanChange) {
  const field = t(`approvals.field_${c.field}` as "approvals.field_summary");
  return c.stepKey ? `${c.stepKey} · ${field}` : field;
}

function Diff({ previous, changes }: { previous: PlanRevision; changes: PlanChange[] }) {
  const { t } = useTranslation();
  const title = t("approvals.diffTitle", { number: previous.number });
  return (
    <Card title={title} className="page-section">
      {changes.length === 0 ? (
        <p className="muted">{t("approvals.diffEmpty")}</p>
      ) : (
        <div className="table-wrap">
          <table>
            <thead>
              <tr>
                <th scope="col">{t("approvals.colChange")}</th>
                <th scope="col">{t("approvals.colField")}</th>
                <th scope="col">{t("approvals.before")}</th>
                <th scope="col">{t("approvals.after")}</th>
              </tr>
            </thead>
            <tbody>
              {changes.map((c) => (
                <tr key={`${c.kind}|${c.stepKey ?? ""}|${c.field}`}>
                  <td>{t(`approvals.change_${c.kind}`)}</td>
                  <td>{changeField(t, c)}</td>
                  <td>{c.before ? <del>{c.before}</del> : "—"}</td>
                  <td>{c.after ? <ins>{c.after}</ins> : "—"}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Card>
  );
}

/** The plan step by step; what each may change is in the first card too, all steps together. */
function Plan({ revision: r }: { revision: PlanRevision }) {
  const { t } = useTranslation();
  const impact = (["contracts", "migrations", "tests", "docs"] as const).filter((k) => r.plan[k].length > 0);
  return (
    <Card title={t("approvals.planTitle", { number: r.number })} className="page-section">
      <ol className="approval-steps">
        {r.plan.steps.map((s) => (
          <li key={s.key}>
            <h3 className="heading-text">
              {s.title} <code className="muted">{s.key}</code>
            </h3>
            <p className="muted">
              {s.repository}
              {s.role && ` · ${t(s.role === "reviewer" ? "tasks.role_reviewer" : "tasks.role_implementer")}`}
              {s.dependsOn.length > 0 && ` · ${t("tasks.dependsOn", { keys: s.dependsOn.join(", ") })}`}
              {!!s.reads?.length && ` · ${t("tasks.reads", { repositories: s.reads.join(", ") })}`}
            </p>
            {s.scope.length > 0 ? <Paths paths={s.scope} label={t("approvals.stepScope", { step: s.key })} /> : <p className="muted">{t("tasks.scopeNone")}</p>}
          </li>
        ))}
      </ol>
      {impact.length > 0 && (
        <dl className="details">
          {impact.map((k) => (
            <Fragment key={k}>
              <dt>{t(`tasks.impact_${k}`)}</dt>
              <dd>
                <ul className="paths">
                  {r.plan[k].map((x) => (
                    <li key={x}>{x}</li>
                  ))}
                </ul>
              </dd>
            </Fragment>
          ))}
        </dl>
      )}
    </Card>
  );
}
