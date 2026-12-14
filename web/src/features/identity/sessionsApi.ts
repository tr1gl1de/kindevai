import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { AccountSessionList } from "../../api/types";

// KIN-176: the account's active sessions on the Security page — list, sign out one, sign out all others.

export const sessionsKey = ["account-sessions"] as const;

export function useAccountSessions() {
  return useQuery({
    queryKey: sessionsKey,
    queryFn: ({ signal }) => api<AccountSessionList>("GET", "/api/auth/sessions", undefined, signal),
  });
}

export function useRevokeSession() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api<void>("DELETE", `/api/auth/sessions/${encodeURIComponent(id)}`),
    onSettled: () => qc.invalidateQueries({ queryKey: sessionsKey }),
  });
}

export function useRevokeOtherSessions() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api<{ revoked: number }>("POST", "/api/auth/sessions/revoke-others", {}),
    onSettled: () => qc.invalidateQueries({ queryKey: sessionsKey }),
  });
}
