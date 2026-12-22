import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { Approval, ApprovalDetail, DecisionRequest } from "../../api/types";

export type ApprovalFilter = "pending" | "decided" | "all";

const keys = {
  all: ["approvals"] as const,
  list: (f: ApprovalFilter) => ["approvals", "list", f] as const,
  one: (id: string) => ["approvals", "one", id] as const,
};

const path = (id: string) => `/api/approvals/${encodeURIComponent(id)}`;

export function useApprovals(filter: ApprovalFilter, refetchInterval?: number) {
  return useQuery({
    meta: { scope: "approvals" },
    queryKey: keys.list(filter),
    refetchInterval,
    queryFn: ({ signal }) => api<Approval[]>("GET", `/api/approvals?state=${filter}`, undefined, signal),
  });
}

export function useApproval(id: string) {
  return useQuery({ queryKey: keys.one(id), queryFn: ({ signal }) => api<ApprovalDetail>("GET", path(id), undefined, signal) });
}

/** Approve or reject the revision the Owner reviewed; every approvals view is refreshed, and what the request held. */
export function useDecide(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ approve, ...body }: DecisionRequest & { approve: boolean }) =>
      api<Approval>("POST", `${path(id)}/${approve ? "approve" : "reject"}`, body),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: ["blockers"] });
      return qc.invalidateQueries({ queryKey: keys.all });
    },
  });
}
