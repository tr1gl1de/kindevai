import type { TFunction } from "i18next";
import type { RequestLimits } from "../../api/types";
import { isApiError } from "../../api/client";
import { errorMessage } from "../../ui/errors";
import { limitBytes } from "../planDiscussion/Attachments";

/** A file chosen for a new task: it waits here until the task exists. */
export interface FileItem {
  key: string;
  file: File;
  state: "waiting" | "uploading" | "done" | "refused";
  /** 0..1 while it uploads. */
  progress: number;
  error?: { code: string; limit: number } | { cause: unknown };
}

let seq = 0;
export const newItem = (file: File): FileItem => ({ key: `r${++seq}`, file, state: "waiting", progress: 0 });

/** Checks what can be known before anything is sent; the server decides by the bytes. */
export function admit(files: File[], have: FileItem[], limits: RequestLimits): FileItem[] {
  const live = have.filter((i) => i.state !== "refused");
  let count = live.length;
  let total = live.reduce((n, i) => n + i.file.size, 0);
  return files.map((file) => {
    const item = newItem(file);
    const refuse = (code: string, limit: number): FileItem => ({ ...item, state: "refused", error: { code, limit } });
    if (file.size === 0) return refuse("empty_file", 0);
    if (file.size > limits.maxFileBytes) return refuse("file_too_large", limits.maxFileBytes);
    if (count + 1 > limits.maxFiles) return refuse("too_many_files", limits.maxFiles);
    if (total + file.size > limits.maxTotalBytes) return refuse("total_too_large", limits.maxTotalBytes);
    count++;
    total += file.size;
    return item;
  });
}

const CODES: Record<string, "file_too_large" | "total_too_large" | "too_many_files" | "unsupported_type" | "empty_file" | "quota_exceeded" | "upload_busy"> = {
  file_too_large: "file_too_large", total_too_large: "total_too_large", message_too_large: "total_too_large", card_too_large: "total_too_large",
  too_many_files: "too_many_files", unsupported_type: "unsupported_type", empty_file: "empty_file", quota_exceeded: "quota_exceeded", upload_busy: "upload_busy",
};
/** What the same file will never pass, however often it is sent. */
const FINAL = new Set(["file_too_large", "total_too_large", "too_many_files", "unsupported_type", "empty_file"]);

const codeOf = (error: FileItem["error"]) => {
  if (!error) return undefined;
  if ("code" in error) return CODES[error.code];
  return isApiError(error.cause) ? CODES[error.cause.code] : undefined;
};

export const canRetry = (i: FileItem) => i.state === "refused" && !FINAL.has(codeOf(i.error) ?? "");

export function fileError(t: TFunction, i: FileItem, lng: string): string | undefined {
  if (!i.error) return undefined;
  const code = codeOf(i.error);
  if (!code) return errorMessage(t, "cause" in i.error ? i.error.cause : undefined);
  const raw = "limit" in i.error ? i.error.limit : isApiError(i.error.cause) ? Number(i.error.cause.body?.limit ?? 0) : 0;
  return t(`request.errors.${code}`, { limit: code === "too_many_files" ? raw : limitBytes(t, raw, lng) });
}

const pad = (n: number) => String(n).padStart(2, "0");

/**
 * The files of a paste: a screenshot, or files copied from a folder. Text from an office program brings a picture of itself
 * along: then the text is what was meant. A screenshot has no name of its own, so it gets one.
 */
export function pastedFiles(data: DataTransfer, now: Date): File[] {
  const files = [...data.files];
  if (files.length === 0 || (data.getData("text/plain").trim() && data.getData("text/html"))) return [];
  const at = `${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}-${pad(now.getHours())}${pad(now.getMinutes())}${pad(now.getSeconds())}`;
  return files.map((f, i) => {
    const kind = /^image\.(\w+)$/.exec(f.name)?.[1];
    return kind ? new File([f], `screenshot-${at}${i ? `-${i + 1}` : ""}.${kind}`, { type: f.type }) : f;
  });
}
