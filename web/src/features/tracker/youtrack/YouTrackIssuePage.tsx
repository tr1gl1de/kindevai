import { useEffect } from "react";
import { useTranslation } from "react-i18next";
import { useParams } from "react-router";
import { isApiError } from "../../../api/client";
import { Badge } from "../../../ui/Badge";
import { EmptyState, PageSkeleton } from "../../../ui/feedback";
import { ExternalLink } from "../../../ui/ExternalLink";
import { PageHeader } from "../../../ui/PageHeader";
import { RelativeTime } from "../../../ui/RelativeTime";
import { StageTrack } from "../../../ui/StageTrack";
import { useProject } from "../../projects/api";
import { NotFoundPage } from "../../projects/NotFoundPage";
import { TaskStateBadge } from "../../tasks/badges";
import { rememberBoard } from "../board/lastBoard";
import { stageOf } from "../../tasks/stage";
import { useYouTrackIssue } from "./api";
import { Refused } from "./YouTrackIssues";
import { YouTrackIssueView } from "./YouTrackIssueView";

/** /projects/:id/youtrack/:issue (KIN-380). */
export function YouTrackIssuePage() {
  const { t } = useTranslation();
  const { id = "", issue = "" } = useParams();
  const project = useProject(id);
  const page = useYouTrackIssue(id, issue);
  const back = { to: `/projects/${encodeURIComponent(id)}/board`, label: t("issue.back"), className: "tap-link" };
  useEffect(() => {
    if (page.isSuccess) rememberBoard(id);
  }, [page.isSuccess, id]);
  if (isApiError(project.error, "not_found")) return <NotFoundPage />;
  if (page.isPending) return <PageSkeleton back={back} title={issue} />;
  // Deleted in YouTrack while it was open here: the next answer does not have it any more.
  const gone = isApiError(page.error, "issue_not_found");
  if (gone || (page.isError && !page.data)) {
    return (
      <>
        <PageHeader back={back} title={issue} />
        {gone ? (
          <EmptyState title={t("youtrackIssues.gone", { key: issue })}>
            <p>{t("youtrackIssues.goneText")}</p>
          </EmptyState>
        ) : (
          <Refused projectId={id} error={page.error} onRetry={() => void page.refetch()} />
        )}
      </>
    );
  }
  const d = page.data!;
  const stage = d.issue.task && stageOf(d.issue.task, d.issue.blockers);
  return (
    <article className="issue-page">
      <PageHeader
        back={back}
        title={
          <>
            <span className="issue-key">{d.issue.id}</span> {d.issue.summary}
          </>
        }
        status={
          <>
            {d.issue.task && <TaskStateBadge state={d.issue.task.state} reason={d.issue.task.blockReason} holds={d.issue.blockers} />}
            {d.issue.restricted && <Badge tone="warning">{t("youtrackIssues.restrictedLong")}</Badge>}
          </>
        }
      />
      <p className="issue-meta muted small">
        {t("youtrackIssues.colUpdated")} <RelativeTime iso={d.issue.updatedAt} /> ·{" "}
        <ExternalLink href={d.href} className="tap-link">
          {t("youtrackIssues.open")}
        </ExternalLink>
      </p>
      {stage && <StageTrack at={stage} />}
      <YouTrackIssueView projectId={id} page={d} />
    </article>
  );
}
