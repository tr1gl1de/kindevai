import type { TFunction } from "i18next";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Board, BoardColumn, IssueCard, IssuePriority } from "../../../api/types";
import { formatDuration } from "../../../ui/format";
import { cardBlockerLine } from "../../blockers/who";
import { TaskStateBadge } from "../../tasks/badges";
import { hasDefaultName } from "./model";

/** A column's name: the default ones (stored in English) in the user's language, renamed ones as written. */
export function columnTitle(t: TFunction, c: Pick<BoardColumn, "name" | "category">): string {
  return hasDefaultName(c) ? t(`board.column_${c.category}`) : c.name;
}

/** Only #rrggbb from the label reaches a style attribute (label colours are user input). */
export const safeColor = (c: string) => (/^#[0-9a-f]{6}$/i.test(c) ? c : undefined);

/** "anna.k" -> "AK", "owner" -> "OW". */
function initials(name: string): string {
  const words = name.split(/[^\p{L}\p{N}]+/u).filter(Boolean);
  const text = words.length > 1 ? words[0]!.charAt(0) + words[1]!.charAt(0) : (words[0] ?? "").slice(0, 2);
  return text.toUpperCase() || "?";
}

/**
 * What a card shows on the board: key, priority (not "normal"), title, blocker strip, labels, the agent task's state,
 * estimate and assignee. Text only — card fields are untrusted input. Everything coloured also has text.
 */
export function BoardCardBody({ card, board, link, actions }: {
  card: IssueCard;
  board: Board;
  /** The title opens the card's page (not on the drag overlay). */
  link?: boolean;
  actions?: ReactNode;
}) {
  const { t, i18n } = useTranslation();
  const labels = card.labelIds.map((id) => board.labels.find((l) => l.id === id)).filter((l) => l !== undefined);
  // KIN-247: what holds the card and who unblocks it; the links and the note alone when the API names no blocker.
  const blocked = cardBlockerLine(t, card.blockers, card.blockedNote) || (card.blockedBy?.length
    ? t("board.blockedBy", { keys: card.blockedBy.join(", ") })
    : card.blockedNote
      ? t("board.blockedNote", { note: card.blockedNote })
      : "");
  return (
    <>
      <div className="board-card-top">
        <span className="board-card-ids">
          <span className="board-card-key">{card.key}</span>
          {card.priority !== "normal" && <Priority priority={card.priority} />}
        </span>
        {actions}
      </div>
      <h3 className="board-card-title">
        {link ? (
          // Not draggable itself: the browser's own link drag would take over the card's.
          <Link to={`/issues/${encodeURIComponent(card.key)}`} className="board-card-open" draggable={false}>
            {card.title}
          </Link>
        ) : (
          card.title
        )}
      </h3>
      {blocked && (
        <p className="board-card-blocked">
          <BlockIcon />
          <span>{blocked}</span>
        </p>
      )}
      {labels.length > 0 && (
        <ul className="board-card-labels" aria-label={t("board.labels")}>
          {labels.map((l) => (
            <li key={l.id}>
              <span className="board-label-dot" style={{ background: safeColor(l.color) }} aria-hidden="true" />
              {l.name}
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

function Priority({ priority }: { priority: IssuePriority }) {
  const { t } = useTranslation();
  return (
    <span className="board-priority" data-priority={priority}>
      <svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true" fill="none" stroke="currentColor" strokeWidth="2">
        {priority === "low" ? <path d="m4 6 4 4 4-4" /> : priority === "critical" ? <path d="m4 9 4-4 4 4M4 13l4-4 4 4" /> : <path d="m4 10 4-4 4 4" />}
      </svg>
      {t(`board.priority_${priority}`)}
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
      <span className="board-avatar" data-agent={agent || undefined} aria-hidden="true">
        {agent ? <AgentIcon /> : initials(name)}
      </span>
      <span className="visually-hidden">{text}</span>
    </span>
  );
}

const AgentIcon = () => (
  <svg viewBox="0 0 20 20" width="16" height="16" fill="currentColor" aria-hidden="true">
    <path d="M10 2.5 11.6 7.4 16.5 9 11.6 10.6 10 15.5 8.4 10.6 3.5 9 8.4 7.4z" />
    <circle cx="15.5" cy="15.5" r="1.5" />
  </svg>
);

const BlockIcon = () => (
  <svg viewBox="0 0 16 16" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="1.75" aria-hidden="true">
    <circle cx="8" cy="8" r="6" />
    <path d="m3.8 12.2 8.4-8.4" />
  </svg>
);
