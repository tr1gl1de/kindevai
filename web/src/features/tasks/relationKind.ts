import type { IssueLinkKind } from "../../api/types";
import type { RelationKind } from "../../ui/RelationTree";

/** The API's link kind is the shown task's own role; the tree names what the other one is to it (ui/RelationTree). */
const PLACE: Record<IssueLinkKind, RelationKind> = {
  parent: "subtasks",
  subtask: "parent",
  blocked_by: "blockedBy",
  blocks: "blocks",
  relates: "related",
};

/** A kind a newer server knows and this screen does not is still a link. */
export const relationOf = (kind: string): RelationKind => (Object.hasOwn(PLACE, kind) ? PLACE[kind as IssueLinkKind] : "related");
