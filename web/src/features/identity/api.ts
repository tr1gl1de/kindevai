import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, isApiError } from "../../api/client";
import type { LoginRequest, LoginResult, Me, PasskeyLoginBegin, SetupRequest, SetupStatus } from "../../api/types";
import { decodeRequestOptions, encodeAssertion } from "./passkey";

export const keys = {
  setup: ["setup-status"] as const,
  me: ["me"] as const,
};

export function useSetupStatus() {
  return useQuery({ queryKey: keys.setup, queryFn: ({ signal }) => api<SetupStatus>("GET", "/api/setup/status", undefined, signal) });
}

/** Current user, or null when signed out (401 is a state, not an error). */
export function useMe(enabled: boolean) {
  return useQuery({
    queryKey: keys.me,
    enabled,
    queryFn: async ({ signal }) => {
      try {
        return await api<Me>("GET", "/api/auth/me", undefined, signal);
      } catch (e) {
        if (isApiError(e, "unauthenticated")) return null;
        throw e;
      }
    },
  });
}

export function useLogin() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (req: LoginRequest) => api<LoginResult>("POST", "/api/auth/login", req),
    onSuccess: (res) => {
      // Never show a previous session's data to the user who just signed in.
      qc.removeQueries({ predicate: (q) => q.queryKey[0] !== keys.me[0] && q.queryKey[0] !== keys.setup[0] });
      qc.setQueryData(keys.me, res.user);
    },
  });
}

/**
 * Passwordless sign-in with a passkey (KIN-150): begin → navigator.credentials.get() → finish. mediation
 * "conditional" waits for the user to pick a passkey from the login field's autofill; otherwise the browser shows its
 * passkey dialog. Resolves to null when the browser returned no credential.
 */
export function usePasskeyLogin() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({ mediation, signal }: { mediation?: "conditional"; signal?: AbortSignal }) => {
      const begin = await api<PasskeyLoginBegin>("POST", "/api/auth/passkeys/login/begin", {}, signal);
      const cred = (await navigator.credentials.get({
        publicKey: decodeRequestOptions(begin.options),
        mediation,
        signal,
      })) as PublicKeyCredential | null;
      if (!cred) return null;
      return api<LoginResult>("POST", "/api/auth/passkeys/login/finish", {
        challengeId: begin.challengeId,
        credential: encodeAssertion(cred),
      });
    },
    onSuccess: (res) => {
      if (!res) return;
      qc.removeQueries({ predicate: (q) => q.queryKey[0] !== keys.me[0] && q.queryKey[0] !== keys.setup[0] });
      qc.setQueryData(keys.me, res.user);
    },
  });
}

export function useLogout() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api<void>("POST", "/api/auth/logout"),
    onSettled: () => {
      // Drop everything the signed-in user could see, keep the gate's own state.
      qc.removeQueries({ predicate: (q) => q.queryKey[0] !== keys.me[0] && q.queryKey[0] !== keys.setup[0] });
      qc.setQueryData(keys.me, null);
    },
  });
}

export function useCompleteSetup() {
  return useMutation({ mutationFn: (req: SetupRequest) => api<{ login: string }>("POST", "/api/setup", req) });
}
