import type { TFunction } from "i18next";
import { useCallback, useEffect, useId, useRef, useState, type DragEvent } from "react";
import { useTranslation } from "react-i18next";
import type { AttachmentLimits, DiscussionAttachment } from "../../api/types";
import { errorMessage } from "../../ui/errors";
import { formatBytes } from "../../ui/format";
import { attachmentError, attachmentUrl, removeAttachment, uploadAttachment, type Upload } from "./api";

/**
 * Plan chat attachments in the UI (KIN-125 over the KIN-123 API): the composer's picker (file input with a label,
 * drag & drop), one row per file with name, size, type, progress or error and "Remove" until the message is sent;
 * and the files of sent messages. Names are untrusted and rendered as text only.
 */

/** A file in the composer: uploading, uploaded (a draft on the server) or refused. */
export interface DraftItem {
  key: string;
  name: string;
  size: number;
  type: string;
  progress: number;
  attachment?: DiscussionAttachment;
  error?: string;
  upload?: Upload;
}

let seq = 0;
const nextKey = () => `f${++seq}`;

/** The composer's attachments: the drafts the server already holds plus the files picked now. */
export function useDraftAttachments(taskId: string, limits: AttachmentLimits | undefined, drafts: DiscussionAttachment[] | undefined) {
  const { t, i18n } = useTranslation();
  const [items, setItems] = useState<DraftItem[]>(() =>
    (drafts ?? []).map((a) => ({ key: a.id, name: a.name, size: a.size, type: kindLabel(t, a.kind), progress: 1, attachment: a })),
  );
  const itemsRef = useRef(items);
  useEffect(() => {
    itemsRef.current = items;
  }, [items]);
  useEffect(() => () => itemsRef.current.forEach((i) => i.upload?.abort()), []);

  const update = useCallback((key: string, f: (i: DraftItem) => DraftItem) => {
    setItems((list) => list.map((i) => (i.key === key ? f(i) : i)));
  }, []);

  const add = useCallback(
    (files: File[]) => {
      if (!limits) return;
      const live = itemsRef.current.filter((i) => !i.error);
      let count = live.length;
      let total = live.reduce((n, i) => n + i.size, 0);
      const added: DraftItem[] = files.map((file) => {
        const item: DraftItem = { key: nextKey(), name: file.name, size: file.size, type: file.type || t("planDiscussion.attachments.unknownType"), progress: 0 };
        const fmt = (b: number) => limitBytes(t, b, i18n.language);
        if (file.size === 0) return { ...item, error: t("planDiscussion.attachments.errors.empty_file") };
        if (file.size > limits.maxFileBytes) return { ...item, error: t("planDiscussion.attachments.errors.file_too_large", { limit: fmt(limits.maxFileBytes) }) };
        if (count + 1 > limits.maxFiles) return { ...item, error: t("planDiscussion.attachments.errors.too_many_files", { limit: limits.maxFiles }) };
        if (total + file.size > limits.maxMessageBytes) {
          return { ...item, error: t("planDiscussion.attachments.errors.message_too_large", { limit: fmt(limits.maxMessageBytes) }) };
        }
        count++;
        total += file.size;
        const up = uploadAttachment(taskId, file, (p) => update(item.key, (i) => ({ ...i, progress: p })));
        up.done.then(
          (a) => update(item.key, (i) => ({ ...i, upload: undefined, progress: 1, attachment: a, type: kindLabel(t, a.kind) })),
          (e: unknown) => update(item.key, (i) => ({ ...i, upload: undefined, error: uploadError(t, e, i18n.language) })),
        );
        return { ...item, upload: up };
      });
      setItems((list) => [...list, ...added]);
    },
    [i18n.language, limits, t, taskId, update],
  );

  const remove = useCallback(
    (key: string) => {
      const item = itemsRef.current.find((i) => i.key === key);
      if (!item) return;
      item.upload?.abort();
      setItems((list) => list.filter((i) => i.key !== key));
      if (item.attachment) void removeAttachment(taskId, item.attachment.id).catch(() => undefined); // an unsent draft expires anyway
    },
    [taskId],
  );

  const clear = useCallback(() => setItems([]), []);
  const uploading = items.some((i) => i.upload);
  const ids = items.flatMap((i) => (i.attachment && !i.error ? [i.attachment.id] : []));
  return { items, add, remove, clear, uploading, ids };
}

