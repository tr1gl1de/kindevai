import { useEffect, useRef, useState, type ReactNode, type RefObject } from "react";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import { Link, useLocation } from "react-router";
import type { Approval, DiscussionThread, TaskDetail } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { ErrorState } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { RelativeTime } from "../../ui/RelativeTime";
import { Skeleton } from "../../ui/Skeleton";
import { useHighlightNew } from "../../ui/useHighlightNew";
import { StateBadge } from "../approvals/badges";
import { useDiscussion } from "../planDiscussion/api";
import { MessageItem, retryableId, ThreadFooter, useRefreshOnNews } from "../planDiscussion/DiscussionPanel";
import { useMe } from "../identity/api";
import { taskChatHash } from "../telegram/webapp";
import { revisionPath } from "./api";
import { AttemptLog } from "./AttemptLog";
import { AttemptWorkspace } from "./AttemptWorkspace";
import { AttemptStateBadge, TaskStateBadge } from "./badges";
import { buildTimeline, dayKey, type TimelineEvent } from "./taskActivity";
import { PrBadges } from "./TaskHeader";
import { agentLabel, approverLabel, authorLabel } from "../../ui/labels";

/**
 * The task's activity (KIN-159): one chronological timeline grouped by day — chat messages, plan revisions with their
 * diff, approvals, attempts with their live state and collapsed log, the execution's end and the pull requests — and
 * the chat composer after it. The chat exists once the task has a plan.
 */
export function Timeline({ d, approvals }: { d: TaskDetail; approvals: Approval[] }) {
  const { t } = useTranslation();
  // One tree whether or not the plan exists yet, so a plan arriving keeps open logs and focus.
  const q = useDiscussion(d.task.id, !!d.revision);
  useRefreshOnNews(d.task.id, q.data);
  const chatState = !d.revision ? undefined
    : q.isError && !q.data ? <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />
    : q.data ? undefined : <Skeleton variant="text" />;
  return <TimelineView d={d} approvals={approvals} th={d.revision ? q.data : undefined} stale={q.isError && !!q.data} chatState={chatState} />;
}

function TimelineView({ d, approvals, th, stale, chatState }: {
  d: TaskDetail;
  approvals: Approval[];
  th?: DiscussionThread;
  stale?: boolean;
  /** Loading or error of the chat thread, shown where the composer goes. */
  chatState?: ReactNode;
}) {
  const { t, i18n } = useTranslation();
  const me = useMe(true);
  const events = buildTimeline(d, approvals, th?.messages ?? []);
  const retryable = th ? retryableId(th) : undefined;
  const list = useRef<HTMLOListElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  const rows: ({ day: string; at: string } | TimelineEvent)[] = [];
  let last = "";
  for (const ev of events) {
    const day = dayKey(ev.at);
    if (day !== last) rows.push({ day, at: ev.at });
    last = day;
    rows.push(ev);
  }
  useHighlightNew(list, rows.map((r) => ("day" in r ? `day-${r.day}` : r.id)));
  useFocusChat(list, heading, th !== undefined || !d.revision);

  return (
    <section aria-labelledby="task-activity" className="section task-activity">
      {/* KIN-186: the "Activity" tab already names it on screen; the heading stays for the outline and focus moves. */}
      <h2 id="task-activity" ref={heading} tabIndex={-1} className="visually-hidden">
        {t("taskPage.activity")}
      </h2>
      {stale && <p className="card warn">{t("planDiscussion.refreshFailed")}</p>}
      <div role="log" aria-label={t("taskPage.activityLog")} className="timeline-log">
        <ol ref={list} className="timeline">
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
              <EventItem key={r.id} d={d} ev={r} />
            ),
          )}
        </ol>
      </div>
      {th ? (
        <div className="timeline-composer">
          {th.messages.length === 0 && th.canWrite && <p className="muted">{t("planDiscussion.empty")}</p>}
          <ThreadFooter taskId={d.task.id} th={th} canManage={d.canManage} />
        </div>
      ) : (
        (chatState ?? <p className="muted">{t("taskPage.chatAfterPlan")}</p>)
      )}
    </section>
  );
}

