import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, ApiError } from "../../api/client";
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

/** The plan chat; `enabled` false (no plan yet) asks nothing. */
export function useDiscussion(taskId: string, enabled = true) {
  return useQuery({
    queryKey: keys.thread(taskId),
    enabled,
    queryFn: ({ signal }) => api<DiscussionThread>("GET", path(taskId), undefined, signal),
    refetchInterval: (q) => {
      const d = q.state.data;
      if (!d) return false;
      if (d.messages.some((m) => m.role === "user" && m.status === "DELIVERED")) return ACTIVE_POLL_MS;
      return d.inFlight || d.messages.some(isOpen) ? QUEUED_POLL_MS : IDLE_POLL_MS;
    },
    refetchIntervalInBackground: false,
  });
}

function useThreadAction<V>(taskId: string, fn: (v: V) => Promise<DiscussionMessage>) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSettled: () => qc.invalidateQueries({ queryKey: keys.thread(taskId) }),
  });
}

/** A message: its text and the ids of the sender's drafts it carries. */
export interface NewMessage {
  text: string;
  attachments: string[];
}

/** Sends a message (202: the AI answers asynchronously). */
export const usePostMessage = (taskId: string) =>
  useThreadAction(taskId, (m: NewMessage) =>
    api<DiscussionMessage>("POST", `${path(taskId)}/messages`, m.attachments.length ? m : { text: m.text }),
  );

/** Where an attachment downloads (images also preview from here). */
export const attachmentUrl = (taskId: string, id: string) => `${path(taskId)}/attachments/${encodeURIComponent(id)}`;

const attachmentCodes: AttachmentErrorCode[] = ["file_too_large", "message_too_large", "too_many_files", "unsupported_type",
  "empty_file", "quota_exceeded", "upload_busy", "drafts_too_large"];

/** The attachment code an error carries, if any. */
export function attachmentError(e: unknown): { code: AttachmentErrorCode; limit: number } | undefined {
  if (!(e instanceof ApiError) || !attachmentCodes.includes(e.code as AttachmentErrorCode)) return undefined;
  const limit = typeof e.body?.limit === "number" ? e.body.limit : 0;
  return { code: e.code as AttachmentErrorCode, limit };
}

/** An upload in progress: abort() cancels it. */
export interface Upload {
  done: Promise<DiscussionAttachment>;
  abort: () => void;
}

/**
 * Uploads one file as a draft (multipart, field "file"). XMLHttpRequest rather than fetch: it reports upload
 * progress (0..1). Errors are ApiErrors like api()'s (status 0: network or aborted).
 */
export function uploadAttachment(taskId: string, file: File, onProgress?: (p: number) => void): Upload {
  const xhr = new XMLHttpRequest();
  const done = new Promise<DiscussionAttachment>((resolve, reject) => {
    xhr.open("POST", `${path(taskId)}/attachments`);
    xhr.withCredentials = true;
    xhr.setRequestHeader("Accept", "application/json");
    xhr.responseType = "text";
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable && onProgress) onProgress(e.loaded / e.total);
    };
    xhr.onload = () => {
      let data: Record<string, unknown> | undefined;
      try {
        data = xhr.responseText ? (JSON.parse(xhr.responseText) as Record<string, unknown>) : undefined;
      } catch {
        data = undefined;
      }
      if (xhr.status >= 200 && xhr.status < 300 && data) {
        resolve(data as unknown as DiscussionAttachment);
        return;
      }
      const str = (v: unknown) => (typeof v === "string" ? v : undefined);
      reject(new ApiError(xhr.status, str(data?.error) ?? "unknown", str(data?.field), str(data?.message), data));
    };
    xhr.onerror = () => reject(new ApiError(0, "network"));
    xhr.onabort = () => reject(new ApiError(0, "aborted"));
    const form = new FormData();
    form.append("file", file, file.name);
    xhr.send(form);
  });
  return { done, abort: () => xhr.abort() };
}

/** Removes a draft before it is sent. */
export const removeAttachment = (taskId: string, id: string) =>
  api<void>("DELETE", `${path(taskId)}/attachments/${encodeURIComponent(id)}`);

/** Deletes a sent file (KIN-229, a manager): its row stays, marked deleted. */
export function useDeleteSentAttachment(taskId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => removeAttachment(taskId, id),
    onSettled: () => qc.invalidateQueries({ queryKey: keys.thread(taskId) }),
  });
}

/** Sends the last FAILED message again (a new turn). */
export const useRetryMessage = (taskId: string) =>
  useThreadAction(taskId, (id: string) =>
    api<DiscussionMessage>("POST", `${path(taskId)}/messages/${encodeURIComponent(id)}/retry`, {}),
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
