import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { Me, PasskeyList, PasskeyRegisterBegin, RemovePasswordRequest } from "../../api/types";
import { keys as identityKeys } from "./api";
import { createCredential } from "./webauthnCreate";

// KIN-151: the account Security page — passkeys (KIN-147) and removing the password (accounts may be passwordless).

export const passkeysKey = ["passkeys"] as const;

export function usePasskeys() {
  return useQuery({ queryKey: passkeysKey, queryFn: ({ signal }) => api<PasskeyList>("GET", "/api/auth/passkeys", undefined, signal) });
}

/**
 * Registers a passkey: begin (the server re-checks who you are; 403 reauth_required asks for a step-up) →
 * navigator.credentials.create() → finish with the chosen name.
 */
export function useAddPasskey() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (name: string) => {
      const begin = await api<PasskeyRegisterBegin>("POST", "/api/auth/passkeys/register/begin", {});
      const credential = await createCredential(begin.options);
      await api<void>("POST", "/api/auth/passkeys/register/finish", { challengeId: begin.challengeId, name, credential });
    },
    onSettled: () => qc.invalidateQueries({ queryKey: passkeysKey }),
  });
}

export function useRenamePasskey() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, name }: { id: string; name: string }) => api<void>("PATCH", `/api/auth/passkeys/${encodeURIComponent(id)}`, { name }),
    onSuccess: () => qc.invalidateQueries({ queryKey: passkeysKey }),
  });
}

export function useRevokePasskey() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api<void>("DELETE", `/api/auth/passkeys/${encodeURIComponent(id)}`),
    onSuccess: () => qc.invalidateQueries({ queryKey: passkeysKey }),
  });
}

export function useRemovePassword() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (req: RemovePasswordRequest) => api<void>("DELETE", "/api/auth/password", req),
    onSuccess: () => qc.setQueryData<Me | null>(identityKeys.me, (me) => (me ? { ...me, hasPassword: false } : me)),
  });
}
