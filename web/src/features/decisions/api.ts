import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, isApiError } from "../../api/client";
import type { AgentDecision, AgentDecisions } from "../../api/types";
import { keys as taskKeys } from "../tasks/queries";

// KIN-481: the agent's decision requests of a task (KIN-480) and the answer to one.

/** How often the requests are read while the task works or one is open: an answer given elsewhere shows within this. */
export const DECISIONS_POLL_MS = 5000;

const key = (taskId: string) => ["tasks", taskId, "decisions"] as const;
const path = (taskId: string) => `/api/tasks/${encodeURIComponent(taskId)}/decisions`;

/** The server has no decision store: nothing to show, not an error. */
export const decisionsOff = (e: unknown) => isApiError(e, "decisions_unavailable");

/** The requests, newest first; asked again every 5 s while `live` (the task works) or a request is open. */
export function useTaskDecisions(taskId: string, live: boolean) {
  return useQuery({
    queryKey: key(taskId),
    queryFn: ({ signal }) => api<AgentDecisions>("GET", path(taskId), undefined, signal),
    refetchInterval: (q) => (live || q.state.data?.decisions.some((d) => d.state === "open") ? DECISIONS_POLL_MS : false),
    refetchIntervalInBackground: false,
  });
}

/**
 * Answers a request with one of its options. A 403 step_up_required (an L2 or L3 task) opens the shell's step-up prompt
 * in api() and the answer is sent again once confirmed. The list and the task are read again either way: the step
 * resumes, or the request was closed meanwhile.
 */
export function useAnswerDecision(taskId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ decision, option }: { decision: string; option: string }) =>
      api<AgentDecision>("POST", `${path(taskId)}/${encodeURIComponent(decision)}/answer`, { option }),
    onSuccess: (d) =>
      qc.setQueryData<AgentDecisions>(key(taskId), (old) => old && { ...old, decisions: old.decisions.map((x) => (x.id === d.id ? d : x)) }),
    onSettled: () => Promise.all([qc.invalidateQueries({ queryKey: key(taskId) }), qc.invalidateQueries({ queryKey: taskKeys.one(taskId) })]),
  });
}
