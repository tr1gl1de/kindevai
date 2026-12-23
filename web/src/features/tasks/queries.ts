import { useQuery, type InfiniteData, type QueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { TaskDetail, TaskList, TaskState } from "../../api/types";

// KIN-284: what the first visit (menu, project tree, Overview) reads; the pages' hooks stay in api.ts, which re-exports these.

export interface TaskFilter {
  projectId: string; // "" = every visible project
  state: string; // "" = all states; several with commas
  group?: string; // a group of the owner's states, picked by the server (KIN-627)
  counts?: boolean; // ask for the groups' sizes
}

export const keys = {
  all: ["tasks"] as const,
  list: (f: TaskFilter) => ["tasks", "list", f.projectId, f.state, f.group ?? "", !!f.counts] as const,
  pages: (f: TaskFilter) => ["tasks", "pages", f.projectId, f.state, f.group ?? ""] as const,
  one: (id: string) => ["tasks", "one", id] as const,
  approvals: (id: string) => ["approvals", "task", id] as const,
  revision: (id: string, n: number, base: number) => ["tasks", "revision", id, n, base] as const,
};

/** The project of a task as a list of tasks read before has it (KIN-579). */
export function listedProject(client: QueryClient, taskId: string): string | null {
  const read = [
    ...client.getQueriesData<TaskList>({ queryKey: [...keys.all, "list"] }).map(([, l]) => l),
    ...client.getQueriesData<InfiniteData<TaskList>>({ queryKey: [...keys.all, "pages"] }).flatMap(([, d]) => d?.pages ?? []),
  ];
  for (const list of read) {
    const found = list?.tasks.find((x) => x.id === taskId);
    if (found) return found.projectId;
  }
  return null;
}

export const path = (id: string) => `/api/tasks/${encodeURIComponent(id)}`;

const terminal: TaskState[] = ["COMPLETED", "FAILED", "CANCELLED"];
export const isTerminal = (s: TaskState) => terminal.includes(s);

/** How often task views refresh while work is going on. */
export const LIVE_REFRESH_MS = 3000;
/** A closed task keeps refreshing briefly: the runner reports a cancelled process's end a few seconds later. */
const SETTLE_MS = 60_000;

/** The task still moves: what is shown of it keeps refreshing. */
export function live(d: TaskDetail | undefined): boolean {
  if (!d) return false;
  if (!isTerminal(d.task.state) || d.time.agentStatus === "running") return true;
  return d.time.agentStatus === "incomplete" && Date.now() - Date.parse(d.task.updatedAt) < SETTLE_MS;
}

export function listPath(f: TaskFilter, cursor = "") {
  const qs = new URLSearchParams();
  for (const [key, value] of [["projectId", f.projectId], ["state", f.state], ["group", f.group], ["counts", f.counts ? "1" : ""], ["cursor", cursor]] as const) {
    if (value) qs.set(key, value);
  }
  return `/api/tasks?${qs.toString()}`;
}

/** A list with work going on in it is read again. */
export const moves = (l: TaskList | undefined) => !!l?.tasks.some((t) => !isTerminal(t.state) || t.time.running);

/** How often what takes the server's read of every hold is asked again (KIN-627): a group, the figures. */
export const DERIVED_REFRESH_MS = 15_000;

/** The project's figures and its tasks' groups: their own read, made now and then (KIN-627). */
export function useTaskCounts(projectId: string) {
  const f = { projectId, state: "", counts: true };
  return useQuery({
    queryKey: keys.list(f),
    queryFn: ({ signal }) => api<TaskList>("GET", listPath(f), undefined, signal),
    refetchInterval: DERIVED_REFRESH_MS,
  });
}

/** poll = false: no polling (the sidebar tree, KIN-136); the list still refreshes when it is opened again. */
export function useTasks(f: TaskFilter, poll = true, enabled = true) {
  return useQuery({
    queryKey: keys.list(f),
    enabled,
    queryFn: ({ signal }) => api<TaskList>("GET", listPath(f), undefined, signal),
    refetchInterval: (q) => (poll && moves(q.state.data) ? LIVE_REFRESH_MS : false),
  });
}

export function useTask(id: string, enabled = true) {
  return useQuery({
    queryKey: keys.one(id),
    enabled,
    queryFn: ({ signal }) => api<TaskDetail>("GET", path(id), undefined, signal),
    refetchInterval: (q) => (live(q.state.data) ? LIVE_REFRESH_MS : false),
  });
}
