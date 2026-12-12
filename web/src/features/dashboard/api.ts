import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { BlockerList, Overview, OverviewPeriod } from "../../api/types";

/** The Overview dashboard (KIN-158), refreshed every minute; the previous period stays on screen while switching. */
export function useOverview(period: OverviewPeriod) {
  return useQuery({
    queryKey: ["overview", period] as const,
    queryFn: ({ signal }) => api<Overview>("GET", `/api/overview?period=${period}`, undefined, signal),
    placeholderData: keepPreviousData,
    refetchInterval: 60_000,
  });
}

/** The blockers' counts for the Blockers tile (KIN-247), as often as the rest of the Overview. */
export function useBlockerSummary() {
  return useQuery({
    queryKey: ["blockers", "summary"] as const,
    queryFn: ({ signal }) => api<BlockerList>("GET", "/api/blockers?mine=1", undefined, signal),
    select: (d) => d.summary,
    refetchInterval: 60_000,
  });
}