function dayLabel(iso: string, lng: string, today: string, yesterday: string): string {
  const key = dayKey(iso);
  const now = new Date();
  if (key === dayKey(now.toISOString())) return today;
  if (key === dayKey(new Date(now.getTime() - 86_400_000).toISOString())) return yesterday;
  return new Intl.DateTimeFormat(lng, { dateStyle: "long" }).format(new Date(iso));
}

/**
 * A notification link (/tasks/<id>#chat, KIN-145): once the timeline is ready, scroll to the latest chat message and
 * focus it (the activity heading when there is none yet). Only once; later polls never move focus.
 */
function useFocusChat(list: RefObject<HTMLOListElement | null>, heading: RefObject<HTMLHeadingElement | null>, ready: boolean) {
  const toChat = useLocation().hash === taskChatHash;
  const done = useRef(false);
  useEffect(() => {
    if (!toChat || !ready || done.current) return;
    done.current = true;
    if (document.activeElement?.matches("input, textarea, select, [contenteditable='true']")) return;
    const msgs = list.current?.querySelectorAll<HTMLElement>(":scope > li.discussion-msg");
    const target = msgs?.[msgs.length - 1] ?? heading.current;
    if (!target) return;
    if (!target.hasAttribute("tabindex")) target.setAttribute("tabindex", "-1");
    target.scrollIntoView?.({ block: "center" });
    target.focus({ preventScroll: true });
  }, [toChat, ready, list, heading]);
}

function EventItem({ d, ev }: { d: TaskDetail; ev: Exclude<TimelineEvent, { kind: "message" }> }) {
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
          {t("taskPage.ev_planning")} <Badge>{t(`tasks.planning_${d.planning!.state}`)}</Badge>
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
          <Link to={`/approvals/${encodeURIComponent(a.id)}`}>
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
      body = <AttemptEvent taskId={taskId} ev={ev} />;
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
          {p.url && p.number ? <a href={p.url} target="_blank" rel="noreferrer">#{p.number}</a> : p.number ? `#${p.number}` : null}{" "}
          {p.state === "failed" ? <Badge tone="danger">{t("taskPage.prNotOpened")}</Badge> : <PrBadges p={p} />}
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

function AttemptEvent({ taskId, ev }: { taskId: string; ev: Extract<TimelineEvent, { kind: "attempt" }> }) {
  const { t } = useTranslation();
  const { step: s, attempt: a } = ev;
  const [logOpen, setLogOpen] = useState(false);
  const [wsOpen, setWsOpen] = useState(false);
  const live = a.state === "RUNNING" || a.state === "UNKNOWN";
  const verdict = s.review?.verdict?.attempt === a.number ? s.review.verdict : null;
  const role = a.role === "reviewer"
    ? t("taskPage.reviewRound", { n: (a.round ?? 0) + 1 })
    : a.role === "publisher" ? t("tasks.rolePublisher") : null;
  return (
    <>
      <p>
        {t("taskPage.ev_attempt", { step: s.title, n: a.number })}
        {role && <span className="muted"> · {role}</span>}
        {/* The publisher's agent is its own git push: the role already says it (KIN-202). */}
        {a.agent && a.role !== "publisher" && <span className="muted"> · {agentLabel(t, a.agent)}</span>}{" "}
        <AttemptStateBadge state={a.state} />
        {verdict && (
          <>
            {" "}
            <Badge tone={verdict.verdict === "approve" ? "success" : "warning"}>
              {verdict.verdict === "approve" ? t("taskPage.reviewApproved") : t("taskPage.reviewChanges")}
            </Badge>
          </>
        )}
      </p>
      {a.error && <p className="field-error">{a.error}</p>}
      <details className="attempt-details" onToggle={(e) => setLogOpen(e.currentTarget.open)}>
        <summary>{t("taskPage.logOf", { n: a.number })}</summary>
        {logOpen && <AttemptLog taskId={taskId} stepId={s.id} fence={a.fence} number={a.number} live={live} />}
      </details>
      <details className="attempt-details" onToggle={(e) => setWsOpen(e.currentTarget.open)}>
        <summary>{t("tasks.wsShow", { n: a.number })}</summary>
        {wsOpen && <AttemptWorkspace taskId={taskId} stepId={s.id} fence={a.fence} number={a.number} live={live} />}
      </details>
    </>
  );
}
