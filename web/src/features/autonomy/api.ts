import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { AutonomyRequest, ProjectAutonomy, TaskAutonomy, TaskState } from "../../api/types";

const projectKey = (id: string) => ["autonomy", "project", id] as const;
const taskKey = (id: string) => ["autonomy", "task", id] as const;
const projectPath = (id: string) => `/api/projects/${encodeURIComponent(id)}/autonomy`;
const taskPath = (id: string) => `/api/tasks/${encodeURIComponent(id)}/autonomy`;

export function useProjectAutonomy(projectId: string, enabled = true) {
  return useQuery({
    enabled,
    queryKey: projectKey(projectId),
    queryFn: ({ signal }) => api<ProjectAutonomy>("GET", projectPath(projectId), undefined, signal),
  });
}

function useProjectChange<T>(projectId: string, call: (body: T) => Promise<ProjectAutonomy>) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: call,
    onSuccess: (v) => {
      qc.setQueryData(projectKey(projectId), v);
      void qc.invalidateQueries({ queryKey: ["autonomy", "task"] });
    },
  });
}

export function useSaveAutonomy(projectId: string) {
  return useProjectChange(projectId, (body: AutonomyRequest) => api<ProjectAutonomy>("PUT", projectPath(projectId), body));
}

export function useSetPause(projectId: string) {
  return useProjectChange(projectId, (paused: boolean) => api<ProjectAutonomy>("PUT", `${projectPath(projectId)}/pause`, { paused }));
}

/** Read again when the task's state changes: an automatic start or merge comes with one. */
export function useTaskAutonomy(taskId: string, state: TaskState) {
  return useQuery({
    queryKey: [...taskKey(taskId), state],
    queryFn: ({ signal }) => api<TaskAutonomy>("GET", taskPath(taskId), undefined, signal),
    placeholderData: (old) => old,
  });
}

export function useSetAskMe(taskId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (askMe: boolean) => api<TaskAutonomy>("PUT", taskPath(taskId), { askMe }),
    onSuccess: () => qc.invalidateQueries({ queryKey: taskKey(taskId) }),
  });
}
