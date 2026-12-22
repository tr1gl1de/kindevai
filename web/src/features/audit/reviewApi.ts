import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { ReviewRef, ReviewRevokeResult, SecurityReview } from "../../api/types";

const reviewKey = ["audit", "review"] as const;

/** KIN-199: what was created since `since` (RFC 3339; undefined: the server's default of 7 days). Owner only. */
export function useSecurityReview(since: string | undefined) {
  return useQuery({
    meta: { scope: "security review" },
    queryKey: [...reviewKey, since ?? ""],
    queryFn: ({ signal }) =>
      api<SecurityReview>("GET", `/api/audit/review${since ? `?since=${encodeURIComponent(since)}` : ""}`, undefined, signal),
  });
}

/** Revokes items through their own contexts; a step-up is asked for (403 step_up_required) as on each item's own page, and for more than one item. */
export function useReviewRevoke() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (items: ReviewRef[]) => api<{ results: ReviewRevokeResult[] }>("POST", "/api/audit/review/revoke", { items }),
    onSettled: () => qc.invalidateQueries({ queryKey: ["audit"] }),
  });
}
