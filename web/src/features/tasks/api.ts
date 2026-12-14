import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { Approval, MockScenario, RevisionDiff, TaskDetail, TaskState } from "../../api/types";

import { keys, path } from "./queries";

export { isTerminal, LIVE_REFRESH_MS, path, useTask, useTasks, type TaskFilter } from "./queries";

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
    mutationFn: (body: { projectId: string; title: string; repository?: string }) => api<TaskDetail>("POST", "/api/tasks", body),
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
