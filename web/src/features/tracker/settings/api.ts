import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../../api/client";
import type { TrackerSettings, TrackerSettingsRequest } from "../../../api/types";

// KIN-248: the project's tracker settings (GET|PUT /api/projects/{id}/tracker).

export const trackerSettingsKey = (projectId: string) => ["tracker-settings", projectId] as const;
const path = (projectId: string) => `/api/projects/${encodeURIComponent(projectId)}/tracker`;

export function useTrackerSettings(projectId: string, enabled = true) {
  return useQuery({
    queryKey: trackerSettingsKey(projectId),
    queryFn: ({ signal }) => api<TrackerSettings>("GET", path(projectId), undefined, signal),
    enabled,
  });
}

/** The caller puts the answer into the cache (useStoreTrackerSettings) together with its own draft. */
export function useSaveTrackerSettings(projectId: string) {
  return useMutation({
    mutationFn: (req: TrackerSettingsRequest) => api<TrackerSettings>("PUT", path(projectId), req),
  });
}

/** Stores saved settings and refreshes what depends on them: the board and the project's YouTrack intake status. */
export function useStoreTrackerSettings(projectId: string) {
  const qc = useQueryClient();
  return (s: TrackerSettings) => {
    qc.setQueryData(trackerSettingsKey(projectId), s);
    void qc.invalidateQueries({ queryKey: ["board", projectId] });
    void qc.invalidateQueries({ queryKey: ["integrations", "intake", "project", projectId] });
  };
}
