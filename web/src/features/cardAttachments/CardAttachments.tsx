import type { TFunction } from "i18next";
import { useEffect, useId, useRef, useState, type DragEvent } from "react";
import { useTranslation } from "react-i18next";
import { useQueryClient } from "@tanstack/react-query";
import type { CardAttachment, CardAttachmentErrorCode, CardAttachments as CardFiles } from "../../api/types";
import type { Upload } from "../../api/upload";
import { Button } from "../../ui/Button";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { errorMessage } from "../../ui/errors";
import { FormAlert } from "../../ui/feedback";
import { formatBytes } from "../../ui/format";
import { useNotify } from "../../ui/notify";
import { kindLabel, limitBytes } from "../planDiscussion/Attachments";
import {
  cardAttachmentError,
  cardAttachmentsKey,
  cardAttachmentUrl,
  uploadCardAttachment,
  useCardAttachments,
  useDeleteCardAttachment,
} from "./api";

/**
 * A card's files (KIN-250), reusable in the card detail (KIN-246 places it): the stored files with download links
 * and image previews, removed ones with the reason, delete for the uploader or a manager (confirmed first), and a
 * picker (file input with a label, drag & drop) for members who edit cards, checking the card's limits before
 * uploading. Names are untrusted and rendered as text only.
 */
export function CardAttachments({ issueKey, headingLevel = 3 }: { issueKey: string; headingLevel?: 2 | 3 }) {
  const { t } = useTranslation();
  const q = useCardAttachments(issueKey);
  const headingId = useId();
  const Heading = `h${headingLevel}` as const;
  return (
    <section className="card-attachments" aria-labelledby={headingId} aria-busy={q.isPending}>
      <Heading id={headingId}>{t("cardAttachments.title")}</Heading>
      {q.isPending && <p className="muted">{t("cardAttachments.loading")}</p>}
      {q.isError && <FormAlert message={errorMessage(t, q.error)} />}
      {q.data && <Files issueKey={issueKey} data={q.data} />}
    </section>
  );
}

function Files({ issueKey, data }: { issueKey: string; data: CardFiles }) {
  const { t, i18n } = useTranslation();
  const [confirming, setConfirming] = useState<CardAttachment>();
  const files = data.attachments;
  return (
    <>
      {files.length === 0 ? (
        <p className="muted">{t("cardAttachments.empty")}</p>
      ) : (
        <ul className="attachment-list" aria-label={t("cardAttachments.title")}>
          {files.map((a) => {
            const meta = [formatBytes(a.size, i18n.language), kindLabel(t, a.kind), a.uploaderName].filter(Boolean).join(" · ");
            if (a.purgedAt) {
              return (
                <li key={a.id} className="attachment-item purged">
                  <span className="attachment-name">{a.name}</span>
                  <span className="muted">{meta}</span>
                  <span className="attachment-purged">{t(`cardAttachments.purged.${a.purgeReason ?? "deleted"}`)}</span>
                </li>
              );
            }
            const url = cardAttachmentUrl(issueKey, a.id);
            return (
              <li key={a.id} className="attachment-item">
                {a.kind === "image" && <img src={url} alt={a.name} loading="lazy" className="attachment-thumb" />}
                <a href={url} download={a.name} className="attachment-name">{a.name}</a>
                <span className="muted">{meta}</span>
                {a.canDelete && (
                  <Button variant="danger" size="sm" aria-label={t("cardAttachments.deleteName", { name: a.name })}
                    onClick={() => setConfirming(a)}>
                    {t("cardAttachments.delete")}
                  </Button>
                )}
              </li>
            );
          })}
        </ul>
      )}
      {data.canUpload && <Picker issueKey={issueKey} data={data} />}
      {confirming && <DeleteDialog issueKey={issueKey} a={confirming} onClose={() => setConfirming(undefined)} />}
    </>
  );
}

/** A file being uploaded or refused. */
interface Pending {
  key: string;
  name: string;
  size: number;
  progress: number;
  file?: File;
  upload?: Upload<CardAttachment>;
  error?: { code: CardAttachmentErrorCode; limit: number } | { cause: unknown };
}

/** The server takes two uploads per user at once; further files wait. */
const MAX_PARALLEL = 2;
let seq = 0;

function pendingError(t: TFunction, p: Pending, lng: string): string | undefined {
  if (!p.error) return undefined;
  if ("cause" in p.error) return errorMessage(t, p.error.cause);
  const limit = p.error.code === "too_many_files" ? p.error.limit : limitBytes(t, p.error.limit, lng);
  return t(`cardAttachments.errors.${p.error.code}`, { limit });
}

