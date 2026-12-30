import type { TFunction } from "i18next";
import type { IssueLink, IssueLinkKind } from "../../../api/types";
import type { RelationNode } from "../../../ui/RelationTree";
import { relationOf } from "../../tasks/relationKind";

/**
 * A local card's links as ui/RelationTree takes them (the card's page and the task's, KIN-690), with the API's kind of
 * each node for who removes one. A card has one parent; were there ever more, none is dropped.
 */
export function linkTree(t: TFunction, links: readonly IssueLink[]) {
  const by: Record<ReturnType<typeof relationOf>, RelationNode[]> = { parent: [], blockedBy: [], blocks: [], subtasks: [], related: [] };
  const kinds = new Map<RelationNode, IssueLinkKind>();
  for (const { kind, issue: o } of links) {
    const node: RelationNode = {
      id: o.key,
      title: o.title,
      to: `/issues/${encodeURIComponent(o.key)}`,
      tone: o.done ? "success" : "neutral",
      state: t(o.done ? "issue.linkDone" : "issue.linkOpen"),
    };
    kinds.set(node, kind);
    by[relationOf(kind)].push(node);
  }
  const [parent, ...more] = by.parent;
  return { tree: { ...by, parent, related: [...by.related, ...more] }, kinds };
}
