// KIN-373: the concept's world: a snapshot of the demo data (demo.json, taken from `make demo`) and what a person does with it.
import demo from "./demo.json" with { type: "json" };

export interface Step {
  key: string;
  title: string;
  repository: string;
  scope: string[];
  state: string;
  files: string[];
  tests: string;
  machine: string;
  agent: string;
}
export interface Task {
  id: string;
  key: string;
  title: string;
  project: string;
  state: string;
  updatedAt: string;
  risk: string;
  revision: number;
  hash: string;
  summary: string;
  steps: Step[];
  prs: { number: number; repository: string; ci: string; merge: string }[];
  blocker: { kind: string; detail: string; mine: boolean; since: string } | null;
  approvals: { id: string; scope: string; findings: { category: string; path: string }[] }[];
}

export const NOW = Date.parse(demo.now);
export const TASKS = demo.tasks as Task[];
export const PROJECTS = [...new Set(TASKS.map((t) => t.project))].sort();
export const byTitle = (title: string) => TASKS.find((t) => t.title === title)!;

/** The tasks of the five moments. */
export const WORKING = byTitle("Add Apple Pay to checkout");
export const REVIEW = byTitle("Backfill job for the Q3 ledger");
export const PLAN = byTitle("Encrypt card fingerprints at rest");
export const STUCK = byTitle("Settle payouts in the merchant's currency");

export type Group = "you" | "working" | "next" | "done";
export const GROUPS: { id: Group; label: string }[] = [
  { id: "you", label: "Нужны вы" },
  { id: "working", label: "Агенты работают" },
  { id: "next", label: "Дальше по очереди" },
  { id: "done", label: "Готово" },
];

export function groupOf(t: Task): Group {
  if (t.state === "COMPLETED" || t.state === "CANCELLED") return "done";
  if (t.blocker?.mine || t.state === "FAILED") return "you";
  if (t.state === "RUNNING" || t.state === "ANALYZING" || t.state === "VERIFYING") return "working";
  return "next";
}

/** What a task is doing, as a person would say it. */
export function saying(t: Task): string {
  const step = t.steps.find((s) => s.state === "RUNNING");
  switch (t.blocker?.kind) {
    case "approval_plan":
      return "План готов, можно начинать?";
    case "approval_merge":
      return "Всё сделано, сливаем?";
    case "merge_failed":
      return "Не слилось: в dev поменяли тот же файл";
    case "failed":
      return "Один тест из 212 не прошёл";
    case "review_findings":
      return "Проверяющий вернул код второй раз";
    case "pinned_runner_offline":
      return "Ждёт машину win-ws-07, она не в сети";
    case "planning_queued":
      return "Ждёт свободного агента, чтобы составить план";
  }
  if (step) return `Агент делает: ${step.title}`;
  if (t.state === "READY") return "План есть, ждёт свободного агента";
  if (t.state === "CREATED") return "Ещё не начинали";
  if (t.state === "CANCELLED") return "Отменена";
  return "Слито в dev";
}

/** The order people need them in: decisions, what stands still, the rest; the longest wait first. */
const weight = (t: Task) => (t.blocker?.kind === "approval_merge" ? 0 : t.blocker?.kind === "approval_plan" ? 1 : 2);
export const tasksOf = (group: Group) =>
  TASKS.filter((t) => groupOf(t) === group).sort((a, b) => (group === "you" ? weight(a) - weight(b) || a.updatedAt.localeCompare(b.updatedAt) : b.updatedAt.localeCompare(a.updatedAt)));

export function ago(iso: string): string {
  const min = Math.max(1, Math.round((NOW - Date.parse(iso)) / 60_000));
  if (min < 60) return `${min} мин`;
  if (min < 24 * 60) return `${Math.round(min / 60)} ч`;
  return `${Math.round(min / 1440)} дн.`;
}

/** Things that stand still and are not tasks (the demo's open alerts). */
export interface Problem {
  id: string;
  tone: "danger" | "warning";
  what: string;
  why: string;
  to: string;
  where: string;
}
export const PROBLEMS: Problem[] = [
  ...tasksOf("you")
    .filter((t) => !t.blocker?.kind.startsWith("approval"))
    .map((t): Problem => ({ id: t.id, tone: t.blocker?.kind === "pinned_runner_offline" ? "warning" : "danger", what: saying(t), why: t.title, to: `/tasks/${t.id}`, where: t.key })),
  { id: "win", tone: "warning", what: "Машина win-ws-07 не отвечает", why: "Из-за неё стоит 1 задача", to: "/machines", where: "Машины" },
  { id: "disk", tone: "warning", what: "На anna-macbook почти кончилось место", why: "Занят 91 % диска с рабочими копиями", to: "/machines", where: "Машины" },
];
export const WAITING = tasksOf("you").length + 2;
