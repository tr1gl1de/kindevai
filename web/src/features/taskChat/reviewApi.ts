import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ApiError, api } from "../../api/client";
import type { Approval, ReviewCardData } from "../../api/types";
import { useDecide } from "../approvals/api";

/** What `rework` answers when an earlier try of the same send already went through. */
export const ALREADY_SENT = "already_sent";

/**
 * KIN-516: what the review card does. Merge is the existing approval of the merge into dev (owner only, step-up as
 * ever, the revision and hash the card shows); Rework sends the pull request back with the Owner's comment.
 */
export function useReviewActions(taskId: string, card: ReviewCardData) {
  const qc = useQueryClient();
  const decide = useDecide(card.approvalId);
  const rework = useMutation({
    // A retry after a lost answer finds nothing pending (409 not_ready): the first try went through, which is no error.
    mutationFn: (comment: string): Promise<Approval | typeof ALREADY_SENT> =>
      api<Approval>("POST", `/api/tasks/${encodeURIComponent(taskId)}/review/rework`,
        { planRevision: card.planRevision, planHash: card.planHash, comment, requestKey: crypto.randomUUID() })
        .catch((e: unknown) => {
          if (e instanceof ApiError && e.code === "not_ready") return ALREADY_SENT;
          throw e;
        }),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: ["task-chat", taskId] });
      void qc.invalidateQueries({ queryKey: ["approvals"] });
      void qc.invalidateQueries({ queryKey: ["blockers"] });
      return qc.invalidateQueries({ queryKey: ["task", taskId] });
    },
  });
  return {
    // Whatever the answer, the card is read again: a diff that moved is refused as stale and the new card shows it.
    merge: () => {
      rework.reset(); // one refusal on the card: the one of the last try
      return decide.mutateAsync({ approve: true, comment: "", planRevision: card.planRevision, planHash: card.planHash, reviewed: card.fingerprint })
        .finally(() => {
          void qc.invalidateQueries({ queryKey: ["task-chat", taskId] });
          void qc.invalidateQueries({ queryKey: ["task", taskId] });
        });
    },
    rework: (comment: string) => {
      decide.reset();
      return rework.mutateAsync(comment);
    },
    busy: decide.isPending ? "merge" : rework.isPending ? "rework" : null,
    error: decide.error ?? rework.error,
  } as const;
}
