import {
  closestCorners,
  DndContext,
  DragOverlay,
  MouseSensor,
  TouchSensor,
  useDroppable,
  useSensor,
  useSensors,
  type Announcements,
  type DragEndEvent,
  type DragOverEvent,
  type DragStartEvent,
} from "@dnd-kit/core";
import { SortableContext, useSortable, verticalListSortingStrategy } from "@dnd-kit/sortable";
import { CSS } from "@dnd-kit/utilities";
import { useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent, type MouseEvent } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../../api/client";
import type { Board, BoardColumn, IssueCard } from "../../../api/types";
import { ConfirmDialog } from "../../../ui/ConfirmDialog";
import { errorMessage } from "../../../ui/errors";
import { Menu } from "../../../ui/Menu";
import { useTelegramNoSwipeClose } from "../../telegram/buttons";
import { useMediaQuery } from "../../../ui/useMediaQuery";
import { useNotify } from "../../../ui/notify";
import { boardViewKey, useMoveIssue, type MoveVars } from "./api";
import { BoardCardBody, columnTitle } from "./BoardCard";
import { QuickCreate } from "./QuickCreate";
import { columnCards, keyboardStep, moveRequest, moveTo, spotOf, wipState, type BoardFilters, type MoveKey, type Spot } from "./model";

/** Phones show one column at a time with a column switcher (RFC §6); the same layout in the Telegram Mini App. */
export const ONE_COLUMN_QUERY = "(max-width: 767.98px)";

const ARROWS: readonly string[] = ["ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight"];

interface Picked {
  cardId: string;
  spot: Spot;
}

/**
 * The columns and cards with three ways to move a card, all ending in the same move request:
 * - pointer drag (mouse; touch after a long press) with @dnd-kit;
 * - keyboard on the card's move button: Space/Enter picks it up, arrows move it, Space/Enter drops, Escape cancels;
 * - the card's actions menu ("Move to …", top, bottom) — the way on phones and in the Mini App.
 * Every step is announced in a polite live region. A move shows at once and goes back if the server refuses it.
 */
