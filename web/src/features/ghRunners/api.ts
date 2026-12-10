import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { GHBulkResults, GHResourcePolicy, GHRunner, GHRunnerLogs, GHRunnerOp, GovernorDecision } from "../../api/types";

// KIN-219: the GitHub Actions runners of the Owner (KIN-214 API). Shared by the pages and the Overview tile.

export const ghRunnersKey = ["ghrunners"] as const;
const path = (id: string) => `/api/ghrunners/${encodeURIComponent(id)}`;
const node = (id: string) => `/api/runners/${encodeURIComponent(id)}`;

/** Every runner (≤16 a server); refetchInterval keeps a page live (states change on the servers). */
export function useGHRunners(refetchInterval?: number) {
  return useQuery({
    queryKey: ghRunnersKey,
    refetchInterval,
    queryFn: async ({ signal }) => (await api<{ runners: GHRunner[] }>("GET", "/api/ghrunners", undefined, signal)).runners,
  });
}

export function useGHRunner(id: string) {
  return useQuery({
    queryKey: [...ghRunnersKey, id],
    refetchInterval: 10_000,
    queryFn: ({ signal }) => api<GHRunner>("GET", path(id), undefined, signal),
  });
}

/** One lifecycle operation (Remove is DELETE); force-stop and remove may answer 403 step_up_required. */
export function useGHRunnerOp(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (op: GHRunnerOp) => (op === "remove" ? api<GHRunner>("DELETE", path(id)) : api<GHRunner>("POST", `${path(id)}/${op}`)),
    onSuccess: (r) => qc.setQueryData([...ghRunnersKey, id], r),
    onSettled: () => qc.invalidateQueries({ queryKey: ghRunnersKey }),
  });
}

/** One operation on several runners: one outcome each (error code or queued). */
export function useGHRunnersBulk() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (req: { ids: string[]; op: GHRunnerOp }) => api<GHBulkResults>("POST", "/api/ghrunners/bulk", req),
    onSettled: () => qc.invalidateQueries({ queryKey: ghRunnersKey }),
  });
}

/** The latest log tail; polled while a fresh one is on its way from the server. */
export function useGHRunnerLogs(id: string) {
  return useQuery<GHRunnerLogs>({
    queryKey: [...ghRunnersKey, id, "logs"],
    refetchInterval: (q) => (q.state.data?.pending ? 2_000 : false),
    queryFn: ({ signal }) => api<GHRunnerLogs>("GET", `${path(id)}/logs`, undefined, signal),
  });
}

/** Asks the server's agent for a fresh log tail (it needs the server online). */
export function useRequestGHRunnerLogs(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api<GHRunnerLogs>("POST", `${path(id)}/logs?tailLines=500`),
    onSuccess: (v) => qc.setQueryData([...ghRunnersKey, id, "logs"], v),
  });
}

/** The server's governor decisions, newest first (30 days kept). */
export function useGovernorDecisions(nodeId: string, enabled = true) {
  return useQuery({
    queryKey: ["runners", nodeId, "governor-decisions"],
    enabled,
    refetchInterval: 30_000,
    queryFn: async ({ signal }) =>
      (await api<{ decisions: GovernorDecision[] }>("GET", `${node(nodeId)}/governor-decisions?limit=100`, undefined, signal)).decisions,
  });
}

/** The server's resource policy: the recovery thresholds explain when a suspended runner comes back. */
export function useResourcePolicy(nodeId: string, enabled = true) {
  return useQuery({
    queryKey: ["runners", nodeId, "resource-policy"],
    enabled,
    queryFn: ({ signal }) => api<GHResourcePolicy>("GET", `${node(nodeId)}/resource-policy`, undefined, signal),
  });
}
