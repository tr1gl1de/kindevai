import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { ProjectSdkInstall } from "../../api/types";

const key = (id: string) => ["sdk-install", id] as const;
const path = (id: string) => `/api/projects/${encodeURIComponent(id)}/sdk-install`;

/** The project's setting "machines install a missing SDK"; the API answers the Owner only. */
export function useSdkInstall(projectId: string) {
  return useQuery({ queryKey: key(projectId), queryFn: ({ signal }) => api<ProjectSdkInstall>("GET", path(projectId), undefined, signal) });
}

export function useSetSdkInstall(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (enabled: boolean) => api<ProjectSdkInstall>("PUT", path(projectId), { enabled }),
    onSuccess: (v) => qc.setQueryData(key(projectId), v),
  });
}
