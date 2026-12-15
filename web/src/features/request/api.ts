import { useQuery, useQueryClient } from "@tanstack/react-query";
import { api, isApiError } from "../../api/client";
import type { CardAttachment, CreateIssueRequest, DiscussionAttachment, IssueCard, IssueDetail, Project, RequestLimits, TaskDetail } from "../../api/types";
import { uploadFile, type Upload } from "../../api/upload";
import { cardAttachmentsKey, uploadCardAttachment } from "../cardAttachments/api";
import { path as taskPath, keys as taskKeys } from "../tasks/queries";

/** What a new task or card may carry, and how long its files are kept. */
export const useRequestLimits = () =>
  useQuery({
    queryKey: ["request-limits"],
    staleTime: Infinity,
    queryFn: ({ signal }) => api<RequestLimits>("GET", "/api/attachments/limits", undefined, signal),
  });

/** Where the new thing goes: a task of a project the person manages, or a card in a column of its board. */
export type Target =
  | { kind: "task"; projects: Project[]; projectId?: string }
  | { kind: "card"; projectId: string; column: { id: string; title: string }; onCreated?: (card: IssueCard) => void };

export interface Values {
  projectId: string;
  title: string;
  text: string;
  repository: string;
  /** The submission's key (KIN-397): every try of one submission sends the same. */
  requestKey: string;
}

/** What was created, and where its files go. */
export interface Created {
  title: string;
  /** A card's key. */
  key?: string;
  href: string;
  attach: (file: File, onProgress: (share: number) => void) => Upload<unknown>;
  /** Its files have changed. */
  refresh: () => Promise<unknown>;
}

export const taskFilesPath = (id: string) => `${taskPath(id)}/files`;
export const uploadTaskFile = (id: string, file: File, onProgress?: (share: number) => void) =>
  uploadFile<DiscussionAttachment>(taskFilesPath(id), file, onProgress);

/** Creates the task or the card; nothing starts by it. */
export function useCreateRequest(target: Target) {
  const qc = useQueryClient();
  return async (v: Values): Promise<Created> => {
    const body = { title: v.title, ...(v.text && { description: v.text }), ...(v.repository && { repository: v.repository }), requestKey: v.requestKey };
    const board = () => qc.invalidateQueries({ queryKey: ["board", v.projectId] });
    const onCard = (key: string) => (file: File, onProgress: (share: number) => void): Upload<CardAttachment> => uploadCardAttachment(key, file, onProgress);
    if (target.kind === "card") {
      const card = await api<IssueDetail>("POST", `/api/projects/${encodeURIComponent(v.projectId)}/issues`, { ...body, columnId: target.column.id } satisfies CreateIssueRequest);
      target.onCreated?.(card);
      void board();
      return {
        title: card.title, key: card.key, href: `/issues/${encodeURIComponent(card.key)}`, attach: onCard(card.key),
        refresh: () => qc.invalidateQueries({ queryKey: cardAttachmentsKey(card.key) }),
      };
    }
    try {
      const { task } = await api<TaskDetail>("POST", "/api/tasks", { projectId: v.projectId, ...body });
      // On the built-in board the task has a card (KIN-296): its text and its files are there.
      const key = task.issue?.provider === "local" ? task.issue.key : undefined;
      return {
        title: task.title, href: `/tasks/${encodeURIComponent(task.id)}`,
        attach: key ? onCard(key) : (file, onProgress) => uploadTaskFile(task.id, file, onProgress),
        refresh: () => Promise.all([qc.invalidateQueries({ queryKey: taskKeys.all }), key && qc.invalidateQueries({ queryKey: cardAttachmentsKey(key) })]),
      };
    } finally {
      void board();
      void qc.invalidateQueries({ queryKey: taskKeys.all });
    }
  };
}

/** The server still counts an upload that has just ended, or someone else's: worth another try by itself. */
export const isBusy = (e: unknown) => isApiError(e, "upload_busy");