function Picker({ issueKey, data }: { issueKey: string; data: CardFiles }) {
  const { t, i18n } = useTranslation();
  const qc = useQueryClient();
  const inputId = useId();
  const hintId = useId();
  const [over, setOver] = useState(false);
  const [items, setItems] = useState<Pending[]>([]);
  const now = useRef(items); // two picks before a render must see each other, or they bypass the limits
  const commit = (next: Pending[]) => {
    now.current = next;
    setItems(next);
  };
  const update = (key: string, f: (p: Pending) => Pending) => commit(now.current.map((p) => (p.key === key ? f(p) : p)));
  useEffect(() => () => now.current.forEach((p) => p.upload?.abort()), []);
  const { limits } = data;

  const pump = () => {
    let free = MAX_PARALLEL - now.current.filter((p) => p.upload).length;
    for (const p of now.current) {
      if (free <= 0) return;
      if (!p.file || p.upload || p.error) continue;
      free--;
      const up = uploadCardAttachment(issueKey, p.file, (v) => update(p.key, (x) => ({ ...x, progress: v })));
      update(p.key, (x) => ({ ...x, upload: up }));
      up.done
        .then(
          () => {
            commit(now.current.filter((x) => x.key !== p.key));
            return qc.invalidateQueries({ queryKey: cardAttachmentsKey(issueKey) });
          },
          (e: unknown) => update(p.key, (x) => ({ ...x, upload: undefined, file: undefined, error: cardAttachmentError(e) ?? { cause: e } })),
        )
        .finally(pump);
    }
  };

  const add = (files: File[]) => {
    const stored = data.attachments.filter((a) => !a.purgedAt);
    const queued = now.current.filter((p) => !p.error);
    let count = stored.length + queued.length;
    let total = stored.reduce((n, a) => n + a.size, 0) + queued.reduce((n, p) => n + p.size, 0);
    const added = files.map((file): Pending => {
      const p: Pending = { key: `c${++seq}`, name: file.name, size: file.size, progress: 0 };
      if (file.size === 0) return { ...p, error: { code: "empty_file", limit: 0 } };
      if (file.size > limits.maxFileBytes) return { ...p, error: { code: "file_too_large", limit: limits.maxFileBytes } };
      if (count + 1 > limits.maxCardFiles) return { ...p, error: { code: "too_many_files", limit: limits.maxCardFiles } };
      if (total + file.size > limits.maxCardBytes) return { ...p, error: { code: "card_too_large", limit: limits.maxCardBytes } };
      count++;
      total += file.size;
      return { ...p, file };
    });
    commit([...now.current, ...added]);
    pump();
  };

  const onDrop = (e: DragEvent<HTMLDivElement>) => {
    e.preventDefault();
    setOver(false);
    if (e.dataTransfer.files.length) add([...e.dataTransfer.files]);
  };
  return (
    <div className={`attachment-picker${over ? " drag-over" : ""}`}
      onDragOver={(e) => { e.preventDefault(); setOver(true); }}
      onDragLeave={() => setOver(false)}
      onDrop={onDrop}>
      <input id={inputId} type="file" multiple className="visually-hidden attachment-input" aria-describedby={hintId}
        onChange={(e) => {
          const files = e.target.files ? [...e.target.files] : [];
          e.target.value = "";
          if (files.length) add(files);
        }} />
      <label htmlFor={inputId} className="button attachment-button">{t("cardAttachments.add")}</label>
      <span id={hintId} className="muted">
        {t("cardAttachments.hint", {
          files: limits.maxCardFiles,
          file: limitBytes(t, limits.maxFileBytes, i18n.language),
          card: limitBytes(t, limits.maxCardBytes, i18n.language),
        })}
      </span>
      {items.length > 0 && (
        <ul className="attachment-list" aria-label={t("cardAttachments.uploads")}>
          {items.map((p) => (
            <li key={p.key} className={`attachment-item${p.error ? " error" : ""}`}>
              <span className="attachment-name">{p.name}</span>
              <span className="muted">{formatBytes(p.size, i18n.language)}</span>
              {(p.upload ?? p.file) && (
                <progress max={1} value={p.progress} aria-label={t("cardAttachments.uploading", { name: p.name })} />
              )}
              {p.error && <span className="field-error" role="alert">{pendingError(t, p, i18n.language)}</span>}
              {p.error && (
                <button type="button" className="button subtle" onClick={() => commit(now.current.filter((x) => x.key !== p.key))}
                  aria-label={t("cardAttachments.dismiss", { name: p.name })}>
                  {t("cardAttachments.dismissShort")}
                </button>
              )}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

/** Confirms deleting a stored file; a refused delete keeps the dialog open with the reason. */
function DeleteDialog({ issueKey, a, onClose }: { issueKey: string; a: CardAttachment; onClose: () => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const del = useDeleteCardAttachment(issueKey);
  const [error, setError] = useState<string>();
  return (
    <ConfirmDialog
      title={t("cardAttachments.deleteTitle", { name: a.name })}
      text={t("cardAttachments.deleteText")}
      confirmLabel={t("cardAttachments.deleteConfirm")}
      cancelLabel={t("cardAttachments.deleteKeep")}
      busy={del.isPending}
      onCancel={onClose}
      onConfirm={() => {
        setError(undefined);
        del.mutate(a.id, {
          onSuccess: () => {
            onClose();
            notify(t("cardAttachments.deleted", { name: a.name }));
          },
          onError: (e) => setError(errorMessage(t, e)),
        });
      }}
    >
      <FormAlert message={error} />
    </ConfirmDialog>
  );
}
