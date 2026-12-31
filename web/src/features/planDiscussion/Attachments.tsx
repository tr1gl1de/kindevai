import type { TFunction } from "i18next";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import type { AttachmentErrorCode, AttachmentLimits, DiscussionAttachment } from "../../api/types";
import { isApiError } from "../../api/client";
import { FileRow } from "../../ui/FilePicker";
import { errorMessage } from "../../ui/errors";
import { Button } from "../../ui/Button";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { FormAlert } from "../../ui/feedback";
import { formatBytes, formatDay } from "../../ui/format";
import { useNotify } from "../../ui/notify";
import { attachmentError, attachmentUrl, removeAttachment, uploadAttachment, useDeleteSentAttachment, type Upload } from "./api";

/**
 * Plan chat attachments in the UI (KIN-125 over the KIN-123 API): the files of the message being written (picked with
 * ui/Composer's button, pasted or dropped on it), one row per file with name, size, type, progress or error and "Remove" until the message is sent;
 * and the files of sent messages. Names are untrusted and rendered as text only.
 */

/** A file in the composer: queued or uploading (no attachment yet), uploaded (a draft on the server) or refused. */
export interface DraftItem {
  key: string;
  name: string;
  size: number;
  type: string;
  progress: number;
  file?: File;
  attachment?: DiscussionAttachment;
  /** Why it was refused; worded when shown. */
  error?: { code: AttachmentErrorCode; limit: number } | { cause: unknown };
  upload?: Upload;
  removing?: boolean;
  removeFailed?: boolean;
}

/** The server takes two uploads per user at once; further files wait here. */
const MAX_PARALLEL = 2;

let seq = 0;
const nextKey = () => `f${++seq}`;
const fromDraft = (a: DiscussionAttachment): DraftItem => ({ key: a.id, name: a.name, size: a.size, type: "", progress: 1, attachment: a });

/** Where a chat keeps the files of the message being written: the same object while the chat is the same. */
export interface DraftStore {
  upload: (file: File, onProgress: (p: number) => void) => Upload;
  remove: (id: string) => Promise<unknown>;
}

/** The plan chat's attachments in its composer. */
export function useDraftAttachments(taskId: string, limits: AttachmentLimits | undefined, drafts: DiscussionAttachment[] | undefined) {
  const store = useMemo<DraftStore>(() => ({
    upload: (file, onProgress) => uploadAttachment(taskId, file, onProgress),
    remove: (id) => removeAttachment(taskId, id),
  }), [taskId]);
  return useDraftFiles(store, limits, drafts);
}

/**
 * A composer's attachments in any chat that keeps drafts (`store`): the drafts the server already holds, when it lists
 * them, plus the files picked now.
 */
