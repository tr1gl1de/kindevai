import type { BlockerWhoKind, Board, BoardColumn, CardBlocker, IssueCard, IssuePriority, MoveIssueRequest } from "../../../api/types";

// KIN-245: the board's pure logic — column order, the neighbours a move sends, the optimistic board, the keyboard
// move steps and the filters kept in the URL. No I/O, no React: every rule here has a unit test.

export const PRIORITIES: readonly IssuePriority[] = ["critical", "high", "normal", "low"];

/** A column's cards in the server's order (GET …/board lists cards by column position, then rank). */
export function columnCards(board: Board, columnId: string): IssueCard[] {
  return board.issues.filter((c) => c.columnId === columnId);
}

/** Where a card goes: a column and its index among that column's other cards (the moving card left out). */
export interface Spot {
  columnId: string;
  index: number;
  /** The card being moved, left out of the target column when counting indexes. */
  cardId?: string;
}

const others = (board: Board, columnId: string, cardId?: string) =>
  columnCards(board, columnId).filter((c) => c.id !== cardId);

/**
 * The body of POST /api/issues/{key}/move for putting the card at index of the column: the visible cards around the
 * spot as afterId/beforeId (the server places it between them, or after/before the one given). Null for an unknown
 * card.
 */
export function moveRequest(board: Board, cardId: string, columnId: string, index: number): MoveIssueRequest | null {
  const moving = board.issues.find((c) => c.id === cardId);
  if (!moving) return null;
  const list = others(board, columnId, cardId);
  const at = Math.max(0, Math.min(index, list.length));
  const req: MoveIssueRequest = { columnId, version: moving.version };
  const after = list[at - 1];
  const before = list[at];
  if (after) req.afterId = after.id;
  if (before) req.beforeId = before.id;
  return req;
}

/** The board with the card moved (optimistic update before the server answers); counts follow the card. */
export function moveTo(board: Board, cardId: string, columnId: string, index: number): Board {
  const moving = board.issues.find((c) => c.id === cardId);
  if (!moving) return board;
  const from = moving.columnId;
  const moved = { ...moving, columnId };
  const issues: IssueCard[] = [];
  for (const col of board.columns) {
    const list = others(board, col.id, cardId);
    if (col.id === columnId) list.splice(Math.max(0, Math.min(index, list.length)), 0, moved);
    issues.push(...list);
  }
  // Cards of a column the board does not list (none expected) keep their place at the end.
  issues.push(...board.issues.filter((c) => c.id !== cardId && !board.columns.some((col) => col.id === c.columnId)));
  const columns =
    from === columnId
      ? board.columns
      : board.columns.map((c) =>
          c.id === from ? { ...c, count: Math.max(0, c.count - 1) } : c.id === columnId ? { ...c, count: c.count + 1 } : c,
        );
  return { ...board, columns, issues };
}

export type MoveKey = "ArrowUp" | "ArrowDown" | "ArrowLeft" | "ArrowRight";

/**
 * One arrow press while a card is picked up with the keyboard: Up/Down move it inside its column, Left/Right to the
 * neighbouring column at the same row (or that column's end). Stops at the edges.
 */
export function keyboardStep(board: Board, columnIds: readonly string[], spot: Spot, key: MoveKey): Spot {
  const len = (col: string) => others(board, col, spot.cardId).length;
  switch (key) {
    case "ArrowUp":
      return { columnId: spot.columnId, index: Math.max(0, spot.index - 1) };
    case "ArrowDown":
      return { columnId: spot.columnId, index: Math.min(len(spot.columnId), spot.index + 1) };
    case "ArrowLeft":
    case "ArrowRight": {
      const i = columnIds.indexOf(spot.columnId) + (key === "ArrowLeft" ? -1 : 1);
      const next = columnIds[i];
      if (next === undefined) return { columnId: spot.columnId, index: spot.index };
      return { columnId: next, index: Math.min(len(next), spot.index) };
    }
  }
}

/** The index a card has among the other cards of its column (its own spot). */
export function spotOf(board: Board, cardId: string): Spot | null {
  const c = board.issues.find((x) => x.id === cardId);
  if (!c) return null;
  return { columnId: c.columnId, index: columnCards(board, c.columnId).findIndex((x) => x.id === cardId), cardId };
}

