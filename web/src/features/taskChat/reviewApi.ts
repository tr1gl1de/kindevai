import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api, isApiError } from "../../api/client";
import type { Approval, ReviewCardData } from "../../api/types";
import { refused } from "../../ui/stale";
import { useDecide } from "../approvals/api";
import { useMe } from "../identity/api";
import { readText } from "../request/textDrafts";
import { useDraft } from "../request/useDraft";
import { keys as taskKeys } from "../tasks/queries";
import { reworkPlace, useReviewKept } from "./reviewKept";

/** What `rework` answers when an earlier try of the same send already went through. */
export const ALREADY_SENT = "already_sent";

/**
 * KIN-516: what the review card does. Merge is the existing approval of the merge into dev (owner only, step-up as
 * ever, the revision and hash the card shows); Rework sends the pull request back with the Owner's comment.
 */
export function useReviewActions(taskId: string, card: ReviewCardData) {
  const qc = useQueryClient();
  const decide = useDecide(card.approvalId);
  const { kept, read, keep } = useReviewKept(taskId);
  const under = reworkPlace(useMe(true).data?.id, taskId);
  const place = under && `${under}/${card.approvalId}.${card.planHash}`;
  // With the words, the changes they were written about (the fingerprint moves with the commit).
  const draft = useDraft(place, undefined, card.fingerprint);
  // Rework closes the merge request as superseded: that, and nothing weaker, says an earlier try got through.
  const sentBack = () =>
    api<Approval[]>("GET", `/api/approvals?taskId=${encodeURIComponent(taskId)}`)
      .then((list) => list.some((a) => a.id === card.approvalId && a.state === "superseded"))
      .catch(() => false);
  const refusal = (error: unknown) => keep({ refusal: { error, approvalId: card.approvalId } });
  const rework = useMutation({
    mutationFn: async (comment: string): Promise<Approval | typeof ALREADY_SENT> => {
      try {
        return await api<Approval>("POST", `/api/tasks/${encodeURIComponent(taskId)}/review/rework`,
          { planRevision: card.planRevision, planHash: card.planHash, comment, requestKey: crypto.randomUUID() });
      } catch (e) {
        // A retry after a lost answer finds nothing pending (409 not_ready), and so does a merge approved elsewhere.
        const { lost } = read();
        if (isApiError(e, "not_ready") && lost?.text === comment && lost.approvalId === card.approvalId && (await sentBack())) return ALREADY_SENT;
        if (!refused(e)) keep({ lost: { text: comment, approvalId: card.approvalId } });
        throw e;
      }
    },
    // Before the re-read below, which is awaited: a sent text never flashes as "not confirmed".
    onSuccess: (_, comment) => {
      draft.delivered(comment);
      keep({ lost: undefined });
    },
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: ["task-chat", taskId] });
      void qc.invalidateQueries({ queryKey: ["approvals"] });
      void qc.invalidateQueries({ queryKey: ["blockers"] });
      return qc.invalidateQueries({ queryKey: taskKeys.one(taskId) });
    },
  });
  return {
    // Whatever the answer, the card is read again: a diff that moved is refused as stale and the new card shows it.
    merge: () => {
      keep({ refusal: undefined });
      return decide.mutateAsync({ approve: true, comment: "", planRevision: card.planRevision, planHash: card.planHash, reviewed: card.fingerprint })
        .catch((e: unknown) => {
          refusal(e);
          throw e;
        })
        .finally(() => {
          void qc.invalidateQueries({ queryKey: ["task-chat", taskId] });
          void qc.invalidateQueries({ queryKey: taskKeys.one(taskId) });
        });
    },
    rework: (comment: string) => {
      keep({ refusal: undefined });
      return rework.mutateAsync(comment).catch((e: unknown) => {
        refusal(e);
        throw e;
      });
    },
    busy: decide.isPending ? "merge" : rework.isPending ? "rework" : null,
    error: kept.refusal?.approvalId === card.approvalId ? kept.refusal.error : undefined,
    draft,
    place,
    /** The changes under review are not the ones the words were written about. */
    moved: !!draft.text && (readText(place)?.base ?? card.fingerprint) !== card.fingerprint,
  } as const;
}
