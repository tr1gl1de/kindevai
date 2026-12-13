import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { BlockerList, KeptAttachments, Overview, OverviewPeriod } from "../../api/types";

/** The Overview dashboard (KIN-158), refreshed every minute; the previous period stays on screen while switching. */
export function useOverview(period: OverviewPeriod) {
  return useQuery({
    queryKey: ["overview", period] as const,
    queryFn: ({ signal }) => api<Overview>("GET", `/api/overview?period=${period}`, undefined, signal),
    placeholderData: keepPreviousData,
    refetchInterval: 60_000,
  });
}

/** The blockers' counts for the Blockers tile (KIN-247), as often as the rest of the Overview; one request with the menu's counter (inbox/useWaiting.ts). */
export function useBlockerSummary() {
  return useQuery({
    queryKey: ["blockers", "?mine=1"] as const,
    queryFn: ({ signal }) => api<BlockerList>("GET", "/api/blockers?mine=1", undefined, signal),
    select: (d) => d.summary,
    refetchInterval: 60_000,
  });
}

/** Files from before the retention rules that an upgrade keeps for a while (KIN-297). */
export function useKeptFiles(enabled: boolean) {
  return useQuery({
    queryKey: ["kept-files"] as const,
    queryFn: ({ signal }) => api<KeptAttachments>("GET", "/api/attachments/kept", undefined, signal),
    enabled,
  });
}
