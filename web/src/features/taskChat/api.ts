import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ApiError, api } from "../../api/client";
import type { TaskChat, TaskChatLive, TaskChatPosted, TaskChatTurn, ToolCalls } from "../../api/types";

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
/** A refused or failed read waits twice as long each time, up to this; a success goes back to LIVE_POLL_MS. */
export const MAX_LIVE_BACKOFF_MS = 10_000;

/**
 * The pause before the next live read: none once the turn ended or the reader may no longer see it (401/403/404);
 * after failures the longer of the server's Retry-After and a doubling backoff, at most MAX_LIVE_BACKOFF_MS.
 */
export function liveDelay(ended: boolean, error: unknown, failures: number): number | false {
  if (ended) return false;
  if (error instanceof ApiError && [401, 403, 404].includes(error.status)) return false;
  if (!error || failures <= 0) return LIVE_POLL_MS;
  const asked = error instanceof ApiError && typeof error.body?.retryAfterSec === "number" ? error.body.retryAfterSec * 1000 : 0;
  return Math.min(MAX_LIVE_BACKOFF_MS, Math.max(asked, LIVE_POLL_MS * 2 ** Math.min(failures, 10)));
}

/**
 * When each turn was last read, over every view that follows it (the classic page and the workbench share the query):
 * the per-person limit of the server counts reads, not views, so one turn is read at most once a LIVE_POLL_MS.
 */
const lastRead = new Map<string, number>();

/** The page keeps at most this much of the thinking (the answer is bounded by the server). */
export const MAX_THINKING_CHARS = 48 * 1024;

/**
 * The task's chat (KIN-417). Polled only while the browser tab is shown (React Query pauses its interval in a hidden
 * tab): often while a turn is active, slowly otherwise.
 */
export function useTaskChat(taskId: string, enabled = true) {
  return useQuery({
    queryKey: keys.chat(taskId),
    enabled,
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
  /** KIN-497, KIN-540: the turn's tool calls, the reads' new and changed calls merged by id. */
  tools?: ToolCalls;
  /** KIN-540: where the next read asks the tool calls on from (a log place the server gave). */
  toolsAfter: number;
}

/** The page keeps at most this many of a turn's tool calls (the server sends the newest in bounds, oldest first). */
export const MAX_LIVE_TOOL_CALLS = 100;

/** Merges a read's calls into those held: a call seen before is replaced (a finished one for its running version), a new one is added. */
export function mergeToolCalls(was: ToolCalls | undefined, got: ToolCalls | undefined): ToolCalls | undefined {
  if (!got) return was;
  const calls = [...(was?.calls ?? [])];
  for (const c of got.calls) {
    const i = c.id ? calls.findIndex((x) => x.id === c.id) : -1;
    if (i >= 0) calls[i] = c;
    else calls.push(c);
  }
  const over = Math.max(0, calls.length - MAX_LIVE_TOOL_CALLS);
  return { calls: calls.slice(over), earlier: !!(was?.earlier || got.earlier || over > 0) || undefined };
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
    tools: mergeToolCalls(was?.tools, r.tools),
    toolsAfter: r.toolsNext ?? was?.toolsAfter ?? 0,
  };
}

/**
 * KIN-420: follows a RUNNING turn's answer and thinking once a second while the browser tab is shown, asking only for
 * what came after the last read. When the turn ends the history is read again, where the stored answer is the one that
 * counts. A refused (429) or failed read backs off (liveDelay); a reader who may no longer see the task stops.
 */
export function useLiveAnswer(taskId: string, turnId: string | undefined) {
  const qc = useQueryClient();
  return useQuery({
    queryKey: keys.live(taskId, turnId ?? ""),
    enabled: !!turnId,
    queryFn: async ({ signal }) => {
      const key = keys.live(taskId, turnId ?? "");
      const was = qc.getQueryData<LiveAnswer>(key);
      const id = key.join("/");
      const now = Date.now();
      // Another view of the same turn read it a moment ago: what it got is the answer for now.
      if (was && now - (lastRead.get(id) ?? 0) < LIVE_POLL_MS - 100) return was;
      lastRead.set(id, now);
      const q = new URLSearchParams({ after: String(was?.after ?? 0), thinkingAfter: String(was?.thinkingAfter ?? 0),
        toolsAfter: String(was?.toolsAfter ?? 0) });
      const r = await api<TaskChatLive>("GET", `${path(taskId)}/turns/${encodeURIComponent(turnId ?? "")}/live?${q}`, undefined, signal);
      const next = gather(was, r);
      if (next.ended) {
        lastRead.delete(id);
        void qc.invalidateQueries({ queryKey: keys.chat(taskId) });
      }
      return next;
    },
    refetchInterval: (q) => liveDelay(!!q.state.data?.ended, q.state.error, q.state.fetchFailureCount),
    refetchIntervalInBackground: false,
    // Each read asks for the next part: never twice for the same one, never kept after the turn.
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    retry: false,
    gcTime: 0,
    structuralSharing: false,
  });
}

function useChatAction<V, R>(taskId: string, fn: (v: V) => Promise<R>, put?: (was: TaskChat, r: R) => TaskChat) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: fn,
    // What the server answered shows at once, before the history is read again: a second click finds the question sent.
    onSuccess: (r) => {
      if (put) qc.setQueryData<TaskChat>(keys.chat(taskId), (was) => (was ? put(was, r) : was));
    },
    onSettled: () => qc.invalidateQueries({ queryKey: keys.chat(taskId) }),
  });
}

/** The thread with a question sent or sent again: the message in its place (or at the end) and its turn active. */
function posted(was: TaskChat, r: TaskChatPosted): TaskChat {
  const at = was.messages.findIndex((m) => m.id === r.message.id);
  const messages = at < 0 ? [...was.messages, r.message] : was.messages.map((m, i) => (i === at ? r.message : m));
  const turn = r.message.turn;
  const open = turn && (turn.state === "QUEUED" || turn.state === "RUNNING");
  return { ...was, messages, active: open ? turn : was.active, wait: r.wait };
}

/** Asks a question (202: queued for a runner); the same request key gets the first one back. */
export function useAskTaskChat() {
  const qc = useQueryClient();
  return useMutation({
    // The task is part of the question: one that waited goes where it was written, whatever is on screen by then (KIN-581).
    mutationFn: ({ taskId, signal, ...q }: { taskId: string; text: string; requestKey: string; signal?: AbortSignal }) =>
      api<TaskChatPosted>("POST", `${path(taskId)}/messages`, q, signal),
    onSuccess: (r, { taskId }) => {
      qc.setQueryData<TaskChat>(keys.chat(taskId), (was) => was && posted(was, r));
    },
    onSettled: (_, _e, { taskId }) => qc.invalidateQueries({ queryKey: keys.chat(taskId) }),
  });
}

/** Sends a question whose turn FAILED again (a new turn). */
export const useRetryTaskChat = (taskId: string) =>
  useChatAction(taskId, (messageId: string) =>
    api<TaskChatPosted>("POST", `${path(taskId)}/messages/${encodeURIComponent(messageId)}/retry`, {}), posted);

/** Takes a QUEUED question back or stops its RUNNING answer (the asker or a manager). */
export const useCancelTaskChat = (taskId: string) =>
  useChatAction(taskId, (messageId: string) =>
    api<TaskChatTurn>("POST", `${path(taskId)}/messages/${encodeURIComponent(messageId)}/cancel`, {}));
