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
import { memo, useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type FocusEvent, type KeyboardEvent, type MouseEvent } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../../api/client";
import type { Board, BoardColumn, IssueCard, QueueItem } from "../../../api/types";
import { BareButton, Button } from "../../../ui/Button";
import { ConfirmDialog } from "../../../ui/ConfirmDialog";
import { Segmented } from "../../../ui/Segmented";
import { errorMessage } from "../../../ui/errors";
import { Menu } from "../../../ui/Menu";
import { DURATION, EASE, reducedMotion } from "../../../ui/motion/motion";
import { useTelegramNoSwipeClose } from "../../telegram/buttons";
import { useMediaQuery } from "../../../ui/useMediaQuery";
import { useNotify } from "../../../ui/notify";
import { boardViewKey, useMoveIssue, type MoveVars } from "./api";
import { BoardCardBody, columnTitle } from "./BoardCard";
import { useCardMotion, useChangedCards } from "./motion";
import { useMyBlockers } from "../../inbox/useWaiting";
import { AddCard } from "./AddCard";
import { RequestDialog } from "../../request/RequestDialog";
import { boardPath, columnCards, keyboardStep, moveRequest, moveTo, needsPerson, personBlocker, spotOf, wipState, type BoardFilters, type MoveKey, type Spot } from "./model";
import { Icon } from "../../../ui/Icon";
import { dragIcon } from "../../../ui/icons";

/** Phones show one column at a time with a column switcher (RFC §6); the same layout in the Telegram Mini App. */
export const ONE_COLUMN_QUERY = "(max-width: 767.98px)";

/** A column shows so many cards at first and adds as many on request (KIN-278): 2,000 at once made every move wait. */
export const COLUMN_PAGE = 50;

const ARROWS: readonly string[] = ["ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight"];

/** A dropped card goes from the pointer to its place. */
const DROP = { duration: DURATION.base, easing: EASE.move };

interface Picked {
  cardId: string;
  spot: Spot;
}

/** What a card calls on the board; the object never changes, so a card renders again only when it has changed itself. */
interface CardEvents {
  key: (card: IssueCard, e: KeyboardEvent<HTMLButtonElement>) => void;
  click: (card: IssueCard, e: MouseEvent<HTMLButtonElement>) => void;
  menuMove: (card: IssueCard, columnId: string, where: "top" | "bottom") => void;
  /** Closes the note of a refused move, on a board that keeps such notes. */
  dismiss?: (card: IssueCard) => void;
}

/**
 * KIN-686: the browser takes a card with a strip in view for visible and does not scroll the row of columns to it, so what
 * the keyboard focused could lie past the edge. Only the row scrolls, and only for the keyboard: under a pointer nothing moves.
 */
function wholeColumn(e: FocusEvent<HTMLElement>) {
  const column = e.target.closest(".board-column");
  if (!column || !e.target.matches(":focus-visible")) return;
  const row = e.currentTarget;
  const [at, view] = [column.getBoundingClientRect(), row.getBoundingClientRect()];
  if (at.left < view.left) row.scrollLeft += at.left - view.left;
  else if (at.right > view.right) row.scrollLeft += at.right - view.right;
}

/**
 * The columns and cards with three ways to move a card, all ending in the same move request:
 * - pointer drag (mouse; touch after a long press) with @dnd-kit;
 * - keyboard on the card's move button: Space/Enter picks it up, arrows move it, Space/Enter drops, Escape cancels;
 * - the card's actions menu ("Move to …", top, bottom) — the way on phones and in the Mini App.
 * Every step is announced in a polite live region. A move shows at once and goes back if the server refuses it;
 * the card then says why, until the next move.
 */
