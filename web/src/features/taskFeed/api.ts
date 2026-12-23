import { useEffect, useRef } from "react";
import { useIsMutating, useMutation, useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { api, ApiError } from "../../api/client";
import type { DiscussionMessage, DiscussionThread, TaskChat, TaskChatPosted, TaskDetail } from "../../api/types";
import { threadKey } from "../planDiscussion/api";
import type { InterruptResult } from "../tasks/api";
import { chatKey, posted } from "../taskChat/api";
import { usePaused, useReadOnResume } from "../thinking/paused";
import { notesKey, type AgentNote, type AgentNotes } from "./notesApi";

/** What a message about a task does: the server decides it (KIN-435, workflow/domain/talk.go). */
export type TalkKind = "question" | "note" | "plan" | "interrupt";
export type TalkReason = "plan_limit" | "note_limit" | "merge_waits" | "no_right" | "no_plan" | "over" | "nothing";
interface Budget {
  used: number;
  max: number;
}

/** A kind the person can choose for the next message (KIN-422). */
export interface TalkMode {
  kind: TalkKind;
  /** Why it cannot be chosen now; absent when it can. */
  because?: TalkReason;
  maxMessageChars: number;
  messages?: Budget;
  /** An interrupt: what it would stop now. */
  stops?: TalkStop[];
}

/** An attempt that an interrupt stops: the step and its fence. `title` is untrusted: render as text. */
export interface TalkStop {
  stepId: string;
  fence: number;
  title?: string;
}

/** GET /api/tasks/{id}/talk. */
export interface Talk {
  /** What the next message is unless the person chooses another of `modes`. "": the reader may not write. */
  kind: TalkKind | "";
  /** Absent: `kind` alone. */
  modes?: TalkMode[];
  because?: TalkReason;
  maxMessageChars: number;
  /** The messages of the plan discussion or the notes; absent for a question. */
  messages?: Budget;
  /** The reader's messages of every kind and task in the last hour. */
  hour: Budget;
  retryAfterSec?: number;
}

/** POST …/talk/messages: the stored message under its kind. */
export interface Said {
  kind: TalkKind;
  question?: TaskChatPosted;
  note?: AgentNote;
  plan?: DiscussionMessage;
  /** What an interrupt did; its message is the note. */
  interrupted?: { status: InterruptResult["status"]; steps: string[] };
}

export const modesOf = (talk: Talk): TalkMode[] =>
  talk.modes ?? (talk.kind ? [{ kind: talk.kind, maxMessageChars: talk.maxMessageChars, messages: talk.messages }] : []);

/** What the next message can be. */
export const openKinds = (talk: Talk): TalkKind[] => modesOf(talk).flatMap((m) => (m.because ? [] : m.kind));

/** What the field sends: the kind that was chosen or begun with while that is allowed, else the server's default. */
export const kindNow = (talk: Talk, wanted?: TalkKind): TalkKind | undefined =>
  (wanted && openKinds(talk).includes(wanted) ? wanted : talk.kind) || undefined;

const key = (taskId: string) => ["tasks", taskId, "talk"] as const;
const path = (taskId: string) => `/api/tasks/${encodeURIComponent(taskId)}/talk`;
/** The kind follows the task; what the task's own events do not tell (the hour, a colleague's message) is read at this pace. */
export const TALK_POLL_MS = 15_000;

/** What the next message does. Read again at once when the task changes. */
export function useTalk(d: TaskDetail) {
  const qc = useQueryClient();
  const paused = usePaused();
  const taskId = d.task.id;
  const q = useQuery({
    queryKey: key(taskId),
    queryFn: ({ signal }) => api<Talk>("GET", path(taskId), undefined, signal),
    refetchInterval: paused ? false : TALK_POLL_MS,
    refetchIntervalInBackground: false,
  });
  useReadOnResume(paused, () => q.refetch({ cancelRefetch: false }));
  const stand = JSON.stringify([d.task.state, d.task.planRevision, d.canWork, d.canManage, (d.pullRequests ?? []).map((p) => [p.ci, p.merge]),
    (d.execution?.steps ?? []).map((s) => [s.state, s.attempts.at(-1)?.fence, s.attempts.at(-1)?.state])]);
  const was = useRef(stand);
  useEffect(() => {
    if (was.current === stand) return;
    was.current = stand;
    void qc.invalidateQueries({ queryKey: key(taskId) });
  }, [stand, qc, taskId]);
  return q;
}

/**
 * The refusal of a message written for something else than it would be now: nothing of it was stored. An interrupt that is
 * still possible and would stop other attempts than the confirmed ones (`stops`: those) is refused the same way.
 */
export function movedTo(e: unknown): { now: TalkKind | ""; because?: TalkReason; stops?: TalkStop[] } | undefined {
  if (!(e instanceof ApiError) || e.code !== "talk_moved") return undefined;
  return { now: (e.body?.now as TalkKind | undefined) ?? "", because: e.body?.because as TalkReason | undefined, stops: e.body?.stops as TalkStop[] | undefined };
}

export interface Saying {
  taskId: string;
  as: TalkKind;
  text: string;
  requestKey: string;
  attachments?: string[];
  /** An interrupt: the attempts the person confirmed; it stops these or nothing. */
  stops?: TalkStop[];
  signal?: AbortSignal;
}

/** Puts what the server stored into the history it belongs to, before that is read again. */
function place(qc: QueryClient, taskId: string, r: Said) {
  if (r.question) qc.setQueryData<TaskChat>(chatKey(taskId), (was) => was && posted(was, r.question!));
  if (r.note) qc.setQueryData<AgentNotes>(notesKey(taskId), (was) => was && { ...was, notes: withNew(was.notes, { ...r.note!, read: r.note!.read ?? null }) });
  if (r.plan) {
    const files = new Set(r.plan.attachments?.map((a) => a.id));
    qc.setQueryData<DiscussionThread>(threadKey(taskId), (was) => was && {
      ...was, messages: withNew(was.messages, r.plan!), inFlight: was.inFlight || r.plan!.status === "PENDING", drafts: was.drafts?.filter((f) => !files.has(f.id)),
    });
  }
}
const withNew = <T extends { id: string }>(list: T[], x: T) => (list.some((y) => y.id === x.id) ? list : [...list, x]);

const sayKey = (chat: string) => ["say", chat] as const;
/** A message to this task is on its way, from whichever part of its chat. */
export const useSaying = (taskId: string) => useIsMutating({ mutationKey: sayKey(taskId) }) > 0;

/**
 * Sends a message as the kind the person was shown. The task is part of it: one that waited goes where it was written,
 * whatever is on screen by then (KIN-581). `chat`: the task whose chat sends it.
 */
export function useSay(chat: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationKey: sayKey(chat),
    mutationFn: ({ taskId, signal, attachments, stops, ...m }: Saying) =>
      api<Said>("POST", `${path(taskId)}/messages`, {
        ...m, ...(attachments?.length ? { attachments } : {}), ...(stops ? { stops: stops.map(({ stepId, fence }) => ({ stepId, fence })) } : {}),
      }, signal),
    onSuccess: async (r, { taskId }) => {
      // A read that started before must not take the message away again.
      await Promise.all([chatKey(taskId), notesKey(taskId), threadKey(taskId)].map((queryKey) => qc.cancelQueries({ queryKey })));
      place(qc, taskId, r);
    },
    onSettled: (_, _e, { taskId }) =>
      Promise.all([key(taskId), chatKey(taskId), notesKey(taskId), threadKey(taskId)].map((queryKey) => qc.invalidateQueries({ queryKey }))),
  });
}