export function useDraftFiles(store: DraftStore, limits: AttachmentLimits | undefined, drafts?: DiscussionAttachment[]) {
  const [items, setItems] = useState<DraftItem[]>(() => (drafts ?? []).map(fromDraft));
  // The list as of now: two picks before a render must see each other, or they bypass the limits.
  const now = useRef(items);
  const gone = useRef(new Set<string>()); // drafts sent or removed here: an older poll must not bring them back
  const commit = useCallback((next: DraftItem[]) => {
    now.current = next;
    setItems(next);
  }, []);
  const update = useCallback(
    (key: string, f: (i: DraftItem) => DraftItem) => commit(now.current.map((i) => (i.key === key ? f(i) : i))),
    [commit],
  );
  useEffect(() => () => now.current.forEach((i) => i.upload?.abort()), []);

  // Drafts uploaded in another tab, or whose response was lost, show up with the next poll; one the server listed and lists
  // no more has gone with its message (sent while this chat was closed, or in another tab: KIN-581).
  const listed = useRef(new Set<string>());
  useEffect(() => {
    if (!drafts) return;
    const lists = new Set(drafts.map((a) => a.id));
    const left = now.current.filter((i) => !i.attachment || lists.has(i.attachment.id) || !listed.current.has(i.attachment.id));
    listed.current = lists;
    if (left.length < now.current.length) commit(left);
    const known = new Set(now.current.map((i) => i.attachment?.id));
    const fresh = (drafts ?? []).filter((a) => !known.has(a.id) && !gone.current.has(a.id));
    if (fresh.length) commit([...now.current, ...fresh.map(fromDraft)]);
  }, [commit, drafts]);

  const pump = useCallback(() => {
    const start = () => {
      let free = MAX_PARALLEL - now.current.filter((i) => i.upload).length;
      for (const item of now.current) {
        if (free <= 0) return;
        if (!item.file || item.upload || item.attachment || item.error) continue;
        free--;
        const up = store.upload(item.file, (p) => update(item.key, (i) => ({ ...i, progress: p })));
        update(item.key, (i) => ({ ...i, upload: up }));
        up.done
          .then(
            (a) =>
              commit(
                now.current
                  .filter((i) => i.key === item.key || i.attachment?.id !== a.id) // a poll may have shown it already
                  .map((i) => (i.key === item.key ? { ...i, upload: undefined, file: undefined, progress: 1, attachment: a } : i)),
              ),
            (e: unknown) => update(item.key, (i) => ({ ...i, upload: undefined, file: undefined, error: attachmentError(e) ?? { cause: e } })),
          )
          .finally(start);
      }
    };
    start();
  }, [commit, store, update]);

  const add = useCallback(
    (files: File[]) => {
      if (!limits) return;
      const live = now.current.filter((i) => !i.error);
      let count = live.length;
      let total = live.reduce((n, i) => n + i.size, 0);
      const added = files.map((file): DraftItem => {
        const item: DraftItem = { key: nextKey(), name: file.name, size: file.size, type: file.type, progress: 0 };
        if (file.size === 0) return { ...item, error: { code: "empty_file", limit: 0 } };
        if (file.size > limits.maxFileBytes) return { ...item, error: { code: "file_too_large", limit: limits.maxFileBytes } };
        if (count + 1 > limits.maxFiles) return { ...item, error: { code: "too_many_files", limit: limits.maxFiles } };
        if (total + file.size > limits.maxMessageBytes) return { ...item, error: { code: "message_too_large", limit: limits.maxMessageBytes } };
        count++;
        total += file.size;
        return { ...item, file };
      });
      commit([...now.current, ...added]);
      pump();
    },
    [commit, limits, pump],
  );

  const remove = useCallback(
    (key: string) => {
      const item = now.current.find((i) => i.key === key);
      if (!item || item.removing) return;
      const drop = () => {
        if (item.attachment) gone.current.add(item.attachment.id);
        commit(now.current.filter((i) => i.key !== key));
      };
      if (!item.attachment) {
        drop();
        item.upload?.abort();
        return;
      }
      update(key, (i) => ({ ...i, removing: true, removeFailed: false }));
      store.remove(item.attachment.id).then(drop, (e: unknown) =>
        isApiError(e) && e.status === 404 ? drop() : update(key, (i) => ({ ...i, removing: false, removeFailed: true })),
      );
    },
    [commit, store, update],
  );

  /** The message was sent with ids: exactly those rows go. */
  const sent = useCallback(
    (ids: string[]) => {
      ids.forEach((id) => gone.current.add(id));
      commit(now.current.filter((i) => !i.attachment || !ids.includes(i.attachment.id)));
    },
    [commit],
  );
  /** KIN-581: a message that waited with these files was taken back. */
  const back = useCallback(
    (files: DiscussionAttachment[]) => {
      files.forEach((a) => gone.current.delete(a.id));
      const here = new Set(now.current.map((i) => i.attachment?.id));
      commit([...files.filter((a) => !here.has(a.id)).map(fromDraft), ...now.current]);
    },
    [commit],
  );
  return {
    items, add, remove, sent, back,
    busy: items.some((i) => i.upload ?? i.file ?? i.removing),
    failed: items.some((i) => i.error),
    ids: items.flatMap((i) => (i.attachment ? [i.attachment.id] : [])),
  };
}

function itemError(t: TFunction, i: DraftItem, lng: string): string | undefined {
  if (i.removeFailed) return t("planDiscussion.attachments.removeFailed");
  if (!i.error) return undefined;
  if ("cause" in i.error) return errorMessage(t, i.error.cause);
  const limit = i.error.code === "too_many_files" ? i.error.limit : limitBytes(t, i.error.limit, lng);
  return t(`planDiscussion.attachments.errors.${i.error.code}`, { limit });
}

/** A limit in bytes: whole MiB as "20 MiB" (the server's limits are binary), anything else as formatBytes. */
export function limitBytes(t: TFunction, b: number, lng: string): string {
  return b > 0 && b % (1 << 20) === 0 ? t("planDiscussion.attachments.mib", { n: b / (1 << 20) }) : formatBytes(b, lng);
}

export function kindLabel(t: TFunction, kind: string): string {
  return t(`planDiscussion.attachments.kinds.${kind}`, { defaultValue: kind });
}

/** What may be attached to one message: the types, how many files and how large (describes the Attach button). */
export function filesHint(t: TFunction, limits: AttachmentLimits, lng: string): string {
  return t("planDiscussion.attachments.hint", {
    files: limits.maxFiles,
    file: limitBytes(t, limits.maxFileBytes, lng),
    message: limitBytes(t, limits.maxMessageBytes, lng),
  });
}

/**
 * The files of the message being written, above its text in ui/Composer (which takes them by its button, paste or drop,
 * KIN-430): one row per file with its progress or why it was refused, and Remove; how many are in, said politely.
 */