export function BoardView({
  projectId,
  board,
  filters,
  editable,
  filtered,
  onHold,
}: {
  projectId: string;
  board: Board;
  filters: BoardFilters;
  editable: boolean;
  filtered: boolean;
  /** Tells the page a card is held (dragged or picked up), so the board does not reload under it. */
  onHold: (holding: boolean) => void;
}) {
  const { t } = useTranslation();
  const notify = useNotify();
  useTelegramNoSwipeClose();
  const instructionsId = useId();
  const oneColumn = useMediaQuery(ONE_COLUMN_QUERY);
  const move = useMoveIssue(projectId, boardViewKey(projectId, filters));
  const [announcement, setAnnouncement] = useState("");
  const [picked, setPicked] = useState<Picked | null>(null);
  const [drag, setDrag] = useState<{ cardId: string; spot: Spot } | null>(null);
  // A card just dropped, with the board it was dropped on: it stays in its new place until the optimistic board
  // arrives (the mutation applies it a moment later), so it neither jumps back nor loses the focus.
  const [placed, setPlaced] = useState<{ cardId: string; spot: Spot; on: Board } | null>(null);
  const [confirm, setConfirm] = useState<MoveVars | null>(null);
  const [shownColumn, setShownColumn] = useState<string | null>(null);
  const boardRef = useRef<HTMLDivElement>(null);

  const columnIds = useMemo(() => board.columns.map((c) => c.id), [board.columns]);
  const colById = (id: string) => board.columns.find((c) => c.id === id);
  const name = (id: string) => {
    const c = colById(id);
    return c ? columnTitle(t, c) : "";
  };
  const cardById = (id: string) => board.issues.find((c) => c.id === id);

  // What the page shows: the board with a card in the place it is being moved to.
  const view = useMemo(() => {
    if (picked) return moveTo(board, picked.cardId, picked.spot.columnId, picked.spot.index);
    if (drag) return moveTo(board, drag.cardId, drag.spot.columnId, drag.spot.index);
    if (placed && placed.on === board) return moveTo(board, placed.cardId, placed.spot.columnId, placed.spot.index);
    return board;
  }, [board, picked, drag, placed]);

  const holding = picked !== null || drag !== null;
  useEffect(() => {
    onHold(holding);
    return () => onHold(false);
  }, [holding, onHold]);

  const say = (text: string) => {
    // Empty first, so a repeated text is announced again.
    setAnnouncement("");
    window.setTimeout(() => setAnnouncement(text), 30);
  };

  const position = (spot: Spot, cardId: string) => {
    const total = columnCards(board, spot.columnId).filter((c) => c.id !== cardId).length + 1;
    return { column: name(spot.columnId), position: spot.index + 1, total };
  };

  /** Sends the move; the optimistic board is in the cache until the server answers. */
  const commit = (cardId: string, columnId: string, index: number) => {
    const card = cardById(cardId);
    const req = moveRequest(board, cardId, columnId, index);
    if (!card || !req) return;
    setPlaced({ cardId, spot: { columnId, index }, on: board });
    void send({ key: card.key, cardId, index, req });
  };

  // mutateAsync: every move reports its own result (mutate's callbacks run only for the latest call).
  const send = async (vars: MoveVars) => {
    const column = name(vars.req.columnId);
    try {
      await move.mutateAsync(vars);
      notify(t("board.moved", { key: vars.key, column }));
    } catch (e) {
      if (isApiError(e, "active_task")) setConfirm(vars);
      else if (isApiError(e, "conflict")) notify(t("board.conflict", { key: vars.key }));
      else notify(t("board.moveFailed", { key: vars.key, reason: errorMessage(t, e) }));
    }
  };

  // ---- keyboard moves (on the card's move button)

  // A moved card's element is re-created in another column (also when a move is cancelled or refused): the focus,
  // dropped to the page then, goes back to its move button. Not after a pointer press: the user went elsewhere.
  const keyboardCard = useRef<string | null>(null);
  useLayoutEffect(() => {
    const id = keyboardCard.current;
    if (!id || (document.activeElement && document.activeElement !== document.body)) return;
    [...(boardRef.current?.querySelectorAll<HTMLElement>("[data-move-handle]") ?? [])].find((h) => h.dataset.moveHandle === id)?.focus();
  }); // after every render: any of them may have re-created the card
  useEffect(() => {
    const forget = () => {
      keyboardCard.current = null;
    };
    document.addEventListener("pointerdown", forget);
    return () => document.removeEventListener("pointerdown", forget);
  }, []);

  const pickUp = (card: IssueCard) => {
    const origin = spotOf(board, card.id);
    if (!origin || !editable) return;
    keyboardCard.current = card.id;
    setPicked({ cardId: card.id, spot: origin });
    setShownColumn(origin.columnId);
    say(t("board.pickedUp", { key: card.key, ...position(origin, card.id) }));
  };

  const drop = (card: IssueCard, spot: Spot) => {
    setPicked(null);
    const origin = spotOf(board, card.id);
    if (!origin || (spot.columnId === origin.columnId && spot.index === origin.index)) {
      say(t("board.droppedUnchanged", { key: card.key }));
      return;
    }
    say(t("board.dropped", { key: card.key, ...position(spot, card.id) }));
    commit(card.id, spot.columnId, spot.index);
  };

  // Screen readers in browse mode activate a button with a click, not a key (detail 0: no pointer behind it).
  const onHandleClick = (card: IssueCard) => (e: MouseEvent<HTMLButtonElement>) => {
    if (e.detail !== 0) return;
    if (picked?.cardId === card.id) drop(card, picked.spot);
    else if (!picked) pickUp(card);
  };

  const onHandleKey = (card: IssueCard) => (e: KeyboardEvent<HTMLButtonElement>) => {
    const isDrop = e.key === " " || e.key === "Enter";
    if (!picked) {
      if (!isDrop) return;
      e.preventDefault();
      pickUp(card);
      return;
    }
    if (picked.cardId !== card.id) return;
    if (ARROWS.includes(e.key)) {
      e.preventDefault();
      const spot = keyboardStep(board, columnIds, { ...picked.spot, cardId: card.id }, e.key as MoveKey);
      setPicked({ cardId: card.id, spot });
      setShownColumn(spot.columnId);
      say(t("board.movedOver", position(spot, card.id)));
    } else if (isDrop) {
      e.preventDefault();
      drop(card, picked.spot);
    } else if (e.key === "Escape" || e.key === "Tab") {
      if (e.key === "Escape") e.preventDefault();
      const home = cardById(card.id)?.columnId ?? card.columnId; // the board without the preview
      setPicked(null);
      setShownColumn(home);
      say(t("board.cancelled", { key: card.key, column: name(home) }));
    }
  };

  // ---- pointer drags (@dnd-kit; its keyboard sensor is not used: the keyboard path above is the accessible one)

  const sensors = useSensors(
    useSensor(MouseSensor, { activationConstraint: { distance: 6 } }),
    useSensor(TouchSensor, { activationConstraint: { delay: 250, tolerance: 8 } }),
  );

  const columnOf = (id: string) => (columnIds.includes(id) ? id : view.issues.find((c) => c.id === id)?.columnId);

  // A drag that ends over the card's title ends in a click on its link. @dnd-kit only keeps that click from React's
  // handlers, so the browser itself would follow the link and reload the app: while a card is dragged, and a moment
  // after, no click does anything.
  const allowClicks = useRef<(() => void) | undefined>(undefined);
  useEffect(() => () => allowClicks.current?.(), []);
  const blockClicks = () => {
    allowClicks.current?.();
    const block = (e: Event) => e.preventDefault();
    const stop = () => {
      window.removeEventListener("click", block, true);
      window.removeEventListener("pointerdown", stop, true);
    };
    window.addEventListener("click", block, true);
    // A new press means the drag is over, also when its end was never reported (the window lost the pointer).
    window.addEventListener("pointerdown", stop, true);
    allowClicks.current = stop;
  };
  const dragOver = () => {
    const stop = allowClicks.current; // this drag's: the next one may start before the timeout
    window.setTimeout(() => stop?.(), 50);
  };

  const onDragStart = ({ active }: DragStartEvent) => {
    blockClicks();
    const origin = spotOf(board, String(active.id));
    if (origin) setDrag({ cardId: String(active.id), spot: origin });
  };

  const onDragOver = ({ active, over }: DragOverEvent) => {
    if (!over || !drag) return;
    const overId = String(over.id);
    const col = columnOf(overId);
    if (!col || col === drag.spot.columnId) return; // inside a column the sortable list shows the place itself
    const list = columnCards(board, col).filter((c) => c.id !== drag.cardId);
    let index = list.length;
    if (!columnIds.includes(overId)) {
      const i = list.findIndex((c) => c.id === overId);
      const below = (active.rect.current.translated?.top ?? 0) > over.rect.top + over.rect.height / 2;
      index = i < 0 ? list.length : i + (below ? 1 : 0);
    }
    setDrag({ cardId: drag.cardId, spot: { columnId: col, index } });
  };

  const onDragEnd = ({ over }: DragEndEvent) => {
    dragOver();
    const d = drag;
    setDrag(null);
    if (!d || !over) return; // released outside the columns: the card stays where it was
    const origin = spotOf(board, d.cardId);
    let index = d.spot.index;
    if (columnOf(String(over.id)) === d.spot.columnId && !columnIds.includes(String(over.id))) {
      // The final place inside the column is where the card sits in the shown list.
      const i = columnCards(view, d.spot.columnId).findIndex((c) => c.id === String(over.id));
      if (i >= 0) index = i;
    }
    if (!origin || (origin.columnId === d.spot.columnId && origin.index === index)) return;
    commit(d.cardId, d.spot.columnId, index);
  };

  const keyOf = (id: string | number) => cardById(String(id))?.key ?? "";
  const announcements: Announcements = {
    onDragStart: () => undefined, // the instructions of a picked-up card are about the keyboard
    onDragOver: ({ active, over }) => {
      const col = over && columnOf(String(over.id));
      return col ? t("board.dragOver", { key: keyOf(active.id), column: name(col) }) : undefined;
    },
    onDragEnd: () => undefined, // the result is announced when the server has answered
    onDragCancel: ({ active }) => {
      const c = cardById(String(active.id));
      return c ? t("board.cancelled", { key: c.key, column: name(c.columnId) }) : undefined;
    },
  };

  // ---- the menu moves

  const menuMove = (card: IssueCard, columnId: string, where: "top" | "bottom") => {
    const others = columnCards(board, columnId).filter((c) => c.id !== card.id);
    commit(card.id, columnId, where === "top" ? 0 : others.length);
  };

  const shown = oneColumn ? (shownColumn && colById(shownColumn) ? shownColumn : columnIds[0]) : null;
  const dragged = drag ? cardById(drag.cardId) : undefined;

  return (
    <>
      <p id={instructionsId} className="visually-hidden">
        {t("board.instructions")}
      </p>
      <div className="visually-hidden" aria-live="polite" aria-atomic="true">
        {announcement}
      </div>
      {oneColumn && (
        <fieldset className="segmented board-switcher">
          <legend>{t("board.switcher")}</legend>
          {board.columns.map((c) => (
            <label key={c.id}>
              <input type="radio" className="visually-hidden" name="board-column" checked={shown === c.id} onChange={() => setShownColumn(c.id)} />
              {columnTitle(t, c)} <span className="board-switcher-count">{c.count}</span>
            </label>
          ))}
        </fieldset>
      )}
      <DndContext
        sensors={editable ? sensors : []}
        collisionDetection={closestCorners}
        onDragStart={onDragStart}
        onDragOver={onDragOver}
        onDragEnd={onDragEnd}
        onDragCancel={() => {
          dragOver();
          setDrag(null);
        }}
        accessibility={{ announcements, screenReaderInstructions: { draggable: t("board.instructions") } }}
      >
        <div ref={boardRef} className="board-grid" data-one-column={oneColumn || undefined}>
          {view.columns.map((col) =>
            shown && shown !== col.id ? null : (
              <BoardColumnView
                key={col.id}
                column={col}
                cards={columnCards(view, col.id)}
                board={board}
                editable={editable}
                filtered={filtered}
                doneTruncated={board.doneTruncated && col.category === "done"}
                projectId={projectId}
                pickedId={picked?.cardId ?? null}
                draggingId={drag?.cardId ?? null}
                instructionsId={instructionsId}
                onHandleKey={onHandleKey}
                onHandleClick={onHandleClick}
                onMenuMove={menuMove}
              />
            ),
          )}
        </div>
        <DragOverlay dropAnimation={null}>
          {dragged ? (
            <div className="board-card board-card-overlay">
              <BoardCardBody card={dragged} board={board} />
            </div>
          ) : null}
        </DragOverlay>
      </DndContext>
      {confirm && (
        <ConfirmDialog
          title={t("board.activeTaskTitle", { key: confirm.key })}
          text={t("board.activeTaskText", { key: confirm.key, column: name(confirm.req.columnId) })}
          confirmLabel={t("board.activeTaskConfirm")}
          cancelLabel={t("board.keepTask")}
          onCancel={() => setConfirm(null)}
          onConfirm={() => {
            const v = confirm;
            setConfirm(null);
            void send({ ...v, req: { ...v.req, cancelTask: true } });
          }}
        />
      )}
    </>
  );
}