export function BoardView({
  projectId,
  board,
  filters,
  editable,
  filtered,
  settled,
  work,
  onHold,
  narrow,
  cardHref,
  viewKey,
  elsewhere,
}: {
  projectId: string;
  board: Board;
  filters: BoardFilters;
  editable: boolean;
  filtered: boolean;
  /** False while the board of the previous filters is still shown. */
  settled: boolean;
  /** The agents' queue by task. */
  work: Map<string, QueueItem[]>;
  /** Tells the page a card is held (dragged or picked up), so the board does not reload under it. */
  onHold: (holding: boolean) => void;
  /** One column at a time: a place narrower than the window (a panel) says so itself; left out, the window decides. */
  narrow?: boolean;
  /** Where a card opens; left out, on the built-in board's card page. Must stay the same function. */
  cardHref?: (card: IssueCard) => string;
  /** What tells this view from the same board under other filters; left out, the built-in board's address. */
  viewKey?: string;
  /** The cards live in another system (KIN-381): it decides their order, new ones are made there, and a move is a request to it. */
  elsewhere?: { move: (vars: MoveVars) => Promise<unknown>; sent: (key: string, column: string) => string; dismiss?: (key: string) => void };
}) {
  const { t } = useTranslation();
  const notify = useNotify();
  useTelegramNoSwipeClose();
  const instructionsId = useId();
  const phone = useMediaQuery(ONE_COLUMN_QUERY);
  const oneColumn = narrow ?? phone;
  const boardRef = useRef<HTMLDivElement>(null);
  const switcherRef = useRef<HTMLFieldSetElement>(null);
  const expectMove = useCardMotion(boardRef);
  const ownChange = useChangedCards(boardRef, board, settled ? (viewKey ?? boardPath(projectId, filters)) : null);
  // KIN-586: what the caller may lift themselves is the server's word, in the query the shell's counter already keeps.
  const lifts = useMyBlockers(60_000).data?.blockers;
  const mine = useMemo(
    () => new Set(lifts?.filter((b) => b.actionable && b.projectId === board.projectId).map((b) => `${b.issue?.key}\n${b.kind}`)),
    [lifts, board.projectId],
  );
  const move = useMoveIssue(projectId, boardViewKey(projectId, filters), { beforeReturn: expectMove, beforeSaved: ownChange });
  const [announcement, setAnnouncement] = useState("");
  const [picked, setPicked] = useState<Picked | null>(null);
  const [drag, setDrag] = useState<{ cardId: string; spot: Spot } | null>(null);
  // A card just dropped, with the board it was dropped on: it stays in its new place until the optimistic board
  // arrives (the mutation applies it a moment later), so it neither jumps back nor loses the focus.
  const [placed, setPlaced] = useState<{ cardId: string; spot: Spot; on: Board } | null>(null);
  const [confirm, setConfirm] = useState<MoveVars | null>(null);
  const [shownColumn, setShownColumn] = useState<string | null>(null);
  // Why cards are back, by card: several moves may be refused one after another.
  const [refused, setRefused] = useState<Record<string, string>>({});
  const [pages, setPages] = useState<Record<string, number>>({});
  // The card moved last by hand: it stays in view when it goes just past the cards its column shows.
  const [near, setNear] = useState<string | null>(null);

  // The card moved last and the button it was moved with: the focus follows it.
  const focusCard = useRef<{ id: string; with: "handle" | "menu" } | null>(null);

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

  /** A column's cards that are shown, of all it has. */
  const shownOf = (cards: IssueCard[], columnId: string) =>
    cards.slice(0, Math.max((pages[columnId] ?? 1) * COLUMN_PAGE, near ? cards.findIndex((c) => c.id === near) + 1 : 0));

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
    if (!card || !req || (elsewhere && card.columnId === columnId)) return;
    setRefused({});
    setPlaced({ cardId, spot: { columnId, index }, on: board });
    void send({ key: card.key, cardId, index, req });
  };

  // mutateAsync: every move reports its own result (mutate's callbacks run only for the latest call).
  const send = async (vars: MoveVars) => {
    const column = name(vars.req.columnId);
    const from = cardById(vars.cardId)?.columnId;
    const back = (text: string) => {
      setRefused((r) => ({ ...r, [vars.cardId]: text }));
      if (from && focusCard.current?.id === vars.cardId) setShownColumn(from); // on a phone the focus goes back with it
    };
    try {
      await (elsewhere ? elsewhere.move(vars) : move.mutateAsync(vars));
      notify(elsewhere ? elsewhere.sent(vars.key, column) : t("board.moved", { key: vars.key, column }));
    } catch (e) {
      if (isApiError(e, "active_task")) setConfirm(vars);
      else if (isApiError(e, "conflict")) {
        back(t("board.refusedConflict"));
        notify(t("board.conflict", { key: vars.key }));
      } else {
        const reason = errorMessage(t, e);
        back(t("board.refused", { reason }));
        notify(t("board.moveFailed", { key: vars.key, reason }));
      }
    }
  };

  // ---- keyboard moves (on the card's move button)

  // A moved card's element is re-created in another column (also when a move is cancelled or refused): the focus,
  // dropped to the page then, goes back to its move button. Not after a pointer press: the user went elsewhere.
  useLayoutEffect(() => {
    const moved = focusCard.current;
    if (!moved || (document.activeElement && document.activeElement !== document.body)) return;
    const card = [...(boardRef.current?.querySelectorAll<HTMLElement>("li[data-card]") ?? [])].find((li) => li.dataset.card === moved.id);
    if (moved.with === "handle") {
      card?.querySelector<HTMLElement>("[data-move-handle]")?.focus();
      return;
    }
    // The menu may send a card where it is not shown: past the cards of a long column, or to a phone's other column.
    const column = view.issues.find((c) => c.id === moved.id)?.columnId;
    const more = [...(boardRef.current?.children ?? [])].find((c) => (c as HTMLElement).dataset.column === column)?.querySelector<HTMLElement>(".board-more button");
    (card?.querySelector<HTMLElement>(".menu-wrap button") ?? more ?? switcherRef.current?.querySelector<HTMLElement>("input:checked"))?.focus({ preventScroll: true });
  }); // after every render: any of them may have re-created the card
  useEffect(() => {
    const forget = () => {
      focusCard.current = null;
    };
    document.addEventListener("pointerdown", forget);
    return () => document.removeEventListener("pointerdown", forget);
  }, []);

  const pickUp = (card: IssueCard) => {
    const origin = spotOf(board, card.id);
    if (!origin || !editable) return;
    focusCard.current = { id: card.id, with: "handle" };
    setNear(card.id);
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
  const onHandleClick = (card: IssueCard, e: MouseEvent<HTMLButtonElement>) => {
    if (e.detail !== 0) return;
    if (picked?.cardId === card.id) drop(card, picked.spot);
    else if (!picked) pickUp(card);
  };

  const onHandleKey = (card: IssueCard, e: KeyboardEvent<HTMLButtonElement>) => {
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
      expectMove();
      setPicked({ cardId: card.id, spot });
      setShownColumn(spot.columnId);
      say(t("board.movedOver", position(spot, card.id)));
    } else if (isDrop) {
      e.preventDefault();
      drop(card, picked.spot);
    } else if (e.key === "Escape" || e.key === "Tab") {
      if (e.key === "Escape") e.preventDefault();
      const home = cardById(card.id)?.columnId ?? card.columnId; // the board without the preview
      expectMove();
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
    if (!origin) return;
    setNear(String(active.id));
    setDrag({ cardId: String(active.id), spot: origin });
  };

  const onDragOver = ({ active, over }: DragOverEvent) => {
    if (!over || !drag) return;
    const overId = String(over.id);
    const col = columnOf(overId);
    if (!col || col === drag.spot.columnId) return; // inside a column the sortable list shows the place itself
    // The end is where the shown cards end: the ones after it stay after the card.
    const list = columnCards(board, col).filter((c) => c.id !== drag.cardId).slice(0, (pages[col] ?? 1) * COLUMN_PAGE);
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
    setNear(null);
    focusCard.current = { id: card.id, with: "menu" };
    expectMove();
    commit(card.id, columnId, where === "top" ? 0 : others.length);
  };

  const dismiss = elsewhere?.dismiss && editable ? (card: IssueCard) => elsewhere.dismiss?.(card.key) : undefined;
  const latest = useRef<CardEvents>({ key: onHandleKey, click: onHandleClick, menuMove, dismiss });
  useLayoutEffect(() => {
    latest.current = { key: onHandleKey, click: onHandleClick, menuMove, dismiss };
  });
  const dismissible = !!dismiss;
  const events = useMemo<CardEvents>(
    () => ({
      key: (c, e) => latest.current.key(c, e),
      click: (c, e) => latest.current.click(c, e),
      menuMove: (c, columnId, where) => latest.current.menuMove(c, columnId, where),
      dismiss: dismissible ? (c) => latest.current.dismiss?.(c) : undefined,
    }),
    [dismissible],
  );
  const created = useCallback(
    (card: IssueCard) => {
      ownChange(card);
      expectMove();
    },
    [ownChange, expectMove],
  );
  // KIN-458: the form of a new card belongs to the board, not to its column: a window that turns narrow shows one column,
  // and the form for a hidden one must stay open (the column's button comes back with it, a new element). It follows the
  // board: another project, a poll without its column, a done column or a read-only board close it.
  const [adding, setAdding] = useState<{ projectId: string; columnId: string } | null>(null);
  const addingTo =
    adding && adding.projectId === projectId && editable && !elsewhere
      ? board.columns.find((c) => c.id === adding.columnId && c.category !== "done")
      : undefined;
  const addedTo = useRef<string | null>(null);
  const add = useCallback(
    (c: BoardColumn) => {
      addedTo.current = c.id;
      setAdding({ projectId, columnId: c.id });
    },
    [projectId],
  );
  // Gone for good, not hidden: it does not open again if the column comes back (state adjusted while rendering).
  if (adding && !addingTo) setAdding(null);
  useEffect(() => {
    if (adding || addedTo.current === null) return;
    const id = addedTo.current;
    addedTo.current = null;
    const button = [...(boardRef.current?.querySelectorAll<HTMLElement>("[data-add-to]") ?? [])].find((b) => b.dataset.addTo === id);
    if (button && !button.contains(document.activeElement)) button.focus();
  }, [adding]);
  const showMore = useCallback((columnId: string) => setPages((p) => ({ ...p, [columnId]: (p[columnId] ?? 1) + 1 })), []);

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
        <Segmented
          ref={switcherRef}
          className="board-switcher"
          label={t("board.switcher")}
          value={shown ?? ""}
          onChange={setShownColumn}
          options={board.columns.map((c) => ({
            value: c.id,
            label: (
              <>
                {columnTitle(t, c)} <span className="board-switcher-count">{c.count}</span>
              </>
            ),
          }))}
        />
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
        <div ref={boardRef} className="board-grid" data-one-column={oneColumn || undefined} onFocus={wholeColumn}>
          {view.columns.map((col) => {
            if (shown && shown !== col.id) return null;
            const cards = columnCards(view, col.id);
            return (
              <BoardColumnView
                key={col.id}
                column={col}
                cards={shownOf(cards, col.id)}
                total={cards.length}
                lastId={cards.at(-1)?.id}
                board={board}
                work={work}
                refused={refused}
                mine={mine}
                editable={editable}
                elsewhere={!!elsewhere}
                filtered={filtered}
                doneTruncated={board.doneTruncated && col.category === "done"}
                over={drag?.spot.columnId === col.id}
                pickedId={picked?.cardId ?? null}
                draggingId={drag?.cardId ?? null}
                instructionsId={instructionsId}
                cardHref={cardHref}
                events={events}
                onShowMore={showMore}
                onAdd={add}
              />
            );
          })}
        </div>
        <DragOverlay dropAnimation={reducedMotion() ? null : DROP}>
          {dragged ? (
            <div className="board-card board-card-overlay" data-waits={needsPerson(dragged) || undefined}>
              <BoardCardBody card={dragged} work={dragged.task && work.get(dragged.task.id)} mine={isMine(mine, dragged)} />
            </div>
          ) : null}
        </DragOverlay>
      </DndContext>
      {addingTo && (
        <RequestDialog
          key={`${projectId}/${addingTo.id}`}
          target={{ kind: "card", projectId, column: { id: addingTo.id, title: columnTitle(t, addingTo) }, onCreated: created }}
          onClose={() => setAdding(null)}
        />
      )}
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
            expectMove();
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
  total,
  lastId,
  board,
  work,
  refused,
  mine,
  over,
  editable,
  elsewhere,
  filtered,
  doneTruncated,
  pickedId,
  draggingId,
  instructionsId,
  cardHref,
  events,
  onShowMore,
  onAdd,
}: {
  column: BoardColumn;
  /** The shown ones, the first of total. */
  cards: IssueCard[];
  total: number;
  lastId: string | undefined;
  board: Board;
  work: Map<string, QueueItem[]>;
  refused: Record<string, string>;
  mine: Set<string>;
  /** The dragged card would drop into this column. */
  over: boolean;
  editable: boolean;
  elsewhere: boolean;
  filtered: boolean;
  doneTruncated: boolean;
  pickedId: string | null;
  draggingId: string | null;
  instructionsId: string;
  cardHref?: (card: IssueCard) => string;
  events: CardEvents;
  onShowMore: (columnId: string) => void;
  /** "Add card" at the foot of the column: the board opens the form. */
  onAdd: (column: BoardColumn) => void;
}) {
  const { t } = useTranslation();
  const headingId = useId();
  const { setNodeRef, isOver } = useDroppable({ id: column.id });
  const title = columnTitle(t, column);
  const wip = wipState(column);
  const more = Math.min(total - cards.length, COLUMN_PAGE);
  // The button may be gone after a press, so the focus goes on to the first card it brought.
  const list = useRef<HTMLOListElement | null>(null);
  const focusFrom = useRef<number | null>(null);
  useLayoutEffect(() => {
    const from = focusFrom.current;
    if (from === null || cards.length <= from) return;
    focusFrom.current = null;
    list.current?.children[from]?.querySelector<HTMLElement>(".board-card-open")?.focus({ preventScroll: true });
  }, [cards.length]);
  return (
    <section className="board-column page-section" aria-labelledby={headingId} data-column={column.id} data-wip={wip} data-over={isOver || over || undefined}>
      <header className="section-head board-column-head">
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
        <ol
          ref={(el) => {
            setNodeRef(el);
            list.current = el;
          }}
          className="plain-list board-cards"
          aria-label={title}
        >
          {cards.map((c, i) => (
            <SortableCard
              key={c.id}
              card={c}
              columns={board.columns}
              work={c.task && work.get(c.task.id)}
              refused={refused[c.id]}
              mine={isMine(mine, c)}
              first={i === 0}
              last={c.id === lastId}
              editable={editable}
              elsewhere={elsewhere}
              picked={pickedId === c.id}
              dragging={draggingId === c.id}
              instructionsId={instructionsId}
              cardHref={cardHref}
              events={events}
            />
          ))}
        </ol>
      </SortableContext>
      {cards.length === 0 && <p className="board-column-empty muted">{filtered ? t("board.emptyColumnFiltered") : t("board.emptyColumn")}</p>}
      {more > 0 && (
        <div className="board-more">
          <p className="board-column-note muted">{t("board.showing", { shown: cards.length, count: total })}</p>
          <Button
            variant="ghost"
            className="board-add"
            aria-label={t("board.showMoreLabel", { count: more, column: title })}
            onClick={() => {
              focusFrom.current = cards.length;
              onShowMore(column.id);
            }}
          >
            {t("board.showMore", { count: more })}
          </Button>
        </div>
      )}
      {more <= 0 && column.shown !== undefined && column.shown < column.count && (
        <p className="board-column-note muted">{t("youtrackIssues.columnCut", { shown: column.shown, count: column.count })}</p>
      )}
      {doneTruncated && <p className="board-column-note muted">{t("board.doneTruncated")}</p>}
      {editable && !elsewhere && column.category !== "done" && <AddCard column={column} onAdd={onAdd} />}
    </section>
  );
}

