import { useRef, type ReactNode } from "react";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Approval, DiscussionThread, TaskDetail } from "../../api/types";
import { ExternalLink } from "../../ui/ExternalLink";
import { ErrorState } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { RelativeTime } from "../../ui/RelativeTime";
import { Skeleton } from "../../ui/Skeleton";
import { useHighlightNew } from "../../ui/useHighlightNew";
import { StateBadge } from "../approvals/badges";
import { useDiscussion } from "../planDiscussion/api";
import { MessageItem, retryableId, useRefreshOnNews } from "../planDiscussion/DiscussionPanel";
import { useMe } from "../identity/api";
import { taskChatHash, writeState } from "../telegram/webapp";
import { revisionPath } from "./api";
import { AttemptRow } from "./AttemptRow";
import { TaskStateBadge } from "./badges";
import { buildTimeline, canWork, dayKey, yesterdayKey, type TimelineEvent } from "./taskActivity";
import { PlanningBadge, PrBadges } from "./workBadges";
import { agentLabel, approverLabel, authorLabel } from "../../ui/labels";
import { dateFormat } from "../../ui/intl";

/**
 * The task's activity (KIN-159): one chronological timeline grouped by day — chat messages, plan revisions with their
 * diff, approvals, attempts with their live state and collapsed log, the execution's end and the pull requests. It is
 * read here and written in the task's one chat, where the line under it leads (KIN-684).
 */
export function Timeline({ d, approvals, isOwner }: { d: TaskDetail; approvals: Approval[]; isOwner: boolean }) {
  const { t } = useTranslation();
  // One tree whether or not the plan exists yet, so a plan arriving keeps open logs and focus.
  const q = useDiscussion(d.task.id, !!d.revision);
  useRefreshOnNews(d.task.id, q.data);
  return (
    <TimelineView d={d} approvals={approvals} isOwner={isOwner} th={d.revision ? q.data : undefined} stale={q.isError && !!q.data}>
      {d.revision && !q.data && (q.isError
        ? <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} /> : <Skeleton variant="text" />)}
      <p><Link className="tap-link" to={taskChatHash} state={canWork(d) ? writeState : undefined}>{t(canWork(d) ? "taskPage.openChat" : "taskPage.seeChat")}</Link></p>
    </TimelineView>
  );
}

function TimelineView({ d, approvals, isOwner, th, stale, children }: {
  d: TaskDetail;
  approvals: Approval[];
  isOwner: boolean;
  th?: DiscussionThread;
  stale?: boolean;
  /** What follows the list: a thread that is late or failed, the way to the chat. */
  children: ReactNode;
}) {
  const { t, i18n } = useTranslation();
  const me = useMe(true);
  const events = buildTimeline(d, approvals, th?.messages ?? []);
  const retryable = th ? retryableId(th) : undefined;
  const list = useRef<HTMLOListElement>(null);
  const rows: ({ day: string; at: string } | TimelineEvent)[] = [];
  let last = "";
  for (const ev of events) {
    const day = dayKey(ev.at);
    if (day !== last) rows.push({ day, at: ev.at });
    last = day;
    rows.push(ev);
  }
  useHighlightNew(list, rows.map((r) => ("day" in r ? `day-${r.day}` : r.id)));

  return (
    <section aria-labelledby="task-activity" className="section task-activity">
      {/* KIN-186: the "Activity" tab already names it on screen; the heading stays for the outline and focus moves. */}
      <h2 id="task-activity" className="visually-hidden">
        {t("taskPage.activity")}
      </h2>
      {stale && <p className="card warn">{t("planDiscussion.refreshFailed")}</p>}
      <div role="log" aria-label={t("taskPage.activityLog")} className="timeline-log">
        <ol ref={list} className="plain-list timeline">
          {rows.map((r) =>
            "day" in r ? (
              <li key={`day-${r.day}`} data-kind="day" className="timeline-day">
                <h3>{dayLabel(r.at, i18n.language, t("taskPage.today"), t("taskPage.yesterday"))}</h3>
              </li>
            ) : r.kind === "message" ? (
              <MessageItem key={r.id} level={3} m={r.message} mine={r.message.author === me.data?.id} taskId={d.task.id}
                retryable={r.message.id === retryable} currentRevision={d.task.planRevision} approvals={approvals} timeOnly
                canDeleteFiles={th?.canDeleteAttachments} />
            ) : (
              <EventItem key={r.id} d={d} ev={r} isOwner={isOwner} />
            ),
          )}
        </ol>
      </div>
      {children}
    </section>
  );
}

