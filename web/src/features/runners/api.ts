import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import { runnersKey } from "./queries";
import type {
  AgentUpdateBulkResult,
  AgentUpdateRequested,
  CLIInstall,
  CreateEnrollmentTokenResult,
  EnrollmentToken,
  MirrorPrune,
  RefreshUsageResult,
  Runner,
  RunnerMirrors,
  RunnerUsage,
  StorageMachineDetail,
  TerminalRecordings,
  TerminalSession,
  TerminalStatus,
} from "../../api/types";

export { useRunners, useStorageOverview } from "./queries";

const keys = {
  runners: runnersKey,
  runner: (id: string) => ["runners", id] as const,
  tokens: ["runner-enrollment-tokens"] as const,
};

const path = (id: string) => `/api/runners/${encodeURIComponent(id)}`;

/** Open terminal sessions of a runner (KIN-139), refreshed while the page is open. */
export function useTerminalSessions(id: string) {
  return useQuery({
    queryKey: ["runners", id, "terminal-sessions"],
    refetchInterval: 10_000,
    queryFn: ({ signal }) => api<TerminalSession[]>("GET", `${path(id)}/terminal/sessions`, undefined, signal),
  });
}

/** Whether a terminal could be opened now (KIN-140 asks before the step-up dialog). */
export function fetchTerminalStatus(id: string) {
  return api<TerminalStatus>("GET", `${path(id)}/terminal/status`);
}

export function useEndTerminalSession(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (session: string) => api<void>("DELETE", `${path(id)}/terminal/sessions/${encodeURIComponent(session)}`),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["runners", id, "terminal-sessions"] }),
  });
}

export function useTerminalRecordings(id: string) {
  return useQuery({
    queryKey: ["runners", id, "terminal-recordings"],
    queryFn: ({ signal }) => api<TerminalRecordings>("GET", `${path(id)}/terminal/recordings`, undefined, signal),
  });
}

/** Download URL of a terminal recording (Owner only, asciicast v2). */
export const terminalRecordingURL = (id: string, session: string) =>
  `${path(id)}/terminal/recordings/${encodeURIComponent(session)}`;

/** One runner ("" asks nothing yet); refetchInterval keeps it live (the Add runner dialog, KIN-266). */
export function useRunner(id: string, refetchInterval?: number) {
  return useQuery({ queryKey: keys.runner(id), enabled: id !== "", refetchInterval, queryFn: ({ signal }) => api<Runner>("GET", path(id), undefined, signal) });
}

/** The runner's CLI usage limits (KIN-142/143, Owner), refreshed while shown. */
export function useRunnerUsage(id: string) {
  return useQuery({
    queryKey: ["runners", id, "usage"],
    refetchInterval: 30_000,
    queryFn: ({ signal }) => api<RunnerUsage>("GET", `${path(id)}/usage`, undefined, signal),
  });
}

/** Asks the runner for fresh usage numbers (all CLIs when cli is omitted); 429 refresh_too_soon carries retryAfterSec. */
export function useRefreshUsage(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (cli?: string) => api<RefreshUsageResult>("POST", `${path(id)}/usage/refresh`, cli ? { cli } : {}),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["runners", id, "usage"] }),
  });
}

/** The runner's repository mirrors and its latest prune (KIN-168, Owner); polled while a prune runs. */
export function useRunnerMirrors(id: string) {
  return useQuery<RunnerMirrors>({
    queryKey: ["runners", id, "mirrors"],
    refetchInterval: (q) => (q.state.data?.prune?.status === "pending" ? 3_000 : 60_000),
    queryFn: ({ signal }) => api<RunnerMirrors>("GET", `${path(id)}/mirrors`, undefined, signal),
  });
}

/** Asks the runner to delete the mirrors of repositories it no longer needs; 403 step_up_required asks for step-up. */
export function usePruneMirrors(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api<MirrorPrune>("POST", `${path(id)}/mirrors/prune`),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["runners", id, "mirrors"] }),
  });
}

