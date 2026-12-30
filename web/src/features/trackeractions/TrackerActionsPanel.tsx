import { useTranslation } from "react-i18next";
import type { TrackerAction } from "../../api/types";
import { Badge, type Tone } from "../../ui/Badge";
import { Card } from "../../ui/Card";
import { ContextPanelContent } from "../../ui/ContextPanelSlot";
import { ExternalLink } from "../../ui/ExternalLink";
import { RelativeTime } from "../../ui/RelativeTime";
import { useTrackerActions } from "./api";
import "./trackeractions.css";

const WORKING = ["RUNNING", "VERIFYING", "BLOCKED"];
const TONES: Record<TrackerAction["status"], Tone> = { applied: "success", rejected: "danger", pending: "neutral" };
/** The reason codes the Control Plane writes; any other one is shown as "other". */
export const TRACKER_REASONS = [
  "kind", "issue_format", "other_project", "stage_required", "stage_format", "unexpected_stage", "commit_required", "commit_format",
  "text_required", "text_too_long", "duplicate", "unknown_field", "malformed", "too_large", "version", "too_many", "not_bound",
  "task_limit", "not_configured", "issue_not_found", "unauthorized", "unavailable", "close_not_mapped", "stage_not_allowed",
  "unchanged", "reopen_refused", "transition_unknown", "backward_refused", "repository_unknown", "github_unavailable",
  "commit_not_referencing_issue", "commit_not_on_branch", "awaiting_merge", "dead", "other",
] as const;
type Reason = (typeof TRACKER_REASONS)[number];
const KINDS = ["close", "stage", "comment", "report", "other"] as const;
type Kind = (typeof KINDS)[number];
const isReason = (r: string): r is Reason => (TRACKER_REASONS as readonly string[]).includes(r);
const isKind = (k: string): k is Kind => (KINDS as readonly string[]).includes(k);

/** The tracker actions of a task in the shell's context panel (after the page on phones and in Telegram). */
export function TaskTrackerActionsPanel({ taskId, state }: { taskId: string; state: string }) {
  return (
    <ContextPanelContent>
      <TrackerActionsPanel taskId={taskId} live={WORKING.includes(state)} />
    </ContextPanelContent>
  );
}

/**
 * KIN-487: what became of the tracker actions the agent asked for: applied, waiting for its commit to be merged, or
 * refused and why. The agent's words (issue, stage, commit, comment) are plain text; nothing here is markup. Hidden
 * while the agent has asked for nothing.
 */
export function TrackerActionsPanel({ taskId, live }: { taskId: string; live: boolean }) {
  const { t } = useTranslation();
  const q = useTrackerActions(taskId, live);
  // A side panel: it appears when there is something to show, and stays quiet while loading or when it cannot be read
  // (the task page has its own errors); the next poll or visit tries again.
  const list = q.data?.actions ?? [];
  if (list.length === 0) return null;
  return (
    <Card title={t("trackerActions.title")} className="tracker-actions" headingLevel={3} flat>
      <ul className="plain-list tracker-list">
        {list.map((a, i) => (
          <ActionRow key={`${a.createdAt}-${i}`} a={a} />
        ))}
      </ul>
    </Card>
  );
}

function ActionRow({ a }: { a: TrackerAction }) {
  const { t } = useTranslation();
  const kind: Kind = isKind(a.kind) ? a.kind : "other";
  const reason: Reason | "" = a.reason ? (isReason(a.reason) ? a.reason : "other") : "";
  const what = kind === "stage" && a.stage ? t("trackerActions.what_stage", { stage: a.stage }) : t(`trackerActions.what_${kind === "stage" ? "other" : kind}`);
  return (
    <li className={`tracker-row tracker-${a.status}`}>
      <div className="tracker-head">
        <span className="tracker-what">
          {what}
          {a.issue && <code className="tracker-issue">{a.issue}</code>}
        </span>
        {/* Waiting for a merge is the one pending action a person has to move on. */}
        <Badge tone={a.status === "pending" && a.reason === "awaiting_merge" ? "warning" : TONES[a.status]}>{t(`trackerActions.status_${a.status}`)}</Badge>
      </div>
      {reason && <p className="tracker-reason">{t(`trackerActions.reason_${reason}`)}</p>}
      {a.text && (
        <blockquote className="tracker-text">
          {a.text}
          {a.textCut && <span className="muted"> {t("trackerActions.cut")}</span>}
        </blockquote>
      )}
      <p className="tracker-meta muted small">
        {a.commit && (
          <>
            {a.commitUrl ? (
              <ExternalLink href={a.commitUrl} aria-label={t("trackerActions.commitLink", { commit: a.commit.slice(0, 7) })}>
                <code>{a.commit.slice(0, 7)}</code>
              </ExternalLink>
            ) : (
              <code>{a.commit.slice(0, 12)}</code>
            )}{" "}
          </>
        )}
        <RelativeTime iso={a.updatedAt} />
      </p>
    </li>
  );
}
