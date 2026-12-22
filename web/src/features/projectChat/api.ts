import { useInfiniteQuery, useMutation, useQuery, useQueryClient, type InfiniteData } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { ApiError, api } from "../../api/client";
import type { OrchestratorAction, OrchestratorActionsPage, OrchestratorLive, ProjectChatMessage, ProjectChatPage, ToolCalls } from "../../api/types";
import { mergeToolCalls } from "../taskChat/api";
import { usePaused, useReadOnResume } from "../thinking/paused";

export const keys = { chat: (projectId: string) => ["project-chat", projectId] as const };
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
    mutationFn: ({ projectId, signal, ...m }: { projectId: string; text: string; requestKey: string; signal?: AbortSignal }) => api<ProjectChatMessage>("POST", path(projectId), m, signal),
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
export function useStopRun(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (runId: string) => {
      try {
        return await api<ProjectChatMessage>("POST", `/api/projects/${encodeURIComponent(projectId)}/orchestrator/stop`, { runId });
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

const liveKey = (projectId: string) => ["project-live", projectId] as const;

/** The newest lines, read now. */
export const readNewest = (projectId: string) => api<ProjectChatPage>("GET", `${path(projectId)}?limit=${PAGE_SIZE}`);

const ENDED = new Set(["COMPLETED", "FAILED", "CANCELLED"]);
/** One of the action's tasks can still change its state. */
const moving = (a: OrchestratorAction) => (a.tasks ?? []).some((x) => !ENDED.has(x.state));

const actionsPath = (projectId: string) => `/api/projects/${encodeURIComponent(projectId)}/orchestrator/actions`;
/** The newest actions read at once: the cards belong to the lines on screen, which are the newest too. */
export const ACTIONS_LIMIT = 100;

/**
 * What became of the orchestrator's actions (KIN-543), newest page first, older pages on request. Read only while an
 * answer is awaited (`waiting`), and slowly while a task on a card still moves; otherwise the caller invalidates it when the
 * newest chat line changes. Off when the chat
 * itself cannot be read (`enabled`); a refusal (403/404) is not retried.
 */
export function useProjectActions(projectId: string, waiting: boolean, enabled: boolean) {
  const paused = usePaused();
  const acts = useInfiniteQuery({
    queryKey: ["project-actions", projectId],
    enabled,
    initialPageParam: 0,
    queryFn: ({ pageParam, signal }) =>
      api<OrchestratorActionsPage>("GET", `${actionsPath(projectId)}?limit=${ACTIONS_LIMIT}${pageParam ? `&before=${pageParam}` : ""}`, undefined, signal),
    getNextPageParam: (last) => last.nextBefore || undefined,
    retry: (n, err) => !(err instanceof ApiError && [403, 404].includes(err.status)) && n < 2,
    refetchInterval: (q) => !paused && (waiting ? ACTIVE_POLL_MS : q.state.data?.pages.some((pg) => pg.actions.some(moving)) ? IDLE_POLL_MS : false),
    refetchIntervalInBackground: false,
  });
  useReadOnResume(paused, () => enabled && acts.refetch({ cancelRefetch: false }));
  return acts;
}

const livePath = (projectId: string) => `/api/projects/${encodeURIComponent(projectId)}/orchestrator/live`;
/** A run is followed this often while it waits or runs (the runner sends about once a second); idle, rarely. */
export const LIVE_POLL_MS = 1500;
export const LIVE_IDLE_MS = 10_000;

/** What the reader has gathered of the current run: its calls merged by id and the cursor to ask on with. */
export interface RunStream {
  runId?: string;
  state?: OrchestratorLive["state"];
  wait?: OrchestratorLive["wait"];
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
export function useRunStream(projectId: string, enabled: boolean) {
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

/**
 * KIN-539: one tap on a held action's card. Confirm runs it under the tapping person's own rights; dismiss drops it. A
 * second tap (or another device's) is a 409: the list is read again and shows what it became.
 */
export function useDecideAction(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, decision }: { id: string; decision: "confirm" | "dismiss" }) =>
      api<OrchestratorAction>("POST", `${actionsPath(projectId)}/${encodeURIComponent(id)}/${decision}`, {}),
    onSettled: () => void qc.invalidateQueries({ queryKey: ["project-actions", projectId] }),
  });
}
