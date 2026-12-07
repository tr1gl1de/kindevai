import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import type {
  AuthMethods,
  LoginResult,
  TelegramIdentity,
  TelegramLinkPreview,
  TelegramLinkRequest,
  TelegramLinkStatus,
  TelegramSettings,
  TelegramSettingsRequest,
} from "../../api/types";
import { keys } from "../identity/api";

const linkKey = ["telegram-link"] as const;
const settingsKey = ["telegram-settings"] as const;

/** Polls while a link request waits for the Mini App, so the code form appears by itself. */
export function useTelegramLink() {
  return useQuery({
    queryKey: linkKey,
    queryFn: ({ signal }) => api<TelegramLinkStatus>("GET", "/api/telegram/link", undefined, signal),
    refetchInterval: (q) => (q.state.data?.request?.state === "awaiting_telegram" ? 3000 : false),
  });
}

export function useStartLink() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api<TelegramLinkRequest>("POST", "/api/telegram/link"),
    gcTime: 0, // carries the one-time link
    onSuccess: () => qc.invalidateQueries({ queryKey: linkKey }),
  });
}

export function useCancelLink() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api<void>("POST", "/api/telegram/link/cancel"),
    onSuccess: () => qc.invalidateQueries({ queryKey: linkKey }),
  });
}

export function useCompleteLink() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (code: string) => api<TelegramIdentity>("POST", "/api/telegram/link/complete", { code }),
    onSettled: () => qc.invalidateQueries({ queryKey: linkKey }),
  });
}

export function useUnlink() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api<void>("DELETE", "/api/telegram/link"),
    onSuccess: () => qc.invalidateQueries({ queryKey: linkKey }),
  });
}

export function useTelegramSettings() {
  return useQuery({ queryKey: settingsKey, queryFn: ({ signal }) => api<TelegramSettings>("GET", "/api/telegram/settings", undefined, signal) });
}

export function useSaveTelegramSettings() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (req: TelegramSettingsRequest) => api<TelegramSettings>("PUT", "/api/telegram/settings", req),
    gcTime: 0, // the variables hold the bot token
    onSuccess: (s) => qc.setQueryData(settingsKey, s),
  });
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

/** Checked once per Mini App start (the link token is single-use and the endpoint rate limited). */
export function useLinkPreview(initData: string) {
  return useQuery({
    queryKey: ["telegram-link-preview"],
    gcTime: 0,
    retry: false,
    staleTime: Infinity,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    queryFn: ({ signal }) => api<TelegramLinkPreview>("POST", "/api/telegram/link/preview", { initData }, signal),
  });
}

export function useConfirmLink() {
  return useMutation({
    mutationFn: (initData: string) => api<TelegramLinkPreview>("POST", "/api/telegram/link/confirm", { initData }),
    gcTime: 0,
  });
}

const methodsKey = ["auth-methods"] as const;

/** Sign-in methods enabled on this site (the Telegram button needs a bot and an HTTPS public URL). */
export function useAuthMethods() {
  return useQuery({ queryKey: methodsKey, queryFn: ({ signal }) => api<AuthMethods>("GET", "/api/auth/methods", undefined, signal) });
}

/** Telegram Login on the website: posts the raw #tgAuthResult and opens a normal web session. */
export function useTelegramWebLogin() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (tgAuthResult: string) => api<LoginResult>("POST", "/api/auth/telegram-web/login", { tgAuthResult }),
    onSuccess: (res) => {
      qc.removeQueries({ predicate: (q) => q.queryKey[0] !== keys.me[0] && q.queryKey[0] !== keys.setup[0] });
      qc.setQueryData(keys.me, res.user);
    },
  });
}

/**
 * Links Telegram from the website with a Telegram Login result, confirmed with the account password; without one
 * the server uses the session's step-up grant (KIN-173) or answers 403 step_up_required.
 */
export function useLinkTelegramWeb() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ tgAuthResult, password }: { tgAuthResult: string; password: string }) =>
      api<TelegramIdentity>("POST", "/api/telegram/link/web", password ? { tgAuthResult, password } : { tgAuthResult }),
    onSuccess: () => qc.invalidateQueries({ queryKey: linkKey }),
  });
}

/**
 * Why this tab went to Telegram: sign in or link the signed-in account. Kept in sessionStorage for the round trip.
 * Telegram Login has no state parameter, so the marker is also what ties a result to a flow this tab started: a
 * result arriving without one (a link someone else sent, i.e. login CSRF) is never posted. The server still decides
 * what a result may do.
 */
const intentKey = "kd_tg_web_intent";
export type TelegramWebIntent = "login" | "link";

export function setTelegramWebIntent(intent: TelegramWebIntent) {
  try {
    sessionStorage.setItem(intentKey, intent);
  } catch {
    /* storage disabled: the callback page will refuse the result and explain */
  }
}

/** Reads and clears the marker; null when this tab did not start a Telegram Login. */
export function takeTelegramWebIntent(): TelegramWebIntent | null {
  try {
    const v = sessionStorage.getItem(intentKey);
    sessionStorage.removeItem(intentKey);
    return v === "link" || v === "login" ? v : null;
  } catch {
    return null;
  }
}

/** The tgAuthResult value from a URL fragment ("" when there is none). */
export function readTgAuthResult(hash: string): string {
  const m = /[#&]tgAuthResult=([A-Za-z0-9\-_=+/%]*)/.exec(hash);
  if (!m) return "";
  try {
    return decodeURIComponent(m[1] ?? "");
  } catch {
    return "";
  }
}
