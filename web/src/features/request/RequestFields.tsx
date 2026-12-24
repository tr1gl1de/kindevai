import { useEffect, useRef, useState, type DragEvent, type KeyboardEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "../../ui/Button";
import { errorMessage } from "../../ui/errors";
import { FormAlert, Loading } from "../../ui/feedback";
import { SelectField, TextAreaField, TextField } from "../../ui/Field";
import { FilePicker, FileRow } from "../../ui/FilePicker";
import { formatBytes, formatDuration } from "../../ui/format";
import { LimitGauge } from "../../ui/LimitGauge";
import { Markdown } from "../../ui/Markdown";
import { limitBytes } from "../planDiscussion/Attachments";
import { RepositoryField } from "../tasks/RepositoryField";
import { fileError, pastedFiles } from "./files";
import type { RequestForm } from "./useRequestForm";
import "./request.css";

/**
 * The fields of a new task or card (KIN-369): title, what should be done, files, where to start. As wide as its place, a dialog,
 * a page or a panel; the buttons are RequestActions, for the place to put where it keeps its own.
 */
export function RequestFields({ form, id }: { form: RequestForm; id: string }) {
  const { t } = useTranslation();
  const { values, set, errors, register, target, phase, ready, restored } = form;
  const title = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (ready) title.current?.focus();
  }, [ready]);
  if (!ready) return <Loading />;
  const fixed = phase !== "write";

  // Files may be dropped anywhere on the form: beside the marked place the browser would open them instead.
  const onDrop = (e: DragEvent) => {
    if (e.defaultPrevented || !e.dataTransfer.files.length) return;
    e.preventDefault();
    form.add([...e.dataTransfer.files]);
  };
  const onKeyDown = (e: KeyboardEvent) => {
    // Not while an input method is choosing a word: its Enter belongs to it.
    if (e.key !== "Enter" || !(e.ctrlKey || e.metaKey) || e.nativeEvent.isComposing || e.repeat) return;
    e.preventDefault();
    void form.submit();
  };
  return (
    // oxlint-disable-next-line jsx-a11y/no-noninteractive-element-interactions -- shortcuts of the fields inside it
    <form
      id={id}
      className="request-form"
      noValidate
      aria-label={t(target.kind === "card" ? "request.cardTitle" : "tasks.createTitle")}
      onSubmit={(e) => {
        e.preventDefault();
        e.stopPropagation();
        void form.submit();
      }}
      onKeyDown={onKeyDown}
      onDragOver={(e) => e.dataTransfer.types.includes("Files") && e.preventDefault()}
      onDrop={onDrop}
      onPaste={(e) => {
        const files = pastedFiles(e.clipboardData, new Date());
        if (files.length === 0) return;
        e.preventDefault();
        form.add(files);
      }}
    >
      <FormAlert message={form.error} />
      {restored && phase === "write" && (
        <p className="row request-restored small">
          {t("request.restored")}{" "}
          <Button size="sm" variant="ghost" onClick={() => {
            form.reset();
            title.current?.focus();
          }}>
            {t("request.startOver")}
          </Button>
        </p>
      )}
      <div aria-live="polite" className="draft-notices">
        {form.other && (
          <p className="row draft-notice small">
            {t("request.draftOther")}
            <Button size="sm" variant="ghost" onClick={form.takeOther}>
              {t("request.draftTake")}
            </Button>
          </p>
        )}
        {form.secret && <p className="draft-notice small">{t("request.draftSecret")}</p>}
      </div>
      <TextField
        ref={(el) => {
          title.current = el;
          register("title")(el);
        }}
        label={t("tasks.taskTitle")}
        placeholder={t("request.titleExample")}
        error={errors.title}
        measure="full"
        value={values.title}
        maxLength={200}
        required
        disabled={fixed}
        autoComplete="off"
        onChange={(e) => set({ title: e.target.value })}
      />
      <What form={form} fixed={fixed} />
      <div className="request-where">
        {target.kind === "task" && target.projects.length > 1 && (
          // Another project has other repositories.
          <SelectField label={t("tasks.project")} value={values.projectId} disabled={fixed} onChange={(e) => set({ projectId: e.target.value, repository: "" })}>
            {target.projects.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </SelectField>
        )}
        {!fixed && <RepositoryField projectId={values.projectId} value={values.repository} onChange={(repository) => set({ repository })} />}
      </div>
      <Files form={form} fixed={fixed} />
      <p className="request-next">
        <strong>{t("request.nextTitle")}</strong>{" "}
        {target.kind === "card" ? t("request.nextCard", { column: target.column.title }) : t("request.nextTask", { button: t("tasks.planAI") })}
      </p>
    </form>
  );
}

