import { useQuery } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { TrackerActions } from "../../api/types";

// KIN-487: what became of the tracker actions the agent asked for.

/** How often the list is read while the task works: a waiting action may be applied once its commit is merged. */
export const TRACKER_ACTIONS_POLL_MS = 15_000;

/**
 * When to read the list again: every 15 s while the task works, and also while an action waits for its commit to be
 * merged (that happens after the task stopped working); never otherwise.
 */
export function trackerPollMs({ live, pending }: { live: boolean; pending: boolean }): number | false {
  return live || pending ? TRACKER_ACTIONS_POLL_MS : false;
}

/** The task's tracker actions, oldest first; asked again while `live` (the task works) or an action is pending. */
export function useTrackerActions(taskId: string, live: boolean) {
  return useQuery({
    queryKey: ["tasks", taskId, "tracker-actions"],
    queryFn: ({ signal }) => api<TrackerActions>("GET", `/api/tasks/${encodeURIComponent(taskId)}/tracker-actions`, undefined, signal),
    refetchInterval: (q) => trackerPollMs({ live, pending: !!q.state.data?.actions.some((a) => a.status === "pending") }),
    refetchIntervalInBackground: false,
  });
}
