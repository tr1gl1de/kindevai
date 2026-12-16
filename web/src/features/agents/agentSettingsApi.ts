import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { EffectiveAgentSettings } from "../../api/types";

const key = (id: string) => ["agent-settings", id] as const;
const path = (id: string) => `/api/projects/${encodeURIComponent(id)}/agent-settings`;

/** The project's effective agent settings (KIN-425; Owner and project admins). */
export function useAgentSettings(projectId: string) {
  return useQuery({ queryKey: key(projectId), queryFn: ({ signal }) => api<EffectiveAgentSettings>("GET", path(projectId), undefined, signal) });
}

export interface ApproveWidening {
  repository: string;
  path: string;
  sha256: string;
  allow: string[];
}

/** The Owner approves lines of a repository settings file for exactly its content (a step-up is asked for). */
export function useApproveWidening(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: ApproveWidening) => api<EffectiveAgentSettings>("POST", `${path(projectId)}/approvals`, body),
    onSuccess: (v) => qc.setQueryData(key(projectId), v),
  });
}

/** The Owner revokes a repository file's approval. */
export function useRevokeWidening(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: { repository: string; path: string }) => api<EffectiveAgentSettings>("POST", `${path(projectId)}/approvals/revoke`, body),
    onSuccess: (v) => qc.setQueryData(key(projectId), v),
  });
}