/** What should be done, as Markdown; it can be read as it will look. */
function What({ form: { values, set, errors, register }, fixed }: { form: RequestForm; fixed: boolean }) {
  const { t } = useTranslation();
  const [preview, setPreview] = useState(false);
  const shown = preview && !errors.text; // an error is at the field
  return (
    <div className="request-what">
      {shown ? (
        <section className="request-preview" aria-label={t("request.text")}>
          <p className="request-label">{t("request.text")}</p>
          {values.text.trim() ? <Markdown breaks text={values.text} /> : <p className="muted">{t("issue.previewEmpty")}</p>}
        </section>
      ) : (
        <TextAreaField
          ref={register("text")}
          label={t("request.text")}
          hint={t("request.textHint")}
          placeholder={t("request.textExample")}
          error={errors.text}
          keepHint
          measure="full"
          rows={6}
          value={values.text}
          disabled={fixed}
          onChange={(e) => set({ text: e.target.value })}
        />
      )}
      {/* After the field for the keyboard, beside its label for the eye. */}
      <Button size="sm" variant="ghost" className="request-view" onClick={() => setPreview(!shown)}>
        {t(shown ? "request.toText" : "issue.preview")}
      </Button>
    </div>
  );
}

function Files({ form: { items, add, remove, limits }, fixed }: { form: RequestForm; fixed: boolean }) {
  const { t, i18n } = useTranslation();
  const l = limits.data;
  if (limits.isPending) return <Loading />;
  if (!l) {
    return (
      <div className="row">
        <p className="request-limits">{t("request.filesUnknown", { reason: errorMessage(t, limits.error) })}</p>
        <Button size="sm" onClick={() => void limits.refetch()}>{t("request.filesRetry")}</Button>
      </div>
    );
  }
  if (!l.files) return <p className="muted small">{t("request.filesOff")}</p>;
  const size = (b: number) => limitBytes(t, b, i18n.language);
  const uploading = items.filter((i) => i.state === "uploading").length;
  // KIN-409: the read-only limits as the use against them; a refused file takes no room.
  const kept = items.filter((i) => i.state !== "refused");
  return (
    <div>
      <p className="request-label">{t("request.files")}</p>
      <FilePicker
        label={t("planDiscussion.attachments.add")}
        hint={t("request.filesHint")}
        disabled={fixed}
        onFiles={add}
      >
        <p aria-live="polite" className="visually-hidden">
          {uploading > 0 ? t("planDiscussion.attachments.progress", { done: items.filter((i) => i.state === "done").length, total: items.length })
            : items.length > 0 && t("request.chosen", { count: items.length })}
        </p>
        {items.length > 0 && (
          <ul className="attachment-list" aria-label={t("request.files")}>
            {items.map((i) => (
              <FileRow
                key={i.key}
                name={i.file.name}
                meta={[formatBytes(i.file.size, i18n.language), i.state === "done" && t("request.uploaded")].filter(Boolean).join(" · ")}
                progress={i.state === "uploading" ? { value: i.progress, label: t("planDiscussion.attachments.uploading", { name: i.file.name }), active: true } : undefined}
                error={fileError(t, i, i18n.language)}
                action={
                  (!fixed || i.state === "refused") && (
                    <Button variant="ghost" onClick={() => remove(i.key)} aria-label={t("planDiscussion.attachments.remove", { name: i.file.name })}>
                      {t("planDiscussion.attachments.removeShort")}
                    </Button>
                  )
                }
              />
            ))}
          </ul>
        )}
      </FilePicker>
      <div className="request-gauges">
        <LimitGauge label={t("request.gaugeFiles")} value={kept.length} limit={l.maxFiles} unit={t("request.filesUnit")} size="compact" />
        <LimitGauge label={t("request.gaugeTotal")} value={kept.reduce((n, i) => n + i.file.size, 0)} limit={l.maxTotalBytes} format={size} size="compact" />
      </div>
      <p className="muted small request-limits">
        {t("request.limits", { files: l.maxFiles, file: size(l.maxFileBytes), total: size(l.maxTotalBytes) })}{" "}
        {t("request.kept", { finished: formatDuration(l.finishedGraceSec * 1000, i18n.language), failed: formatDuration(l.failedGraceSec * 1000, i18n.language) })}
        {l.maxAgeDays > 0 ? `, ${t("request.keptAtMost", { count: l.maxAgeDays })}` : "."}
      </p>
    </div>
  );
}

/** The buttons, for the foot of the place the form stands in. `id` is the form's. */
export function RequestActions({ form, id, onCancel, onOpen }: { form: RequestForm; id: string; onCancel: () => void; onOpen: () => void }) {
  const { t } = useTranslation();
  const card = form.target.kind === "card";
  if (form.phase === "left") {
    return (
      <>
        <LeftOver>{t(card ? "request.leftCard" : "request.leftTask")}</LeftOver>
        {form.retryable && <Button onClick={onOpen}>{t("request.openWithout")}</Button>}
        <Button variant="primary" onClick={form.retryable ? () => void form.submit() : onOpen}>
          {t(form.retryable ? "request.uploadAgain" : "request.openWithout")}
        </Button>
      </>
    );
  }
  return (
    <>
      <Button onClick={onCancel}>{t("tasks.createCancel")}</Button>
      <Button type="submit" form={id} variant="primary" aria-keyshortcuts="Control+Enter Meta+Enter" loading={form.phase !== "write"}
        loadingText={t(form.phase === "upload" ? "request.uploading" : "tasks.creating")}>
        {t(card ? "board.create" : "tasks.create")}
      </Button>
    </>
  );
}

/** Said when it appears: the buttons under it have changed. */
function LeftOver({ children }: { children: ReactNode }) {
  return <p role="alert" className="request-left">{children}</p>;
}
