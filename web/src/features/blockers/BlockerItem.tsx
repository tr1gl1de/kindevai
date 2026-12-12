import type { TFunction } from "i18next";
import { useId } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Blocker, BlockerRoot, BlockerWho } from "../../api/types";
import { buttonClass } from "../../ui/Button";
import { CliText } from "../../ui/CliText";
import { agentLabel } from "../../ui/labels";
import { RelativeTime } from "../../ui/RelativeTime";
import { ToneIcon } from "../../ui/Badge";
import { TaskStateBadge } from "../tasks/badges";
import { PriorityBadge } from "../queues/PriorityBadge";
import { blockerDetail, destination } from "./model";

/** Who acts, as a short sentence part: "You", "The Owner", a login. */
function whoIs(t: TFunction, who: BlockerWho, you: boolean): string {
  if (you) return t("blockers.whoIs_you");
  if (who.kind === "user") return who.label || t("blockers.who_user");
  return t(`blockers.whoIs_${who.kind}`, { key: who.id ?? "" });
}

function issueHref(key: string) {
  return `/issues/${encodeURIComponent(key)}`;
}

/** One blocker: the task it holds, then what holds it, who acts, what to do and where. Task texts are untrusted: text only. */
export function BlockerItem({ b }: { b: Blocker }) {
  const { t, i18n } = useTranslation();
  const title = useId();
  const own = b.taskId ? `/tasks/${encodeURIComponent(b.taskId)}` : b.issue ? issueHref(b.issue.key) : undefined;
  const detail = blockerDetail(b);
  const to = destination(b.where.href);
  const action = to === "approval" && b.actionable
    ? t("blockers.decide")
    : t(`blockers.open_${to}`, { key: to === "issue" ? (b.blockedBy?.key ?? b.issue?.key ?? "") : "" });
  return (
    <li className="card blocker">
      <article aria-labelledby={title}>
        <p className="blocker-task muted small">
          {b.issue && <span className="blocker-key">{b.issue.key}</span>}
          <span>{b.projectName}</span>
          <PriorityBadge priority={b.priority} />
          {b.taskState && <TaskStateBadge state={b.taskState} />}
        </p>
        <h3 id={title} className="blocker-title">{own ? <Link to={own}>{b.title}</Link> : b.title}</h3>
        <p className="blocker-kind">
          <ToneIcon tone={b.who.kind === "system" ? "info" : "warning"} className="blocker-icon" />
          <span className="visually-hidden">{t("blockers.heldBy")}: </span>
          <strong>{t(`blockers.kind_${b.kind}`)}</strong>
        </p>
        <p className="blocker-todo">
          <span className="visually-hidden">{t("blockers.todo")}: </span>
          <span>{t(`blockers.action_${b.action}`)}</span>
        </p>
        <dl className="blocker-facts">
          <div>
            <dt>{t("blockers.who")}</dt>
            <dd>{whoIs(t, b.who, b.actionable)}</dd>
          </div>
          <div>
            <dt>{t("blockers.since")}</dt>
            <dd><RelativeTime iso={b.since} /></dd>
          </div>
          <div>
            <dt>{t("blockers.holdsUp")}</dt>
            <dd>{t("blockers.impact", { count: b.impact })}</dd>
          </div>
          {b.retryAt && (
            <div>
              <dt>{t("blockers.retryAt")}</dt>
              <dd><RelativeTime iso={b.retryAt} /></dd>
            </div>
          )}
          {(b.stepTitle || b.agent) && (
            <div>
              <dt>{t("blockers.step")}</dt>
              <dd>{[b.stepTitle, b.agent && agentLabel(t, b.agent)].filter(Boolean).join(" · ")}</dd>
            </div>
          )}
        </dl>
        {b.blockedBy && <Chain b={b} />}
        {detail && (
          <p className="blocker-detail small">
            <span className="muted">{t(b.kind === "manual" ? "blockers.note" : "blockers.detail")}: </span>
            {/* The platform and GitHub write it in English; a card's note is in whatever language its author used. */}
            <span lang={b.kind === "manual" || i18n.language === "en" ? undefined : "en"}><CliText>{detail}</CliText></span>
          </p>
        )}
        <p className="blocker-action">
          <Link to={b.where.href} className={buttonClass("secondary")}>
            {action}{" "}
            <span className="visually-hidden">{t("blockers.openFor", { title: b.title })}</span>
          </Link>
        </p>
      </article>
    </li>
  );
}

/** A blocked-by card: the blocking card, the way to the root when there is more than one, and who starts there. */
function Chain({ b }: { b: Blocker }) {
  const { t } = useTranslation();
  const chain = b.chain ?? [];
  const length = b.chainLength ?? chain.length;
  return (
    <dl className="blocker-chain">
      <div>
        <dt>{t("blockers.blockedBy")}</dt>
        <dd><Link to={b.blockedBy!.href}>{b.blockedBy!.key}</Link> {b.blockedBy!.title}</dd>
      </div>
      {length > 1 && (
        <div>
          <dt>{t("blockers.chain")}</dt>
          <dd>
            <ol className="blocker-path">
              {b.issue && <li>{b.issue.key}</li>}
              {chain.map((key, i) => (
                <li key={key}>
                  {/* The API leaves out the middle of a long chain; the root always comes last. */}
                  {length > chain.length && i === chain.length - 1 && <span aria-hidden="true">… </span>}
                  <Link to={issueHref(key)}>{key}</Link>
                </li>
              ))}
            </ol>
            {length > chain.length && <span className="muted small">{t("blockers.chainMore", { count: length })}</span>}
          </dd>
        </div>
      )}
      {length > 1 && b.root && <Root root={b.root} />}
    </dl>
  );
}

function Root({ root }: { root: BlockerRoot }) {
  const { t } = useTranslation();
  return (
    <div>
      <dt>{t("blockers.root")}</dt>
      <dd>
        <Link to={root.href}>{root.key}</Link> {root.title}
        <span className="muted"> · {whoIs(t, root.who, false)}</span>
        {root.kind && <span className="muted"> · {t("blockers.rootKind", { kind: t(`blockers.kind_${root.kind}`) })}</span>}
      </dd>
    </div>
  );
}
