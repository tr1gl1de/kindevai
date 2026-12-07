import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { Artifact, ArtifactList, ArtifactShareList, CreatedArtifactShare } from "../../api/types";

/** How often the panel looks for new files while it is shown (an attempt may return files at any time). */
export const ARTIFACTS_POLL_MS = 15_000;
/** Text previews read at most this much (a Range request): the rest is offered as a download. */
export const TEXT_PREVIEW_BYTES = 1 << 20;
/** CSV previews show at most this many rows, the header included. */
export const CSV_PREVIEW_ROWS = 1000;
/** Larger images are not previewed (the whole file would sit in memory): details and download instead. */
export const IMAGE_PREVIEW_BYTES = 25 << 20;

const path = (taskId: string) => `/api/tasks/${encodeURIComponent(taskId)}/artifacts`;

/** The task's artifacts by attempt, newest first (KIN-131). */
export function useArtifacts(taskId: string) {
  return useQuery({
    queryKey: ["artifacts", taskId],
    queryFn: ({ signal }) => api<ArtifactList>("GET", path(taskId), undefined, signal),
    refetchInterval: ARTIFACTS_POLL_MS,
    refetchIntervalInBackground: false,
  });
}

/** The download URL: an attachment; with inline, images, PDFs and text kinds open in the browser (text as text/plain). */
export const artifactUrl = (taskId: string, a: Pick<Artifact, "id">, inline = false) =>
  `${path(taskId)}/${encodeURIComponent(a.id)}${inline ? "?inline=1" : ""}`;

export class PreviewError extends Error {
  constructor(readonly status: number) {
    super(`artifact preview: ${status}`);
  }
}

/** The file's bytes (with bytes, only the first ones: a Range request). */
export async function fetchArtifact(url: string, signal: AbortSignal, bytes?: number): Promise<Blob> {
  const res = await fetch(url, {
    signal,
    credentials: "same-origin",
    headers: bytes ? { Range: `bytes=0-${bytes - 1}` } : undefined,
  });
  if (!res.ok) throw new PreviewError(res.status);
  if (!bytes || !res.body) {
    const blob = await res.blob();
    return bytes && blob.size > bytes ? blob.slice(0, bytes) : blob;
  }
  // Read no more than asked even if the Range was ignored (a 200 with the whole file): stop and cancel at the limit.
  const reader = res.body.getReader();
  const parts: Uint8Array<ArrayBuffer>[] = [];
  let got = 0;
  while (got < bytes) {
    const { done, value } = await reader.read();
    if (done) break;
    const part = value.subarray(0, bytes - got);
    parts.push(new Uint8Array(part));
    got += part.length;
  }
  if (got >= bytes) await reader.cancel().catch(() => undefined);
  return new Blob(parts);
}

const sharesPath = (taskId: string, artId: string) => `${path(taskId)}/${encodeURIComponent(artId)}/shares`;
const sharesKey = (taskId: string, artId: string) => ["artifact-shares", taskId, artId] as const;

/** The live external links of an artifact and whether the caller may create one (KIN-133). */
export function useShares(taskId: string, artId: string | undefined) {
  return useQuery({
    queryKey: sharesKey(taskId, artId ?? ""),
    queryFn: ({ signal }) => api<ArtifactShareList>("GET", sharesPath(taskId, artId ?? ""), undefined, signal),
    enabled: artId !== undefined,
    retry: false,
  });
}

/**
 * Whether the caller may create share links in this task: the platform's setting and the caller's role are the same
 * for every file of a task, so one file's answer stands for all (any error = no links).
 */
export function useCanLink(taskId: string, anyArtId: string | undefined): boolean {
  return useShares(taskId, anyArtId).data?.canShare === true;
}

/** Lifetimes offered for a link, in seconds (the server takes 5 min … 7 days; 24 h is its default). */
export const SHARE_TTLS = [3600, 86_400, 604_800] as const;

export function useCreateShare(taskId: string, artId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (v: { ttl: number; oneTime: boolean }) => api<CreatedArtifactShare>("POST", sharesPath(taskId, artId), v),
    onSettled: () => qc.invalidateQueries({ queryKey: sharesKey(taskId, artId) }),
  });
}

export function useRevokeShare(taskId: string, artId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api<void>("DELETE", `${sharesPath(taskId, artId)}/${encodeURIComponent(id)}`),
    onSettled: () => qc.invalidateQueries({ queryKey: sharesKey(taskId, artId) }),
  });
}

/** Deletes a file (KIN-131, the Owner only): the list and the plan chat's answer cards drop it. */
export function useDeleteArtifact(taskId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (artId: string) => api<void>("DELETE", `${path(taskId)}/${encodeURIComponent(artId)}`),
    onSuccess: () =>
      Promise.all([
        qc.invalidateQueries({ queryKey: ["artifacts", taskId] }),
        qc.invalidateQueries({ queryKey: ["plan-discussion", taskId] }),
      ]),
  });
}

/** Whether the caller may delete the task's files (the Owner); the list says so. */
export function useCanDelete(taskId: string): boolean {
  return useArtifacts(taskId).data?.canDelete === true;
}
