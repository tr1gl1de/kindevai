import { useQuery } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { Runner, StorageOverview } from "../../api/types";

// KIN-190: the runner queries of the app shell and the Overview; the runner pages' hooks stay in api.ts (which
// re-exports these), so the first visit does not download them.

export const runnersKey = ["runners"] as const;

/** The runner list; refetchInterval keeps it live (the Overview card, KIN-55). */
export function useRunners(refetchInterval?: number | ((runners: Runner[] | undefined) => number | false)) {
  return useQuery<Runner[]>({
    queryKey: runnersKey,
    refetchInterval: typeof refetchInterval === "function" ? (q) => refetchInterval(q.state.data) : refetchInterval,
    queryFn: ({ signal }) => api<Runner[]>("GET", "/api/runners", undefined, signal),
  });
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