/** KIN-232: asks the runner to update its agent to the Control Plane's release; 403 step_up_required asks for step-up. */
export function useUpdateAgent(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api<AgentUpdateRequested>("POST", `${path(id)}/agent-update`),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.runners }),
  });
}

/** KIN-232: asks several runners to update their agents (step-up scope agent_update:all). */
export function useUpdateAgents() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (runnerIds: string[]) => api<AgentUpdateBulkResult>("POST", "/api/runners/agent-update", { runnerIds }),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.runners }),
  });
}

/** KIN-290: asks the runner to install a listed CLI, or to update its own copy; 403 step_up_required asks for step-up. */
export function useInstallCli(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (cli: string) => api<CLIInstall>("POST", `${path(id)}/clis/${encodeURIComponent(cli)}/install`),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.runners }),
  });
}

export function useEnrollmentTokens(refetchInterval?: number | false) {
  return useQuery({
    queryKey: keys.tokens,
    refetchInterval,
    queryFn: ({ signal }) => api<EnrollmentToken[]>("GET", "/api/runners/enrollment-tokens", undefined, signal),
  });
}

export function useCreateEnrollmentToken() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api<CreateEnrollmentTokenResult>("POST", "/api/runners/enrollment-tokens"),
    gcTime: 0, // the response carries the one-time token
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.tokens }),
  });
}

export function useRevokeEnrollmentToken() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api<void>("POST", `/api/runners/enrollment-tokens/${encodeURIComponent(id)}/revoke`),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.tokens }),
  });
}

export type RunnerAction =
  | { kind: "approve"; projectIds: string[] }
  | { kind: "projects"; projectIds: string[] }
  | { kind: "maxParallel"; maxParallelSteps: number | null }
  | { kind: "disable" | "enable" | "revoke" };

/** One mutation for every Owner action on a runner; the response is the updated runner. */
export function useRunnerAction(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (a: RunnerAction) => {
      if (a.kind === "approve") return api<Runner>("POST", `${path(id)}/approve`, { projectIds: a.projectIds });
      if (a.kind === "projects") return api<Runner>("PUT", `${path(id)}/projects`, { projectIds: a.projectIds });
      if (a.kind === "maxParallel")
        return api<Runner>("PUT", `${path(id)}/max-parallel-steps`, { maxParallelSteps: a.maxParallelSteps });
      return api<Runner>("POST", `${path(id)}/${a.kind}`);
    },
    onSuccess: (r) => {
      qc.setQueryData(keys.runner(id), r);
      void qc.invalidateQueries({ queryKey: keys.runners, exact: true });
    },
  });
}

/** Infrastructure → Storage: one machine with its history window (7 or 30 days) and space consumers (KIN-55). */
export const useStorageMachine = (id: string, days: 7 | 30) => useQuery(storageMachine(id, days));

/**
 * Loads all machines at once, for useFirstLoad: the page shows them together (KIN-271). Not whose code every
 * first visit would download with the shared library chunk.
 */
export function useStorageMachines(ids: string[], days: 7 | 30) {
  const qc = useQueryClient();
  return useQuery({
    queryKey: ["storage-machines", ids, days] as const,
    enabled: ids.length > 0,
    queryFn: async () => {
      await Promise.all(ids.map((id) => qc.prefetchQuery(storageMachine(id, days)))); // a failure is the machine's own
      return true;
    },
  });
}

const storageMachine = (id: string, days: 7 | 30) => ({
  queryKey: ["storage-machine", id, days] as const,
  refetchInterval: 5 * 60_000,
  placeholderData: keepPreviousData, // keep the chart while the other window loads
  queryFn: ({ signal }: { signal: AbortSignal }) =>
    api<StorageMachineDetail>("GET", `/api/storage/machines/${encodeURIComponent(id)}?days=${days}`, undefined, signal),
});
