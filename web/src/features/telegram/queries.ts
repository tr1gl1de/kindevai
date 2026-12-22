import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { AuthMethods, LoginResult, TelegramLinkStatus, TelegramSettings } from "../../api/types";
import { keys } from "../identity/api";

// KIN-190: what sign-in, the Mini App sign-in and the Overview (setup banner) need; linking and settings stay in api.ts (which
// re-exports these), so the first visit does not download them.

export const linkKey = ["telegram-link"] as const;
export const settingsKey = ["telegram-settings"] as const;

/** Polls while a link request waits for the Mini App, so the code form appears by itself. */
export function useTelegramLink() {
  return useQuery({
    queryKey: linkKey,
    queryFn: ({ signal }) => api<TelegramLinkStatus>("GET", "/api/telegram/link", undefined, signal),
    refetchInterval: (q) => (q.state.data?.request?.state === "awaiting_telegram" ? 3000 : false),
  });
}

export function useTelegramSettings(refetchInterval?: number) {
  return useQuery({ queryKey: settingsKey, refetchInterval, queryFn: ({ signal }) => api<TelegramSettings>("GET", "/api/telegram/settings", undefined, signal) });
}

/** Mini App sign-in with the raw initData; on success the gate sees the user. */
export function useMiniAppLogin() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (initData: string) => api<LoginResult>("POST", "/api/telegram/login", { initData }),
    onSuccess: (res) => {
      qc.removeQueries({ predicate: (q) => q.queryKey[0] !== keys.me[0] && q.queryKey[0] !== keys.setup[0] });
      qc.setQueryData(keys.me, res.user);
    },
  });
}

const methodsKey = ["auth-methods"] as const;

/** Sign-in methods enabled on this site (the Telegram button needs a bot and an HTTPS public URL). */
export function useAuthMethods(enabled = true) {
  return useQuery({ queryKey: methodsKey, enabled, queryFn: ({ signal }) => api<AuthMethods>("GET", "/api/auth/methods", undefined, signal) });
}

export const intentKey = "kd_tg_web_intent";
export type TelegramWebIntent = "login" | "link";

export function setTelegramWebIntent(intent: TelegramWebIntent) {
  try {
    sessionStorage.setItem(intentKey, intent);
  } catch {
    /* storage disabled: the callback page will refuse the result and explain */
  }
}
