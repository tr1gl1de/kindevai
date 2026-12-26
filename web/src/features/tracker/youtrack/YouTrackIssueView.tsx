import { useTranslation } from "react-i18next";
import type { YouTrackIssue, YouTrackIssueDetail, YouTrackIssuePage } from "../../../api/types";
import { Badge } from "../../../ui/Badge";
import { Button } from "../../../ui/Button";
import { Card, Section } from "../../../ui/Card";
import { useMe } from "../../identity/api";
import { DescriptionList } from "../../../ui/DescriptionList";
import { errorMessage } from "../../../ui/errors";
import { ExternalLink } from "../../../ui/ExternalLink";
import { ErrorState, FormAlert } from "../../../ui/feedback";
import { formatBytes } from "../../../ui/format";
import { RelationTree, type RelationNode } from "../../../ui/RelationTree";
import { RelativeTime } from "../../../ui/RelativeTime";
import { Skeleton } from "../../../ui/Skeleton";
import { Tag } from "../../../ui/Tag";
import { Markdown } from "../../../ui/Markdown";
import { useReadAgain } from "./api";
import { issueHref } from "./model";
import { RunAgent } from "./RunAgent";
import "../styles";

/** YouTrack's link kind is the shown issue's own role; the tree names what the other one is to it. */
const PLACE = { parent: "subtasks", subtask: "parent", blocked_by: "blockedBy", blocks: "blocks", relates: "related" } as const;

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
      {detail && <Rest projectId={projectId} issue={issue} detail={detail} href={page.href} />}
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

/**
 * The issue among the issues YouTrack says it is linked with (ui/RelationTree); only what the answer holds, nothing is
 * read to fill it in. The kinds are the panel's; a relation that has none keeps YouTrack's own word beside its title.
 */
function IssueRelations({ projectId, issue, links }: { projectId: string; issue: YouTrackIssue; links: YouTrackIssueDetail["links"] }) {
  const { t } = useTranslation();
  const tree: Record<"parent" | "blockedBy" | "blocks" | "subtasks" | "related", Map<string, RelationNode>> =
    { parent: new Map(), blockedBy: new Map(), blocks: new Map(), subtasks: new Map(), related: new Map() };
  for (const l of links) {
    const kind = Object.hasOwn(PLACE, l.kind) ? PLACE[l.kind] : "related";
    const word = kind === "related" && l.relation.toLowerCase() !== "relates to" ? l.relation : "";
    // Two relations with one issue of one kind are one row.
    const before = tree[kind].get(l.issueId);
    if (before) {
      if (word) before.title = [before.title, word].filter(Boolean).join(" · ");
      continue;
    }
    tree[kind].set(l.issueId, {
      id: l.issueId,
      title: [l.summary, word].filter(Boolean).join(" · "),
      ...(l.here ? { to: issueHref(projectId, l.issueId) } : { href: l.href }),
      tone: l.resolved ? "success" : "neutral",
      state: t(l.resolved ? "youtrackIssues.resolved" : "issue.linkOpen"),
    });
  }
  const [parent, ...more] = tree.parent.values();
  return (
    <RelationTree
      self={{ id: issue.id, title: issue.summary }}
      parent={parent}
      blockedBy={[...tree.blockedBy.values()]}
      blocks={[...tree.blocks.values()]}
      subtasks={[...tree.subtasks.values()]}
      related={[...tree.related.values(), ...more]}
    />
  );
}

function Rest({ projectId, issue, detail, href }: { projectId: string; issue: YouTrackIssue; detail: YouTrackIssueDetail; href: string }) {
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
          <IssueRelations projectId={projectId} issue={issue} links={detail.links} />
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
