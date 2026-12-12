import { useQuery } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { BlockerList } from "../../api/types";
import { blockersQuery, type BlockerFilters } from "./model";

/** KB KIN-A-34 §18 (KIN-244): no event stream; the page asks again every 5 s, only while it is visible. */
export const BLOCKERS_POLL_MS = 5000;
/** The Overview tile only needs the counts, as often as the rest of the Overview. */
const SUMMARY_POLL_MS = 60_000;

/** GET /api/blockers with the page's filters; the previous list stays on screen while a changed filter loads. */
export function useBlockers(f: BlockerFilters) {
  const query = blockersQuery(f);
  return useQuery({
    queryKey: ["blockers", query] as const,
    queryFn: ({ signal }) => api<BlockerList>("GET", `/api/blockers${query}`, undefined, signal),
    refetchInterval: BLOCKERS_POLL_MS,
    refetchIntervalInBackground: false, // a hidden tab (or a minimised Mini App) does not poll
    placeholderData: (prev) => prev,
  });
}

/** The counts of everything the user sees, for the Overview tile. */
export function useBlockerSummary() {
  return useQuery({
    queryKey: ["blockers", "summary"] as const,
    queryFn: ({ signal }) => api<BlockerList>("GET", "/api/blockers?mine=1", undefined, signal),
    select: (d) => d.summary,
    refetchInterval: SUMMARY_POLL_MS,
    refetchIntervalInBackground: false,
  });
}
