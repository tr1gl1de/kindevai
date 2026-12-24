import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { Approval, MockScenario, RevisionDiff, TaskDetail, TaskList, TaskState } from "../../api/types";

import { DERIVED_REFRESH_MS, keys, listPath, live, LIVE_REFRESH_MS, moves, path, type TaskFilter } from "./queries";

export { isTerminal, LIVE_REFRESH_MS, path, useTask, useTaskCounts, useTasks, type TaskFilter } from "./queries";

/** The groups what holds a task decides (KIN-590): a task may join one while nothing in it moves. */
export const BY_HOLD: readonly string[] = ["preparing", "waiting", "working"];

/** The task list page by page (KIN-627): the tasks read so far; the time is the whole filter's, as last read. */
export function useTaskPages(f: TaskFilter) {
  return useInfiniteQuery({
    queryKey: keys.pages(f),
    initialPageParam: "",
    queryFn: ({ pageParam, signal }) => api<TaskList>("GET", listPath(f, pageParam), undefined, signal),
    getNextPageParam: (last) => last.next || undefined,
    select: (d): TaskList => ({ total: d.pages[0]!.total, truncated: d.pages.at(-1)!.truncated, tasks: d.pages.flatMap((p) => p.tasks) }),
    // An empty group is read too, or nothing would ever join it. Every page is read again each time, a group's with the
    // server's read of every hold: more than one page is read less often.
    refetchInterval: (q) => {
      const pages = q.state.data?.pages;
      if (!pages) return false;
      const every = pages.some(moves) ? LIVE_REFRESH_MS : BY_HOLD.includes(f.group ?? "") ? DERIVED_REFRESH_MS : false;
      return every && pages.length > 1 ? DERIVED_REFRESH_MS : every;
    },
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
    meta: { scope: `revision ${id} ${n}` },
    enabled: n > 0,
    queryFn: ({ signal }) => api<RevisionDiff>("GET", `${path(id)}/revisions/${n}${qs}`, undefined, signal),
  });
}

/**
 * The task's approvals (visible to the Owner and project admins only). They come up while the agent works, so they are read
 * as often as the task itself: a list read just before the plan was ready must not hide it (KIN-608).
 */
export function useTaskApprovals(id: string, enabled: boolean) {
  const qc = useQueryClient();
  return useQuery({
    queryKey: keys.approvals(id),
    enabled,
    staleTime: LIVE_REFRESH_MS,
    refetchInterval: () => (live(qc.getQueryData<TaskDetail>(keys.one(id))) ? LIVE_REFRESH_MS : false),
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

/** KIN-533: a person pauses a queued or running task: it keeps its state and the scheduler hands it nothing. */
export const usePauseTask = (id: string) => useTaskAction(id, () => api<TaskDetail>("POST", `${path(id)}/pause`, {}));
/** KIN-533: lifts the pause (the same endpoint resumes a task BLOCKED on CI, KIN-105). */
export const useResumeTask = (id: string) => useTaskAction(id, () => api<TaskDetail>("POST", `${path(id)}/resume`, {}));

/** KIN-532: what the interrupt did; the status says whether the attempt is being stopped or the message waits. */
export interface InterruptResult {
  status: "stopping" | "queued" | "queued_for_implementer";
  steps: string[];
}
/** KIN-532: a message to a working task, read now: the running attempt stops at a safe point and resumes with it. */
export function useInterruptTask(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (message: string) => api<InterruptResult>("POST", `${path(id)}/interrupt`, { message }),
    onSettled: () => qc.invalidateQueries({ queryKey: keys.all }),
  });
}
