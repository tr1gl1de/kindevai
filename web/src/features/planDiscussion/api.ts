import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, ApiError } from "../../api/client";
import { fileDeleted, keepEarlier } from "../taskFeed/earlier";
import { usePaused, useReadOnResume } from "../thinking/paused";
import { uploadFile, type Upload as UploadOf } from "../../api/upload";
import type {
  AttachmentErrorCode,
  DiscussionAttachment,
  DiscussionLimitCode,
  DiscussionLimits,
  DiscussionMessage,
  DiscussionThread,
} from "../../api/types";

const keys = {
  thread: (taskId: string) => ["plan-discussion", taskId] as const,
  limits: ["plan-discussion-limits"] as const,
};

const path = (taskId: string) => `/api/tasks/${encodeURIComponent(taskId)}/discussion`;

/** While the AI works on a message the thread is polled often, so states and the answer show up without a reload. */
export const ACTIVE_POLL_MS = 1500;
/** A message waits for a runner (possibly offline for long): a medium pace. */
export const QUEUED_POLL_MS = 5000;
/** Otherwise slowly: another admin's messages and answers still appear. */
export const IDLE_POLL_MS = 15_000;

/** A message still waits for the AI (queued, runner offline or being answered). */
export const isOpen = (m: DiscussionMessage) => m.role === "user" && (m.status === "PENDING" || m.status === "DELIVERED");

/** The thread as last read, and read now. */
export const threadKey = keys.thread;
export const readThread = (taskId: string) => api<DiscussionThread>("GET", path(taskId));

/** The plan chat; `enabled` false (no plan yet) asks nothing. */
export function useDiscussion(taskId: string, enabled = true) {
  const qc = useQueryClient();
  const paused = usePaused();
  const thread = useQuery({
    queryKey: keys.thread(taskId),
    enabled,
    queryFn: async ({ signal }) => keepEarlier(qc, "plan", taskId, await api<DiscussionThread>("GET", path(taskId), undefined, signal)),
    refetchInterval: (q) => {
      const d = q.state.data;
      if (!d || paused) return false;
      if (d.messages.some((m) => m.role === "user" && m.status === "DELIVERED")) return ACTIVE_POLL_MS;
      return d.inFlight || d.messages.some(isOpen) ? QUEUED_POLL_MS : IDLE_POLL_MS;
    },
    refetchIntervalInBackground: false,
  });
  useReadOnResume(paused, () => enabled && thread.refetch({ cancelRefetch: false }));
  return thread;
}

function useThreadAction<V>(taskId: string, fn: (v: V) => Promise<DiscussionMessage>) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSettled: () => qc.invalidateQueries({ queryKey: keys.thread(taskId) }),
  });
}

/** A message: its text, the ids of the sender's drafts it carries and the draft's request key (KIN-430). */
export interface NewMessage {
  text: string;
  attachments: string[];
  /** Sent with every try of the same draft: a retry after a lost answer gets the first message back (200). */
  requestKey?: string;
  signal?: AbortSignal;
}

/**
 * Sends a message (202: the AI answers asynchronously). The task is part of it: one that waited goes where it was written,
 * whatever is on screen by then (KIN-581).
 */
export function usePostMessage() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ taskId, text, attachments, requestKey, signal }: NewMessage & { taskId: string }) =>
      api<DiscussionMessage>("POST", `${path(taskId)}/messages`, attachments.length ? { text, attachments, requestKey } : { text, requestKey }, signal),
    // Its files are the message's now: a chat opened before the next read must not take them for files still to send.
    onSuccess: async (_, { taskId, attachments }) => {
      await qc.cancelQueries({ queryKey: keys.thread(taskId) });
      qc.setQueryData<DiscussionThread>(keys.thread(taskId), (was) => was && { ...was, drafts: was.drafts?.filter((d) => !attachments.includes(d.id)) });
    },
    onSettled: (_, _e, { taskId }) => qc.invalidateQueries({ queryKey: keys.thread(taskId) }),
  });
}

/** Where an attachment downloads (images also preview from here). */
export const attachmentUrl = (taskId: string, id: string) => `${path(taskId)}/attachments/${encodeURIComponent(id)}`;

