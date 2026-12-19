import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import { QUEUES_KEY } from "./api";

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
