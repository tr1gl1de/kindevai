// The risk policy's own file: it loads with its screen, not with the first visit, which needs the approvals (KIN-597).
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { RiskPolicy } from "../../api/types";

const policyKey = (projectId: string) => ["risk-policy", projectId] as const;
const policyPath = (projectId: string) => `/api/projects/${encodeURIComponent(projectId)}/risk-policy`;

export function useRiskPolicy(projectId: string) {
  return useQuery({
    queryKey: policyKey(projectId),
    queryFn: ({ signal }) => api<RiskPolicy>("GET", policyPath(projectId), undefined, signal),
  });
}

/** A change of the policy, saved or reset: the answer is the policy now in force. */
function useChange<B>(projectId: string, send: (body: B) => Promise<RiskPolicy>) {
  const qc = useQueryClient();
  return useMutation({ mutationFn: send, onSuccess: (p) => qc.setQueryData(policyKey(projectId), p) });
}

export const useSaveRiskPolicy = (projectId: string) =>
  useChange(projectId, (body: Pick<RiskPolicy, "version" | "rules">) => api<RiskPolicy>("PUT", policyPath(projectId), body));

/** Back to the default rules (KIN-597), based on the same version as a save. */
export const useResetRiskPolicy = (projectId: string) =>
  useChange(projectId, (body: Pick<RiskPolicy, "version" | "defaultsVersion">) => api<RiskPolicy>("POST", `${policyPath(projectId)}/reset`, body));