/** Whether the caller may lift what a person has to settle on the card. */
const isMine = (mine: Set<string>, card: IssueCard) => {
  const waiting = personBlocker(card);
  return !!waiting && mine.has(`${card.key}\n${waiting.kind}`);
};

/** The other cards make room while one is dragged over them. */
const ROOM = { duration: DURATION.base, easing: EASE.move };

interface CardProps {
  card: IssueCard;
  columns: BoardColumn[];
  work?: QueueItem[];
  refused?: string;
  mine: boolean;
  /** Its place among all the cards of its column. */
  first: boolean;
  last: boolean;
  editable: boolean;
  elsewhere: boolean;
  picked: boolean;
  dragging: boolean;
  instructionsId: string;
  cardHref?: (card: IssueCard) => string;
  events: CardEvents;
}

const SortableCard = memo(function SortableCard(props: CardProps) {
  const { card, work, refused, mine, editable, picked, dragging } = props;
  const { setNodeRef, listeners, transform, transition } = useSortable({ id: card.id, disabled: !editable, transition: reducedMotion() ? null : ROOM });
  const style = { transform: CSS.Translate.toString(transform), transition };
  return (
    <li
      ref={setNodeRef}
      style={style}
      className="board-card"
      data-card={card.id}
      data-waits={needsPerson(card) || undefined}
      data-picked={picked || undefined}
      data-dragging={dragging || undefined}
      {...(editable ? listeners : {})}
    >
      <BoardCardBody card={card} work={work} refused={refused} mine={mine} link onDismiss={props.events.dismiss && (() => props.events.dismiss?.(card))} href={props.cardHref?.(card)} actions={editable && <CardActions {...props} />} />
    </li>
  );
});