/** Every code of a refused file (the contract tests pin them to the Go golden files). */
export const attachmentCodes: AttachmentErrorCode[] = ["file_too_large", "message_too_large", "too_many_files", "unsupported_type",
  "empty_file", "quota_exceeded", "upload_busy", "drafts_too_large"];

/** The attachment code an error carries, if any. */
export function attachmentError(e: unknown): { code: AttachmentErrorCode; limit: number } | undefined {
  if (!(e instanceof ApiError) || !attachmentCodes.includes(e.code as AttachmentErrorCode)) return undefined;
  const limit = typeof e.body?.limit === "number" ? e.body.limit : 0;
  return { code: e.code as AttachmentErrorCode, limit };
}

/** An upload in progress: abort() cancels it. */
export type Upload = UploadOf<DiscussionAttachment>;

/** Uploads one file as a draft (multipart, field "file"), reporting progress (0..1). */
export function uploadAttachment(taskId: string, file: File, onProgress?: (p: number) => void): Upload {
  return uploadFile<DiscussionAttachment>(`${path(taskId)}/attachments`, file, onProgress);
}

/** Removes a draft before it is sent. */
export const removeAttachment = (taskId: string, id: string) =>
  api<void>("DELETE", `${path(taskId)}/attachments/${encodeURIComponent(id)}`);

/** Deletes a sent file (KIN-229, a manager): its row stays, marked deleted. */
export function useDeleteSentAttachment(taskId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => removeAttachment(taskId, id),
    onSuccess: (_, id) => fileDeleted(qc, taskId, id),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: ["tasks", "one", taskId] }); // a file of the task itself (KIN-368)
      return qc.invalidateQueries({ queryKey: keys.thread(taskId) });
    },
  });
}

/** Sends the last FAILED message again (a new turn). */
export const useRetryMessage = (taskId: string) =>
  useThreadAction(taskId, (id: string) =>
    api<DiscussionMessage>("POST", `${path(taskId)}/messages/${encodeURIComponent(id)}/retry`, {}),
  );

/** Stops a waiting or running answer (KIN-459): the message ends CANCELLED. */
export const useCancelMessage = (taskId: string) =>
  useThreadAction(taskId, (id: string) =>
    api<DiscussionMessage>("POST", `${path(taskId)}/messages/${encodeURIComponent(id)}/cancel`, {}),
  );

export function useDiscussionLimits() {
  return useQuery({
    queryKey: keys.limits,
    queryFn: ({ signal }) => api<DiscussionLimits>("GET", "/api/plan-discussion/limits", undefined, signal),
  });
}

export function useSaveDiscussionLimits() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (l: DiscussionLimits) => api<DiscussionLimits>("PUT", "/api/plan-discussion/limits", l),
    onSuccess: (l) => qc.setQueryData(keys.limits, l),
    onSettled: () => qc.invalidateQueries({ queryKey: ["plan-discussion"] }),
  });
}

export interface LimitHit {
  code: DiscussionLimitCode;
  limit: number;
  retryAfterSec: number;
  /** When the next message is allowed (ISO time), if the limit says. */
  at?: string;
}

const limitCodes: DiscussionLimitCode[] = ["message_too_long", "answer_in_flight", "plan_message_limit", "hourly_message_limit"];

/** The limit a 429 from the discussion names, or undefined for any other error; now is when it was received. */
export function limitHit(e: unknown, now = Date.now()): LimitHit | undefined {
  if (!(e instanceof ApiError) || e.status !== 429 || !e.body) return undefined;
  const code = e.body.code;
  if (typeof code !== "string" || !limitCodes.includes(code as DiscussionLimitCode)) return undefined;
  const num = (v: unknown) => (typeof v === "number" && Number.isFinite(v) && v > 0 ? v : 0);
  const retryAfterSec = num(e.body.retryAfterSec);
  const at = retryAfterSec > 0 ? new Date(now + retryAfterSec * 1000).toISOString() : undefined;
  return { code: code as DiscussionLimitCode, limit: num(e.body.limit), retryAfterSec, at };
}
