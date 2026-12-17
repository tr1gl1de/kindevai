import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { Approval } from "../../api/types";
import { useDecide } from "../approvals/api";
import type { ReviewCardData } from "./reviewTypes";

/**
 * KIN-516: what the review card does. Merge is the existing approval of the merge into dev (owner only, step-up as
 * ever, the revision and hash the card shows); Rework sends the pull request back with the Owner's comment.
 */
export function useReviewActions(taskId: string, card: ReviewCardData) {
  const qc = useQueryClient();
  const decide = useDecide(card.approvalId);
  const rework = useMutation({
    mutationFn: (comment: string) =>
      api<Approval>("POST", `/api/tasks/${encodeURIComponent(taskId)}/review/rework`,
        { planRevision: card.planRevision, planHash: card.planHash, comment, requestKey: crypto.randomUUID() }),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: ["task-chat", taskId] });
      void qc.invalidateQueries({ queryKey: ["approvals"] });
      void qc.invalidateQueries({ queryKey: ["blockers"] });
      return qc.invalidateQueries({ queryKey: ["task", taskId] });
    },
  });
  return {
    merge: () => decide.mutateAsync({ approve: true, comment: "", planRevision: card.planRevision, planHash: card.planHash }),
    rework: (comment: string) => rework.mutateAsync(comment),
    busy: decide.isPending ? "merge" : rework.isPending ? "rework" : null,
    error: decide.error ?? rework.error,
  } as const;
}