function dayLabel(iso: string, lng: string, today: string, yesterday: string): string {
  const key = dayKey(iso);
  const now = new Date();
  if (key === dayKey(now.toISOString())) return today;
  if (key === yesterdayKey(now)) return yesterday;
  return dateFormat(lng, { dateStyle: "long" }).format(new Date(iso));
}

function EventItem({ d, ev, isOwner }: { d: TaskDetail; ev: Exclude<TimelineEvent, { kind: "message" }>; isOwner: boolean }) {
  const { t } = useTranslation();
  const taskId = d.task.id;
  let body;
  switch (ev.kind) {
    case "created":
      body = <p>{t("taskPage.ev_created")}</p>;
      break;
    case "planning":
      body = (
        <p>
          {t("taskPage.ev_planning")} <PlanningBadge state={d.planning!.state} />
          {d.planning!.agent && <span className="muted"> · {agentLabel(t, d.planning!.agent)}</span>}
        </p>
      );
      break;
    case "revision": {
      const rev = d.revision!;
      body = (
        <p>
          <Link to={revisionPath(taskId, rev.number)}>{t("taskPage.ev_revision", { n: rev.number })}</Link>
          <span className="muted"> · {authorLabel(t, rev.createdBy)}</span>
          <span className="timeline-summary">{rev.summary}</span>
        </p>
      );
      break;
    }
    case "approval": {
      const a = ev.approval;
      body = ev.decided ? (
        <p>
          {decidedText(t, a)}{" "}
          <StateBadge state={a.state} />
          {a.comment && <span className="timeline-summary">{a.comment}</span>}
        </p>
      ) : (
        <p>
          <Link className={a.state === "pending" ? undefined : "touch-link"} to={`/approvals/${encodeURIComponent(a.id)}`}>
            {t("taskPage.ev_approvalAsked", { scope: t(`approvals.scope_${a.scope}`), n: a.planRevision })}
          </Link>
          {a.state === "pending" && (
            <>
              {" "}
              <StateBadge state={a.state} />
            </>
          )}
        </p>
      );
      break;
    }
    case "attempt":
      body = (
        <AttemptRow taskId={taskId} stepId={ev.step.id} a={ev.attempt} step={ev.step.title} isOwner={isOwner} inLog
          verdict={ev.step.review?.verdict?.attempt === ev.attempt.number ? ev.step.review.verdict : undefined} />
      );
      break;
    case "execution":
      body = (
        <p>
          {t("taskPage.ev_execution", { n: d.execution!.planRevision })}{" "}
          <TaskStateBadge state={d.execution!.state === "SUCCEEDED" ? "COMPLETED" : d.execution!.state} />
        </p>
      );
      break;
    case "pr": {
      const p = ev.pr;
      body = (
        <p>
          {t("taskPage.ev_pr", { repo: p.repository })}{" "}
          {p.url && p.number ? <ExternalLink href={p.url}>#{p.number}</ExternalLink> : p.number ? `#${p.number}` : null}{" "}
          <PrBadges p={p} />
        </p>
      );
      break;
    }
  }
  return (
    <li data-kind={ev.kind} className={`timeline-item timeline-${ev.kind}`}>
      <RelativeTime iso={ev.at} className="timeline-time muted small" timeOnly />
      <div className="timeline-body">{body}</div>
    </li>
  );
}

/** "Approved by alice" / "Approved by the risk policy" (KIN-202: a sentence per decider, never the raw "policy"). */
function decidedText(t: TFunction, a: Approval): string {
  if (a.state !== "approved" && a.state !== "rejected") return t("taskPage.ev_superseded");
  if (a.approver === "policy") return t(a.state === "approved" ? "taskPage.ev_approvedByPolicy" : "taskPage.ev_rejectedByPolicy");
  const who = a.approver ? approverLabel(t, a.approver) : "—";
  return t(a.state === "approved" ? "taskPage.ev_approved" : "taskPage.ev_rejected", { who });
}
