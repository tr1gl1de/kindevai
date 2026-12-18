import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { AgentQueues } from "../../api/types";

/** KB KIN-A-34 §17 (KIN-243): no event stream; a page asks again every 5 s, only while it is visible. */
export const QUEUES_POLL_MS = 5000;

export function useAgentQueues(pollMs = QUEUES_POLL_MS, enabled = true) {
  return useQuery({
    queryKey: ["agent-queues"] as const,
    queryFn: ({ signal }) => api<AgentQueues>("GET", "/api/agent-queues", undefined, signal),
    enabled,
    refetchInterval: pollMs,
    refetchIntervalInBackground: false, // a hidden tab (or a minimised Mini App) does not poll
  });
}

export const QUEUES_KEY = ["agent-queues"] as const;

/** KIN-538: where a task stands in the start order. Raise puts it ahead of its priority class; pin to the head. */
export type OrderAction = "raise" | "pin" | "unpin";

/** The Owner's or a project admin's change of the order; the queue is read again whatever the answer (the scheduler moves on). */
export function useQueueOrder(taskId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (a: OrderAction) => api<unknown>("POST", `/api/tasks/${encodeURIComponent(taskId)}/${a}`, {}),
    onSettled: () => qc.invalidateQueries({ queryKey: QUEUES_KEY }),
  });
}
