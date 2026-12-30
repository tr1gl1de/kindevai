import { useTranslation } from "react-i18next";
import type { YouTrackIssue, YouTrackIssueDetail } from "../../../api/types";
import { RelationTree, type RelationKind, type RelationNode } from "../../../ui/RelationTree";
import { relationOf } from "../../tasks/relationKind";
import { issueHref } from "./model";

/**
 * The issue among the issues YouTrack says it is linked with (ui/RelationTree); only what the answer holds, nothing is
 * read to fill it in. The kinds are the panel's; a related one keeps YouTrack's own word before its title.
 */
export function IssueRelations({ projectId, issue, links }: { projectId: string; issue: YouTrackIssue; links: YouTrackIssueDetail["links"] }) {
  const { t } = useTranslation();
  const tree: Record<RelationKind, Map<string, RelationNode>> =
    { parent: new Map(), blockedBy: new Map(), blocks: new Map(), subtasks: new Map(), related: new Map() };
  // Two relations with one issue in one place are one row, with both words.
  const rows = new Map<string, { kind: RelationKind; words: string[]; link: (typeof links)[number] }>();
  for (const l of links) {
    const kind = relationOf(l.kind);
    const key = `${kind} ${l.issueId}`;
    const row = rows.get(key) ?? { kind, words: [], link: l };
    // "Related" says nothing of how: YouTrack's word does, and it leads, where a cut title keeps it.
    if (kind === "related" && !row.words.includes(l.relation)) row.words.push(l.relation);
    rows.set(key, row);
  }
  for (const { kind, words, link: l } of rows.values()) {
    tree[kind].set(l.issueId, {
      id: l.issueId,
      title: [...words, l.summary].filter(Boolean).join(" · "),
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
