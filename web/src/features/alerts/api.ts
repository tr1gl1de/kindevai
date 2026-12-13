import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { Alert, AlertAction, AlertAnalysisPreview, AlertState, NotificationPreferences } from "../../api/types";

export type AlertFilter = "active" | "all";

const keys = {
  all: ["alerts"] as const,
  list: (f: AlertFilter) => ["alerts", "list", f] as const,
  prefs: ["notification-preferences"] as const,
};

/** Alerts visible to the signed-in user; refreshed every minute so the navigation count stays current. */
export function useAlerts(filter: AlertFilter, pollMs = 60_000) {
  return useQuery({
    queryKey: keys.list(filter),
    queryFn: ({ signal }) => api<Alert[]>("GET", `/api/alerts?state=${filter}`, undefined, signal),
    refetchInterval: pollMs,
  });
}

const after: Record<AlertAction, AlertState> = { acknowledge: "ACKNOWLEDGED", resolve: "RESOLVED", dismiss: "DISMISSED" };

/**
 * A quick alert action (KIN-161: optimistic). Every cached alert list shows the new state at once; if the server
 * refuses, the lists are put back as they were and the caller reports the error. The lists refetch either way.
 */
export function useAlertAction() {
  const qc = useQueryClient();
  const lists = { queryKey: [...keys.all, "list"] };
  const setState = (id: string, state: AlertState) =>
    qc.setQueriesData<Alert[]>(lists, (l) => l?.map((a) => (a.id === id ? { ...a, state } : a)));
  return useMutation({
    mutationFn: ({ id, action }: { id: string; action: AlertAction }) =>
      api<Alert>("POST", `/api/alerts/${encodeURIComponent(id)}/${action}`),
    onMutate: async ({ id, action }) => {
      await qc.cancelQueries(lists);
      const was = qc
        .getQueriesData<Alert[]>(lists)
        .flatMap(([, l]) => l ?? [])
        .find((a) => a.id === id)?.state;
      setState(id, after[action]);
      return { was };
    },
    // Only this alert goes back, so another action still in flight keeps its own optimistic state.
    onError: (_err, { id }, ctx) => {
      if (ctx?.was) setState(id, ctx.was);
    },
    onSettled: () => qc.invalidateQueries({ queryKey: keys.all }),
  });
}

/** Draft of an alert's analysis task (KIN-61); creates nothing. */
export function useAnalysisPreview(id: string | undefined, lang: string) {
  return useQuery({
    queryKey: ["alerts", "analysis", id, lang],
    enabled: id !== undefined,
    queryFn: ({ signal }) =>
      api<AlertAnalysisPreview>(
        "GET",
        `/api/alerts/${encodeURIComponent(id ?? "")}/analysis-task?lang=${lang}`,
        undefined,
        signal,
      ),
  });
}

/** The user's explicit confirmation: the server enqueues the YouTrack issue. */
export function useSuggestAnalysis() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, language, projectId }: { id: string; language: string; projectId?: string }) =>
      api<Alert>("POST", `/api/alerts/${encodeURIComponent(id)}/analysis-task`, { language, projectId }),
    onSettled: () => qc.invalidateQueries({ queryKey: keys.all }),
  });
}

export function useNotificationPreferences() {
  return useQuery({
    queryKey: keys.prefs,
    queryFn: ({ signal }) => api<NotificationPreferences>("GET", "/api/notifications/preferences", undefined, signal),
  });
}

export function useSaveNotificationPreferences() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (p: NotificationPreferences) =>
      api<NotificationPreferences>("PUT", "/api/notifications/preferences", {
        language: p.language,
        disabled: p.disabled,
        // Omitted unless changed: the server then keeps the stored list (KIN-144).
        ...(p.mutedProjects ? { mutedProjects: p.mutedProjects } : {}),
      }),
    onSuccess: (p) => qc.setQueryData(keys.prefs, p),
  });
}

/**
 * Mutes or unmutes one project's notifications (KIN-145): reads the stored settings first, so the types and language
 * are sent back unchanged and a project muted elsewhere meanwhile is kept.
 */
export function useMuteProject(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (muted: boolean) => {
      const cur = await api<NotificationPreferences>("GET", "/api/notifications/preferences");
      const others = (cur.mutedProjects ?? []).filter((id) => id !== projectId);
      return api<NotificationPreferences>("PUT", "/api/notifications/preferences", {
        language: cur.language,
        disabled: cur.disabled,
        mutedProjects: muted ? [...others, projectId] : others,
      });
    },
    // KIN-161: the switch flips at once; a refused save puts the stored settings back.
    onMutate: async (muted) => {
      await qc.cancelQueries({ queryKey: keys.prefs });
      const before = qc.getQueryData<NotificationPreferences>(keys.prefs);
      if (before) {
        const others = (before.mutedProjects ?? []).filter((id) => id !== projectId);
        qc.setQueryData<NotificationPreferences>(keys.prefs, { ...before, mutedProjects: muted ? [...others, projectId] : others });
      }
    },
    // Put back only this project's mute; the refetch below settles anything else that changed meanwhile.
    onError: (_err, muted) => {
      const cur = qc.getQueryData<NotificationPreferences>(keys.prefs);
      if (!cur) return;
      const others = (cur.mutedProjects ?? []).filter((id) => id !== projectId);
      qc.setQueryData<NotificationPreferences>(keys.prefs, { ...cur, mutedProjects: muted ? others : [...others, projectId] });
    },
    onSuccess: (p) => qc.setQueryData(keys.prefs, p),
    onSettled: () => qc.invalidateQueries({ queryKey: keys.prefs }),
  });
}
