import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { Overview, OverviewPeriod } from "../../api/types";

/** The Overview dashboard (KIN-158), refreshed every minute; the previous period stays on screen while switching. */
export function useOverview(period: OverviewPeriod) {
  return useQuery({
    queryKey: ["overview", period] as const,
    queryFn: ({ signal }) => api<Overview>("GET", `/api/overview?period=${period}`, undefined, signal),
    placeholderData: keepPreviousData,
    refetchInterval: 60_000,
  });
}
