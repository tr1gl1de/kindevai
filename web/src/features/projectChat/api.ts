import { useInfiniteQuery, useMutation, useQuery, useQueryClient, type InfiniteData } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { ApiError, api } from "../../api/client";
import type { ChatCommands, OrchestratorAction, OrchestratorActionsPage, OrchestratorLive, ProjectChatMessage, ProjectChatPage, ToolCalls } from "../../api/types";
import { flags } from "./text";
import { mergeToolCalls } from "../taskChat/api";
import { useShownData } from "../../ui/errors";
import { refused } from "../../ui/stale";
import { usePaused, useReadOnResume } from "../thinking/paused";
import { uploadFile } from "../../api/upload";
import type { AttachmentLimits, ChatAttachment } from "../../api/types";
import type { DraftStore } from "../planDiscussion/Attachments";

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
/** A report takes minutes: its state is read this often while it waits or runs. */
export const REPORT_POLL_MS = 5000;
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
    refetchInterval: (q) => {
      if (paused) return false;
      const list = oldestFirst(q.state.data?.pages);
      if (awaitingAnswer(list)) return ACTIVE_POLL_MS;
      return reportUnderway(list) ? REPORT_POLL_MS : IDLE_POLL_MS;
    },
    refetchIntervalInBackground: false,
  });
  useReadOnResume(paused, () => chat.refetch({ cancelRefetch: false }));
  return chat;
}

/** The pages (each newest first) as one list, oldest first. */
export function oldestFirst(pages: ProjectChatPage[] | undefined): ProjectChatMessage[] {
  return (pages ?? []).flatMap((p) => p.messages).reverse();
}

/** The newest line about each report says how it stands. */
export function reportLines(list: ProjectChatMessage[]): Map<string, ProjectChatMessage> {
  return new Map(list.flatMap((m) => (m.report && m.code !== "withheld" ? [[m.report.id, m] as const] : [])));
}

export const underway = (state: string) => state === "queued" || state === "running";
const reportUnderway = (list: ProjectChatMessage[]) => [...reportLines(list).values()].some((m) => underway(m.report!.state));

/** A person's line the orchestrator is to answer. A command is not one: the platform answered it as it was stored. */
const asks = (m: ProjectChatMessage) => m.role === "user" && !m.command;

/** When the question at the end stops being awaited, in ms since the epoch; null when no question is open. */
export function awaitingUntil(list: ProjectChatMessage[]): number | null {
  const last = list.at(-1);
  return last && asks(last) ? Date.parse(last.createdAt) + WAIT_MS : null;
}

/** The last line is a question that is not answered yet and is recent. */
export function awaitingAnswer(list: ProjectChatMessage[], now = Date.now()): boolean {
  const last = list.at(-1);
  return !!last && asks(last) && now - Date.parse(last.createdAt) < WAIT_MS;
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
    mutationFn: ({ projectId, signal, ...m }: { projectId: ChatScope; text: string; requestKey: string; attachments?: string[]; signal?: AbortSignal }) => api<ProjectChatMessage>("POST", path(projectId), m, signal),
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

/** The catalogue changes with a release of the platform, not while a chat is open. */
const COMMANDS_FRESH_MS = 10 * 60_000;

/**
 * The commands the chat takes ("/" and a name), in the server's order. Read when first needed (`enabled`: a slash was
 * typed, a reply lists them) and kept; a chat that cannot be read, or an older server, has none.
 */
export function useChatCommands(projectId: ChatScope, enabled: boolean) {
  return useQuery({
    queryKey: ["project-chat-commands", projectId] as const,
    enabled,
    queryFn: ({ signal }) => api<ChatCommands>("GET", `${base(projectId)}/commands`, undefined, signal),
    select: (d) => d.commands,
    staleTime: COMMANDS_FRESH_MS,
    retry: noRetryOnRefusal,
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
        qc.setQueryData<RunStream>(liveKey(projectId), (old) => (old?.runId === runId ? { ...old, state: "stopped", running: false, reply: undefined, replyAfter: 0 } : old));
      }
      void qc.invalidateQueries({ queryKey: keys.chat(projectId) });
      void qc.invalidateQueries({ queryKey: ["project-actions", projectId] });
      void qc.invalidateQueries({ queryKey: liveKey(projectId) });
    },
  });
}

