import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../../api/client";
import type { ImportState, StartImportRequest, TrackerImportStatus } from "../../../api/types";
import { trackerSettingsKey } from "./api";

// KIN-252: the import of open YouTrack issues into the built-in board (/api/projects/{id}/tracker/import). The actions
// only queue work, so the status is polled while something runs.

export const IMPORT_POLL_MS = 2_000;
const key = (projectId: string) => ["tracker-import", projectId] as const;
const path = (projectId: string) => `/api/projects/${encodeURIComponent(projectId)}/tracker/import`;

export const isImportRunning = (s?: ImportState) => s === "previewing" || s === "importing" || s === "linking";

export function useTrackerImport(projectId: string, enabled = true) {
  return useQuery({
    queryKey: key(projectId),
    enabled,
    queryFn: ({ signal }) => api<TrackerImportStatus>("GET", path(projectId), undefined, signal),
    refetchInterval: (q) => (isImportRunning(q.state.data?.import?.state) ? IMPORT_POLL_MS : false),
    refetchIntervalInBackground: false,
  });
}

export type ImportAction = { action: "preview" | "cancel" } | { action: "start"; body: StartImportRequest };

export function useImportAction(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (a: ImportAction) =>
      api<TrackerImportStatus>("POST", `${path(projectId)}/${a.action}`, a.action === "start" ? a.body : undefined),
    onSuccess: (s) => qc.setQueryData(key(projectId), s),
    // Refused: somebody else previewed, started or cancelled it. Show what is there.
    onError: () => void qc.invalidateQueries({ queryKey: key(projectId) }),
  });
}

/** Refreshes what new cards change: the board and the column counts. */
export function useRefreshBoard(projectId: string) {
  const qc = useQueryClient();
  return () => {
    void qc.invalidateQueries({ queryKey: ["board", projectId] });
    void qc.invalidateQueries({ queryKey: trackerSettingsKey(projectId) });
  };
}
