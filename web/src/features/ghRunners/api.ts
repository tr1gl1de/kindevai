import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import type {
  DockerModes,
  GHBulkResults,
  GHDeployRequest,
  GHBlockedAccount, GHRepository,
  GHRunner,
  GHRunnerLogs,
  GHRunnerOp,
  GHRunnerUpdate,
  GovernorDecision,
  NodePolicy,
  NodeSchedule,
  ResourcePolicy,
  Schedule,
} from "../../api/types";
import { ghRunnersKey } from "./queries";
import { useLastShown } from "../../ui/lastShown";

// KIN-219: the GitHub Actions runners of the Owner (KIN-214 API). Shared by the pages and the Overview tile.

export { ghRunnersKey, useGHRunners } from "./queries";

const path = (id: string) => `/api/ghrunners/${encodeURIComponent(id)}`;
const node = (id: string) => `/api/runners/${encodeURIComponent(id)}`;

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
    // confirmPublicDind: the Owner accepted the risk of starting a dind runner of a public repository (KIN-223).
    mutationFn: (v: GHRunnerOp | { op: "start"; confirmPublicDind: true }) => {
      if (typeof v !== "string") return api<GHRunner>("POST", `${path(id)}/start`, { confirmPublicDind: v.confirmPublicDind });
      return v === "remove" ? api<GHRunner>("DELETE", path(id)) : api<GHRunner>("POST", `${path(id)}/${v}`);
    },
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

/** How long a requested log tail is awaited before the page says the server did not answer. */
export const LOGS_WAIT_MS = 60_000;

/** A log request still worth waiting for: pending, and asked for less than LOGS_WAIT_MS ago. */
export function logsAwaited(v: GHRunnerLogs | undefined, now = Date.now()): boolean {
  return !!v?.pending && (!v.at || now - Date.parse(v.at) < LOGS_WAIT_MS);
}

/** The latest log tail; polled while a fresh one is on its way from the server. */
export function useGHRunnerLogs(id: string) {
  return useQuery<GHRunnerLogs>({
    queryKey: [...ghRunnersKey, id, "logs"],
    // A fresh tail is awaited for LOGS_WAIT_MS at most: an agent that never answers must not keep the page polling.
    refetchInterval: (q) => (logsAwaited(q.state.data) ? 2_000 : false),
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
    // Its own key: the server page (KIN-218) reads the newest 20 under ["runners", id, "governor-decisions"].
    queryKey: ["runners", nodeId, "governor-decisions", 100],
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
    queryFn: ({ signal }) => api<NodePolicy>("GET", `${node(nodeId)}/resource-policy`, undefined, signal),
  });
}

// KIN-220: deploying runners, the per-runner settings, and the server's policy, budget and schedule editors.

/** The repositories the GitHub App reaches, from the last sync (the server filters by name). */
export function useRepositories(query: string) {
  const q = useQuery<{ repositories: GHRepository[]; installations?: GHBlockedAccount[] }>({
    // Its own key: the integrations page keeps the bare list under ["github", "repositories", ""].
    queryKey: ["github", "repositories", "picker", query],
    meta: { scope: "github repositories" },
    placeholderData: (prev) => prev,
    queryFn: ({ signal }) => api("GET", `/api/github/repositories?query=${encodeURIComponent(query)}`, undefined, signal),
  });
  return useLastShown(q, "", query, true);
}

/** Asks the Control Plane to sync the App's repositories with GitHub now (an outbox job). */
export function useRefreshRepositories() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api<{ status: string }>("POST", "/api/github/repositories/refresh"),
    onSuccess: () => {
      // The sync runs in the background: look again shortly.
      setTimeout(() => void qc.invalidateQueries({ queryKey: ["github", "repositories"] }), 3_000);
    },
  });
}

/** Deploys runners; 409 oversubscribed / critical_apps and 403 step_up_required ask the Owner first. */
export function useDeploy() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (req: GHDeployRequest) => api<{ runners: GHRunner[] }>("POST", "/api/ghrunners", req),
    onSettled: (_data, _error, req) =>
      Promise.all([
        qc.invalidateQueries({ queryKey: ghRunnersKey }),
        ...req.nodeIds.map((id) => qc.invalidateQueries({ queryKey: ["runners", id, "budget"] })),
      ]),
  });
}

/** Changes a runner's limits, priority or drain timeout (409 oversubscribed asks to confirm). */
export function useUpdateGHRunner(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (req: GHRunnerUpdate) => api<GHRunner>("PATCH", path(id), req),
    onSuccess: (r) => qc.setQueryData([...ghRunnersKey, id], r),
    onSettled: () => qc.invalidateQueries({ queryKey: ghRunnersKey }),
  });
}

/** Sets the runner's own schedule (null: the server's). */
export function useSetGHRunnerSchedule(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (schedule: Schedule | null) => api<GHRunner>("PUT", `${path(id)}/schedule`, { schedule }),
    onSuccess: (r) => qc.setQueryData([...ghRunnersKey, id], r),
    onSettled: () => qc.invalidateQueries({ queryKey: ghRunnersKey }),
  });
}

/** Replaces the server's resource policy and CI budget. */
export function useSetResourcePolicy(nodeId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (req: { policy: ResourcePolicy; budget: { cpuMillis: number; memoryBytes: number } }) =>
      api<NodePolicy>("PUT", `${node(nodeId)}/resource-policy`, req),
    onSuccess: (v) => qc.setQueryData(["runners", nodeId, "resource-policy"], v),
    onSettled: () => qc.invalidateQueries({ queryKey: ["runners", nodeId, "budget"] }),
  });
}

/** The server's schedule (null: always on) and its boot policy. */
export function useNodeSchedule(nodeId: string, enabled = true) {
  return useQuery({
    queryKey: ["runners", nodeId, "schedule"],
    enabled,
    queryFn: ({ signal }) => api<NodeSchedule>("GET", `${node(nodeId)}/schedule`, undefined, signal),
  });
}

export function useSetNodeSchedule(nodeId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (req: NodeSchedule) => api<NodeSchedule>("PUT", `${node(nodeId)}/schedule`, req),
    onSuccess: (v) => qc.setQueryData(["runners", nodeId, "schedule"], v),
  });
}

/** The server's Docker modes with their risks, and whether it hosts critical applications (KIN-217). */
export function useDockerModes(nodeId: string, enabled = true) {
  return useQuery({
    queryKey: ["runners", nodeId, "docker-modes"],
    enabled: enabled && !!nodeId,
    queryFn: ({ signal }) => api<DockerModes>("GET", `${node(nodeId)}/docker-modes`, undefined, signal),
  });
}
