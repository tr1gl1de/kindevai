import { useQuery } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { Runner, StorageOverview } from "../../api/types";

// KIN-190: the runner queries of the app shell and the Overview; the runner pages' hooks stay in api.ts (which
// re-exports these), so the first visit does not download them.

export const runnersKey = ["runners"] as const;

/** The runner list; refetchInterval keeps it live (the Overview card, KIN-55). */
export function useRunners(refetchInterval?: number | ((runners: Runner[] | undefined) => number | false), enabled = true) {
  return useQuery<Runner[]>({
    queryKey: runnersKey,
    enabled,
    refetchInterval: typeof refetchInterval === "function" ? (q) => refetchInterval(q.state.data) : refetchInterval,
    queryFn: ({ signal }) => api<Runner[]>("GET", "/api/runners", undefined, signal),
  });
}

/** What to call a machine: its host name for the Owner; the API tells nobody else, so they get the start of its id (KIN-284). */
export function useMachineName(id: string, isOwner: boolean): string {
  const runners = useRunners(undefined, isOwner);
  return (isOwner && runners.data?.find((r) => r.id === id)?.hostname) || id.slice(0, 6);
}

/** Storage Overview of the Control Plane and the runners (Owner only); refreshed while the dashboard is open. */
export function useStorageOverview(enabled: boolean) {
  return useQuery({
    queryKey: ["storage-overview"] as const,
    enabled,
    refetchInterval: 60_000,
    queryFn: ({ signal }) => api<StorageOverview>("GET", "/api/storage/overview", undefined, signal),
  });
}