function BoardColumnView({
  column,
  cards,
  board,
  editable,
  filtered,
  doneTruncated,
  projectId,
  pickedId,
  draggingId,
  instructionsId,
  onHandleKey,
  onHandleClick,
  onMenuMove,
}: {
  column: BoardColumn;
  cards: IssueCard[];
  board: Board;
  editable: boolean;
  filtered: boolean;
  doneTruncated: boolean;
  projectId: string;
  pickedId: string | null;
  draggingId: string | null;
  instructionsId: string;
  onHandleKey: (c: IssueCard) => (e: KeyboardEvent<HTMLButtonElement>) => void;
  onHandleClick: (c: IssueCard) => (e: MouseEvent<HTMLButtonElement>) => void;
  onMenuMove: (c: IssueCard, columnId: string, where: "top" | "bottom") => void;
}) {
  const { t } = useTranslation();
  const headingId = useId();
  const { setNodeRef, isOver } = useDroppable({ id: column.id });
  const title = columnTitle(t, column);
  const wip = wipState(column);
  return (
    <section className="board-column" aria-labelledby={headingId} data-wip={wip} data-over={isOver || undefined}>
      <header className="board-column-head">
        <h2 id={headingId}>{title}</h2>
        {column.wipLimit ? (
          <span className="board-column-count" data-wip={wip}>
            <span aria-hidden="true">{t("board.wip", { count: column.count, limit: column.wipLimit })}</span>
            <span className="visually-hidden">{t("board.wipLabel", { count: column.count, limit: column.wipLimit })}</span>
          </span>
        ) : (
          <span className="board-column-count">
            <span aria-hidden="true">{column.count}</span>
            <span className="visually-hidden">{t("board.count", { count: column.count })}</span>
          </span>
        )}
      </header>
      {wip === "over" && (
        <p className="board-wip-warning">
          <strong>{t("board.wipOver")}.</strong> {t("board.wipOverHint", { column: title, count: column.count, limit: column.wipLimit ?? 0 })}
        </p>
      )}
      <SortableContext id={column.id} items={cards.map((c) => c.id)} strategy={verticalListSortingStrategy}>
        <ol ref={setNodeRef} className="board-cards" aria-label={title}>
          {cards.map((c) => (
            <SortableCard
              key={c.id}
              card={c}
              board={board}
              editable={editable}
              picked={pickedId === c.id}
              dragging={draggingId === c.id}
              instructionsId={instructionsId}
              onHandleKey={onHandleKey(c)}
              onHandleClick={onHandleClick(c)}
              onMenuMove={onMenuMove}
            />
          ))}
        </ol>
      </SortableContext>
      {cards.length === 0 && <p className="board-column-empty muted">{filtered ? t("board.emptyColumnFiltered") : t("board.emptyColumn")}</p>}
      {doneTruncated && <p className="board-column-note muted">{t("board.doneTruncated")}</p>}
      {editable && column.category !== "done" && <QuickCreate projectId={projectId} column={column} />}
    </section>
  );
}

