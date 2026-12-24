import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { beforeAll, describe, expect, it } from "vitest";
import type { TFunction } from "i18next";
import type { Blocker, TaskState, WaitReason } from "../../api/types";
import { createI18n, loadFullCatalogue, type Locale } from "../../i18n";
import { en } from "../../i18n/locales/en";
import { ru } from "../../i18n/locales/ru";
import { countGroups, groupFromAddress, groupWord, holdsByTask, OWNER_STATES, ownerState, stateLine, stateWord, type Hold } from "./ownerState";

// KIN-590: ten states of the server, one table of words. The states and reasons are read from the Go code, so one added
// there fails here until it has a word.

const go = readFileSync(join(dirname(fileURLToPath(import.meta.url)), "../../../../internal/workflow/domain/task.go"), "utf8");
const goStates = [...go.matchAll(/\bTask[A-Z]\w*\s+TaskState\s*=\s*"([A-Z_]+)"/g)].map((m) => m[1] as TaskState);
const goReasons = [...go.matchAll(/\bWait[A-Z]\w*\s+WaitReason\s*=\s*"([a-z_]+)"/g)].map((m) => m[1] as WaitReason);

const t: Record<Locale, TFunction> = {} as Record<Locale, TFunction>;
beforeAll(async () => {
  for (const lng of ["en", "ru"] as const) {
    const i18n = await createI18n({ lng });
    await loadFullCatalogue(i18n);
    t[lng] = i18n.t;
  }
});

const hold = (kind: Hold["kind"], who: Hold["who"], more: Partial<Hold> = {}): Hold => ({ kind, who, ...more });
const owner = { kind: "owner" } as const;
const system = { kind: "system" } as const;

describe("the words of the server's states", () => {
  it("reads the states and reasons of the Go code", () => {
    expect(goStates).toHaveLength(10);
    expect(goReasons).toHaveLength(7);
  });

  it("shows every server state as one of the owner's states", () => {
    const table = Object.fromEntries(goStates.map((s) => [s, stateWord(t.ru, ownerState(s), true)]));
    expect(table).toEqual({
      CREATED: "Готовится",
      ANALYZING: "Готовится",
      READY: "Готовится",
      AWAITING_APPROVAL: "Ждёт вас",
      RUNNING: "В работе",
      VERIFYING: "В работе",
      BLOCKED: "Ждёт",
      COMPLETED: "Готово",
      FAILED: "Не получилось",
      CANCELLED: "Закрыта",
    });
    expect(goStates.map((s) => stateWord(t.en, ownerState(s), true))).toEqual(
      goStates.map((s) => ({ CREATED: "Preparing", ANALYZING: "Preparing", READY: "Preparing", AWAITING_APPROVAL: "Waiting for you",
        RUNNING: "In progress", VERIFYING: "In progress", BLOCKED: "Waiting", COMPLETED: "Done", FAILED: "Failed", CANCELLED: "Closed" })[s]),
    );
  });

  it("splits a stopped task by who lifts it", () => {
    const shown = Object.fromEntries(goReasons.map((r) => [r, stateWord(t.ru, ownerState("BLOCKED", { reason: r }), true)]));
    expect(shown).toEqual({
      approval: "Ждёт вас", ci: "Ждёт вас", decision: "Ждёт вас", agent: "Ждёт вас",
      runner: "В работе", network: "В работе", cli_limit: "В работе",
    });
  });

  it("says why, where a wait that ends by itself reads as work", () => {
    expect(stateLine(t.ru, "BLOCKED", { reason: "network" }, true)).toBe(`В работе · ${ru.tasks.block_network}`);
    expect(stateLine(t.ru, "BLOCKED", { reason: "approval" }, true)).toBe("Ждёт вас");
    expect(stateLine(t.ru, "RUNNING", {}, true)).toBe("В работе");
  });

  it("has an exact word for every state and reason in both languages", () => {
    for (const cat of [en.tasks, ru.tasks] as Record<string, string>[]) {
      const exact = goStates.map((s) => cat[`state_${s}`]);
      expect(exact.every(Boolean)).toBe(true);
      expect(new Set(exact).size).toBe(goStates.length); // the details tell apart what the short word joins
      expect(goReasons.filter((r) => !cat[`block_${r}`])).toEqual([]);
    }
  });
});

