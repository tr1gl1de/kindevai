import { useInfiniteQuery, useMutation, useQuery, useQueryClient, type InfiniteData } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { ApiError, api } from "../../api/client";
import type { OrchestratorAction, OrchestratorActionsPage, OrchestratorLive, ProjectChatMessage, ProjectChatPage, ToolCalls } from "../../api/types";
import { flags } from "./text";
import { mergeToolCalls } from "../taskChat/api";
import { useShownData } from "../../ui/errors";
import { refused } from "../../ui/stale";
import { usePaused, useReadOnResume } from "../thinking/paused";

/** KIN-656: what a chat is about: a project, or `null` for all of the person's projects (KIN-652). */
export type ChatScope = string | null;

export const keys = { chat: (projectId: ChatScope) => ["project-chat", projectId] as const };
const base = (projectId: ChatScope) => (projectId === null ? "/api/orchestrator" : `/api/projects/${encodeURIComponent(projectId)}/orchestrator`);
const path = (projectId: ChatScope) => `${base(projectId)}/messages`;

export const PAGE_SIZE = 30;
/** Right after a question the answer is awaited: read often. */
export const ACTIVE_POLL_MS = 3000;
/** Otherwise other people's and devices' messages still show up. */
export const IDLE_POLL_MS = 15_000;
/** A question older than this is no longer "being answered" on the page. */
export const WAIT_MS = 2 * 60_000;

/** The project's chat, newest page first, older pages on request. Polled only while the tab is shown. */
export function useProjectChat(projectId: ChatScope) {
  const paused = usePaused();
  const chat = useInfiniteQuery({
    queryKey: keys.chat(projectId),
    initialPageParam: 0,
    queryFn: ({ pageParam, signal }) =>
      api<ProjectChatPage>("GET", `${path(projectId)}?limit=${PAGE_SIZE}${pageParam ? `&before=${pageParam}` : ""}`, undefined, signal),
    getNextPageParam: (last) => last.nextBefore || undefined,
    refetchInterval: (q) => !paused && (awaitingAnswer(oldestFirst(q.state.data?.pages)) ? ACTIVE_POLL_MS : IDLE_POLL_MS),
    refetchIntervalInBackground: false,
  });
  useReadOnResume(paused, () => chat.refetch({ cancelRefetch: false }));
  return chat;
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

/** The project is part of the message: one that waited goes where it was written, whatever is on screen by then (KIN-581). */
export function usePostProjectMessage() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ projectId, signal, ...m }: { projectId: ChatScope; text: string; requestKey: string; signal?: AbortSignal }) => api<ProjectChatMessage>("POST", path(projectId), m, signal),
    onSuccess: (m, { projectId }) => {
      // The line shows at once, without waiting for the next read; the read then confirms it.
      qc.setQueryData<InfiniteData<ProjectChatPage, number>>(keys.chat(projectId), (old) => {
        if (!old || old.pages.length === 0 || old.pages.some((pg) => pg.messages.some((x) => x.id === m.id))) return old;
        const [first, ...rest] = old.pages;
        return { ...old, pages: [{ ...first!, messages: [m, ...first!.messages] }, ...rest] };
      });
      void qc.invalidateQueries({ queryKey: keys.chat(projectId) });
      void qc.invalidateQueries({ queryKey: liveKey(projectId) }); // the run it starts shows at once, not at the idle poll
    },
  });
}

/** KIN-576: ends the run the person saw. A run that is over already (409) is not an error: everything is read again. */
export function useStopRun(projectId: ChatScope) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (runId: string) => {
      try {
        return await api<ProjectChatMessage>("POST", `${base(projectId)}/stop`, { runId });
      } catch (e) {
        if (e instanceof ApiError && e.status === 409) return null;
        throw e;
      }
    },
    onSuccess: (m, runId) => {
      if (m) {
        qc.setQueryData<InfiniteData<ProjectChatPage, number>>(keys.chat(projectId), (old) => {
          if (!old || old.pages.length === 0 || old.pages.some((pg) => pg.messages.some((x) => x.id === m.id))) return old;
          const [first, ...rest] = old.pages;
          return { ...old, pages: [{ ...first!, messages: [m, ...first!.messages] }, ...rest] };
        });
        qc.setQueryData<RunStream>(liveKey(projectId), (old) => (old?.runId === runId ? { ...old, state: "stopped", running: false } : old));
      }
      void qc.invalidateQueries({ queryKey: keys.chat(projectId) });
      void qc.invalidateQueries({ queryKey: ["project-actions", projectId] });
      void qc.invalidateQueries({ queryKey: liveKey(projectId) });
    },
  });
}

