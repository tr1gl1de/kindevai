import { useInfiniteQuery, useMutation, useQueryClient, type InfiniteData } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { ApiError, api } from "../../api/client";
import type { OrchestratorActionsPage, ProjectChatMessage, ProjectChatPage } from "../../api/types";

const keys = { chat: (projectId: string) => ["project-chat", projectId] as const };
const path = (projectId: string) => `/api/projects/${encodeURIComponent(projectId)}/orchestrator/messages`;

export const PAGE_SIZE = 30;
/** Right after a question the answer is awaited: read often. */
export const ACTIVE_POLL_MS = 3000;
/** Otherwise other people's and devices' messages still show up. */
export const IDLE_POLL_MS = 15_000;
/** A question older than this is no longer "being answered" on the page. */
export const WAIT_MS = 2 * 60_000;

/** The project's chat, newest page first, older pages on request. Polled only while the tab is shown. */
export function useProjectChat(projectId: string) {
  return useInfiniteQuery({
    queryKey: keys.chat(projectId),
    initialPageParam: 0,
    queryFn: ({ pageParam, signal }) =>
      api<ProjectChatPage>("GET", `${path(projectId)}?limit=${PAGE_SIZE}${pageParam ? `&before=${pageParam}` : ""}`, undefined, signal),
    getNextPageParam: (last) => last.nextBefore || undefined,
    refetchInterval: (q) => (awaitingAnswer(oldestFirst(q.state.data?.pages)) ? ACTIVE_POLL_MS : IDLE_POLL_MS),
    refetchIntervalInBackground: false,
  });
}

/** The pages (each newest first) as one list, oldest first. */
export function oldestFirst(pages: ProjectChatPage[] | undefined): ProjectChatMessage[] {
  return (pages ?? []).flatMap((p) => p.messages).reverse();
}

/** When the question at the end stops being awaited, in ms since the epoch; null when no question is open. */
export function awaitingUntil(list: ProjectChatMessage[]): number | null {
  const last = list.at(-1);
  return last && last.role === "user" ? Date.parse(last.createdAt) + WAIT_MS : null;
}

/** The last line is a question that is not answered yet and is recent. */
export function awaitingAnswer(list: ProjectChatMessage[], now = Date.now()): boolean {
  const last = list.at(-1);
  return !!last && last.role === "user" && now - Date.parse(last.createdAt) < WAIT_MS;
}

/** `awaitingAnswer`, re-evaluated when the wait runs out: the "waiting" line goes away without any other change. */
export function useAwaiting(list: ProjectChatMessage[]): boolean {
  const until = awaitingUntil(list);
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (until === null || until - Date.now() <= 0) return;
    const id = window.setTimeout(() => setNow(Date.now()), until - Date.now() + 5);
    return () => window.clearTimeout(id);
  }, [until]);
  return until !== null && now < until;
}

export function usePostProjectMessage(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (text: string) => api<ProjectChatMessage>("POST", path(projectId), { text }),
    onSuccess: (m) => {
      // The line shows at once, without waiting for the next read; the read then confirms it.
      qc.setQueryData<InfiniteData<ProjectChatPage, number>>(keys.chat(projectId), (old) => {
        if (!old || old.pages.length === 0 || old.pages.some((pg) => pg.messages.some((x) => x.id === m.id))) return old;
        const [first, ...rest] = old.pages;
        return { ...old, pages: [{ ...first!, messages: [m, ...first!.messages] }, ...rest] };
      });
      void qc.invalidateQueries({ queryKey: keys.chat(projectId) });
    },
  });
}

const actionsPath = (projectId: string) => `/api/projects/${encodeURIComponent(projectId)}/orchestrator/actions`;
/** The newest actions read at once: the cards belong to the lines on screen, which are the newest too. */
export const ACTIONS_LIMIT = 100;

/**
 * What became of the orchestrator's actions (KIN-543), newest page first, older pages on request. Read only while an
 * answer is awaited (`waiting`); otherwise the caller invalidates it when the newest chat line changes. Off when the chat
 * itself cannot be read (`enabled`); a refusal (403/404) is not retried.
 */
export function useProjectActions(projectId: string, waiting: boolean, enabled: boolean) {
  return useInfiniteQuery({
    queryKey: ["project-actions", projectId],
    enabled,
    initialPageParam: 0,
    queryFn: ({ pageParam, signal }) =>
      api<OrchestratorActionsPage>("GET", `${actionsPath(projectId)}?limit=${ACTIONS_LIMIT}${pageParam ? `&before=${pageParam}` : ""}`, undefined, signal),
    getNextPageParam: (last) => last.nextBefore || undefined,
    retry: (n, err) => !(err instanceof ApiError && [403, 404].includes(err.status)) && n < 2,
    refetchInterval: waiting ? ACTIVE_POLL_MS : false,
    refetchIntervalInBackground: false,
  });
}
