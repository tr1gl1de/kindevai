import type { BoardColumn, ColumnCategory, TaskState, TrackerSettings, TrackerSettingsRequest } from "../../../api/types";

// KIN-248: the draft of the board settings form and its translation to and from the API.

export const CATEGORIES: ColumnCategory[] = ["backlog", "todo", "in_progress", "review", "blocked", "done"];
/** Task states in the order a task goes through them. */
export const TASK_STATES: TaskState[] = [
  "CREATED", "ANALYZING", "READY", "AWAITING_APPROVAL", "RUNNING", "VERIFYING", "BLOCKED", "FAILED", "COMPLETED", "CANCELLED",
];

/** Limits of internal/tracker/domain. */
export const MAX_COLUMNS = 12;
export const MAX_NAME = 40;

/** The English names new boards get (stored in English only): the UI shows them in the user's language. */
const DEFAULT_NAMES: Record<ColumnCategory, string> = {
  backlog: "Backlog",
  todo: "To do",
  in_progress: "In progress",
  review: "Review",
  blocked: "Blocked",
  done: "Done",
};

export interface ColumnDraft {
  /** Stable React key: the column's id, or a local one for a new column. */
  uid: string;
  id?: string;
  /** null: the category's default name, shown in the user's language. */
  name: string | null;
  category: ColumnCategory;
  wip: string;
}

export interface Draft {
  key: string;
  columns: ColumnDraft[];
  /** "" = off. */
  autoRun: string;
  /** Every task state's category; "" leaves the card in place. */
  states: Record<string, ColumnCategory | "">;
}

/** The category's name in the user's language, which is also its default column's name. */
export type CategoryName = (c: ColumnCategory) => string;

export const hasDefaultName = (c: Pick<BoardColumn, "name" | "category">) => DEFAULT_NAMES[c.category] === c.name;
export const columnName = (c: Pick<ColumnDraft, "name" | "category">, categoryName: CategoryName) => c.name ?? categoryName(c.category);
/** A stored column's name as shown: default names translated, others as written. */
export const storedName = (c: Pick<BoardColumn, "name" | "category">, categoryName: CategoryName) =>
  hasDefaultName(c) ? categoryName(c.category) : c.name;

export function toDraft(s: TrackerSettings): Draft {
  return {
    key: s.key,
    columns: s.columns.map((c) => ({
      uid: c.id,
      id: c.id,
      name: hasDefaultName(c) ? null : c.name,
      category: c.category,
      wip: c.wipLimit ? String(c.wipLimit) : "",
    })),
    autoRun: s.autoRunColumnId ?? "",
    states: Object.fromEntries(TASK_STATES.map((st) => [st, s.stateMap[st] ?? s.defaultStateMap[st] ?? ""])),
  };
}

/** The PUT body for a draft over the settings it was made from (their token, provider and default state map). */
export function toRequest(base: TrackerSettings, d: Draft, categoryName: CategoryName): TrackerSettingsRequest {
  const stateMap: Partial<Record<TaskState, ColumnCategory>> = {};
  for (const st of TASK_STATES) {
    const c = d.states[st];
    if (c && c !== base.defaultStateMap[st]) stateMap[st] = c;
  }
  return {
    version: base.version,
    provider: base.provider,
    key: d.key.trim(),
    ...(d.autoRun ? { autoRunColumnId: d.autoRun } : {}),
    stateMap,
    columns: d.columns.map((c) => {
      const name = columnName(c, categoryName).trim();
      return {
        ...(c.id ? { id: c.id } : {}),
        // A default name typed back in the user's language is the default again.
        name: name === categoryName(c.category) ? DEFAULT_NAMES[c.category] : name,
        category: c.category,
        ...(c.wip.trim() ? { wipLimit: Number(c.wip) } : {}),
      };
    }),
  };
}

export const validKey = (k: string) => /^[A-Z][A-Z0-9]{1,9}$/.test(k.trim());
export const validName = (n: string) => n.trim() !== "" && [...n.trim()].length <= MAX_NAME;
export const validWip = (w: string) => w.trim() === "" || /^[1-9]\d{0,3}$/.test(w.trim());

/** The column a card goes to for a category: the first one of it, like the server's write-back. */
export const firstOf = <C extends { category: ColumnCategory }>(columns: C[], c: ColumnCategory) => columns.find((x) => x.category === c);

export function moved<T>(list: T[], from: number, to: number): T[] {
  const out = [...list];
  const [x] = out.splice(from, 1);
  if (x !== undefined) out.splice(to, 0, x);
  return out;
}
