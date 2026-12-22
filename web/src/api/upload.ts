import { ApiError, unanswered } from "./client";
import { answered, gatewayStatus } from "./connection";

/** An upload in progress: abort() cancels it. */
export interface Upload<T> {
  done: Promise<T>;
  abort: () => void;
}

/**
 * Uploads one file as multipart (field "file") to url (plan chat KIN-125, card files KIN-250). XMLHttpRequest rather
 * than fetch: it reports upload progress (0..1). Errors are ApiErrors like api()'s (status 0: network or aborted).
 */
export function uploadFile<T>(url: string, file: File, onProgress?: (p: number) => void): Upload<T> {
  const xhr = new XMLHttpRequest();
  const done = new Promise<T>((resolve, reject) => {
    xhr.open("POST", url);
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
        answered(true);
        resolve(data as unknown as T);
        return;
      }
      if (xhr.status < 300) return void unanswered().catch(reject); // not the server's answer
      answered(!!data || !(xhr.responseText || gatewayStatus(xhr.status)));
      const str = (v: unknown) => (typeof v === "string" ? v : undefined);
      reject(new ApiError(xhr.status, str(data?.error) ?? "unknown", str(data?.field), str(data?.message), data));
    };
    xhr.onerror = () => void unanswered().catch(reject);
    xhr.onabort = () => reject(new ApiError(0, "aborted"));
    const form = new FormData();
    form.append("file", file, file.name);
    xhr.send(form);
  });
  return { done, abort: () => xhr.abort() };
}
