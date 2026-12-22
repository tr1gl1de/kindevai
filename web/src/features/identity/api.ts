import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { api, isApiError } from "../../api/client";
import type { LoginRequest, LoginResult, Me, SessionStatus, SetupRequest, SetupStatus } from "../../api/types";
import { isOffline } from "../../api/connection";
import { coreErrorMessage } from "../../ui/coreErrors";
import { useNotify } from "../../ui/notify";
import { askedToSignOut, forgetDrafts, signOutAnswered } from "../request/forget";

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
      const me = s.authenticated && s.user ? s.user : null;
      signOutAnswered(!me);
      return me;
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
  const { t } = useTranslation();
  const notify = useNotify();
  return useMutation({
    mutationFn: () => api<void>("POST", "/api/auth/logout"),
    onSettled: (_, e) => {
      // KIN-581: no answer, so the session most likely lives: not signed out here, and it says so. If the server heard of
      // it all the same, the next look at the session finds nobody, and then the drafts go.
      if (isApiError(e, "network")) {
        askedToSignOut();
        notify(coreErrorMessage(t, e));
        void qc.invalidateQueries({ queryKey: keys.me, refetchType: isOffline() ? "none" : "active" });
        return;
      }
      forgetDrafts();
      // Drop everything the signed-in user could see, keep the gate's own state.
      qc.removeQueries({ predicate: (q) => q.queryKey[0] !== keys.me[0] && q.queryKey[0] !== keys.setup[0] });
      qc.setQueryData(keys.me, null);
    },
  });
}

export function useCompleteSetup() {
  return useMutation({ mutationFn: (req: SetupRequest) => api<{ login: string }>("POST", "/api/setup", req) });
}
