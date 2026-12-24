import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { TaskDetail } from "../../api/types";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { errorMessage } from "../../ui/errors";
import { FilePicker, FileRow } from "../../ui/FilePicker";
import { formatBytes } from "../../ui/format";
import { Markdown } from "../../ui/Markdown";
import { limitBytes, MessageAttachments } from "../planDiscussion/Attachments";
import { keys } from "../tasks/queries";
import { uploadTaskFile, useRequestLimits } from "./api";
import { admit, fileError, newItem, type FileItem } from "./files";
import { Disclosure } from "../../ui/Disclosure";
import "./request.css";

/** So much text is read at once; more is folded once the task is under way. */
const LONG = 600;

/** What the task was asked to do (KIN-369): the text and the files the agent gets, on the task's page. */
export function TaskRequest({ d }: { d: TaskDetail }) {
  const { t } = useTranslation();
  const card = d.task.issue?.provider === "local" ? d.task.issue.key : undefined;
  const files = d.files ?? [];
  if (!d.description && files.length === 0 && !d.canAddFiles) return null;
  const text = d.description && <Markdown breaks text={d.description} />;
  return (
    <Card title={t("request.text")} className="page-section request-shown">
      {text && (d.description!.length > LONG && d.task.state !== "CREATED" ? (
        <Disclosure title={t("request.showText")}>
          {text}
        </Disclosure>
      ) : text)}
      {card && (
        <p className="muted small">
          <Link to={`/issues/${encodeURIComponent(card)}`}>{t("request.onCard", { key: card })}</Link>
        </p>
      )}
      {files.length > 0 && <MessageAttachments taskId={d.task.id} files={files} canDelete={d.canManage || (!!d.canWork && d.task.state === "CREATED")} />}
      {d.canAddFiles && <AddFiles d={d} />}
    </Card>
  );
}

/** Adds files until the first plan is made: later ones would reach neither the plan nor those who carry it out. */
function AddFiles({ d }: { d: TaskDetail }) {
  const { t, i18n } = useTranslation();
  const qc = useQueryClient();
  const read = useRequestLimits();
  const limits = read.data;
  const [items, setItems] = useState<FileItem[]>([]);
  const running = useRef<() => void>(undefined);
  useEffect(() => () => running.current?.(), []);
  if (!limits && read.isError) {
    return (
      <div className="row">
        <p className="request-limits">{t("request.filesUnknown", { reason: errorMessage(t, read.error) })}</p>
        <Button size="sm" onClick={() => void read.refetch()}>{t("request.filesRetry")}</Button>
      </div>
    );
  }
  if (!limits?.files) return null;
  const update = (key: string, patch: Partial<FileItem>) => setItems((list) => list.map((i) => (i.key === key ? { ...i, ...patch } : i)));

  const add = async (files: File[]) => {
    const stored = (d.files ?? []).filter((f) => !f.purgedAt).map((f): FileItem => ({ ...newItem(new File([], f.name)), state: "done" }));
    const room = { ...limits, maxTotalBytes: limits.maxTotalBytes - (d.files ?? []).reduce((n, f) => n + (f.purgedAt ? 0 : f.size), 0) };
    const added = admit(files, [...stored, ...items], room).map((i) => (i.state === "waiting" ? { ...i, state: "uploading" as const } : i));
    setItems((list) => [...list.filter((i) => i.state !== "done"), ...added]);
    for (const i of added.filter((x) => x.state === "uploading")) {
      const up = uploadTaskFile(d.task.id, i.file, (progress) => update(i.key, { progress }));
      running.current = up.abort;
      await up.done.then(
        () => setItems((list) => list.filter((x) => x.key !== i.key)),
        (cause: unknown) => update(i.key, { state: "refused", error: { cause } }),
      );
      await qc.invalidateQueries({ queryKey: keys.one(d.task.id) });
    }
    running.current = undefined;
  };
  return (
    <FilePicker
      label={t("planDiscussion.attachments.add")}
      hint={`${t("request.addLater")} ${t("request.limits", { files: limits.maxFiles, file: limitBytes(t, limits.maxFileBytes, i18n.language), total: limitBytes(t, limits.maxTotalBytes, i18n.language) })}`}
      disabled={items.some((i) => i.state === "uploading")}
      onFiles={(files) => void add(files)}
    >
      {items.length > 0 && (
        <ul className="attachment-list" aria-label={t("request.files")}>
          {items.map((i) => (
            <FileRow
              key={i.key}
              name={i.file.name}
              meta={formatBytes(i.file.size, i18n.language)}
              progress={i.state === "uploading" ? { value: i.progress, label: t("planDiscussion.attachments.uploading", { name: i.file.name }), active: true } : undefined}
              error={fileError(t, i, i18n.language)}
              action={i.state === "refused" && (
                <Button variant="ghost" onClick={() => setItems((list) => list.filter((x) => x.key !== i.key))} aria-label={t("planDiscussion.attachments.remove", { name: i.file.name })}>
                  {t("planDiscussion.attachments.removeShort")}
                </Button>
              )}
            />
          ))}
        </ul>
      )}
    </FilePicker>
  );
}
