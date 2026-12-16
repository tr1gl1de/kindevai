import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { TaskChat, TaskChatLive, TaskChatPosted, TaskChatTurn } from "../../api/types";

const keys = {
  chat: (taskId: string) => ["task-chat", taskId] as const,
  live: (taskId: string, turnId: string) => ["task-chat-live", taskId, turnId] as const,
};

const path = (taskId: string) => `/api/tasks/${encodeURIComponent(taskId)}/chat`;

/** A turn waits for a runner or is being answered: the history is read again at this pace to see it end. */
export const ACTIVE_POLL_MS = 3000;
/** Nothing is asked: other people's questions and answers still show up. */
export const IDLE_POLL_MS = 15_000;
/** The live answer: the server refuses faster polling per person (KIN-420), the runner sends about once a second. */
export const LIVE_POLL_MS = 1000;
/** The page keeps at most this much of the thinking (the answer is bounded by the server). */
export const MAX_THINKING_CHARS = 48 * 1024;

/**
 * The task's chat (KIN-417). Polled only while the browser tab is shown (React Query pauses its interval in a hidden
 * tab): often while a turn is active, slowly otherwise.
 */
export function useTaskChat(taskId: string) {
  return useQuery({
    queryKey: keys.chat(taskId),
    queryFn: ({ signal }) => api<TaskChat>("GET", path(taskId), undefined, signal),
    refetchInterval: (q) => (q.state.data?.active ? ACTIVE_POLL_MS : IDLE_POLL_MS),
    refetchIntervalInBackground: false,
  });
}

/** What has been streamed of a running turn so far, gathered over the live reads. Untrusted text, in memory only. */
export interface LiveAnswer {
  turn: TaskChatTurn;
  answer: string;
  /** Where the next reads start. */
  after: number;
  thinkingAfter: number;
  thinking: string;
  /** The thinking is shown at all (off: the installation hides it). */
  thinkingOn: boolean;
  /** The agent is thinking right now. */
  thinkingActive: boolean;
  /** The turn is no longer RUNNING: the stored answer counts. */
  ended: boolean;
}

/** Adds a read to what was gathered: a part that does not follow on (the older text is gone) starts the text anew. */
export function gather(was: LiveAnswer | undefined, r: TaskChatLive): LiveAnswer {
  let answer = was?.answer ?? "";
  let thinking = was?.thinking ?? "";
  if (r.answer.state === "text") {
    if (r.answer.from !== (was?.after ?? 0)) answer = "";
    answer += r.answer.text ?? "";
  }
  if (r.thinking.state === "text") {
    if (r.thinking.from !== (was?.thinkingAfter ?? 0)) thinking = "";
    thinking = (thinking + (r.thinking.text ?? "")).slice(-MAX_THINKING_CHARS);
  }
  return {
    turn: r.turn,
    answer,
    after: r.answer.state === "text" ? r.answer.next : (was?.after ?? 0),
    thinking,
    thinkingAfter: r.thinking.state === "text" ? r.thinking.next : (was?.thinkingAfter ?? 0),
    thinkingOn: r.thinking.state !== "off",
    thinkingActive: r.thinking.active,
    ended: r.turn.state !== "RUNNING" || r.answer.state === "ended",
  };
}

/**
 * KIN-420: follows a RUNNING turn's answer and thinking once a second while the browser tab is shown, asking only for
 * what came after the last read. When the turn ends the history is read again, where the stored answer is the one that
 * counts. A refused or failed read is simply followed by the next one.
 */
export function useLiveAnswer(taskId: string, turnId: string | undefined) {
  const qc = useQueryClient();
  return useQuery({
    queryKey: keys.live(taskId, turnId ?? ""),
    enabled: !!turnId,
    queryFn: async ({ signal }) => {
      const key = keys.live(taskId, turnId ?? "");
      const was = qc.getQueryData<LiveAnswer>(key);
      const q = new URLSearchParams({ after: String(was?.after ?? 0), thinkingAfter: String(was?.thinkingAfter ?? 0) });
      const r = await api<TaskChatLive>("GET", `${path(taskId)}/turns/${encodeURIComponent(turnId ?? "")}/live?${q}`, undefined, signal);
      const next = gather(was, r);
      if (next.ended) void qc.invalidateQueries({ queryKey: keys.chat(taskId) });
      return next;
    },
    refetchInterval: (q) => (q.state.data?.ended ? false : LIVE_POLL_MS),
    refetchIntervalInBackground: false,
    // Each read asks for the next part: never twice for the same one, never kept after the turn.
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    retry: false,
    gcTime: 0,
    structuralSharing: false,
  });
}

function useChatAction<V>(taskId: string, fn: (v: V) => Promise<unknown>) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSettled: () => qc.invalidateQueries({ queryKey: keys.chat(taskId) }),
  });
}

/** Asks a question (202: queued for a runner); the same request key gets the first one back. */
export const useAskTaskChat = (taskId: string) =>
  useChatAction(taskId, (q: { text: string; requestKey: string }) => api<TaskChatPosted>("POST", `${path(taskId)}/messages`, q));

/** Sends a question whose turn FAILED again (a new turn). */
export const useRetryTaskChat = (taskId: string) =>
  useChatAction(taskId, (messageId: string) =>
    api<TaskChatPosted>("POST", `${path(taskId)}/messages/${encodeURIComponent(messageId)}/retry`, {}));

/** Takes a QUEUED question back or stops its RUNNING answer (the asker or a manager). */
export const useCancelTaskChat = (taskId: string) =>
  useChatAction(taskId, (messageId: string) =>
    api<TaskChatTurn>("POST", `${path(taskId)}/messages/${encodeURIComponent(messageId)}/cancel`, {}));