/** KIN-704: ends a report the person saw queued or running. Over already (409) is no error: the chat is read again. */
export function useStopReport(projectId: ChatScope) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (reportId: string) => {
      try {
        await api<unknown>("POST", `${base(projectId)}/reports/${encodeURIComponent(reportId)}/stop`);
      } catch (e) {
        if (!(e instanceof ApiError && e.status === 409)) throw e;
      }
    },
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.chat(projectId) }),
  });
}

const liveKey = (projectId: ChatScope) => ["project-live", projectId] as const;

const filesPath = (projectId: ChatScope) => `${base(projectId)}/attachments`;
/** Where a file of the chat downloads (an image also previews from here): a sent one for its readers, a draft for its uploader. */
export const chatFileUrl = (projectId: ChatScope, id: string) => `${filesPath(projectId)}/${encodeURIComponent(id)}`;

/** The chat's drafts: a file is uploaded as its uploader's draft and sent by naming its id in the message (`attachments`). */
export const chatFiles = (projectId: ChatScope): DraftStore => ({
  upload: (file, onProgress) => uploadFile<ChatAttachment>(filesPath(projectId), file, onProgress),
  remove: (id) => api<void>("DELETE", chatFileUrl(projectId, id)),
});

/** The limits change with the installation's settings, not while a chat is open. */
const LIMITS_FRESH_MS = 10 * 60_000;

/**
 * What one message of the chat may carry. Without an answer the chat takes no files: they are off on this server (503),
 * the server is older (404), or the person may not write here (403); none of these is asked again.
 */
export function useChatFileLimits(projectId: ChatScope) {
  return useQuery({
    queryKey: ["project-chat-file-limits", projectId] as const,
    queryFn: ({ signal }) => api<AttachmentLimits>("GET", `${filesPath(projectId)}/limits`, undefined, signal),
    staleTime: LIMITS_FRESH_MS,
    retry: (n, err) => !(err instanceof ApiError && [403, 404, 503].includes(err.status)) && n < 2,
  });
}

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
  /**
   * KIN-703: the answer as far as it is written (untrusted). `at`: when it first showed. `base`: the newest chat line
   * before the last read of a working run (`undefined` while the chat is not read): an answer stored after it stands for
   * these words.
   */
  reply?: { text: string; at: string; base?: number };
  replyAfter: number;
}

/**
 * The reply after a read (KIN-700): a part goes on from the cursor sent, or stands for all of it. A run that is answered
 * keeps its words until the stored line is here; a stopped or failed one loses them. `newest`: the chat's last line.
 */
function gatherReply(was: RunStream | undefined, r: OrchestratorLive, newest: number | undefined): Pick<RunStream, "reply" | "replyAfter"> {
  if (r.state === "answered" && !r.reply) return { reply: was?.reply, replyAfter: was?.replyAfter ?? 0 };
  if (r.state !== "running" && r.state !== "answered" || !r.reply) return { replyAfter: 0 };
  const goesOn = !!was?.reply && r.reply.from === was.replyAfter;
  const text = goesOn ? was.reply!.text + r.reply.text : r.reply.text;
  // While the run works, a chat read before cannot hold its answer (the server stores it and ends the run as one): the
  // newest line then is the base, so an earlier answer that a stale chat lacked is not taken for this one.
  const after = r.state === "running" ? (newest ?? was?.reply?.base) : (was?.reply?.base ?? newest);
  return { reply: { text, at: was?.reply?.at ?? new Date().toISOString(), base: after }, replyAfter: r.reply.next };
}

/** Adds a read to what was gathered; a different run starts from nothing (its cursors are its own). */
export function gatherRun(was: RunStream | undefined, r: OrchestratorLive, newest?: number): RunStream {
  const same = !!was && was.runId === r.runId;
  return {
    ...gatherReply(same ? was : undefined, r, newest),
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
      // The chat as it was before the read: an answer stored while the read is on its way must not count as older than the
      // words. A chat that was not there yet gives no base: a later read does.
      const chat = qc.getQueryData<InfiniteData<ProjectChatPage>>(keys.chat(projectId));
      const read = (tools: number, reply: number) => api<OrchestratorLive>("GET", `${livePath(projectId)}?toolsAfter=${tools}&replyAfter=${reply}`, undefined, signal);
      let r = await read(was?.toolsAfter ?? 0, was?.replyAfter ?? 0);
      if (was && r.runId !== was.runId && (was.toolsAfter > 0 || was.replyAfter > 0)) {
        // Another run: the old cursor means nothing to it.
        was = undefined;
        r = await read(0, 0);
      }
      return gatherRun(was, r, chat && (chat.pages[0]?.messages[0]?.cursor ?? 0));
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
