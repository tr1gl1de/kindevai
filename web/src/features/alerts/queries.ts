import { useQuery } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { Alert } from "../../api/types";

// KIN-284: what the first visit (menu, project tree, Overview) reads; the pages' hooks stay in api.ts, which re-exports these.

export type AlertFilter = "active" | "all";

export const keys = {
  all: ["alerts"] as const,
  list: (f: AlertFilter) => ["alerts", "list", f] as const,
  prefs: ["notification-preferences"] as const,
};

/** Alerts visible to the signed-in user; refreshed every minute so the navigation count stays current. */
export function useAlerts(filter: AlertFilter, pollMs = 60_000) {
  return useQuery({
    meta: { scope: "alerts" },
    queryKey: keys.list(filter),
    queryFn: ({ signal }) => api<Alert[]>("GET", `/api/alerts?state=${filter}`, undefined, signal),
    refetchInterval: pollMs,
  });
}