const liveKey = (projectId: ChatScope) => ["project-live", projectId] as const;

/** The newest lines, read now. */
export const readNewest = (projectId: ChatScope) => api<ProjectChatPage>("GET", `${path(projectId)}?limit=${PAGE_SIZE}`);

const ENDED = new Set(["COMPLETED", "FAILED", "CANCELLED"]);
/** Tasks that are merely blocked move rarely: they wait for a person. */
export const BLOCKED_POLL_MS = 60_000;

/** How often the newest cards are worth reading again without an answer awaited: a held action may be decided in another
 * tab, a task on a card may move. */
export function actionsPace(actions: OrchestratorAction[]): number | false {
  const states = actions.flatMap((a) => (a.tasks ?? []).map((x) => x.state));
  // A write queued for the tracker (`accepted`, KIN-656) changes without a word in the chat.
  if (actions.some((a) => a.status === "pending_confirmation" || (a.status === "accepted" && !!a.issue)) || states.some((x) => x !== "BLOCKED" && !ENDED.has(x))) return IDLE_POLL_MS;
  return states.includes("BLOCKED") ? BLOCKED_POLL_MS : false;
}

const actionsPath = (projectId: ChatScope) => `${base(projectId)}/actions`;
/** The newest actions read at once: the cards belong to the lines on screen, which are the newest too. */
export const ACTIONS_LIMIT = 100;
const actionsKey = (projectId: ChatScope) => ["project-actions", projectId] as const;
const newestKey = (projectId: ChatScope) => ["project-actions", projectId, "newest"] as const;
const noRetryOnRefusal = (n: number, err: unknown) => !(err instanceof ApiError && [403, 404].includes(err.status)) && n < 2;

/**
 * What became of the orchestrator's actions (KIN-543), newest page first, older pages on request. Only the newest page is
 * polled (KIN-582): often while an answer is awaited (`waiting`), slowly while something on it can still change. The
 * caller invalidates both when the newest chat line changes. Off when the chat itself cannot be read (`enabled`); a
 * refusal (403/404) is not retried.
 */
export function useProjectActions(projectId: ChatScope, waiting: boolean, enabled: boolean) {
  const paused = usePaused();
  const read = (before: number, signal: AbortSignal) =>
    api<OrchestratorActionsPage>("GET", `${actionsPath(projectId)}?limit=${ACTIONS_LIMIT}${before ? `&before=${before}` : ""}`, undefined, signal);
  const older = useInfiniteQuery({
    queryKey: actionsKey(projectId),
    enabled,
    initialPageParam: 0,
    queryFn: ({ pageParam, signal }) => read(pageParam, signal),
    getNextPageParam: (last) => last.nextBefore || undefined,
    retry: noRetryOnRefusal,
  });
  const olderData = useShownData(older);
  const cache = useQueryClient();
  const known = cache.getQueryData<OrchestratorActionsPage>(newestKey(projectId));
  const every = waiting ? ACTIVE_POLL_MS : actionsPace(merge(olderData?.pages, older.dataUpdatedAt, known, cache.getQueryState(newestKey(projectId))?.dataUpdatedAt ?? 0));
  const newest = useQuery({
    queryKey: newestKey(projectId),
    enabled: enabled && older.isSuccess && every !== false,
    queryFn: ({ signal }) => read(0, signal),
    retry: noRetryOnRefusal,
    refetchInterval: paused ? false : every,
    refetchIntervalInBackground: false,
  });
  // KIN-582: a failed read of the newest page leaves only older data on the screen, which may be old just the same.
  const behind = newest.isError && newest.data === undefined && !refused(newest.error);
  const newestData = useShownData(behind ? { ...newest, data: { actions: [], nextBefore: 0 }, dataUpdatedAt: older.dataUpdatedAt } : newest);
  useReadOnResume(paused, () => enabled && older.refetch({ cancelRefetch: false }));
  return {
    /** The first read of the cards, for a screen that waits for them. */
    first: older,
    /** What is on the screen may be old: nothing is confirmed on it. */
    stale: older.isError || newest.isError,
    actions: merge(olderData?.pages, older.dataUpdatedAt, newestData, newest.dataUpdatedAt),
    hasNextPage: older.hasNextPage,
    isFetchingNextPage: older.isFetchingNextPage,
    fetchNextPage: older.fetchNextPage,
  };
}

/** Both reads by id: what was read later wins. */
function merge(pages: OrchestratorActionsPage[] | undefined, pagesAt: number, newest: OrchestratorActionsPage | undefined, newestAt: number) {
  const a = (pages ?? []).flatMap((p) => p.actions);
  const b = newest?.actions ?? [];
  return [...new Map((newestAt >= pagesAt ? [...a, ...b] : [...b, ...a]).map((x) => [x.id, x])).values()];
}