// ---- filters (kept in the page URL, sent as the board API's query)

export interface BoardFilters {
  /** "", "agent", "none" or "user:<id>". */
  assignee: string;
  label: string;
  priority: IssuePriority | "";
  blocked: boolean;
  q: string;
}

const isPriority = (v: string): v is IssuePriority => (PRIORITIES as readonly string[]).includes(v);

export function readFilters(sp: URLSearchParams): BoardFilters {
  const priority = sp.get("priority") ?? "";
  return {
    assignee: sp.get("assignee") ?? "",
    label: sp.get("label") ?? "",
    priority: isPriority(priority) ? priority : "",
    blocked: sp.get("blocked") === "true",
    q: sp.get("q") ?? "",
  };
}

const FILTER_KEYS = ["assignee", "label", "priority", "blocked", "q"] as const;

/** Writes the filters into sp (empty ones removed); other parameters stay. */
export function writeFilters(f: BoardFilters, sp: URLSearchParams): URLSearchParams {
  for (const k of FILTER_KEYS) sp.delete(k);
  if (f.assignee) sp.set("assignee", f.assignee);
  if (f.label) sp.set("label", f.label);
  if (f.priority) sp.set("priority", f.priority);
  if (f.blocked) sp.set("blocked", "true");
  if (f.q.trim()) sp.set("q", f.q.trim());
  return sp;
}

export function activeFilterCount(f: BoardFilters): number {
  return [f.assignee, f.label, f.priority, f.blocked, f.q.trim()].filter(Boolean).length;
}

export const NO_FILTERS: BoardFilters = { assignee: "", label: "", priority: "", blocked: false, q: "" };

/** GET /api/projects/{id}/board with the filters as its query. */
export function boardPath(projectId: string, f: BoardFilters): string {
  const qs = writeFilters(f, new URLSearchParams()).toString();
  return `/api/projects/${encodeURIComponent(projectId)}/board${qs ? `?${qs}` : ""}`;
}

// ---- columns

export type WipState = "none" | "under" | "at" | "over";

/** A WIP limit only warns (RFC §6): over it the column is highlighted, moves still go through. */
export function wipState(c: Pick<BoardColumn, "count" | "wipLimit">): WipState {
  if (!c.wipLimit) return "none";
  if (c.count > c.wipLimit) return "over";
  return c.count === c.wipLimit ? "at" : "under";
}

/** The English names new boards get (KIN-241 stores them in English only): shown translated by category. */
export const DEFAULT_NAMES: Record<BoardColumn["category"], string> = {
  backlog: "Backlog",
  todo: "To do",
  in_progress: "In progress",
  review: "Review",
  blocked: "Blocked",
  done: "Done",
};

/** True when the column still has its default name, which the UI shows in the user's language. */
export const hasDefaultName = (c: Pick<BoardColumn, "name" | "category">) => DEFAULT_NAMES[c.category] === c.name;

/** Who can lift a blocker by doing something; "agent", "issue" and "system" are waits that need nobody here. */
const PEOPLE: readonly BlockerWhoKind[] = ["owner", "role", "task_worker", "user"];

/**
 * The blocker of the card that a person has to settle (KIN-586). A note is always somebody's to settle; a wait for
 * another card is not: that card says itself whether it waits for a person.
 */
export const personBlocker = (card: Pick<IssueCard, "blockers">): CardBlocker | undefined =>
  card.blockers?.find((b) => b.kind === "manual" || (b.kind !== "dependency" && PEOPLE.includes(b.who.kind)));

/** Whether the card stands out on the board: only when it waits for a person, never for work that goes on. */
export function needsPerson(card: Pick<IssueCard, "blockers" | "task">): boolean {
  const { state, blockReason } = card.task ?? {};
  return !!personBlocker(card) || state === "AWAITING_APPROVAL" || blockReason === "approval" || blockReason === "decision";
}

/** The narrowest line that takes the board's search, three lists and checkbox whole; under it they go into a sheet. */
export const FILTERS_IN_A_LINE = 940;
