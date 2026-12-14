import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { ReadAccess } from "../../api/types";

const key = (id: string) => ["read-access", id] as const;
const path = (id: string) => `/api/projects/${encodeURIComponent(id)}/read-access`;

export function useReadAccess(projectId: string) {
  return useQuery({ queryKey: key(projectId), queryFn: ({ signal }) => api<ReadAccess>("GET", path(projectId), undefined, signal) });
}

export function useSetReadAccess(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (enabled: boolean) => api<ReadAccess>("PUT", path(projectId), { enabled }),
    onSuccess: (a) => qc.setQueryData(key(projectId), a),
  });
}
