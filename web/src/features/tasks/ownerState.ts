import type { TFunction } from "i18next";
import type { Blocker, BlockerWho, CardBlocker, TaskState, WaitReason } from "../../api/types";
import { waitsFor } from "../blockers/who";

// KIN-590: the one table from the server's states to the words a person reads. The API, the database and the audit keep
// the ten states; every badge, filter and counter goes through here, so they agree. Part of the first visit: no React.
// The server picks and counts the task list's groups by the same rule (KIN-627, internal/workflow/domain/ownerstate.go);
// its testdata/owner_states.json is read by both tests.

export const OWNER_STATES = ["preparing", "waiting", "working", "done", "failed", "closed"] as const;
export type OwnerState = (typeof OWNER_STATES)[number];

/** What holds a task, as the blockers or a board card name it. */
export type Hold = Pick<CardBlocker, "kind" | "who"> & { actionable?: boolean; taskState?: TaskState };

/** What is known besides the state: the reason of BLOCKED, and what holds the task where that was read. */
export interface Held {
  reason?: WaitReason;
  holds?: readonly Hold[];
}

/** The state shown: for "waiting" also who has to act, when that is known. */
export interface Shown {
  state: OwnerState;
  who?: BlockerWho;
  /** The server's own word that it waits for the caller; absent when it did not say. */
  you?: boolean;
}

const BY_STATE: Record<TaskState, OwnerState> = {
  CREATED: "preparing",
  ANALYZING: "preparing",
  READY: "preparing",
  AWAITING_APPROVAL: "waiting",
  RUNNING: "working",
  VERIFYING: "working",
  BLOCKED: "waiting", // unless what holds it ends by itself, below
  COMPLETED: "done",
  FAILED: "failed",
  CANCELLED: "closed",
};

/** Who lifts a wait when only its reason is known (the server's rules, internal/tracker/app/blockers.go); null: it ends by itself. */
const BY_REASON: Record<WaitReason, BlockerWho | null> = {
  approval: { kind: "owner" },
  decision: { kind: "task_worker" },
  ci: { kind: "role" },
  agent: { kind: "owner" },
  runner: null,
  network: null,
  cli_limit: null,
};

/** Whether a text of the API names a task state. */
export const isTaskState = (x: string | undefined): x is TaskState => !!x && Object.hasOwn(BY_STATE, x);

const OVER: readonly OwnerState[] = ["done", "failed", "closed"];

/** A hold a person lifts. A link to another card and a note are about the card, not about the task's work. */
const byPerson = (h: Hold) => h.kind !== "dependency" && h.kind !== "manual" && h.who.kind !== "system";

/** The server's state, and what holds the task, as one of the owner's states. */
export function ownerState(state: TaskState, { reason, holds }: Held = {}): Shown {
  const usual = BY_STATE[state];
  if (OVER.includes(usual)) return { state: usual };
  // A hold read before the task's last change no longer holds.
  const own = (holds ?? []).filter((h) => (!h.taskState || h.taskState === state) && h.kind !== "dependency" && h.kind !== "manual");
  const person = own.find((h) => byPerson(h) && h.actionable) ?? own.find(byPerson);
  if (person) return { state: "waiting", who: person.who, you: person.actionable };
  if (state === "AWAITING_APPROVAL") return { state: "waiting", who: BY_REASON.approval! };
  if (state !== "BLOCKED") return { state: usual };
  if (own.length > 0) return { state: "working" }; // everything that holds it ends by itself
  if (!reason) return { state: "waiting" };
  const who = BY_REASON[reason];
  return who ? { state: "waiting", who } : { state: "working" };
}

/**
 * The state shown beside a group the server gave the task (KIN-627): the server read every hold, so its group stands.
 * Who has to act is told only by the holds read here; where they disagree, nobody is named.
 */
export const inGroup = (shown: Shown, group?: OwnerState): Shown => (!group || group === shown.state ? shown : { state: group });

/** The word of a state. `owner`: the reader is the Owner, who may lift whatever a role may. */
export function stateWord(t: TFunction, x: Shown, owner: boolean): string {
  if (x.state !== "waiting") return t(`tasks.owner_${x.state}`);
  if (!x.who) return t("tasks.owner_waits");
  return waitsFor(t, x.who, x.you ?? (owner && x.who.kind !== "user"));
}

/** The name of a state as a group: a filter, a counter. Others than the Owner see there what waits for somebody else too. */
export const groupWord = (t: TFunction, s: OwnerState, owner: boolean): string =>
  s === "waiting" ? t(owner ? "blockers.waits_you" : "blockers.waits_person") : t(`tasks.owner_${s}`);

/** The word where no reason stands beside it (a palette row): a wait that ends by itself says what it is for. */
export function stateLine(t: TFunction, state: TaskState, held: Held, owner: boolean): string {
  const x = ownerState(state, held);
  const word = stateWord(t, x, owner);
  return state === "BLOCKED" && x.state === "working" && held.reason ? `${word} · ${t(`tasks.block_${held.reason}`)}` : word;
}

/** A group from the address: its own name, or a server state of an address saved before KIN-590; "" for anything else. */
export function groupFromAddress(raw: string): OwnerState | "" {
  if ((OWNER_STATES as readonly string[]).includes(raw)) return raw as OwnerState;
  return Object.hasOwn(BY_STATE, raw) ? BY_STATE[raw as TaskState] : "";
}

/** The holds of each task, from one read of the blockers. */
export function holdsByTask(blockers: readonly Blocker[] | undefined): Map<string, Blocker[]> {
  const out = new Map<string, Blocker[]>();
  for (const b of blockers ?? []) {
    if (!b.taskId) continue;
    const list = out.get(b.taskId);
    if (list) list.push(b);
    else out.set(b.taskId, [b]);
  }
  return out;
}

/**
 * The server's counts per state as the owner's groups. A count does not say what holds its tasks; the blockers do, so
 * each held task moves to the group its badge shows. `known`: the blockers were read, all of them. If not, who lifts a
 * BLOCKED task is unknown: it is counted apart, never as waiting for a person.
 */
export function countGroups(counts: readonly { state: TaskState; count: number }[], blockers: readonly Blocker[] | undefined, known: boolean): { groups: { state: OwnerState; count: number }[]; unknown: number } {
  const left = new Map(counts.map((c) => [c.state, c.count]));
  const n = new Map<OwnerState, number>();
  const add = (s: OwnerState, by: number) => n.set(s, (n.get(s) ?? 0) + by);
  for (const holds of holdsByTask(blockers).values()) {
    const state = holds[0]!.taskState;
    const rest = state && left.get(state);
    if (!state || !rest) continue; // counted a moment earlier or later than the blockers
    left.set(state, rest - 1);
    add(ownerState(state, { holds }).state, 1);
  }
  let unknown = 0;
  for (const [state, count] of left) {
    if (state === "BLOCKED" && !known) unknown += count;
    else add(ownerState(state).state, count);
  }
  return { groups: OWNER_STATES.map((state) => ({ state, count: n.get(state) ?? 0 })).filter((x) => x.count > 0), unknown };
}