export function DraftFiles({ items, onRemove, disabled }: {
  items: DraftItem[];
  onRemove: (key: string) => void;
  disabled?: boolean;
}) {
  const { t, i18n } = useTranslation();
  return (
    <>
      <p aria-live="polite" className="visually-hidden">
        {items.length > 0 && t("planDiscussion.attachments.progress", { done: items.filter((i) => i.attachment).length, total: items.length })}
      </p>
      {items.length > 0 && (
        <ul className="attachment-list" aria-label={t("planDiscussion.attachments.selected")}>
          {items.map((i) => (
            <FileRow
              key={i.key}
              name={i.name}
              meta={`${formatBytes(i.size, i18n.language)} · ${i.attachment ? kindLabel(t, i.attachment.kind) : i.type || t("planDiscussion.attachments.unknownType")}`}
              progress={(i.upload ?? i.file) && { value: i.progress, label: t("planDiscussion.attachments.uploading", { name: i.name }), active: !i.attachment && !i.error }}
              error={itemError(t, i, i18n.language)}
              failed={!!i.error}
              action={
                <Button variant="ghost" disabled={disabled || i.removing} onClick={() => onRemove(i.key)} aria-label={t("planDiscussion.attachments.remove", { name: i.name })}>
                  {t("planDiscussion.attachments.removeShort")}
                </Button>
              }
            />
          ))}
        </ul>
      )}
    </>
  );
}

/**
 * The files of a sent message in any chat: download links (`url`), image previews. A removed file (KIN-229) keeps its
 * name and size and says why it is gone; with `onDelete` a stored one has Delete.
 */
export function SentFiles({ files, url, onDelete }: {
  files: DiscussionAttachment[];
  url: (id: string) => string;
  onDelete?: (a: DiscussionAttachment) => void;
}) {
  const { t, i18n } = useTranslation();
  return (
    <ul className="attachment-list message-attachments" aria-label={t("planDiscussion.attachments.title")}>
      {files.map((a) => {
        const meta = `${formatBytes(a.size, i18n.language)} · ${kindLabel(t, a.kind)}`;
        if (a.purgedAt) {
          return (
            <li key={a.id} className="attachment-item purged">
              <span className="attachment-name">{a.name}</span>
              <span className="muted">{meta}</span>
              <span className="muted small">{t(`planDiscussion.attachments.purged.${a.purgeReason ?? "deleted"}`)}</span>
            </li>
          );
        }
        return (
          <li key={a.id} className="attachment-item">
            {a.kind === "image" && <img src={url(a.id)} alt={a.name} loading="lazy" className="attachment-thumb" />}
            <a href={url(a.id)} download={a.name} className="attachment-name touch-link">{a.name}</a>
            <span className="muted">{meta}</span>
            {a.keepUntil && (
              <span className="muted">{t("planDiscussion.attachments.keptUntil", { date: formatDay(a.keepUntil, i18n.language) })}</span>
            )}
            {onDelete && (
              <Button variant="danger" size="sm" aria-label={t("planDiscussion.attachments.deleteName", { name: a.name })}
                onClick={() => onDelete(a)}>
                {t("planDiscussion.attachments.delete")}
              </Button>
            )}
          </li>
        );
      })}
    </ul>
  );
}

/** The files of a sent message of the plan chat; a manager may delete a stored one (confirmed first). */
export function MessageAttachments({ taskId, files, canDelete }: { taskId: string; files: DiscussionAttachment[]; canDelete?: boolean }) {
  const [confirming, setConfirming] = useState<DiscussionAttachment>();
  return (
    <>
      <SentFiles files={files} url={(id) => attachmentUrl(taskId, id)} onDelete={canDelete ? setConfirming : undefined} />
      {confirming && <DeleteSentDialog taskId={taskId} a={confirming} onClose={() => setConfirming(undefined)} />}
    </>
  );
}

/** Confirms deleting a sent file; a refused delete keeps the dialog open with the reason. */
function DeleteSentDialog({ taskId, a, onClose }: { taskId: string; a: DiscussionAttachment; onClose: () => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const del = useDeleteSentAttachment(taskId);
  const [error, setError] = useState<string>();
  return (
    <ConfirmDialog
      title={t("planDiscussion.attachments.deleteTitle", { name: a.name })}
      text={t("planDiscussion.attachments.deleteText")}
      confirmLabel={t("planDiscussion.attachments.deleteConfirm")}
      cancelLabel={t("planDiscussion.attachments.deleteKeep")}
      busy={del.isPending}
      onCancel={onClose}
      onConfirm={() => {
        setError(undefined);
        del.mutate(a.id, {
          onSuccess: () => {
            onClose();
            notify(t("planDiscussion.attachments.deleted", { name: a.name }));
          },
          onError: (e) => setError(errorMessage(t, e)),
        });
      }}
    >
      <FormAlert message={error} />
    </ConfirmDialog>
  );
}