const livePath = (projectId: ChatScope) => `${base(projectId)}/live`;
/** A run is followed this often while it waits or runs (the runner sends about once a second); idle, rarely. */
export const LIVE_POLL_MS = 1500;
export const LIVE_IDLE_MS = 10_000;

/** What the reader has gathered of the current run: its calls merged by id and the cursor to ask on with. */
export interface RunStream {
  runId?: string;
  state?: OrchestratorLive["state"];
  wait?: OrchestratorLive["wait"];
  uncovered?: OrchestratorLive["uncovered"];
  running: boolean;
  tools?: ToolCalls;
  capped: boolean;
  toolsAfter: number;
}

/** Adds a read to what was gathered; a different run starts from nothing (its cursor is its own). */
export function gatherRun(was: RunStream | undefined, r: OrchestratorLive): RunStream {
  const same = !!was && was.runId === r.runId;
  return {
    runId: r.runId,
    state: r.state,
    wait: r.wait,
    uncovered: r.uncovered,
    running: r.running,
    tools: mergeToolCalls(same ? was.tools : undefined, r.tools),
    capped: !!r.toolsCapped,
    toolsAfter: r.toolsNext,
  };
}

/**
 * KIN-539: follows the project's orchestrator run — its steps (tool calls, KIN-540 cursor) — while the tab is shown,
 * asking only for what came after the last read. A capped read is followed by another at once. A refusal (403/404)
 * is not retried; nothing is read when `enabled` is false.
 */
export function useRunStream(projectId: ChatScope, enabled: boolean) {
  const qc = useQueryClient();
  const key = liveKey(projectId);
  const paused = usePaused();
  const live = useQuery({
    queryKey: key,
    enabled,
    queryFn: async ({ signal }) => {
      let was = qc.getQueryData<RunStream>(key);
      let r = await api<OrchestratorLive>("GET", `${livePath(projectId)}?toolsAfter=${was?.toolsAfter ?? 0}`, undefined, signal);
      if (was && r.runId !== was.runId && was.toolsAfter > 0) {
        // Another run: the old cursor means nothing to it.
        was = undefined;
        r = await api<OrchestratorLive>("GET", `${livePath(projectId)}?toolsAfter=0`, undefined, signal);
      }
      return gatherRun(was, r);
    },
    retry: (n, err) => !(err instanceof ApiError && [403, 404].includes(err.status)) && n < 2,
    refetchInterval: (q) => !paused && (q.state.data?.state === "running" || q.state.data?.state === "waiting" ? (q.state.data.capped ? 200 : LIVE_POLL_MS) : LIVE_IDLE_MS),
    refetchIntervalInBackground: false,
  });
  useReadOnResume(paused, () => enabled && live.refetch({ cancelRefetch: false }));
  return live;
}

export type Decision = { action: OrchestratorAction; decision: "confirm" | "dismiss" };

/**
 * KIN-539: one tap on a held action's card. Confirm runs it under the tapping person's own rights and says what they were
 * shown (KIN-582); dismiss drops it. What the server returns goes into the cache at once. A refusal (decided elsewhere,
 * proposal changed) reads the list again, and the tap stays pending until it is read.
 */
export function useDecideAction(projectId: ChatScope) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ action: a, decision }: Decision) =>
      api<OrchestratorAction>("POST", `${actionsPath(projectId)}/${encodeURIComponent(a.id)}/${decision}`,
        decision === "confirm" ? { payloadHash: a.payloadHash, planRevision: a.proposal?.planRevision } : {}),
    onSuccess: async (done) => {
      // A read already on its way was asked before the decision: it must not bring the buttons back.
      await qc.cancelQueries({ queryKey: actionsKey(projectId) });
      // One of several candidates was picked: the server dropped the others, which only a new read says.
      const dropped = flags(done).choice;
      const put = (p: OrchestratorActionsPage) => ({ ...p, actions: p.actions.map((x) => (x.id === done.id ? done : x)) });
      qc.setQueryData<InfiniteData<OrchestratorActionsPage, number>>(actionsKey(projectId), (old) => old && { ...old, pages: old.pages.map(put) });
      qc.setQueryData<OrchestratorActionsPage>(newestKey(projectId), (old) => old && put(old));
      if (dropped) await qc.invalidateQueries({ queryKey: actionsKey(projectId) });
    },
    onError: () => qc.invalidateQueries({ queryKey: actionsKey(projectId) }),
  });
}
