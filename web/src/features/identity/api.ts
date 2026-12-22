import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { LoginRequest, LoginResult, Me, SessionStatus, SetupRequest, SetupStatus } from "../../api/types";
import { forgetVisits } from "../dashboard/visitStore";
import { forgetDrafts } from "../request/forget";

export const keys = {
  setup: ["setup-status"] as const,
  me: ["me"] as const,
};

export function useSetupStatus() {
  return useQuery({ queryKey: keys.setup, queryFn: ({ signal }) => api<SetupStatus>("GET", "/api/setup/status", undefined, signal) });
}

/**
 * Current user, or null when signed out. Asks the session probe, which answers a signed-out visitor with 200 so the
 * sign-in page logs no failed request (KIN-203); GET /api/auth/me still answers 401 for API clients.
 */
export function useMe(enabled: boolean) {
  return useQuery({
    queryKey: keys.me,
    enabled,
    queryFn: async ({ signal }): Promise<Me | null> => {
      const s = await api<SessionStatus>("GET", "/api/auth/session", undefined, signal);
      return s.authenticated && s.user ? s.user : null;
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

export function useLogout() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api<void>("POST", "/api/auth/logout"),
    onSettled: () => {
      forgetDrafts();
      forgetVisits();
      // Drop everything the signed-in user could see, keep the gate's own state.
      qc.removeQueries({ predicate: (q) => q.queryKey[0] !== keys.me[0] && q.queryKey[0] !== keys.setup[0] });
      qc.setQueryData(keys.me, null);
    },
  });
}

export function useCompleteSetup() {
  return useMutation({ mutationFn: (req: SetupRequest) => api<{ login: string }>("POST", "/api/setup", req) });
}
