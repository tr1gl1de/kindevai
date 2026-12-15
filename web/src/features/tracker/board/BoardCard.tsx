import type { TFunction } from "i18next";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Board, BoardColumn, IssueCard, IssuePriority, QueueItem } from "../../../api/types";
import { Tag } from "../../../ui/Tag";
import { formatDuration } from "../../../ui/format";
import { cardBlockerLine } from "../../blockers/who";
import { TaskStateBadge } from "../../tasks/badges";
import { hasDefaultName } from "./model";
import { workLine } from "./work";
import { Avatar } from "../../../ui/Avatar";
import { Icon } from "../../../ui/Icon";
import { agentIcon, blockedIcon, priorityCriticalIcon, priorityHighIcon, priorityLowIcon } from "../../../ui/icons";

/** A column's name: the default ones (stored in English) in the user's language, renamed ones as written. */
export function columnTitle(t: TFunction, c: Pick<BoardColumn, "name" | "category" | "foreign">): string {
  return !c.foreign && hasDefaultName(c) ? t(`board.column_${c.category}`) : c.name;
}

/** Only #rrggbb from the label reaches a style attribute (label colours are user input). */
export const safeColor = (c: string) => (/^#[0-9a-f]{6}$/i.test(c) ? c : undefined);

/**
 * What a card shows on the board: key, priority (not "normal"), title, blocker strip, what waits for it, labels, the
 * agent task's state with the agent and its place in the queue,
 * estimate and assignee. Text only — card fields are untrusted input. Everything coloured also has text.
 */
export function BoardCardBody({ card, boardLabels, work, refused, link, href, actions }: {
  card: IssueCard;
  boardLabels: Board["labels"];
  /** The queue's items of the card's task (KIN-278). */
  work?: QueueItem[];
  /** Why the server refused the card's last move (KIN-278). */
  refused?: string;
  /** The title opens the card's page (not on the drag overlay). */
  link?: boolean;
  /** The card's page; a card of the built-in board by default. */
  href?: string;
  actions?: ReactNode;
}) {
  const { t, i18n } = useTranslation();
  const labels = card.labelIds.map((id) => boardLabels.find((l) => l.id === id)).filter((l) => l !== undefined);
  // KIN-247: what holds the card and who unblocks it; the links and the note alone when the API names no blocker.
  const blocked = cardBlockerLine(t, card.blockers, card.blockedNote) || (card.blockedBy?.length
    ? t("board.blockedBy", { keys: card.blockedBy.join(", ") })
    : card.blockedNote
      ? t("board.blockedNote", { note: card.blockedNote })
      : "");
  const agentWork = workLine(t, work, !!blocked || !!card.task?.blockReason);
  return (
    <>
      <div className="board-card-top">
        <span className="board-card-ids">
          <span className="board-card-key">{card.key}</span>
          {card.priority !== "normal" && <Priority priority={card.priority} name={card.priorityName} />}
        </span>
        {actions}
      </div>
      <h3 className="board-card-title">
        {link ? (
          // Not draggable itself: the browser's own link drag would take over the card's.
          <Link to={href ?? `/issues/${encodeURIComponent(card.key)}`} className="board-card-open" draggable={false}>
            {card.title}
          </Link>
        ) : (
          card.title
        )}
      </h3>
      {(refused ?? card.moveRefused) && <p className="board-card-refused">{refused ?? card.moveRefused}</p>}
      {card.moving && <p className="muted small">{card.moving}</p>}
      {blocked && (
        <p className="board-card-blocked">
          <Icon of={blockedIcon} size={14} />
          <span>{blocked}</span>
        </p>
      )}
      {card.blocks && <p className="board-card-blocks">{blocksLine(t, card.blocks)}</p>}
      {labels.length > 0 && (
        <ul className="plain-list tags board-card-labels" aria-label={t("board.labels")}>
          {labels.map((l) => (
            <li key={l.id}>
              <Tag color={safeColor(l.color)}>{l.name}</Tag>
            </li>
          ))}
        </ul>
      )}
      {(card.task || card.estimateMinutes !== undefined || card.assignee) && (
        <div className="board-card-meta">
          {card.task && (
            <span className="board-card-task">
              <span className="visually-hidden">{t("board.agentTask")}: </span>
              <TaskStateBadge state={card.task.state} />
              {card.task.blockReason && <span className="muted small">{t(`tasks.block_${card.task.blockReason}`)}</span>}
              {agentWork && <span>{agentWork}</span>}
            </span>
          )}
          {card.estimateMinutes !== undefined && (
            <span className="board-card-estimate">{t("board.estimate", { duration: formatDuration(card.estimateMinutes * 60_000, i18n.language) })}</span>
          )}
          {card.assignee && <Assignee card={card} />}
        </div>
      )}
    </>
  );
}

const MAX_KEYS = 3;

/** The cards that wait for this one; the first few by name. */
function blocksLine(t: TFunction, keys: string[]): string {
  const rest = keys.length - MAX_KEYS;
  const named = keys.slice(0, MAX_KEYS).join(", ");
  return rest > 0 ? t("board.blocksMore", { keys: named, count: rest }) : t("board.blocks", { keys: named });
}

const PRIORITY_ICON = { critical: priorityCriticalIcon, high: priorityHighIcon, low: priorityLowIcon };

function Priority({ priority, name }: { priority: IssuePriority; name?: string }) {
  const { t } = useTranslation();
  return (
    <span className="board-priority" data-priority={priority}>
      {priority !== "normal" && <Icon of={PRIORITY_ICON[priority]} size={14} />}
      {name ?? t(`board.priority_${priority}`)}
    </span>
  );
}

function Assignee({ card }: { card: IssueCard }) {
  const { t } = useTranslation();
  const agent = card.assignee === "agent";
  const name = agent ? t("board.agent") : card.assigneeName || "?";
  const text = agent ? t("board.assignedToAgent") : t("board.assignedTo", { name });
  return (
    <span className="board-assignee" title={text}>
      <Avatar name={name} size="sm" accent={agent}>
        {agent && <Icon of={agentIcon} size={16} />}
      </Avatar>
      <span className="visually-hidden">{text}</span>
    </span>
  );
}
