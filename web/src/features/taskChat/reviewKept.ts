import { skipToken, useQuery, useQueryClient } from "@tanstack/react-query";
import { useMe } from "../identity/api";

/**
 * KIN-583: what must outlive the review card. The card goes away whenever the server has none (the merge was decided
 * elsewhere, CI turned red and the agent started a fix), and it must not take the explanation of a refusal with it. Kept
 * per task in the query cache: in memory only, gone with the session. The Owner's typed text is a draft (KIN-609, reworkPlace).
 */
export interface ReviewKept {
  /** The comment whose send got no answer: it may have gone through. */
  lost?: { text: string; approvalId: string };
  refusal?: { error: unknown; approvalId: string };
}

const EMPTY: ReviewKept = {};
/** The drafts of this task's rework comments (features/request): one per merge request and the plan it is for. */
export const reworkPlace = (userId: string | undefined, taskId: string) => (userId ? `${userId}/rework/${taskId}` : "");
// The user is part of the key: a session re-read as another person never shows them this.
const key = (userId: string | undefined, taskId: string) => ["review-kept", userId ?? "", taskId] as const;

export function useReviewKept(taskId: string) {
  const qc = useQueryClient();
  const userId = useMe(true).data?.id;
  const { data = EMPTY } = useQuery<ReviewKept>({ queryKey: key(userId, taskId), queryFn: skipToken, gcTime: Infinity, staleTime: Infinity });
  return {
    kept: data,
    read: () => qc.getQueryData<ReviewKept>(key(userId, taskId)) ?? EMPTY,
    keep: (patch: Partial<ReviewKept>) => void qc.setQueryData<ReviewKept>(key(userId, taskId), (was) => ({ ...(was ?? EMPTY), ...patch })),
  };
}
