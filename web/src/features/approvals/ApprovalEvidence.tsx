import type { TFunction } from "i18next";
import { Fragment, type Ref } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Approval, ApprovalDetail, PlanChange, PlanRevision, PlanStep } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Card } from "../../ui/Card";
import { RelativeTime } from "../../ui/RelativeTime";
import { MarkdownView } from "../artifacts/markdown";
import { TaskStateBadge } from "../tasks/badges";
import { StateBadge } from "./badges";
import { Paths } from "./Paths";

// What a decision rests on (KIN-370): read when the decision itself raises a question.

function changeField(t: TFunction, c: PlanChange) {
  const field = t(`approvals.field_${c.field}` as "approvals.field_summary");
  return c.stepKey ? `${c.stepKey} · ${field}` : field;
}

/** What changed since the revision before: a list says which items came and went, a text stands there before and after. */
export function Changes({ previous, changes, ref }: { previous: PlanRevision; changes: PlanChange[]; ref?: Ref<HTMLHeadingElement> }) {
  const { t } = useTranslation();
  return (
    <Card title={<span ref={ref} tabIndex={-1}>{t("approvals.diffTitle", { number: previous.number })}</span>}>
      {changes.length === 0 ? (
        <p className="muted">{t("approvals.diffEmpty")}</p>
      ) : (
        <ul className="plain-list approval-changes">
          {changes.map((c) => {
            const items = c.added.length + c.removed.length > 0;
            const gone = items ? c.removed : [c.before].filter(Boolean);
            const come = items ? c.added : [c.after].filter(Boolean);
            return (
              <li key={`${c.kind}|${c.stepKey ?? ""}|${c.field}`}>
                <p className="row">
                  <strong>{changeField(t, c)}</strong>
                  <Badge>{t(`approvals.change_${c.kind}`)}</Badge>
                </p>
                {gone.map((x) => (
                  <p key={`-${x}`} className="approval-gone">
                    <span className="visually-hidden">{t("approvals.before")}: </span>
                    <del>{x}</del>
                  </p>
                ))}
                {come.map((x) => (
                  <p key={`+${x}`} className="approval-come">
                    <span className="visually-hidden">{t("approvals.after")}: </span>
                    <ins>{x}</ins>
                  </p>
                ))}
              </li>
            );
          })}
        </ul>
      )}
    </Card>
  );
}

/** What the person asked for, to hold the plan against (untrusted Markdown). */
export function Request({ text }: { text?: string }) {
  const { t } = useTranslation();
  if (!text) return null;
  return (
    <Card title={t("approvals.requestTitle")}>
      <MarkdownView text={text} />
    </Card>
  );
}

/** So many steps are read at once; a longer plan shows their titles and opens one by one. */
const OPEN_STEPS = 3;

/** Who does a step, after which ones, and what it reads. */
const about = (t: TFunction, s: PlanStep) =>
  [
    s.role && t(s.role === "reviewer" ? "tasks.role_reviewer" : "tasks.role_implementer"),
    s.dependsOn.length > 0 && t("tasks.dependsOn", { keys: s.dependsOn.join(", ") }),
    !!s.reads?.length && t("tasks.reads", { repositories: s.reads.join(", ") }),
  ].filter(Boolean).join(" · ");

/** The plan step by step; what all of them may change together is part of the decision. */
export function PlanDetails({ revision: r }: { revision: PlanRevision }) {
  const { t } = useTranslation();
  const impact = (["contracts", "migrations", "tests", "docs"] as const).filter((k) => r.plan[k].length > 0);
  return (
    <Card title={t("approvals.planTitle", { number: r.number })}>
      <ol className="plain-list approval-steps">
        {r.plan.steps.map((s, i) => (
          <li key={s.key}>
            <details open={r.plan.steps.length <= OPEN_STEPS}>
              <summary>
                <span className="approval-step-title">{i + 1}. {s.title}</span>
                <span className="muted small">{s.repository} · <code>{s.key}</code></span>
              </summary>
              {about(t, s) && <p className="muted small">{about(t, s)}</p>}
              {s.scope.length > 0 ? <Paths paths={s.scope} label={t("approvals.stepScope", { step: s.key })} /> : <p className="muted">{t("tasks.scopeNone")}</p>}
            </details>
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

/** The task's other requests: an earlier revision, the merge that follows. */
export function Others({ d }: { d: ApprovalDetail }) {
  const { t } = useTranslation();
  const others = d.related.filter((r) => r.id !== d.approval.id);
  if (others.length === 0) return null;
  return (
    <Card title={t("approvals.relatedTitle")}>
      <ul className="project-list">
        {others.map((r: Approval) => (
          <li key={r.id}>
            <Link className="project-link" to={`/approvals/${encodeURIComponent(r.id)}`}>
              {t("tasks.approvalRow", { scope: t(`approvals.scope_${r.scope}`), revision: r.planRevision })}
            </Link>
            <StateBadge state={r.state} />
          </li>
        ))}
      </ul>
    </Card>
  );
}

/** For checking against the audit log or the API: hashes, times and the risk rules' patterns. Folded. */
export function Technical({ d }: { d: ApprovalDetail }) {
  const { t } = useTranslation();
  const a = d.approval;
  return (
    <Card title={t("approvals.details")}>
      <details className="learn-more approval-technical">
        <summary>{t("approvals.technical")}</summary>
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
      </details>
    </Card>
  );
}
