import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, isApiError } from "../../api/client";
import type { AgentDecision, AgentDecisions } from "../../api/types";
import { keys as taskKeys } from "../tasks/queries";

// KIN-481: the agent's decision requests of a task (KIN-480) and the answer to one.

/** How often the requests are read while the task works or one is open: an answer given elsewhere shows within this. */
export const DECISIONS_POLL_MS = 5000;
/** The longest wait between reads after failures. */
export const MAX_DECISIONS_POLL_MS = 60_000;
/** The status is emptied this long before it speaks, so the same words are read again. */
export const SAY_MS = 100;

/**
 * When to read the requests again: every 5 s while the task works or a request is open; never when the server has no
 * decision store; after failures twice as late each time, at most a minute.
 */
export function decisionsPollMs({ live, open, error, failures }: { live: boolean; open: boolean; error: unknown; failures: number }): number | false {
  if (decisionsOff(error) || !(live || open)) return false;
  return Math.min(DECISIONS_POLL_MS * 2 ** failures, MAX_DECISIONS_POLL_MS);
}

const key = (taskId: string) => ["tasks", taskId, "decisions"] as const;
const path = (taskId: string) => `/api/tasks/${encodeURIComponent(taskId)}/decisions`;

/** The server has no decision store: nothing to show, not an error. */
export const decisionsOff = (e: unknown) => isApiError(e, "decisions_unavailable");

/** The requests, newest first; asked again every 5 s while `live` (the task works) or a request is open. */
export function useTaskDecisions(taskId: string, live: boolean) {
  return useQuery({
    queryKey: key(taskId),
    queryFn: ({ signal }) => api<AgentDecisions>("GET", path(taskId), undefined, signal),
    refetchInterval: (q) => decisionsPollMs({ live, open: !!q.state.data?.decisions.some((d) => d.state === "open"), error: q.state.error,
      failures: q.state.fetchFailureCount }),
    refetchIntervalInBackground: false,
    retry: (n, e) => !decisionsOff(e) && n < 1,
    // KIN-569: the cards stand in two places; the second one to mount shows the failure the first one met.
    retryOnMount: false,
  });
}

/**
 * Answers a request with one of its options. A 403 step_up_required (an L2 or L3 task) opens the shell's step-up prompt
 * in api() and the answer is sent again once confirmed. The list and the task are read again either way: the step
 * resumes, or the request was closed meanwhile.
 */
export function useAnswerDecision(taskId: string, onSent?: () => void) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ decision, option, text }: { decision: string; option?: string; text?: string }) =>
      api<AgentDecision>("POST", `${path(taskId)}/${encodeURIComponent(decision)}/answer`, text !== undefined ? { text } : { option }),
    onSuccess: (d) => {
      onSent?.(); // before the list changes, so the card knows the answer was the reader's own (KIN-569)
      qc.setQueryData<AgentDecisions>(key(taskId), (old) => old && { ...old, decisions: old.decisions.map((x) => (x.id === d.id ? d : x)) });
    },
    onSettled: () => Promise.all([qc.invalidateQueries({ queryKey: key(taskId) }), qc.invalidateQueries({ queryKey: taskKeys.one(taskId) }),
      // KIN-518: an answer to the planner's options is the owner's next message of the plan discussion.
      qc.invalidateQueries({ queryKey: ["plan-discussion"] })]),
  });
}
