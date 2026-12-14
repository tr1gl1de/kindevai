import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, ApiError } from "../../api/client";
import type { CardAttachment, CardAttachmentErrorCode, CardAttachments } from "../../api/types";
import { uploadFile, type Upload } from "../../api/upload";

/** Card files (KIN-250): GET/POST /api/issues/{key}/attachments, GET/DELETE …/{id}. */
const path = (key: string) => `/api/issues/${encodeURIComponent(key)}/attachments`;

export const cardAttachmentsKey = (key: string) => ["card-attachments", key.toUpperCase()] as const;

/** A card's files; polled slowly so files others add or retention removes show up. */
export function useCardAttachments(key: string) {
  return useQuery({
    queryKey: cardAttachmentsKey(key),
    queryFn: ({ signal }) => api<CardAttachments>("GET", path(key), undefined, signal),
    refetchInterval: 30_000,
    refetchIntervalInBackground: false,
  });
}

/** Where a card file downloads (images also preview from here). */
export const cardAttachmentUrl = (key: string, id: string) => `${path(key)}/${encodeURIComponent(id)}`;

/** Uploads one file to the card, reporting progress (0..1). */
export const uploadCardAttachment = (key: string, file: File, onProgress?: (p: number) => void): Upload<CardAttachment> =>
  uploadFile<CardAttachment>(path(key), file, onProgress);

/** Deletes a stored card file (its uploader or a tracker manager). */
export function useDeleteCardAttachment(key: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api<void>("DELETE", cardAttachmentUrl(key, id)),
    onSettled: () => qc.invalidateQueries({ queryKey: cardAttachmentsKey(key) }),
  });
}

const codes: CardAttachmentErrorCode[] = ["file_too_large", "card_too_large", "too_many_files", "unsupported_type",
  "empty_file", "quota_exceeded", "upload_busy"];

/** The card file code an error carries, if any. */
export function cardAttachmentError(e: unknown): { code: CardAttachmentErrorCode; limit: number } | undefined {
  if (!(e instanceof ApiError) || !codes.includes(e.code as CardAttachmentErrorCode)) return undefined;
  return { code: e.code as CardAttachmentErrorCode, limit: typeof e.body?.limit === "number" ? e.body.limit : 0 };
}