function uploadError(t: TFunction, e: unknown, lng: string): string {
  const ae = attachmentError(e);
  if (ae) {
    const limit = ae.code === "too_many_files" ? ae.limit : limitBytes(t, ae.limit, lng);
    return t(`planDiscussion.attachments.errors.${ae.code}`, { limit });
  }
  return errorMessage(t, e);
}

/** A limit in bytes: whole MiB as "20 MiB" (the server's limits are binary), anything else as formatBytes. */
function limitBytes(t: TFunction, b: number, lng: string): string {
  return b > 0 && b % (1 << 20) === 0 ? t("planDiscussion.attachments.mib", { n: b / (1 << 20) }) : formatBytes(b, lng);
}

export function kindLabel(t: TFunction, kind: string): string {
  return t(`planDiscussion.attachments.kinds.${kind}`, { defaultValue: kind });
}

/** The composer's picker and its list of files. */
export function AttachmentPicker({ items, onAdd, onRemove, limits, disabled }: {
  items: DraftItem[];
  onAdd: (files: File[]) => void;
  onRemove: (key: string) => void;
  limits: AttachmentLimits;
  disabled?: boolean;
}) {
  const { t, i18n } = useTranslation();
  const inputId = useId();
  const hintId = useId();
  const [over, setOver] = useState(false);
  const onDrop = (e: DragEvent<HTMLDivElement>) => {
    e.preventDefault();
    setOver(false);
    if (!disabled && e.dataTransfer.files.length) onAdd([...e.dataTransfer.files]);
  };
  return (
    <div className={`attachment-picker${over ? " drag-over" : ""}`}
      onDragOver={(e) => { e.preventDefault(); setOver(true); }}
      onDragLeave={() => setOver(false)}
      onDrop={onDrop}>
      <input id={inputId} type="file" multiple className="visually-hidden attachment-input" disabled={disabled} aria-describedby={hintId}
        onChange={(e) => {
          const files = e.target.files ? [...e.target.files] : [];
          e.target.value = "";
          if (files.length) onAdd(files);
        }} />
      <label htmlFor={inputId} className="button attachment-button">{t("planDiscussion.attachments.add")}</label>
      <span id={hintId} className="muted">
        {t("planDiscussion.attachments.hint", {
          files: limits.maxFiles,
          file: limitBytes(t, limits.maxFileBytes, i18n.language),
          message: limitBytes(t, limits.maxMessageBytes, i18n.language),
        })}
      </span>
      {items.length > 0 && (
        <ul className="attachment-list" aria-label={t("planDiscussion.attachments.selected")}>
          {items.map((i) => (
            <li key={i.key} className={`attachment-item${i.error ? " error" : ""}`}>
              <span className="attachment-name">{i.name}</span>
              <span className="muted">{formatBytes(i.size, i18n.language)} · {i.type}</span>
              {i.upload && (
                <progress max={1} value={i.progress} aria-label={t("planDiscussion.attachments.uploading", { name: i.name })} />
              )}
              {i.error && <span className="field-error" role="alert">{i.error}</span>}
              <button type="button" className="button subtle" onClick={() => onRemove(i.key)}
                aria-label={t("planDiscussion.attachments.remove", { name: i.name })}>
                {t("planDiscussion.attachments.removeShort")}
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

/** The files of a sent message: download links, image previews. */
export function MessageAttachments({ taskId, files }: { taskId: string; files: DiscussionAttachment[] }) {
  const { t, i18n } = useTranslation();
  return (
    <ul className="attachment-list message-attachments" aria-label={t("planDiscussion.attachments.title")}>
      {files.map((a) => {
        const url = attachmentUrl(taskId, a.id);
        return (
          <li key={a.id} className="attachment-item">
            {a.kind === "image" && <img src={url} alt={a.name} loading="lazy" className="attachment-thumb" />}
            <a href={url} download={a.name} className="attachment-name">{a.name}</a>
            <span className="muted">{formatBytes(a.size, i18n.language)} · {kindLabel(t, a.kind)}</span>
          </li>
        );
      })}
    </ul>
  );
}
