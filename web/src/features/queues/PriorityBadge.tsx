import { useTranslation } from "react-i18next";
import type { IssuePriority } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { priorityCriticalIcon, priorityHighIcon, priorityLowIcon } from "../../ui/icons";
import { shownPriority } from "./model";

/** The signs of the board's cards. */
const SIGN = { critical: priorityCriticalIcon, high: priorityHighIcon, low: priorityLowIcon };

/** A card's priority with the board's names; nothing for normal (or no card), which is what everything else is. Plain
 * words with its sign: a priority asks nothing of anyone (one tinted badge per object, calm-ui.md). */
export function PriorityBadge({ priority }: { priority?: IssuePriority }) {
  const { t } = useTranslation();
  const shown = shownPriority(priority);
  if (!shown) return null;
  return (
    <Badge icon={SIGN[shown]}>
      <span className="visually-hidden">{t("board.priority")}: </span>
      {t(`board.priority_${shown}`)}
    </Badge>
  );
}
