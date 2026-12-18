import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { LoginResult, PasskeyRegisterBegin, RecoverRequest, RecoveryPreview } from "../../api/types";
import { keys } from "./api";
import { createCredential } from "./webauthnCreate";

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

/** Signed in by recovery: never show a previous session's data; the mounted preview stays (refetching it would spend the token). */
function useSignedIn() {
  const qc = useQueryClient();
  return (res: LoginResult) => {
    const keep: unknown[] = [keys.me[0], keys.setup[0], previewKey[0]];
    qc.removeQueries({ predicate: (q) => !keep.includes(q.queryKey[0]) });
    qc.setQueryData(keys.me, res.user);
  };
}

/** Sets the new Owner password; the server signs the Owner in with a fresh session. */
export function useRecover() {
  const onSuccess = useSignedIn();
  return useMutation({
    mutationFn: (req: RecoverRequest) => api<LoginResult>("POST", "/api/auth/recover", req),
    gcTime: 0, // the variables hold the token and the new password
    onSuccess,
  });
}

export interface RecoverPasskeyRequest {
  token: string;
  name: string;
  keepPasskeys: boolean;
  keepTelegram: boolean;
}

/**
 * KIN-443: a passwordless Owner enrols a new passkey instead of a password. The browser creates the passkey for the
 * challenge bound to the link; finishing spends the link and signs the Owner in.
 */
export function useRecoverWithPasskey() {
  const onSuccess = useSignedIn();
  return useMutation({
    mutationFn: async ({ token, name, keepPasskeys, keepTelegram }: RecoverPasskeyRequest) => {
      const begin = await api<PasskeyRegisterBegin>("POST", "/api/auth/recover/passkey/begin", { token, keepPasskeys });
      const credential = await createCredential(begin.options);
      return api<LoginResult>("POST", "/api/auth/recover/passkey/finish", {
        token, challengeId: begin.challengeId, name, credential, keepPasskeys, keepTelegram,
      });
    },
    gcTime: 0, // the variables hold the token
    onSuccess,
  });
}
