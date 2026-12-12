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
import { useId, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../../api/client";
import type { Board, BoardColumn, IssueCard } from "../../../api/types";
import { ConfirmDialog } from "../../../ui/ConfirmDialog";
import { errorMessage } from "../../../ui/errors";
import { Menu } from "../../../ui/Menu";
import { useMediaQuery } from "../../../ui/useMediaQuery";
import { useNotify } from "../../../ui/notify";
import { boardViewKey, useMoveIssue, type MoveVars } from "./api";
import { BoardCardBody, columnTitle } from "./BoardCard";
import { IssuePreview } from "./IssuePreview";
import { QuickCreate } from "./QuickCreate";
import { columnCards, keyboardStep, moveRequest, moveTo, spotOf, wipState, type BoardFilters, type MoveKey, type Spot } from "./model";

/** Phones show one column at a time with a column switcher (RFC §6); the same layout in the Telegram Mini App. */
export const ONE_COLUMN_QUERY = "(max-width: 767.98px)";

const ARROWS: readonly string[] = ["ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight"];

interface Picked {
  cardId: string;
  origin: Spot;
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
}: {
  projectId: string;
  board: Board;
  filters: BoardFilters;
  editable: boolean;
  filtered: boolean;
}) {
  const { t } = useTranslation();
  const notify = useNotify();
  const instructionsId = useId();
  const oneColumn = useMediaQuery(ONE_COLUMN_QUERY);
  const move = useMoveIssue(projectId, boardViewKey(projectId, filters));
  const [announcement, setAnnouncement] = useState("");
  const [picked, setPicked] = useState<Picked | null>(null);
  const [drag, setDrag] = useState<{ cardId: string; spot: Spot } | null>(null);
  const [confirm, setConfirm] = useState<MoveVars | null>(null);
  const [preview, setPreview] = useState<string | null>(null);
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
    return board;
  }, [board, picked, drag]);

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
  const commit = (cardId: string, columnId: string, index: number, cancelTask = false) => {
    const card = cardById(cardId);
    const req = moveRequest(board, cardId, columnId, index);
    if (!card || !req) return;
    const vars: MoveVars = { key: card.key, cardId, index, req: cancelTask ? { ...req, cancelTask: true } : req };
    send(vars);
  };

  const send = (vars: MoveVars) => {
    const column = name(vars.req.columnId);
    move.mutate(vars, {
      onSuccess: () => notify(t("board.moved", { key: vars.key, column })),
      onError: (e) => {
        if (isApiError(e, "active_task")) setConfirm(vars);
        else if (isApiError(e, "conflict")) notify(t("board.conflict", { key: vars.key }));
        else notify(t("board.moveFailed", { key: vars.key, reason: errorMessage(t, e) }));
      },
    });
  };

  // ---- keyboard moves (on the card's move button)

  // A moved card's element may be re-created in another column: keep focus on its move button.
  useLayoutEffect(() => {
    if (!picked) return;
    const handle = boardRef.current?.querySelector<HTMLElement>(`[data-move-handle="${globalThis.CSS.escape(picked.cardId)}"]`);
    if (handle && document.activeElement !== handle) handle.focus();
  }, [picked]);

  const onHandleKey = (card: IssueCard) => (e: KeyboardEvent<HTMLButtonElement>) => {
    const isDrop = e.key === " " || e.key === "Enter";
    if (!picked) {
      if (!isDrop || !editable) return;
      e.preventDefault();
      const origin = spotOf(board, card.id);
      if (!origin) return;
      setPicked({ cardId: card.id, origin, spot: origin });
      setShownColumn(origin.columnId);
      say(t("board.pickedUp", { key: card.key, ...position(origin, card.id) }));
      return;
    }
    if (picked.cardId !== card.id) return;
    if (ARROWS.includes(e.key)) {
      e.preventDefault();
      const spot = keyboardStep(board, columnIds, { ...picked.spot, cardId: card.id }, e.key as MoveKey);
      setPicked({ ...picked, spot });
      setShownColumn(spot.columnId);
      say(t("board.movedOver", position(spot, card.id)));
    } else if (isDrop) {
      e.preventDefault();
      setPicked(null);
      const { spot, origin } = picked;
      if (spot.columnId === origin.columnId && spot.index === origin.index) {
        say(t("board.droppedUnchanged", { key: card.key }));
        return;
      }
      say(t("board.dropped", { key: card.key, ...position(spot, card.id) }));
      commit(card.id, spot.columnId, spot.index);
    } else if (e.key === "Escape" || e.key === "Tab") {
      if (e.key === "Escape") e.preventDefault();
      setPicked(null);
      setShownColumn(picked.origin.columnId);
      say(t("board.cancelled", { key: card.key, column: name(picked.origin.columnId) }));
    }
  };

  // ---- pointer drags (@dnd-kit; its keyboard sensor is not used: the keyboard path above is the accessible one)

  const sensors = useSensors(
    useSensor(MouseSensor, { activationConstraint: { distance: 6 } }),
    useSensor(TouchSensor, { activationConstraint: { delay: 250, tolerance: 8 } }),
  );

  const columnOf = (id: string) => (columnIds.includes(id) ? id : view.issues.find((c) => c.id === id)?.columnId);

  const onDragStart = ({ active }: DragStartEvent) => {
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
    const d = drag;
    setDrag(null);
    if (!d) return;
    const origin = spotOf(board, d.cardId);
    let index = d.spot.index;
    if (over && columnOf(String(over.id)) === d.spot.columnId && !columnIds.includes(String(over.id))) {
      // The final place inside the column is where the card sits in the shown list.
      const i = columnCards(view, d.spot.columnId).findIndex((c) => c.id === String(over.id));
      if (i >= 0) index = i;
    }
    if (!origin || (origin.columnId === d.spot.columnId && origin.index === index)) return;
    commit(d.cardId, d.spot.columnId, index);
  };

  const keyOf = (id: string | number) => cardById(String(id))?.key ?? "";
  const announcements: Announcements = {
    onDragStart: ({ active }) => {
      const s = spotOf(board, String(active.id));
      return s ? t("board.pickedUp", { key: keyOf(active.id), ...position(s, String(active.id)) }) : undefined;
    },
    onDragOver: ({ active, over }) => {
      const col = over && columnOf(String(over.id));
      return col ? t("board.dragOver", { key: keyOf(active.id), column: name(col) }) : undefined;
    },
    onDragEnd: ({ active, over }) => {
      const col = over && columnOf(String(over.id));
      return col ? t("board.moved", { key: keyOf(active.id), column: name(col) }) : undefined;
    },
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
        onDragCancel={() => setDrag(null)}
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
                onMenuMove={menuMove}
                onOpen={(c) => setPreview(c.key)}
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
            // The board was reloaded after the refusal: the card's version may have changed meanwhile.
            const fresh = cardById(v.cardId);
            send({ ...v, req: { ...v.req, version: fresh?.version ?? v.req.version, cancelTask: true } });
          }}
        />
      )}
      {preview && <IssuePreview issueKey={preview} onClose={() => setPreview(null)} />}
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
  onMenuMove,
  onOpen,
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
  onMenuMove: (c: IssueCard, columnId: string, where: "top" | "bottom") => void;
  onOpen: (c: IssueCard) => void;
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
          <span className="board-column-count" data-wip={wip} aria-label={t("board.wipLabel", { count: column.count, limit: column.wipLimit ?? 0 })}>
            {t("board.wip", { count: column.count, limit: column.wipLimit ?? 0 })}
          </span>
        ) : (
          <span className="board-column-count" aria-label={t("board.count", { count: column.count })}>
            {column.count}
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
              onMenuMove={onMenuMove}
              onOpen={() => onOpen(c)}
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
  onMenuMove,
  onOpen,
}: {
  card: IssueCard;
  board: Board;
  editable: boolean;
  picked: boolean;
  dragging: boolean;
  instructionsId: string;
  onHandleKey: (e: KeyboardEvent<HTMLButtonElement>) => void;
  onMenuMove: (c: IssueCard, columnId: string, where: "top" | "bottom") => void;
  onOpen: () => void;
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
        onOpen={onOpen}
        actions={
          editable && (
            <CardActions card={card} board={board} picked={picked} instructionsId={instructionsId} onHandleKey={onHandleKey} onMenuMove={onMenuMove} />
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
  onMenuMove,
}: {
  card: IssueCard;
  board: Board;
  picked: boolean;
  instructionsId: string;
  onHandleKey: (e: KeyboardEvent<HTMLButtonElement>) => void;
  onMenuMove: (c: IssueCard, columnId: string, where: "top" | "bottom") => void;
}) {
  const { t } = useTranslation();
  const items = [
    ...board.columns
      .filter((c) => c.id !== card.columnId)
      .map((c) => ({ id: c.id, label: t("board.moveToColumn", { column: columnTitle(t, c) }), onSelect: () => onMenuMove(card, c.id, "bottom") })),
    { id: "top", label: t("board.moveTop"), onSelect: () => onMenuMove(card, card.columnId, "top") },
    { id: "bottom", label: t("board.moveBottom"), onSelect: () => onMenuMove(card, card.columnId, "bottom") },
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
