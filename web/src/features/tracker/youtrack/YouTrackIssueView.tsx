import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { YouTrackIssueDetail, YouTrackIssuePage } from "../../../api/types";
import { Badge } from "../../../ui/Badge";
import { Button } from "../../../ui/Button";
import { Card, Section } from "../../../ui/Card";
import { useMe } from "../../identity/api";
import { DescriptionList } from "../../../ui/DescriptionList";
import { errorMessage } from "../../../ui/errors";
import { ExternalLink } from "../../../ui/ExternalLink";
import { ErrorState, FormAlert } from "../../../ui/feedback";
import { formatBytes } from "../../../ui/format";
import { RelativeTime } from "../../../ui/RelativeTime";
import { Skeleton } from "../../../ui/Skeleton";
import { Tag } from "../../../ui/Tag";
import { Markdown } from "../../../ui/Markdown";
import { useReadAgain } from "./api";
import { issueHref } from "./model";
import { RunAgent } from "./RunAgent";
import "../styles";

/**
 * An issue of the project's YouTrack: what the panel knows at once, the rest when YouTrack has answered, and the agent
 * beside it. Read only: the issue is changed in YouTrack. Every text is untrusted: Markdown without HTML and images.
 */
export function YouTrackIssueView({ projectId, page }: { projectId: string; page: YouTrackIssuePage }) {
  const { t } = useTranslation();
  const { issue, detail } = page;
  return (
    <div className="issue-layout">
      <Card
        className="issue-text"
        title={t("issue.description")}
        flat
      >
        {detail ? (
          <>
            {detail.description.trim() ? <Markdown breaks text={detail.description} /> : <p className="muted">{t("issue.noDescription")}</p>}
            {detail.descriptionCut && <p className="muted small">{t("youtrackIssues.textCut")}</p>}
          </>
        ) : page.loading ? (
          <div aria-busy="true">
            <p className="muted small">{t("youtrackIssues.detailReading")}</p>
            <Skeleton variant="text" />
          </div>
        ) : null}
        <ReadAt projectId={projectId} page={page} />
      </Card>
      <div className="issue-side">
        <RunAgent projectId={projectId} issue={issue} />
        <Card title={t("issue.details")} flat>
          <DescriptionList
            items={[
              { label: t("youtrackIssues.state"), value: issue.state || "—" },
              { label: t("board.priority"), value: issue.priority || "—" },
              { label: t("board.assignee"), value: issue.assigneeName || issue.assigneeLogin || t("board.unassigned") },
              ...(detail?.reporter ? [{ label: t("youtrackIssues.reporter"), value: detail.reporter }] : []),
              { label: t("youtrackIssues.colUpdated"), value: <RelativeTime iso={issue.updatedAt} /> },
              ...(issue.tags.length > 0
                ? [{ label: t("youtrackIssues.tags"), value: <span className="tags">{issue.tags.map((tag) => <Tag key={tag}>{tag}</Tag>)}</span> }]
                : []),
            ]}
          />
        </Card>
      </div>
      {detail && <Rest projectId={projectId} detail={detail} href={page.href} />}
    </div>
  );
}

/** When the texts were read, or why they were not. */
function ReadAt({ projectId, page }: { projectId: string; page: YouTrackIssuePage }) {
  const { t } = useTranslation();
  const again = useReadAgain(projectId, page.issue.id);
  if (page.problem) {
    return (
      <>
        <ErrorState
          title={t(page.detail ? "youtrackIssues.detailOld" : "youtrackIssues.detailFailed")}
          message={t(`youtrackIssues.detail_${page.problem}`)}
          onRetry={page.problem === "issue_missing" ? undefined : () => again.mutate()}
          retrying={again.isPending ? t("youtrackIssues.refreshing") : undefined}
        />
        {again.isError && <FormAlert message={errorMessage(t, again.error)} />}
      </>
    );
  }
  if (!page.readAt) return null;
  return (
    <div className="row youtrack-status-line youtrack-read-at">
      <span className="muted small">
        {t("youtrackIssues.detailReadAt")} <RelativeTime iso={page.readAt} />
      </span>
      <Button size="sm" variant="ghost" loading={page.loading || again.isPending} loadingText={t("youtrackIssues.refreshing")} onClick={() => again.mutate()}>
        {t("youtrackIssues.refresh")}
      </Button>
      {again.isError && <span className="muted small">{errorMessage(t, again.error)}</span>}
    </div>
  );
}

function Rest({ projectId, detail, href }: { projectId: string; detail: YouTrackIssueDetail; href: string }) {
  const { t, i18n } = useTranslation();
  const me = useMe(false).data;
  // KIN-643: what is only listed here folds, with how much there is in its row.
  const fold = (name: string, count: number) => ({
    rememberAs: me ? `youtrackIssue.${name}.${me.id}` : undefined,
    summary: t("overview.summaryTasks", { count }),
  });
  return (
    <div className="issue-rest">
      {detail.attachments.length > 0 && (
        <Section block title={t("youtrackIssues.attachments")} fold={fold("attachments", detail.attachments.length)}>
          <ul className="plain-list">
            {detail.attachments.map((a, n) => (
              <li key={`${n} ${a.name}`}>
                {a.name} <span className="muted small">{formatBytes(a.size, i18n.language)}</span>
              </li>
            ))}
          </ul>
          <p className="muted small">
            {t("youtrackIssues.attachmentsHint")}{" "}
            <ExternalLink href={href}>{t("youtrackIssues.open")}</ExternalLink>
          </p>
        </Section>
      )}
      {detail.links.length > 0 && (
        <Section block title={t("issue.links")} fold={fold("links", detail.links.length)}>
          <ul className="plain-list touch-links">
            {detail.links.map((l) => (
              <li key={`${l.relation} ${l.issueId}`}>
                <span className="muted">{l.relation}</span>{" "}
                {l.here ? (
                  <Link to={issueHref(projectId, l.issueId)}>
                    {l.issueId} {l.summary}
                  </Link>
                ) : (
                  <ExternalLink href={l.href}>
                    {l.issueId} {l.summary}
                  </ExternalLink>
                )}
                {l.resolved && <> <Badge tone="success">{t("youtrackIssues.resolved")}</Badge></>}
              </li>
            ))}
          </ul>
        </Section>
      )}
      <Card title={t("issue.comments")} className="issue-comments" flat>
        {detail.olderComments && (
          <p className="muted small">
            {t("youtrackIssues.olderComments")} <ExternalLink href={href}>{t("youtrackIssues.open")}</ExternalLink>
          </p>
        )}
        {detail.comments.length === 0 ? (
          <p className="muted">{t("issue.noComments")}</p>
        ) : (
          <ol className="plain-list">
            {detail.comments.map((c, n) => (
              <li key={`${n} ${c.at}`} className="issue-comment">
                <p className="row issue-comment-head">
                  <strong>{c.author || t("issue.someone")}</strong>
                  <span className="muted small">
                    <RelativeTime iso={c.at} />
                  </span>
                  {c.restricted && <Badge>{t("youtrackIssues.restricted")}</Badge>}
                </p>
                <Markdown breaks text={c.text} />
                {c.cut && <p className="muted small">{t("youtrackIssues.textCut")}</p>}
              </li>
            ))}
          </ol>
        )}
      </Card>
    </div>
  );
}
