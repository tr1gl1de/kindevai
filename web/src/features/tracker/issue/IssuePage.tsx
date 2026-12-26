import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate, useParams } from "react-router";
import { isApiError } from "../../../api/client";
import type { IssueDetail, Me } from "../../../api/types";
import { Badge } from "../../../ui/Badge";
import { ConfirmDialog } from "../../../ui/ConfirmDialog";
import { errorMessage } from "../../../ui/errors";
import { ErrorState, FormAlert, PageError, PageSkeleton } from "../../../ui/feedback";
import { PageHeader } from "../../../ui/PageHeader";
import { Skeleton } from "../../../ui/Skeleton";
import { useNotify } from "../../../ui/notify";
import { StageTrack } from "../../../ui/StageTrack";
import { RelativeTime } from "../../../ui/RelativeTime";
import { UnsavedChangesGuard } from "../../../ui/unsaved";
import { CardAttachments } from "../../cardAttachments/CardAttachments";
import { useIssueBlockers } from "../../blockers/api";
import { TaskStateBadge } from "../../tasks/badges";
import { ArchiveNotice } from "../ArchiveNotice";
import { rememberBoard } from "../board/lastBoard";
import { AgentPanel } from "./AgentPanel";
import { useTrackerSettings } from "../settings/api";
import { useDeleteIssue, useIssuePage } from "./api";
import { Comments } from "./Comments";
import { Details } from "./Details";
import { History } from "./History";
import { IssueText } from "./IssueText";
import { Links } from "./Links";
import { isArchived } from "./model";
import { stageOf } from "../../tasks/stage";
import "../styles";

// KIN-246: a card of the local tracker, /issues/:key (RFC KB KIN-A-34 §6).

export function IssuePage({ me }: { me: Me }) {
  const { key = "" } = useParams();
  const issueKey = key.toUpperCase();
  // A link to another card opens a new page: drafts, dialogs and the heading's focus start over.
  return (
    <UnsavedChangesGuard key={issueKey}>
      <LoadedIssue issueKey={issueKey} me={me} />
    </UnsavedChangesGuard>
  );
}

function LoadedIssue({ issueKey, me }: { issueKey: string; me: Me }) {
  const { t } = useTranslation();
  const issue = useIssuePage(issueKey);
  const board = { to: "/board", label: t("issue.back"), className: "tap-link" };
  if (issue.isPending) return <PageSkeleton back={board} title={issueKey} />;
  // A failed poll keeps the card on screen with everything typed into it; only a card that is gone is replaced.
  if (isApiError(issue.error, "not_found")) return <PageError title={issueKey} back={board} message={t("issue.notFound")} />;
  if (!issue.data) return <PageError title={issueKey} back={board} message={errorMessage(t, issue.error)} onRetry={() => void issue.refetch()} />;
  return (
    <IssueView
      issue={issue.data}
      me={me}
      stale={issue.isError && <ErrorState message={errorMessage(t, issue.error)} onRetry={() => void issue.refetch()} />}
    />
  );
}

function IssueView({ issue, me, stale }: { issue: IssueDetail; me: Me; stale: React.ReactNode }) {
  const { t } = useTranslation();
  const settings = useTrackerSettings(issue.projectId);
  const archived = isArchived(issue);
  // /board, where Telegram's Back button leads from a card opened by a link, is then this card's board (KIN-249).
  useEffect(() => rememberBoard(issue.projectId), [issue.projectId]);
  return (
    <article className="issue-page">
      <IssueHead issue={issue} />
      {stale}
      {archived && <ArchiveNotice what="card" projectId={issue.projectId} youtrack={issue.youtrackProject} />}
      <div className="issue-layout">
        <IssueText issue={issue} me={me.id} />
        <div className="issue-side">
          <AgentPanel issue={issue} isOwner={me.role === "owner"} />
          {settings.data ? (
            <Details issue={issue} settings={settings.data} me={me} />
          ) : settings.isError ? (
            <ErrorState message={errorMessage(t, settings.error)} onRetry={() => void settings.refetch()} />
          ) : (
            <Skeleton variant="card" lines={6} />
          )}
        </div>
        <div className="issue-rest">
          <CardAttachments issueKey={issue.key} headingLevel={2} />
          <Links issue={issue} />
          <Comments issue={issue} me={me} />
          <History issue={issue} columns={settings.data?.columns ?? []} />
        </div>
      </div>
    </article>
  );
}

/**
 * The card's name, the state of its agent's task, whether other cards hold it, and in "…" what is done once. Running the
 * agent stays in its panel, next to the reason why it may not start.
 */
function IssueHead({ issue }: { issue: IssueDetail }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const notify = useNotify();
  const del = useDeleteIssue(issue);
  // The same read as the agent's panel: the two say one state.
  const held = useIssueBlockers(issue.key, !isArchived(issue)).data?.blockers.filter((b) => b.taskId === issue.task?.id);
  const [open, setOpen] = useState(false);
  const [error, setError] = useState<string>();
  const stage = issue.task && stageOf(issue.task, held);
  return (
    <>
      <PageHeader
        back={{ to: `/projects/${encodeURIComponent(issue.projectId)}/board`, label: t("issue.back"), className: "tap-link" }}
        title={
          <>
            <span className="issue-key">{issue.key}</span> {issue.title}
          </>
        }
        status={
          <>
            {issue.task && <TaskStateBadge state={issue.task.state} reason={issue.task.blockReason} holds={held} />}
            {!!issue.blockedBy?.length && issue.task?.state !== "BLOCKED" && <Badge tone="warning">{t("issue.blockedState")}</Badge>}
          </>
        }
        menu={{
          label: t("issue.more", { key: issue.key }),
          items: issue.canManage ? [{ id: "delete", label: t("issue.delete"), danger: true, onSelect: () => setOpen(true) }] : [],
        }}
      />
      <p className="issue-meta muted small">
        {issue.createdByName ? t("issue.meta", { name: issue.createdByName }) : t("issue.metaUnknown")}
        {" · "}
        <RelativeTime iso={issue.createdAt} />
      </p>
      {stage && <StageTrack at={stage} />}
      {open && (
        <ConfirmDialog
          title={t("issue.deleteTitle", { key: issue.key })}
          text={t("issue.deleteText", { title: issue.title })}
          confirmLabel={t("issue.delete")}
          cancelLabel={t("issue.deleteKeep")}
          busy={del.isPending}
          onCancel={() => {
            setOpen(false);
            setError(undefined);
          }}
          onConfirm={() => {
            setError(undefined);
            del.mutate(undefined, {
              onSuccess: () => {
                notify(t("issue.deleteDone", { key: issue.key }));
                void navigate(`/projects/${encodeURIComponent(issue.projectId)}/board`, { replace: true });
              },
              onError: (e) =>
                setError(
                  isApiError(e, "active_task") ? t("issue.deleteActive") : isApiError(e, "conflict") ? t("issue.deleteConflict") : errorMessage(t, e),
                ),
            });
          }}
        >
          {error && <FormAlert message={error} />}
        </ConfirmDialog>
      )}
    </>
  );
}