function SortableCard({
  card,
  board,
  editable,
  picked,
  dragging,
  instructionsId,
  onHandleKey,
  onHandleClick,
  onMenuMove,
}: {
  card: IssueCard;
  board: Board;
  editable: boolean;
  picked: boolean;
  dragging: boolean;
  instructionsId: string;
  onHandleKey: (e: KeyboardEvent<HTMLButtonElement>) => void;
  onHandleClick: (e: MouseEvent<HTMLButtonElement>) => void;
  onMenuMove: (c: IssueCard, columnId: string, where: "top" | "bottom") => void;
}) {
  const { setNodeRef, listeners, transform, transition } = useSortable({ id: card.id, disabled: !editable });
  const style = { transform: CSS.Translate.toString(transform), transition };
  return (
    <li
      ref={setNodeRef}
      style={style}
      className="board-card"
      data-priority={card.priority}
      data-picked={picked || undefined}
      data-dragging={dragging || undefined}
      {...(editable ? listeners : {})}
    >
      <BoardCardBody
        card={card}
        board={board}
        link
        actions={
          editable && (
            <CardActions card={card} board={board} picked={picked} instructionsId={instructionsId} onHandleKey={onHandleKey} onHandleClick={onHandleClick} onMenuMove={onMenuMove} />
          )
        }
      />
    </li>
  );
}

