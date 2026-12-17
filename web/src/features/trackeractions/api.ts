import { useQuery } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { TrackerActions } from "../../api/types";

// KIN-487: what became of the tracker actions the agent asked for.

/** How often the list is read while the task works: a waiting action may be applied once its commit is merged. */
export const TRACKER_ACTIONS_POLL_MS = 15_000;

/** The task's tracker actions, oldest first; asked again while `live` (the task works). */
export function useTrackerActions(taskId: string, live: boolean) {
  return useQuery({
    queryKey: ["tasks", taskId, "tracker-actions"],
    queryFn: ({ signal }) => api<TrackerActions>("GET", `/api/tasks/${encodeURIComponent(taskId)}/tracker-actions`, undefined, signal),
    refetchInterval: live ? TRACKER_ACTIONS_POLL_MS : false,
    refetchIntervalInBackground: false,
  });
}
