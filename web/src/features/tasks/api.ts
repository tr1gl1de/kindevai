import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { Approval, MockScenario, RevisionDiff, TaskDetail, TaskList, TaskState } from "../../api/types";

export interface TaskFilter {
  projectId: string; // "" = every visible project
  state: string; // "" = all states; several with commas
}

const keys = {
  all: ["tasks"] as const,
  list: (f: TaskFilter) => ["tasks", "list", f.projectId, f.state] as const,
  one: (id: string) => ["tasks", "one", id] as const,
  approvals: (id: string) => ["approvals", "task", id] as const,
  revision: (id: string, n: number, base: number) => ["tasks", "revision", id, n, base] as const,
};

export const path = (id: string) => `/api/tasks/${encodeURIComponent(id)}`;

const terminal: TaskState[] = ["COMPLETED", "FAILED", "CANCELLED"];
export const isTerminal = (s: TaskState) => terminal.includes(s);

/** How often task views refresh while work is going on. */
export const LIVE_REFRESH_MS = 3000;
/** A closed task keeps refreshing briefly: the runner reports a cancelled process's end a few seconds later. */
const SETTLE_MS = 60_000;

function live(d: TaskDetail | undefined): boolean {
  if (!d) return false;
  if (!isTerminal(d.task.state) || d.time.agentStatus === "running") return true;
  return d.time.agentStatus === "incomplete" && Date.now() - Date.parse(d.task.updatedAt) < SETTLE_MS;
}

/** poll = false: no polling (the sidebar tree, KIN-136); the list still refreshes when it is opened again. */
export function useTasks(f: TaskFilter, poll = true, enabled = true) {
  const qs = new URLSearchParams();
  if (f.projectId) qs.set("projectId", f.projectId);
  if (f.state) qs.set("state", f.state);
  return useQuery({
    queryKey: keys.list(f),
    enabled,
    queryFn: ({ signal }) => api<TaskList>("GET", `/api/tasks?${qs.toString()}`, undefined, signal),
    refetchInterval: (q) =>
      poll && q.state.data?.tasks.some((t) => !isTerminal(t.state) || t.time.running) ? LIVE_REFRESH_MS : false,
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

/** The list of the task's project, with the task in it: the list leaves out what is over unless asked (KIN-277). */
export const tasksPath = (t: { projectId: string; state: TaskState }) =>
  `/tasks?projectId=${encodeURIComponent(t.projectId)}${t.state === "COMPLETED" || t.state === "CANCELLED" ? "&state=all" : ""}`;

/** The page of plan revision n of a task and its diff (KIN-97). */
export const revisionPath = (taskId: string, n: number) => `/tasks/${encodeURIComponent(taskId)}/plan/revisions/${n}`;

/** Plan revision n of a task compared with revision base (0 = the previous one). */
export function useRevisionDiff(id: string, n: number, base: number) {
  const qs = base > 0 ? `?base=${base}` : "";
  return useQuery({
    queryKey: keys.revision(id, n, base),
    enabled: n > 0,
    queryFn: ({ signal }) => api<RevisionDiff>("GET", `${path(id)}/revisions/${n}${qs}`, undefined, signal),
  });
}

/** The task's approvals (visible to the Owner and project admins only). */
export function useTaskApprovals(id: string, enabled: boolean) {
  return useQuery({
    queryKey: keys.approvals(id),
    enabled,
    queryFn: ({ signal }) => api<Approval[]>("GET", `/api/approvals?taskId=${encodeURIComponent(id)}`, undefined, signal),
  });
}

function useTaskAction<V>(id: string, fn: (v: V) => Promise<TaskDetail>) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSuccess: (d) => qc.setQueryData(keys.one(id), d),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: ["blockers"] }); // the action may have lifted what held the task
      return qc.invalidateQueries({ queryKey: keys.all });
    },
  });
}

export function useCreateTask() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: { projectId: string; title: string }) => api<TaskDetail>("POST", "/api/tasks", body),
    onSettled: (_d, _e, body) => {
      // KIN-296: the task has a card on the built-in board. The board's key (boardKey) is spelled out: this module is
      // in the first load, and importing it would pull the board in as well.
      void qc.invalidateQueries({ queryKey: ["board", body.projectId] });
      return qc.invalidateQueries({ queryKey: keys.all });
    },
  });
}

export const useMockRun = (id: string) =>
  useTaskAction(id, (scenario: MockScenario) => api<TaskDetail>("POST", `${path(id)}/mock-run`, { scenario }));
/** Starts the AI planner (KIN-34): the task goes ANALYZING with a new planning run. */
export const usePlanTask = (id: string) => useTaskAction(id, () => api<TaskDetail>("POST", `${path(id)}/plan`));
export const useCancelTask = (id: string) =>
  useTaskAction(id, (reason: string) => api<TaskDetail>("POST", `${path(id)}/cancel`, { reason }));
export const useRetryTask = (id: string) => useTaskAction(id, () => api<TaskDetail>("POST", `${path(id)}/retry`, {}));
/** Resumes a task BLOCKED on CI (KIN-105): it verifies again and CI is checked at once. */
export const useResumeCI = (id: string) => useTaskAction(id, () => api<TaskDetail>("POST", `${path(id)}/resume`, {}));
/** Retries the refused merge of a task BLOCKED on CI (KIN-105); the merge gate still applies. */
export const useRetryMerge = (id: string) =>
  useTaskAction(id, () => api<TaskDetail>("POST", `${path(id)}/retry-merge`, {}));

/** The Owner's explicit merge of pull requests without CI checks (KIN-113); the merge gate still applies. */
export const useMergeWithoutCI = (id: string) =>
  useTaskAction(id, () => api<TaskDetail>("POST", `${path(id)}/merge-without-ci`, { confirm: true }));
