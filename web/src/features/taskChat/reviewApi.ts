import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { Approval, ReviewCardData } from "../../api/types";
import { useDecide } from "../approvals/api";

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
    // Whatever the answer, the card is read again: a diff that moved is refused as stale and the new card shows it.
    merge: () =>
      decide.mutateAsync({ approve: true, comment: "", planRevision: card.planRevision, planHash: card.planHash, reviewed: card.fingerprint })
        .finally(() => void qc.invalidateQueries({ queryKey: ["task-chat", taskId] })),
    rework: (comment: string) => rework.mutateAsync(comment),
    busy: decide.isPending ? "merge" : rework.isPending ? "rework" : null,
    error: decide.error ?? rework.error,
  } as const;
}