function CardActions({
  card,
  board,
  picked,
  instructionsId,
  onHandleKey,
  onHandleClick,
  onMenuMove,
}: {
  card: IssueCard;
  board: Board;
  picked: boolean;
  instructionsId: string;
  onHandleKey: (e: KeyboardEvent<HTMLButtonElement>) => void;
  onHandleClick: (e: MouseEvent<HTMLButtonElement>) => void;
  onMenuMove: (c: IssueCard, columnId: string, where: "top" | "bottom") => void;
}) {
  const { t } = useTranslation();
  const mates = columnCards(board, card.columnId);
  const items = [
    ...board.columns
      .filter((c) => c.id !== card.columnId)
      .map((c) => ({ id: c.id, label: t("board.moveToColumn", { column: columnTitle(t, c) }), onSelect: () => onMenuMove(card, c.id, "bottom") })),
    { id: "top", label: t("board.moveTop"), disabled: mates[0]?.id === card.id, onSelect: () => onMenuMove(card, card.columnId, "top") },
    { id: "bottom", label: t("board.moveBottom"), disabled: mates.at(-1)?.id === card.id, onSelect: () => onMenuMove(card, card.columnId, "bottom") },
  ];
  return (
    <div className="board-card-actions">
      <button
        type="button"
        className="board-move-handle"
        data-move-handle={card.id}
        aria-label={t("board.moveHandle", { key: card.key })}
        aria-describedby={instructionsId}
        aria-pressed={picked}
        onKeyDown={onHandleKey}
        onKeyUp={(e) => e.key === " " && e.preventDefault()} // Firefox clicks a button on Space's keyup
        onClick={onHandleClick}
      >
        <Grip />
      </button>
      <Menu label={t("board.moveMenu", { key: card.key })} items={items} />
    </div>
  );
}

const Grip = () => (
  <svg viewBox="0 0 20 20" width="20" height="20" fill="currentColor" aria-hidden="true">
    <circle cx="7" cy="5" r="1.5" />
    <circle cx="13" cy="5" r="1.5" />
    <circle cx="7" cy="10" r="1.5" />
    <circle cx="13" cy="10" r="1.5" />
    <circle cx="7" cy="15" r="1.5" />
    <circle cx="13" cy="15" r="1.5" />
  </svg>
);
