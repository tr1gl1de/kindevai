import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { LoginResult, RecoverRequest, RecoveryPreview } from "../../api/types";
import { keys } from "./api";

const previewKey = ["recovery-preview"] as const;

/** The token goes in the POST body, never in a URL the server sees. Checked once per page (see invitations). */
export function useRecoveryPreview(token: string) {
  return useQuery({
    queryKey: previewKey,
    enabled: token !== "",
    gcTime: 0,
    retry: false,
    staleTime: Infinity,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    queryFn: ({ signal }) => api<RecoveryPreview>("POST", "/api/auth/recover/preview", { token }, signal),
  });
}

/** Sets the new Owner password; the server signs the Owner in with a fresh session. */
export function useRecover() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (req: RecoverRequest) => api<LoginResult>("POST", "/api/auth/recover", req),
    gcTime: 0, // the variables hold the token and the new password
    onSuccess: (res) => {
      // Never show a previous session's data; the mounted preview stays (refetching it would spend the token).
      const keep: unknown[] = [keys.me[0], keys.setup[0], previewKey[0]];
      qc.removeQueries({ predicate: (q) => !keep.includes(q.queryKey[0]) });
      qc.setQueryData(keys.me, res.user);
    },
  });
}
