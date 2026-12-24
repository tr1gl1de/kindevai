import type { TFunction } from "i18next";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Board, BoardColumn, IssueCard, IssuePriority, QueueItem } from "../../../api/types";
import { Tag } from "../../../ui/Tag";
import { TechnicalDetails } from "../../../ui/TechnicalDetails";
import { formatDuration } from "../../../ui/format";
import { waitsFor, whatHolds } from "../../blockers/who";
import { TaskStateBadge } from "../../tasks/badges";
import { ownerState } from "../../tasks/ownerState";
import { hasDefaultName, needsPerson, personBlocker } from "./model";
import { workLine } from "./work";
import { BareButton } from "../../../ui/Button";
import { Avatar } from "../../../ui/Avatar";
import { Icon } from "../../../ui/Icon";
import { agentIcon, blockedIcon, closeIcon, inboxIcon, priorityCriticalIcon, priorityHighIcon, priorityLowIcon } from "../../../ui/icons";

/** A column's name: the default ones (stored in English) in the user's language, renamed ones as written. */
export function columnTitle(t: TFunction, c: Pick<BoardColumn, "name" | "category" | "foreign">): string {
  return !c.foreign && hasDefaultName(c) ? t(`board.column_${c.category}`) : c.name;
}

/** Only #rrggbb from the label reaches a style attribute (label colours are user input). */
export const safeColor = (c: string) => (/^#[0-9a-f]{6}$/i.test(c) ? c : undefined);

/**
 * What a card shows on the board: key, priority (not "normal"), title, what holds it, the agent task's state with the
 * agent and its place in the queue, the assignee; then, quietly, labels, estimate and the cards it blocks. Text only — card fields are untrusted input. Everything coloured also has text.
 */
export function BoardCardBody({ card, boardLabels, work, refused, mine, link, href, actions, onDismiss }: {
  card: IssueCard;
  boardLabels: Board["labels"];
  /** The queue's items of the card's task (KIN-278). */
  work?: QueueItem[];
  /** Why the server refused the card's last move (KIN-278). */
  refused?: string;
  /** The server says the caller may lift what a person has to settle (KIN-586). */
  mine?: boolean;
  /** The title opens the card's page (not on the drag overlay). */
  link?: boolean;
  /** The card's page; a card of the built-in board by default. */
  href?: string;
  actions?: ReactNode;
  /** Closes the note of the card's refused move (KIN-641). */
  onDismiss?: () => void;
}) {
  const { t, i18n } = useTranslation();
  const labels = card.labelIds.map((id) => boardLabels.find((l) => l.id === id)).filter((l) => l !== undefined);
  // KIN-586: what waits for a person leads the line; a wait nobody has to act on is told quietly.
  const waiting = personBlocker(card);
  const waits = needsPerson(card);
  const blockers = waiting ? [waiting, ...card.blockers!.filter((b) => b !== waiting)] : card.blockers;
  // KIN-247: what holds the card; the links and the note alone when the API names no blocker.
  const { lead, what } = whatHolds(t, blockers, card.blockedNote);
  const held = waiting ? t("blockers.cardWait", { who: waitsFor(t, waiting.who, !!mine), what }) : what;
  const blocked = held || (card.blockedBy?.length
    ? t("board.blockedBy", { keys: card.blockedBy.join(", ") })
    : card.blockedNote
      ? t("board.blockedNote", { note: card.blockedNote })
      : "");
  // KIN-586: a line about the task's own wait tells its state and its reason: neither is said twice. A link or a note is
  // about the card, so the task's reason stays beside it.
  const own = !!lead && lead.kind !== "dependency" && lead.kind !== "manual";
  const holds = blockers?.map((b) => ({ ...b, actionable: b === waiting ? !!mine : undefined }));
  const shown = card.task && ownerState(card.task.state, { reason: card.task.blockReason, holds }).state;
  const badge = !own || (shown !== "waiting" && shown !== "failed");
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
      {(refused ?? card.moveRefused) && (
        <div className="board-card-refused">
          <div className="board-card-refused-line">
            <p>{refused ?? card.moveRefused}</p>
            {!refused && onDismiss && (
              <BareButton
                className="board-card-dismiss"
                aria-label={t("board.dismissRefused", { key: card.key })}
                onClick={(e) => {
                  // The button goes with the note: the focus stays on the card.
                  e.currentTarget.closest("li")?.querySelector<HTMLElement>("[data-move-handle]")?.focus();
                  onDismiss();
                }}
              >
                <Icon of={closeIcon} size={14} />
              </BareButton>
            )}
          </div>
          {!refused && card.moveDetail && <TechnicalDetails>{card.moveDetail}</TechnicalDetails>}
        </div>
      )}
      {card.moving && <p className="muted small">{card.moving}</p>}
      {blocked && (
        <p className="board-card-blocked">
          <Icon of={waits ? inboxIcon : blockedIcon} size={14} />
          <span>{blocked}</span>
        </p>
      )}
      {((card.task && (badge || agentWork)) || card.assignee) && (
        <div className="board-card-meta">
          {card.task && (badge || agentWork) && (
            <span className="board-card-task">
              <span className="visually-hidden">{t("board.agentTask")}: </span>
              {badge && <TaskStateBadge state={card.task.state} reason={card.task.blockReason} holds={holds} />}
              {card.task.blockReason && !own && <span className="muted small">{t(`tasks.block_${card.task.blockReason}`)}</span>}
              {agentWork && <span>{agentWork}</span>}
            </span>
          )}
          {card.assignee && <Assignee card={card} />}
        </div>
      )}
      {/* What is read now and then: one quiet line. */}
      {labels.length > 0 && (
        <ul className="plain-list tags board-card-labels" aria-label={t("board.labels")}>
          {labels.map((l) => (
            <li key={l.id}>
              <Tag color={safeColor(l.color)}>{l.name}</Tag>
            </li>
          ))}
        </ul>
      )}
      {card.estimateMinutes !== undefined && (
        <p className="board-card-fact">{t("board.estimate", { duration: formatDuration(card.estimateMinutes * 60_000, i18n.language) })}</p>
      )}
      {card.blocks && <p className="board-card-fact">{blocksLine(t, card.blocks)}</p>}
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