function CardActions({ card, columns, first, last, elsewhere, picked, instructionsId, events }: CardProps) {
  const { t } = useTranslation();
  const items = [
    ...columns
      .filter((c) => c.id !== card.columnId && !(elsewhere && c.id === "other")) // "other" is no state of its own
      .map((c) => ({ id: c.id, label: t("board.moveToColumn", { column: columnTitle(t, c) }), onSelect: () => events.menuMove(card, c.id, "bottom") })),
    ...(elsewhere ? [] : [
    { id: "top", label: t("board.moveTop"), disabled: first, onSelect: () => events.menuMove(card, card.columnId, "top") },
    { id: "bottom", label: t("board.moveBottom"), disabled: last, onSelect: () => events.menuMove(card, card.columnId, "bottom") },
    ]),
  ];
  return (
    <div className="board-card-actions">
      <BareButton
        className="board-move-handle"
        data-move-handle
        aria-label={t("board.moveHandle", { key: card.key })}
        aria-describedby={instructionsId}
        aria-pressed={picked}
        onKeyDown={(e) => events.key(card, e)}
        onKeyUp={(e) => e.key === " " && e.preventDefault()} // Firefox clicks a button on Space's keyup
        onClick={(e) => events.click(card, e)}
      >
        <Icon of={dragIcon} />
      </BareButton>
      <Menu label={t("board.moveMenu", { key: card.key })} items={items} />
    </div>
  );
}
