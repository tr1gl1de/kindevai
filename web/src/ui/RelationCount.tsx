import { useTranslation } from "react-i18next";
import { Icon } from "./Icon";
import { relationsIcon } from "./icons";

/**
 * How many tasks one is linked with, for a row of a list (KIN-689): an icon and a number; the kinds are in
 * its words. The props are the API's `relations` of a card or a task as they come: `<RelationCount {...card.relations} />`.
 */
export function RelationCount({ parent = false, blockedBy = 0, blocks = 0, subtasks }: {
  parent?: boolean;
  blockedBy?: number;
  blocks?: number;
  subtasks?: { done: number; total: number };
}) {
  const { t } = useTranslation();
  const count = Number(parent) + blockedBy + blocks + (subtasks?.total ?? 0);
  if (count === 0) return null;
  const kinds = [
    parent && t("ui.relations.count_parent"),
    blockedBy > 0 && t("ui.relations.count_blockedBy", { n: blockedBy }),
    blocks > 0 && t("ui.relations.count_blocks", { n: blocks }),
    subtasks && subtasks.total > 0 && t("ui.relations.count_subtasks", subtasks),
  ].filter(Boolean);
  const words = t("ui.relations.count", { kinds: kinds.join(", ") });
  return (
    <span className="relation-count" title={words}>
      <Icon of={relationsIcon} size={14} />
      <span aria-hidden="true">{count}</span>
      <span className="visually-hidden">{words}</span>
    </span>
  );
}
