import { skipToken, useQuery, useQueryClient } from "@tanstack/react-query";

/**
 * KIN-583: what must outlive the review card. The card goes away whenever the server has none (the merge was decided
 * elsewhere, CI turned red and the agent started a fix), and it must not take the Owner's typed text or the
 * explanation of a refusal with it. Kept per task in the query cache: in memory only, gone with the session.
 * KIN-580 builds shared drafts: `text` moves there, this file is the one place to change.
 */
export interface ReviewKept {
  /** The rework comment as typed; cleared only by a confirmed send or by the Owner. */
  text: string;
  /** The comment whose send got no answer: it may have gone through. */
  lost?: string;
  refusal?: { error: unknown; approvalId: string };
}

const EMPTY: ReviewKept = { text: "" };
const key = (taskId: string) => ["review-kept", taskId] as const;

export function useReviewKept(taskId: string) {
  const qc = useQueryClient();
  const { data = EMPTY } = useQuery<ReviewKept>({ queryKey: key(taskId), queryFn: skipToken, gcTime: Infinity, staleTime: Infinity });
  return {
    kept: data,
    read: () => qc.getQueryData<ReviewKept>(key(taskId)) ?? EMPTY,
    keep: (patch: Partial<ReviewKept>) => void qc.setQueryData<ReviewKept>(key(taskId), (was) => ({ ...(was ?? EMPTY), ...patch })),
  };
}
