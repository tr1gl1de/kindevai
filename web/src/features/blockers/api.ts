import { useQuery } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { BlockerList } from "../../api/types";
import { blockersQuery, type BlockerFilters } from "./model";
import { useLastShown } from "../../ui/lastShown";

/** KB KIN-A-34 §18 (KIN-244): no event stream; the page asks again every 5 s, only while it is visible. */
export const BLOCKERS_POLL_MS = 5000;

/** GET /api/blockers with the page's filters; the previous list stays on screen while a changed filter loads. */
export function useBlockers(f: BlockerFilters) {
  const query = blockersQuery(f);
  const q = useQuery({
    queryKey: ["blockers", query] as const,
    meta: { scope: "blockers" },
    queryFn: ({ signal }) => api<BlockerList>("GET", `/api/blockers${query}`, undefined, signal),
    refetchInterval: BLOCKERS_POLL_MS,
    refetchIntervalInBackground: false, // a hidden tab (or a minimised Mini App) does not poll
    placeholderData: (prev) => prev,
  });
  return useLastShown(q, "", query);
}

/** What holds one card (KIN-287): GET /api/blockers?issue=<KEY>, refreshed like the card itself. */
export function useIssueBlockers(key: string, enabled: boolean) {
  return useQuery({
    queryKey: ["issue", key, "blockers"] as const, // a change of the card reloads everything under ["issue", key]
    queryFn: ({ signal }) => api<BlockerList>("GET", `/api/blockers?issue=${encodeURIComponent(key)}`, undefined, signal),
    enabled,
    refetchInterval: BLOCKERS_POLL_MS,
    refetchIntervalInBackground: false,
  });
}

/** What holds one task (KIN-277): under ["blockers"], so that a decision or an action on the task reloads it too. */
export function useTaskBlockers(taskId: string, enabled: boolean) {
  const query = `?taskId=${encodeURIComponent(taskId)}`;
  return useQuery({
    queryKey: ["blockers", query] as const,
    queryFn: ({ signal }) => api<BlockerList>("GET", `/api/blockers${query}`, undefined, signal),
    enabled,
    refetchInterval: BLOCKERS_POLL_MS,
    refetchIntervalInBackground: false,
  });
}
