import { useInfiniteQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { ProjectChatMessage, ProjectChatPage } from "../../api/types";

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

/** The last line is a question that is not answered yet and is recent. */
export function awaitingAnswer(list: ProjectChatMessage[], now = Date.now()): boolean {
  const last = list.at(-1);
  return !!last && last.role === "user" && now - Date.parse(last.createdAt) < WAIT_MS;
}

export function usePostProjectMessage(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (text: string) => api<ProjectChatMessage>("POST", path(projectId), { text }),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.chat(projectId) }),
  });
}