describe("what holds a task", () => {
  it("shows a wait for a person whatever the server's state", () => {
    const decision = hold("decision", { kind: "task_worker" }, { actionable: true });
    expect(ownerState("RUNNING", { holds: [decision] }).state).toBe("waiting");
    expect(ownerState("VERIFYING", { holds: [hold("approval_merge", owner)] })).toEqual({ state: "waiting", who: owner, you: undefined });
  });

  it("prefers the hold the reader lifts", () => {
    const x = ownerState("BLOCKED", { holds: [hold("runner_offline", owner), hold("decision", { kind: "task_worker" }, { actionable: true })] });
    expect(stateWord(t.en, x, false)).toBe("Waiting for you");
  });

  it("names who is waited for when it is not the reader", () => {
    const x = ownerState("AWAITING_APPROVAL");
    expect(stateWord(t.ru, x, false)).toBe("Ждёт владельца");
    expect(stateWord(t.en, ownerState("BLOCKED", { holds: [hold("runner_offline", owner, { actionable: false })] }), false)).toBe("Waiting for the Owner");
  });

  it("keeps a wait that ends by itself apart from one for a person", () => {
    expect(ownerState("BLOCKED", { reason: "runner", holds: [hold("runners_at_limit", system)] }).state).toBe("working");
    // The machine is off: the reason alone would call it a wait that ends by itself.
    expect(ownerState("BLOCKED", { reason: "runner", holds: [hold("runner_offline", owner)] }).state).toBe("waiting");
  });

  it("ignores a link to another card, a note, and a hold of an earlier state", () => {
    expect(ownerState("RUNNING", { holds: [hold("dependency", { kind: "issue" }), hold("manual", { kind: "user", label: "Ann" })] }).state).toBe("working");
    expect(ownerState("RUNNING", { holds: [hold("approval_plan", owner, { taskState: "AWAITING_APPROVAL" })] }).state).toBe("working");
  });

  it("never reopens a task that is over", () => {
    for (const s of ["COMPLETED", "FAILED", "CANCELLED"] as const) {
      expect(ownerState(s, { reason: "approval", holds: [hold("failed", { kind: "task_worker" }, { actionable: true })] })).toEqual(ownerState(s));
    }
  });
});

describe("filters and counters", () => {
  it("opens addresses saved with a server state", () => {
    expect(goStates.map(groupFromAddress)).toEqual(goStates.map((s) => ownerState(s).state));
    expect(OWNER_STATES.map(groupFromAddress)).toEqual([...OWNER_STATES]);
    expect(["", "constructor", "ready", "<b>"].map(groupFromAddress)).toEqual(["", "", "", ""]);
  });

  it("counts each task in the group its badge shows", () => {
    const b = (taskId: string, taskState: TaskState, h: Hold) => ({ ...h, taskId, taskState }) as Blocker;
    const blockers = [
      b("a", "BLOCKED", hold("runner_offline", owner)),
      b("a", "BLOCKED", hold("runners_at_limit", system)), // the same task is counted once
      b("b", "BLOCKED", hold("runners_at_limit", system)),
      b("c", "RUNNING", hold("decision", owner)),
    ];
    const counts = [{ state: "BLOCKED", count: 2 }, { state: "RUNNING", count: 2 }, { state: "READY", count: 1 }, { state: "COMPLETED", count: 4 }] as const;
    const got = Object.fromEntries(countGroups([...counts], blockers, true).groups.map((x) => [x.state, x.count]));
    expect(got).toEqual({ preparing: 1, waiting: 2, working: 2, done: 4 });
    const byTask = holdsByTask(blockers);
    expect(ownerState("BLOCKED", { holds: byTask.get("a") }).state).toBe("waiting");
    expect(ownerState("BLOCKED", { holds: byTask.get("b") }).state).toBe("working");
  });

  it("counts a stopped task apart while it is not known what holds it", () => {
    const counts = [{ state: "BLOCKED", count: 3 }, { state: "AWAITING_APPROVAL", count: 1 }, { state: "FAILED", count: 1 }] as const;
    expect(countGroups([...counts], undefined, false)).toEqual({ groups: [{ state: "waiting", count: 1 }, { state: "failed", count: 1 }], unknown: 3 });
    // A cut list still tells what it holds.
    const some = [{ ...hold("decision", owner), taskId: "a", taskState: "BLOCKED" }] as Blocker[];
    expect(countGroups([...counts], some, false)).toEqual({ groups: [{ state: "waiting", count: 2 }, { state: "failed", count: 1 }], unknown: 2 });
  });

  it("does not promise a member that a group waits for them", () => {
    expect(groupWord(t.ru, "waiting", true)).toBe("Ждёт вас");
    expect(groupWord(t.ru, "waiting", false)).toBe("Ждёт человека");
    expect(groupWord(t.en, "done", false)).toBe("Done");
  });
});

// KIN-627: the server picks a group's tasks by the same rule; this table is read by the Go test too (ownerstate_test.go).
describe("the table shared with the server", () => {
  type Row = { state: TaskState; reason: WaitReason | ""; none: string; system: string; person: string };
  const { rows } = JSON.parse(readFileSync(join(dirname(fileURLToPath(import.meta.url)), "../../../../internal/workflow/domain/testdata/owner_states.json"), "utf8")) as { rows: Row[] };
  const byPerson = hold("approval_plan", owner);
  const bySystem = hold("network", system);

  it("covers every state and reason", () => {
    expect(new Set(rows.map((r) => `${r.state}/${r.reason}`)).size).toBe(goStates.length * (goReasons.length + 1));
  });

  it("gives the group the badge shows", () => {
    for (const r of rows) {
      const reason = r.reason || undefined;
      const got = [[], [bySystem], [byPerson], [bySystem, byPerson]].map((holds) => ownerState(r.state, { reason, holds }).state);
      expect([r.state, r.reason, ...got]).toEqual([r.state, r.reason, r.none, r.system, r.person, r.person]);
    }
  });
});
